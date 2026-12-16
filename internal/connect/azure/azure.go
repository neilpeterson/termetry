// Package azure is the azure connector: Azure Monitor metrics and Log
// Analytics queries (scoped to a resource, an Application Insights
// component or a workspace), and the parameter choices (subscriptions and
// resource groups). Every request goes through the guarded
// clients in internal/azure, so it is read-only and audited.
package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/neilpeterson/termetry/internal/config"

	az "github.com/neilpeterson/termetry/internal/azure"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/kql"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Type is the connector's type name.
const Type = "azure"

// RowCap is appended to every logs query that doesn't use _grain.
const RowCap = kql.RowCap

// GrainRowCap is appended instead to a logs query that uses _grain.
const GrainRowCap = kql.GrainRowCap

// UsesGrain reports whether kql uses _grain (a time series).
func UsesGrain(q string) bool { return kql.UsesGrain(q) }

// Timespan is a grain as a KQL timespan literal: 1m, 5m, 1h, 1d.
func Timespan(g time.Duration) string { return kql.Timespan(g) }

// LogsKQL is the KQL termetry sends for a logs query over window w
// (kql.Windowed). It returns the KQL and the cap.
func LogsKQL(q string, w data.Window, capDefault int) (string, int) {
	return kql.Windowed(q, w, capDefault)
}

// Connector opens azure connections. With no Clients it builds the guarded
// clients from the az login credential on the first Open.
type Connector struct {
	Clients *az.Clients

	once    sync.Once
	err     error    // why the clients couldn't be built
	regions *regions // resources' regions, for batching (#80)
}

// Offline is a connection with no clients: every query and choice fails
// with "Azure isn't available" (for tests).
func Offline() *Connection { return &Connection{name: Type} }

func (*Connector) Type() string { return Type }

// ValueFormat quotes several values in a KQL query, for in (${ns}) (#249).
func (*Connector) ValueFormat(kind string) string {
	if kind == "logs" || kind == "resource-graph" {
		return "quoted"
	}
	return ""
}

// ConfigSchema: an azure connection signs in with az login and takes one
// optional setting, the workspace its logs queries use by default.
func (*Connector) ConfigSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
		`"workspace":{"type":"string","description":` + workspaceDoc + `}}}`)
}

// workspaceDoc describes a workspace key (JSON text).
const workspaceDoc = `"Log Analytics workspace: its ARM ID or its Workspace ID (GUID); an address, not a credential"`

// QuerySchema is one metrics, logs, resource-graph or activity-log query,
// or a list of subscriptions, resource groups or resource types (#241).
func (*Connector) QuerySchema() json.RawMessage {
	return json.RawMessage(`{"oneOf":[` +
		`{"type":"object","additionalProperties":false,"required":["kind","resource","metric"],"properties":{` +
		`"kind":{"const":"metrics"},"resource":{"type":"string","description":"Azure resource ID"},"metric":{"type":"string"},` +
		`"aggregation":{"enum":["sum","avg","min","max","count"]},"split":{"type":"string"}}},` +
		`{"type":"object","additionalProperties":false,"properties":{` +
		`"kind":{"const":"logs"},"resource":{"type":"string","description":"Azure resource ID (a resource, or an Application Insights component)"},` +
		`"workspace":{"type":"string","description":` + workspaceDoc + `},"kql":{"type":"string"}},` +
		`"required":["kind","kql"],"not":{"required":["resource","workspace"]}},` +
		`{"type":"object","additionalProperties":false,"required":["kind","kql"],"properties":{` +
		`"kind":{"const":"resource-graph"},"kql":{"type":"string","description":"a Resource Graph query (its KQL dialect)"},` +
		`"subscriptions":{"type":"array","items":{"type":"string"},"description":"subscription IDs to read; none: every subscription the sign-in can see"},` +
		`"management-group":{"type":"string","description":"a management group ID to read, instead of subscriptions"}},` +
		`"not":{"required":["subscriptions","management-group"]}},` +
		`{"type":"object","additionalProperties":false,"required":["kind"],"properties":{` +
		`"kind":{"const":"subscriptions","description":"the subscriptions you can read: columns id and name"}}},` +
		`{"type":"object","additionalProperties":false,"required":["kind","subscription"],"properties":{"kind":{"enum":["resource-groups","resource-types"],"description":"a subscription's resource groups (column name) or its resources' types (column type)"},"subscription":{"type":"string","description":"a subscription ID, or ${sub}"}}},` +
		`{"type":"object","additionalProperties":false,"required":["kind"],"properties":{` +
		`"kind":{"const":"activity-log"},"subscription":{"type":"string","description":"the subscription ID whose Activity Log to read"},` +
		`"resource-group":{"type":"string","description":"only this resource group's operations"},` +
		`"resource":{"type":"string","description":"only this resource's operations (an Azure resource ID; it names the subscription)"},` +
		`"resource-type":{"type":"string","description":"only this resource type (Microsoft.Compute/virtualMachines) or provider (Microsoft.Compute)"},` +
		`"status":{"type":"string","description":"only operations whose latest status is this: Succeeded, Failed, Started, Accepted…"},` +
		`"level":{"type":"string","description":"Critical, Error, Warning, Informational or Verbose"},` +
		`"category":{"type":"string","description":"Administrative, ServiceHealth, ResourceHealth, Alert, Autoscale, Recommendation, Security or Policy"},` +
		`"operation":{"type":"string","description":"an operation name or display name; * matches anything (Microsoft.Compute/virtualMachines/*)"},` +
		`"caller":{"type":"string","description":"who started the operation: a user, an app or a service principal"},` +
		`"count":{"type":"boolean","description":"count operations per time bucket instead of listing them"},` +
		`"split":{"enum":["status","operation","caller","level","category","resource","resourceGroup","resourceType"]},` +
		`"columns":{"type":"array","items":{"enum":["time","operation","operationName","status","subStatus","caller","level","category","resource","resourceGroup","resourceType","resourceId","correlationId"]}},` +
		`"limit":{"type":"integer","minimum":1,"maximum":5000,"description":"how many events to read (default 200 for a table, 2000 for a count)"}},` +
		`"anyOf":[{"required":["subscription"]},{"required":["resource"]}]}]}`)
}

// Aggregations are a metrics query's aggregations; sum is the default.
var Aggregations = []string{"sum", "avg", "min", "max", "count"}

// No ? or #: either would change the request the ID goes into (#262).
var resourceRE = regexp.MustCompile(`(?i)^/subscriptions/[^/?#]+/resourceGroups/[^/?#]+/providers/[^/?#]+/[^/?#]+/[^/?#]+(/[^/?#]+/[^/?#]+)*$`)

// settings are an azure connection's settings.
type settings struct {
	Workspace string `json:"workspace,omitempty"`
}

// readSettings reads a connection's settings; empty or null is none.
func readSettings(cfg json.RawMessage) (settings, error) {
	var m map[string]any
	if t := bytes.TrimSpace(cfg); len(t) > 0 && string(t) != "null" {
		if err := json.Unmarshal(cfg, &m); err != nil {
			return settings{}, err
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var s settings
	for _, k := range keys {
		if k != "workspace" {
			return s, fmt.Errorf("unknown setting %q: an azure connection takes type and workspace (it signs in with az login)", k)
		}
		ws, ok := m[k].(string)
		if !ok {
			return s, errors.New("workspace must be text")
		}
		if err := checkWorkspace(ws); err != nil {
			return s, err
		}
		s.Workspace = ws
	}
	return s, nil
}

// CheckConfig checks an azure connection's settings: only workspace.
func (*Connector) CheckConfig(cfg json.RawMessage) error {
	_, err := readSettings(cfg)
	return err
}

// wholePlaceholder is a value that is all <placeholder>, left to fill in.
var wholePlaceholder = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9_-]*>$`)

// checkWorkspace accepts a workspace's ARM ID or its Workspace ID (GUID),
// or a <placeholder> still to be filled in.
func checkWorkspace(ws string) error {
	if az.IsGUID(ws) || az.IsWorkspaceID(ws) || wholePlaceholder.MatchString(ws) {
		return nil
	}
	return fmt.Errorf("workspace %q is not a workspace ARM ID (/subscriptions/…/providers/Microsoft.OperationalInsights/workspaces/<name>) or a Workspace ID (GUID)", ws)
}

// ErrNeedTarget is the error for a logs query with nowhere to run.
var ErrNeedTarget = errors.New("a logs query needs resource or workspace (or a connection with workspace)")

// CheckQueryOn checks a query as CheckQuery does, and that a logs query
// has a resource, a workspace or a connection whose workspace it uses.
func (c *Connector) CheckQueryOn(cfg, fields json.RawMessage) error {
	if err := c.CheckQuery(fields); err != nil {
		return err
	}
	s, err := readSettings(cfg)
	if err != nil {
		return err
	}
	v, _ := decodeQuery(connect.Query{Fields: fields})
	if v.Kind == "logs" && v.Resource == "" && v.Workspace == "" && s.Workspace == "" {
		return ErrNeedTarget
	}
	return nil
}

// CheckQuery checks a metrics or logs query's keys and values.
func (*Connector) CheckQuery(fields json.RawMessage) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(fields, &raw); err != nil {
		return err
	}
	var kind string
	json.Unmarshal(raw["kind"], &kind)
	allowed := map[string][]string{
		"metrics":        {"kind", "resource", "metric", "aggregation", "split"},
		"logs":           {"kind", "resource", "workspace", "kql"},
		"resource-graph": {"kind", "kql", "subscriptions", "management-group"},
		"activity-log":   activityKeys,
		// parameter lists (#241)
		"subscriptions":   {"kind"},
		"resource-groups": {"kind", "subscription"},
		"resource-types":  {"kind", "subscription"},
	}[kind]
	if allowed == nil {
		return fmt.Errorf("kind %q: use %s", kind, strings.Join(Kinds, ", "))
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !slices.Contains(allowed, k) {
			if len(allowed) == 1 {
				return fmt.Errorf("unknown key %q: a %s query takes only kind", k, kind)
			}
			return fmt.Errorf("unknown key %q for a %s query: use %s", k, kind, strings.Join(allowed[1:], ", "))
		}
		if kind == "activity-log" {
			continue // checkActivity checks the types
		}
		if k == "subscriptions" {
			var subs []string
			if json.Unmarshal(raw[k], &subs) != nil {
				return errors.New("subscriptions must be a list of subscription IDs")
			}
			continue
		}
		var s string
		if json.Unmarshal(raw[k], &s) != nil {
			return fmt.Errorf("%s must be text", k)
		}
	}
	if kind == "activity-log" {
		if err := checkActivityTypes(raw); err != nil {
			return err
		}
	}
	v, err := decodeQuery(connect.Query{Fields: fields})
	if err != nil {
		return err
	}
	switch kind {
	case "activity-log":
		return checkActivity(raw, v)
	case "metrics":
		if !resourceRE.MatchString(v.Resource) {
			return fmt.Errorf("resource %q is not an Azure resource ID", v.Resource)
		}
		if strings.TrimSpace(v.Metric) == "" {
			return errors.New("metric is required (an Azure Monitor metric name, e.g. Requests)")
		}
		if v.Aggregation != "" && !slices.Contains(Aggregations, v.Aggregation) {
			return fmt.Errorf("aggregation %q: use one of %s", v.Aggregation, strings.Join(Aggregations, ", "))
		}
	case "logs":
		if err := checkTarget(v.Resource, v.Workspace); err != nil {
			return err
		}
		if strings.TrimSpace(v.KQL) == "" {
			return errors.New("kql is required")
		}
	case "resource-groups", "resource-types":
		if v.Subscription == "" {
			return errors.New("subscription is required: a subscription ID, or ${sub}")
		}
	case "resource-graph":
		if strings.TrimSpace(v.KQL) == "" {
			return errors.New("kql is required (a Resource Graph query, e.g. Resources | summarize count() by type)")
		}
		if len(v.Subscriptions) > 0 && v.ManagementGroup != "" {
			return errors.New("use subscriptions or management-group, not both")
		}
		for _, s := range v.Subscriptions {
			if !az.IsGUID(s) && !strings.Contains(s, "${") && !wholePlaceholder.MatchString(s) {
				return fmt.Errorf("subscriptions: %q isn't a subscription ID", s)
			}
		}
	}
	return nil
}

// checkTarget checks a logs query's resource and workspace, either of which
// may be empty (the connection's workspace is checked on its own).
func checkTarget(resource, workspace string) error {
	switch {
	case resource != "" && workspace != "":
		return errors.New("use resource or workspace, not both")
	case resource != "":
		if !resourceRE.MatchString(resource) {
			return fmt.Errorf("resource %q is not an Azure resource ID", resource)
		}
	case workspace != "":
		return checkWorkspace(workspace)
	}
	return nil
}

// Open opens a connection named name. When the clients can't be built (no
// Azure CLI, say), the connection still opens and every query fails with
// that error, so panes show it and the dashboard stays up.
func (c *Connector) Open(name string, cfg json.RawMessage, env connect.Env) (connect.Connection, error) {
	c.once.Do(func() {
		c.regions = newRegions("") // clients given (tests): regions in memory only
		if c.Clients != nil {
			return
		}
		cl, err := az.New()
		if err != nil {
			c.err = err
			f := failing{err}
			c.Clients = &az.Clients{Metrics: f, Logs: f, Graph: f, Activity: f, Discovery: f}
			return
		}
		c.Clients = cl
		c.regions = newRegions(RegionsPath())
	})
	s, err := readSettings(cfg)
	if err != nil {
		return nil, err
	}
	return &Connection{name: name, c: *c.Clients, workspace: s.Workspace, key: settingsKey(s), regions: c.regions}, nil
}

// CacheFiles is the connector's own file in the cache folder, for
// `termetry cache clear` (connect.CacheFiler).
func (*Connector) CacheFiles() []string { return []string{RegionsPath()} }

// RegionsPath is the file in the cache folder that remembers resources'
// regions.
func RegionsPath() string { return filepath.Join(config.CacheDir(), "regions.json") }

// settingsKey is the connection's type and a hash of its resolved settings.
func settingsKey(s settings) string {
	b, _ := json.Marshal(s)
	return connect.SettingsKey(Type, b)
}

// failing stands in for the clients when they can't be built.
type failing struct{ err error }

func (f failing) List(context.Context, string, az.MetricQuery) (az.MetricResponse, error) {
	return az.MetricResponse{}, f.err
}

func (f failing) QueryResource(context.Context, string, string, time.Time, time.Time) (az.LogResponse, error) {
	return az.LogResponse{}, f.err
}

func (f failing) QueryWorkspace(context.Context, string, string, time.Time, time.Time) (az.LogResponse, error) {
	return az.LogResponse{}, f.err
}

func (f failing) Resources(context.Context, az.GraphQuery) (az.GraphResponse, error) {
	return az.GraphResponse{}, f.err
}

func (f failing) Events(context.Context, az.ActivityQuery) ([]az.Event, bool, error) {
	return nil, false, f.err
}

func (f failing) Subscriptions(context.Context) ([]az.Named, error) { return nil, f.err }

func (f failing) ResourceGroups(context.Context, string) ([]az.Named, error) { return nil, f.err }

func (f failing) ResourceTypes(context.Context, string) ([]az.Named, error) { return nil, f.err }

var (
	_ connect.Connector = (*Connector)(nil)
	_ connect.Keyer     = (*Connection)(nil)
	_ connect.Reacher   = (*Connection)(nil)
)

// Hosts are the Azure endpoints a connection can reach, whatever its
// settings (az.Allowlist): Resource Manager (resources, Resource Graph,
// the activity log), Log Analytics and the regional metrics batch.
var Hosts = []string{"management.azure.com", "api.loganalytics.io", "*.metrics.monitor.azure.com"}

// Reach (connect.Reacher): Azure's own endpoints, signed in with az login.
func (c *Connection) Reach() connect.Reach {
	return connect.Reach{Hosts: Hosts, SignIn: "az login"}
}

// Connection runs metrics and logs queries.
type Connection struct {
	name      string
	c         az.Clients
	workspace string // the default workspace of logs queries ("" = none)
	key       string
	regions   *regions
}

func (c *Connection) Name() string { return c.name }

// Key is the connection's type and a hash of its settings (the cache key).
func (c *Connection) Key() string {
	if c.key == "" {
		return settingsKey(settings{Workspace: c.workspace})
	}
	return c.key
}

// target is where a logs query runs: its resource, else its workspace,
// else the connection's workspace. workspace reports which kind it is.
func (c *Connection) target(v query) (id string, workspace bool, err error) {
	switch {
	case v.Resource != "" && v.Workspace != "":
		return "", false, errors.New("use resource or workspace, not both")
	case v.Resource != "":
		return v.Resource, az.IsWorkspaceID(v.Resource), nil
	case v.Workspace != "":
		return v.Workspace, true, nil
	case c.workspace != "":
		return c.workspace, true, nil
	}
	return "", false, ErrNeedTarget
}

// runLogs runs kql against a resource or a workspace: an ARM ID through the
// resource-centric query, a Workspace ID (GUID) through the workspace query.
func (c *Connection) runLogs(ctx context.Context, id, kql string, start, end time.Time) (az.LogResponse, error) {
	if c.c.Logs == nil {
		return az.LogResponse{}, errors.New("Azure isn't available")
	}
	if az.IsGUID(id) {
		return c.c.Logs.QueryWorkspace(ctx, id, kql, start, end)
	}
	return c.c.Logs.QueryResource(ctx, id, kql, start, end)
}

// query is any azure query's fields.
type query struct {
	Kind        string `json:"kind"`
	Resource    string `json:"resource"`
	Metric      string `json:"metric"`
	Aggregation string `json:"aggregation"`
	Split       string `json:"split"`
	Workspace   string `json:"workspace"`
	KQL         string `json:"kql"`
	// resource-graph (#350)
	Subscriptions   []string `json:"subscriptions"`
	ManagementGroup string   `json:"management-group"`
	// activity-log (#352); split and resource are shared with metrics
	Subscription  string   `json:"subscription"`
	ResourceGroup string   `json:"resource-group"`
	ResourceType  string   `json:"resource-type"`
	Status        string   `json:"status"`
	Level         string   `json:"level"`
	Category      string   `json:"category"`
	Operation     string   `json:"operation"`
	Caller        string   `json:"caller"`
	Count         bool     `json:"count"`
	Columns       []string `json:"columns"`
	Limit         int      `json:"limit"`
}

// decodeQuery reads a query's fields strictly: an unknown field is an error.
func decodeQuery(q connect.Query) (query, error) {
	var v query
	dec := json.NewDecoder(bytes.NewReader(q.Fields))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, fmt.Errorf("bad azure query: %v", err)
	}
	return v, nil
}

// aggNames maps Azure's aggregation names to the ones a pane uses.
var aggNames = map[string]string{"Total": "sum", "Average": "avg", "Minimum": "min", "Maximum": "max", "Count": "count"}

// azureAggregation is Azure Monitor's name for a file's aggregation.
func azureAggregation(a string) string {
	for azName, name := range aggNames {
		if name == a {
			return azName
		}
	}
	return "Total"
}

// Describe names a query's resource and says what it reads.
func (c *Connection) Describe(q connect.Query) connect.Description {
	v, _ := decodeQuery(q)
	name := resourceName(v.Resource)
	switch v.Kind {
	case "metrics":
		return connect.Description{Name: name, Caption: metricsCaption(v.Metric, v.Aggregation, v.Split), From: "Azure Monitor"}
	case "logs":
		d := connect.Description{Caption: logsCaption(v.KQL), From: "Log Analytics"}
		id, ws, err := c.target(v)
		switch {
		case err != nil:
			d.Name = name
		case ws:
			d.Name, d.Empty = workspaceName(id), "no rows for this range"
		default:
			d.Name = resourceName(id)
			d.Empty = "no rows for this range; is diagnostic logging on for " + d.Name + "?"
		}
		return d
	}
	if v.Kind == "resource-graph" {
		d := connect.Description{Caption: graphCaption(v.KQL), From: "Resource Graph", Empty: "no resources match", Snapshot: true}
		switch {
		case v.ManagementGroup != "":
			d.Name = v.ManagementGroup
		case len(v.Subscriptions) == 1:
			d.Name = v.Subscriptions[0]
		case len(v.Subscriptions) > 1:
			d.Name = fmt.Sprintf("%d subscriptions", len(v.Subscriptions))
		default:
			d.Name = "all subscriptions"
		}
		return d
	}
	if v.Kind == "activity-log" {
		return activityDescription(v)
	}
	if isList(v.Kind) {
		return connect.Description{Name: c.name, Caption: strings.ReplaceAll(v.Kind, "-", " "), From: "Azure Resource Manager", Empty: "none found", Snapshot: true}
	}
	return connect.Description{Name: name, Caption: v.Kind, From: "Azure"}
}

// graphCaption is a resource-graph query's caption: resource graph · <its
// first table>.
func graphCaption(kql string) string {
	return "resource graph · " + strings.TrimPrefix(logsCaption(kql), "logs · ")
}

// metricsCaption is a metrics query's caption: Requests (sum) by code.
func metricsCaption(metric, agg, split string) string {
	if agg == "" {
		agg = "sum"
	}
	caption := metric + " (" + agg + ")"
	if split != "" {
		caption += " by " + split
	}
	return caption
}

// logsCaption is a logs query's caption: logs · <its first table>.
func logsCaption(kql string) string {
	table := "logs"
	if f := strings.Fields(kql); len(f) > 0 {
		table = f[0]
	}
	return "logs · " + table
}

// workspaceName is a workspace's name: the last segment of its ARM ID, or
// the first 8 characters of its Workspace ID (GUID).
func workspaceName(id string) string {
	if az.IsGUID(id) {
		return id[:8]
	}
	return resourceName(id)
}

// resourceName is the last segment of a resource ID (the resource's name).
func resourceName(id string) string {
	parts := strings.Split(strings.Trim(id, "/"), "/")
	return parts[len(parts)-1]
}

// Query runs q for w. Failures come back as *az.Error with a message for
// the user.
func (c *Connection) Query(ctx context.Context, q connect.Query, w data.Window) ([]frame.Frame, error) {
	v, err := decodeQuery(q)
	if err != nil {
		return nil, err
	}
	switch v.Kind {
	case "metrics":
		if c.c.Metrics == nil {
			return nil, errors.New("Azure isn't available")
		}
		resp, err := c.c.Metrics.List(ctx, v.Resource, az.MetricQuery{
			Name: v.Metric, Aggregation: azureAggregation(v.Aggregation), Split: v.Split,
			Start: w.Start, End: w.End, Grain: w.Grain,
		})
		if err != nil {
			return nil, az.Explain(err, v.Resource)
		}
		c.regions.set(v.Resource, resp.Region)
		return []frame.Frame{metricsFrame(resp, v, w, time.Now())}, nil
	case "logs":
		if c.c.Logs == nil {
			return nil, errors.New("Azure isn't available")
		}
		id, _, err := c.target(v)
		if err != nil {
			return nil, err
		}
		text, limit := LogsKQL(v.KQL, w, RowCap)
		resp, err := c.runLogs(ctx, id, text, w.Start, w.End)
		if err != nil {
			return nil, az.Explain(err, id)
		}
		f := logsFrame(resp, time.Now())
		connect.AggregationsFromNames(&f)
		if UsesGrain(v.KQL) { // only a query that bins by _grain is a time series
			f.Meta.Type, f.Meta.Grain = frame.SeriesLong, w.Grain
		}
		if len(resp.Rows) >= limit {
			f.Meta.Capped = limit
		}
		return []frame.Frame{f}, nil
	case "resource-graph":
		if c.c.Graph == nil {
			return nil, errors.New("Azure isn't available")
		}
		resp, err := c.c.Graph.Resources(ctx, az.GraphQuery{KQL: v.KQL, Subscriptions: v.Subscriptions, ManagementGroup: v.ManagementGroup})
		if err != nil {
			return nil, az.Explain(err, "")
		}
		f := logsFrame(resp.LogResponse, time.Now()) // always a table: inventory has no window
		if resp.Truncated {
			f.Meta.Capped = len(resp.Rows)
		}
		return []frame.Frame{f}, nil
	case "activity-log":
		return c.activity(ctx, v, w)
	case "subscriptions", "resource-groups", "resource-types":
		return c.list(ctx, v)
	}
	return nil, fmt.Errorf("unknown azure query kind %q (%s)", v.Kind, strings.Join(Kinds, ", "))
}

// Kinds are the azure query kinds.
var Kinds = []string{"metrics", "logs", "resource-graph", "activity-log", "subscriptions", "resource-groups", "resource-types"}

// isList reports whether kind is one of the lists a query parameter's
// choices come from (#241).
func isList(kind string) bool {
	return kind == "subscriptions" || kind == "resource-groups" || kind == "resource-types"
}

// list answers a subscriptions, resource-groups or resource-types query
// (#241) with a table: id and name for subscriptions (a parameter's value
// and label), name for groups, type for resource types. ARM GETs the guard
// allows.
func (c *Connection) list(ctx context.Context, v query) ([]frame.Frame, error) {
	if c.c.Discovery == nil {
		return nil, errors.New("Azure isn't available")
	}
	var ns []az.Named
	var err error
	switch v.Kind {
	case "subscriptions":
		ns, err = c.c.Discovery.Subscriptions(ctx)
	case "resource-groups":
		ns, err = c.c.Discovery.ResourceGroups(ctx, v.Subscription)
	case "resource-types":
		ns, err = c.c.Discovery.ResourceTypes(ctx, v.Subscription)
	}
	if err != nil {
		return nil, err
	}
	ids, names := make([]string, len(ns)), make([]string, len(ns))
	for i, n := range ns {
		ids[i], names[i] = n.ID, n.Name
	}
	return []frame.Frame{listFrame(v.Kind, ids, names, time.Now())}, nil
}

// listFrame is a list kind's table: id and name for subscriptions, name
// for resource groups, type for resource types.
func listFrame(kind string, ids, names []string, now time.Time) frame.Frame {
	col := func(name string, vs []string) frame.Field {
		out := make([]any, len(vs))
		for i, v := range vs {
			out[i] = v
		}
		return frame.Field{Name: name, Type: frame.String, Values: out}
	}
	f := frame.Frame{Meta: frame.Meta{Type: frame.Table, Fetched: now}}
	switch kind {
	case "subscriptions":
		f.Fields = []frame.Field{col("id", ids), col("name", names)}
	case "resource-groups":
		f.Fields = []frame.Field{col("name", ids)}
	default:
		f.Fields = []frame.Field{col("type", ids)}
	}
	return f
}

// Incremental (connect.Incremental): a metrics query always (each bucket
// is aggregated on its own); a logs query that bins by _grain unless its
// KQL spans buckets (kql.SpansBuckets). Everything else is fetched in full.
func (c *Connection) Incremental(q connect.Query) bool {
	v, err := decodeQuery(q)
	if err != nil {
		return false
	}
	switch v.Kind {
	case "metrics":
		return true
	case "logs":
		return UsesGrain(v.KQL) && !kql.SpansBuckets(v.KQL)
	}
	return false
}

// metricsFrame places points into fixed grain buckets from w.Start: a time
// field, then one number field per series (labeled with its split value),
// trimmed after the last bucket with data so lines don't dive to 0.
func metricsFrame(resp az.MetricResponse, q query, w data.Window, now time.Time) frame.Frame {
	size := max(1, int(math.Ceil(float64(w.End.Sub(w.Start))/float64(w.Grain))))
	dims := map[string][]float64{}
	has := map[string][]bool{} // buckets with a point: the rest are filled by frame.Fill
	var keys []string
	last := -1
	for _, ts := range resp.Series {
		vals := dims[ts.Dim]
		if vals == nil {
			vals = make([]float64, size)
			has[ts.Dim] = make([]bool, size)
			keys = append(keys, ts.Dim)
		}
		for _, p := range ts.Points {
			i := int(p.Time.Sub(w.Start) / w.Grain)
			if i < 0 || i >= size {
				continue
			}
			vals[i] += p.Value
			has[ts.Dim][i] = true
			last = max(last, i)
		}
		dims[ts.Dim] = vals
	}
	sort.Strings(keys)
	n := last + 1
	times := make([]any, n)
	for i := range times {
		times[i] = w.Start.Add(time.Duration(i) * w.Grain)
	}
	f := frame.Frame{
		Name:   q.Metric,
		Fields: []frame.Field{{Name: "time", Type: frame.Time, Values: times}},
		Meta:   frame.Meta{Type: frame.Series, Fetched: now, Grain: w.Grain},
	}
	for _, k := range keys {
		agg := q.Aggregation
		if agg == "" {
			agg = "sum"
		}
		// a bucket with no point is 0 for sum and count, else carries the
		// last value forward: an average's gap never dives to 0 (#264)
		vals := make([]any, n)
		for i := range vals {
			if has[k][i] {
				vals[i] = dims[k][i]
			}
		}
		frame.Fill(vals, agg)
		fl := frame.Field{Name: q.Metric, Type: frame.Number, Values: vals, Config: frame.FieldConfig{Unit: resp.Unit, Aggregation: agg}}
		if q.Split != "" {
			fl.Labels = map[string]string{q.Split: k}
		}
		f.Fields = append(f.Fields, fl)
	}
	return f
}

// logsFrame is a log query's first table, one field per column.
func logsFrame(resp az.LogResponse, now time.Time) frame.Frame {
	cols := make([]kql.Column, len(resp.Cols))
	for i, c := range resp.Cols {
		cols[i] = kql.Column{Name: c.Name, Type: c.Type}
	}
	return kql.Frame(cols, resp.Rows, now)
}

var _ connect.CacheFiler = (*Connector)(nil)
