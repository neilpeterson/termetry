package azure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	az "github.com/neilpeterson/termetry/internal/azure"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/noise"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// The activity-log kind (#352): a subscription's Activity Log, one row per
// operation, as a table or as counts per bucket.

// ActivityKeys are an activity-log query's keys.
var ActivityKeys = []string{"kind", "subscription", "resource-group", "resource", "resource-type", "status", "level", "category", "operation", "caller", "count", "split", "columns", "limit"}

// ActivityLevels and ActivityCategories are the values Azure gives an
// event's level and category.
var (
	ActivityLevels     = []string{"Critical", "Error", "Warning", "Informational", "Verbose"}
	ActivityCategories = []string{"Administrative", "ServiceHealth", "ResourceHealth", "Alert", "Autoscale", "Recommendation", "Security", "Policy"}
)

// ActivityRetention is how far back Azure keeps the Activity Log.
const ActivityRetention = 90 * 24 * time.Hour

// Activity limits: events read, by default for a table and for a count,
// and at most.
const (
	ActivityTableLimit = 200
	ActivityCountLimit = 2000
	ActivityMaxLimit   = 5000
)

// Operation is one Activity Log operation: its events grouped, with the
// latest event's time, status and level.
type Operation struct {
	Time          time.Time
	Operation     string
	OperationName string
	Status        string
	SubStatus     string
	Caller        string
	Level         string
	Category      string
	ResourceGroup string
	ResourceType  string
	ResourceID    string
	CorrelationID string
}

// Operations groups events into operations (by operation ID and name; an
// event without an operation ID is its own), newest first. The latest
// event gives the time, status, sub-status and level; the caller is the
// latest event's that names one.
func Operations(events []az.Event) []Operation {
	type acc struct {
		op     Operation
		latest time.Time
	}
	idx := map[string]int{}
	var accs []acc
	for _, e := range events {
		k := strings.ToLower(e.OperationID + "|" + e.OperationName)
		if e.OperationID == "" {
			k = "event|" + e.EventID + "|" + e.Time.String()
		}
		i, ok := idx[k]
		if !ok {
			i = len(accs)
			idx[k] = i
			accs = append(accs, acc{op: Operation{Operation: e.Operation, OperationName: e.OperationName, Category: e.Category,
				ResourceGroup: e.ResourceGroup, ResourceType: e.ResourceType, ResourceID: e.ResourceID, CorrelationID: e.CorrelationID}})
		}
		a := &accs[i]
		if a.latest.IsZero() || e.Time.After(a.latest) {
			a.latest = e.Time
			a.op.Time, a.op.Status, a.op.SubStatus, a.op.Level = e.Time, e.Status, e.SubStatus, e.Level
			if e.Caller != "" {
				a.op.Caller = e.Caller
			}
		} else if a.op.Caller == "" {
			a.op.Caller = e.Caller
		}
	}
	out := make([]Operation, len(accs))
	for i, a := range accs {
		out[i] = a.op
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// activityColumn is one table column of an activity-log query.
type activityColumn struct {
	name string
	typ  frame.FieldType
	get  func(Operation) any
}

func text(s string) any {
	if s == "" {
		return nil
	}
	return s
}

var activityColumns = []activityColumn{
	{"time", frame.Time, func(o Operation) any { return o.Time }},
	{"operation", frame.String, func(o Operation) any { return text(o.Operation) }},
	{"operationName", frame.String, func(o Operation) any { return text(o.OperationName) }},
	{"status", frame.String, func(o Operation) any { return text(o.Status) }},
	{"subStatus", frame.String, func(o Operation) any { return text(o.SubStatus) }},
	{"caller", frame.String, func(o Operation) any { return text(o.Caller) }},
	{"level", frame.String, func(o Operation) any { return text(o.Level) }},
	{"category", frame.String, func(o Operation) any { return text(o.Category) }},
	{"resource", frame.String, func(o Operation) any { return text(resourceNameOf(o.ResourceID)) }},
	{"resourceGroup", frame.String, func(o Operation) any { return text(o.ResourceGroup) }},
	{"resourceType", frame.String, func(o Operation) any { return text(o.ResourceType) }},
	{"resourceId", frame.String, func(o Operation) any { return text(o.ResourceID) }},
	{"correlationId", frame.String, func(o Operation) any { return text(o.CorrelationID) }},
}

// ActivityDefaultColumns are what a table shows when its query names none.
var ActivityDefaultColumns = []string{"time", "operation", "status", "resource", "caller"}

// ActivityColumns are every column an activity-log table has, in order.
func ActivityColumns() []string {
	out := make([]string, len(activityColumns))
	for i, c := range activityColumns {
		out[i] = c.name
	}
	return out
}

// ActivitySplits are what a count can split by.
var ActivitySplits = []string{"status", "operation", "caller", "level", "category", "resource", "resourceGroup", "resourceType"}

func resourceNameOf(id string) string {
	if id == "" {
		return ""
	}
	return resourceName(id)
}

// splitValue is the value an operation counts under for split.
func splitValue(split string, o Operation) string {
	i := slices.IndexFunc(activityColumns, func(c activityColumn) bool { return c.name == split })
	if i < 0 {
		return "none"
	}
	if s, ok := activityColumns[i].get(o).(string); ok && s != "" {
		return s
	}
	return "none"
}

// activityLimit is how many events q reads.
func (v query) activityLimit() int {
	switch {
	case v.Limit > 0:
		return v.Limit
	case v.Count:
		return ActivityCountLimit
	}
	return ActivityTableLimit
}

// checkActivity checks an activity-log query's values (its keys are
// already known).
func checkActivity(raw map[string]json.RawMessage, v query) error {
	if err := checkActivityTypes(raw); err != nil {
		return err
	}
	param := func(s string) bool { return strings.Contains(s, "${") || wholePlaceholder.MatchString(s) }
	switch {
	case v.Subscription == "" && v.Resource == "":
		return errors.New("an activity-log query needs subscription (or resource)")
	case v.Resource != "" && v.Subscription != "":
		return errors.New("use subscription or resource, not both: a resource ID names its subscription")
	case v.Resource != "" && v.ResourceGroup != "":
		return errors.New("use resource-group or resource, not both")
	}
	if v.Subscription != "" && !az.IsGUID(v.Subscription) && !param(v.Subscription) {
		return fmt.Errorf("subscription %q isn't a subscription ID", v.Subscription)
	}
	if v.Resource != "" && !resourceRE.MatchString(v.Resource) && !param(v.Resource) {
		return fmt.Errorf("resource %q is not an Azure resource ID", v.Resource)
	}
	oneOf := func(key, val string, vals []string) error {
		if val == "" || param(val) || slices.ContainsFunc(vals, func(x string) bool { return strings.EqualFold(x, val) }) {
			return nil
		}
		return fmt.Errorf("%s %q: use one of %s", key, val, strings.Join(vals, ", "))
	}
	if err := oneOf("level", v.Level, ActivityLevels); err != nil {
		return err
	}
	if err := oneOf("category", v.Category, ActivityCategories); err != nil {
		return err
	}
	switch {
	case v.Split != "" && !v.Count:
		return errors.New("split needs count: true (a table shows every column)")
	case len(v.Columns) > 0 && v.Count:
		return errors.New("columns are for a table: drop count, or drop columns")
	case v.Split != "" && !slices.Contains(ActivitySplits, v.Split):
		return fmt.Errorf("split %q: use one of %s", v.Split, strings.Join(ActivitySplits, ", "))
	}
	for _, c := range v.Columns {
		if !slices.Contains(ActivityColumns(), c) {
			return fmt.Errorf("columns: %q isn't an activity-log column: use %s", c, strings.Join(ActivityColumns(), ", "))
		}
	}
	if _, ok := raw["limit"]; ok && (v.Limit < 1 || v.Limit > ActivityMaxLimit) {
		return fmt.Errorf("limit must be 1 to %d (events read)", ActivityMaxLimit)
	}
	return nil
}

// checkActivityTypes checks each key's type: count is true or false, limit
// a number, columns a list, the rest text.
func checkActivityTypes(raw map[string]json.RawMessage) error {
	for _, k := range ActivityKeys {
		r, ok := raw[k]
		if !ok {
			continue
		}
		var err error
		switch k {
		case "count":
			var b bool
			if json.Unmarshal(r, &b) != nil {
				err = errors.New("count must be true or false")
			}
		case "limit":
			var n int
			if json.Unmarshal(r, &n) != nil {
				err = errors.New("limit must be a whole number")
			}
		case "columns":
			var cs []string
			if json.Unmarshal(r, &cs) != nil {
				err = errors.New("columns must be a list of column names")
			}
		default:
			var s string
			if json.Unmarshal(r, &s) != nil {
				err = fmt.Errorf("%s must be text", k)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// activityQuery is the read for v over w: the server's filters and the
// window, its start no older than Azure keeps.
func activityQuery(v query, w data.Window) az.ActivityQuery {
	q := az.ActivityQuery{Subscription: v.Subscription, ResourceGroup: v.ResourceGroup, Resource: v.Resource,
		Start: w.Start, End: w.End, Max: v.activityLimit()}
	if oldest := w.End.Add(-ActivityRetention); q.Start.Before(oldest) {
		q.Start = oldest
	}
	if v.ResourceType != "" && v.Resource == "" && v.ResourceGroup == "" {
		q.Provider, _, _ = strings.Cut(v.ResourceType, "/")
	}
	return q
}

// activity runs an activity-log query.
func (c *Connection) activity(ctx context.Context, v query, w data.Window) ([]frame.Frame, error) {
	if c.c.Activity == nil {
		return nil, errors.New("Azure isn't available")
	}
	q := activityQuery(v, w)
	events, truncated, err := c.c.Activity.Events(ctx, q)
	if err != nil {
		return nil, az.Explain(err, v.Resource)
	}
	capped := 0
	if truncated {
		capped = q.Max
	}
	return activityFrames(v, events, w, time.Now(), capped), nil
}

// ActivityFrames is what an activity-log query (its fields) returns for
// events read in w. The demo connection builds its answers with it.
func ActivityFrames(fields json.RawMessage, events []az.Event, w data.Window, now time.Time) []frame.Frame {
	v, _ := decodeQuery(connect.Query{Fields: fields})
	return activityFrames(v, events, w, now, 0)
}

func activityFrames(v query, events []az.Event, w data.Window, now time.Time, capped int) []frame.Frame {
	var ops []Operation
	for _, o := range Operations(events) {
		if o.Time.Before(w.Start) || !o.Time.Before(w.End) || !v.keeps(o) {
			continue
		}
		ops = append(ops, o)
	}
	var from time.Time // a capped count covers its first whole bucket on
	if v.Count && capped > 0 && len(events) > 0 {
		g := max(w.Grain, time.Minute)
		oldest := events[0].Time
		for _, e := range events {
			if e.Time.Before(oldest) {
				oldest = e.Time
			}
		}
		if from = oldest.Truncate(g).Add(g); from.After(w.Start) {
			kept := ops[:0]
			for _, o := range ops {
				if !o.Time.Before(from) {
					kept = append(kept, o)
				}
			}
			ops = kept
		} else {
			from = time.Time{}
		}
	}
	var f frame.Frame
	if v.Count {
		f = activityCount(v, ops, w)
	} else {
		f = activityTable(v.Columns, ops)
	}
	f.Name = "activity-log"
	f.Meta.Fetched, f.Meta.Capped, f.Meta.From = now, capped, from
	return []frame.Frame{f}
}

// keeps reports whether an operation passes the query's filters (matched
// without regard to case; operation may use * as a wildcard).
func (v query) keeps(o Operation) bool {
	eq := func(want, got string) bool { return want == "" || strings.EqualFold(want, got) }
	if !eq(v.Status, o.Status) || !eq(v.Level, o.Level) || !eq(v.Category, o.Category) || !eq(v.Caller, o.Caller) {
		return false
	}
	if t := v.ResourceType; t != "" && !strings.EqualFold(t, o.ResourceType) {
		if strings.Contains(t, "/") || !strings.HasPrefix(strings.ToLower(o.ResourceType), strings.ToLower(t)+"/") {
			return false
		}
	}
	if v.Operation != "" {
		re := wildcard(v.Operation)
		if !re.MatchString(o.OperationName) && !re.MatchString(o.Operation) {
			return false
		}
	}
	return true
}

// wildcard is a case-insensitive whole-text match with * for anything.
func wildcard(p string) *regexp.Regexp {
	parts := strings.Split(p, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile(`(?i)^` + strings.Join(parts, ".*") + `$`)
}

// activityTable is operations as a table of the named columns (the
// defaults when none are named), newest first.
func activityTable(names []string, ops []Operation) frame.Frame {
	if len(names) == 0 {
		names = ActivityDefaultColumns
	}
	f := frame.Frame{Meta: frame.Meta{Type: frame.Table}}
	seen := map[string]bool{}
	for _, name := range names {
		i := slices.IndexFunc(activityColumns, func(c activityColumn) bool { return c.name == name })
		if i < 0 || seen[name] {
			continue
		}
		seen[name] = true
		c := activityColumns[i]
		vals := make([]any, len(ops))
		for r, o := range ops {
			vals[r] = c.get(o)
		}
		f.Fields = append(f.Fields, frame.Field{Name: c.name, Type: c.typ, Values: vals})
	}
	return f
}

// activityCount counts operations per bucket of the window's grain,
// split when asked: a series-long frame of time, the split and count.
func activityCount(v query, ops []Operation, w data.Window) frame.Frame {
	g := w.Grain
	if g <= 0 {
		g = time.Minute
	}
	type key struct {
		t     time.Time
		split string
	}
	n := map[key]float64{}
	label := map[string]string{} // Azure varies the case (RG-WEB, rg-web): one split value, first spelling seen
	for _, o := range ops {
		k := key{t: o.Time.Truncate(g)}
		if v.Split != "" {
			s := splitValue(v.Split, o)
			if l, ok := label[strings.ToLower(s)]; ok {
				s = l
			} else {
				label[strings.ToLower(s)] = s
			}
			k.split = s
		}
		n[k]++
	}
	ks := make([]key, 0, len(n))
	for k := range n {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(a, b int) bool {
		if !ks[a].t.Equal(ks[b].t) {
			return ks[a].t.Before(ks[b].t)
		}
		return ks[a].split < ks[b].split
	})
	times, splits, vals := make([]any, len(ks)), make([]any, len(ks)), make([]any, len(ks))
	for i, k := range ks {
		times[i], splits[i], vals[i] = k.t, k.split, n[k]
	}
	f := frame.Frame{Meta: frame.Meta{Type: frame.SeriesLong, Grain: g}}
	f.Fields = append(f.Fields, frame.Field{Name: "time", Type: frame.Time, Values: times})
	if v.Split != "" {
		f.Fields = append(f.Fields, frame.Field{Name: v.Split, Type: frame.String, Values: splits})
	}
	f.Fields = append(f.Fields, frame.Field{Name: "count", Type: frame.Number, Values: vals,
		Config: frame.FieldConfig{Unit: "count", Aggregation: "count"}})
	return f
}

// ActivityDescription describes an activity-log query: named for its
// resource, resource group or subscription; captioned with its filters
// and split.
func ActivityDescription(fields json.RawMessage) connect.Description {
	v, _ := decodeQuery(connect.Query{Fields: fields})
	return activityDescription(v)
}

func activityDescription(v query) connect.Description {
	d := connect.Description{Caption: ActivityCaption(v.Status, v.Level, v.Category, v.Operation, v.ResourceType, v.Caller, v.Split),
		From: "the Activity Log", Empty: "no activity in this range"}
	switch {
	case v.Resource != "":
		d.Name = resourceName(v.Resource)
	case v.ResourceGroup != "":
		d.Name = v.ResourceGroup
	case az.IsGUID(v.Subscription):
		d.Name = v.Subscription[:8]
	default:
		d.Name = strings.NewReplacer("<", "", ">", "").Replace(v.Subscription)
	}
	return d
}

// ActivityCaption is an activity-log query's caption: activity log, then
// its filters, then by its split (activity log · Failed by operation).
func ActivityCaption(filters ...string) string {
	split := filters[len(filters)-1]
	parts := []string{"activity log"}
	for _, f := range filters[:len(filters)-1] {
		if f != "" {
			parts = append(parts, f)
		}
	}
	c := strings.Join(parts, " · ")
	if split != "" {
		c += " by " + split
	}
	return c
}

// Demo data: made-up operations for termetry demo, a function of the query
// and the window, never the clock.
var demoOps = []struct{ name, display, rtype string }{
	{"Microsoft.Compute/virtualMachines/write", "Create or Update Virtual Machine", "Microsoft.Compute/virtualMachines"},
	{"Microsoft.Compute/virtualMachines/restart/action", "Restart Virtual Machine", "Microsoft.Compute/virtualMachines"},
	{"Microsoft.Web/sites/write", "Create or Update Web App", "Microsoft.Web/sites"},
	{"Microsoft.Web/sites/restart/action", "Restart Web App", "Microsoft.Web/sites"},
	{"Microsoft.Resources/deployments/write", "Create Deployment", "Microsoft.Resources/deployments"},
	{"Microsoft.Storage/storageAccounts/write", "Create/Update Storage Account", "Microsoft.Storage/storageAccounts"},
	{"Microsoft.Authorization/roleAssignments/write", "Create role assignment", "Microsoft.Authorization/roleAssignments"},
	{"Microsoft.Network/networkSecurityGroups/securityRules/write", "Create or Update Security Rule", "Microsoft.Network/networkSecurityGroups/securityRules"},
	{"Microsoft.KeyVault/vaults/write", "Update Key Vault", "Microsoft.KeyVault/vaults"},
	{"Microsoft.Compute/virtualMachines/delete", "Delete Virtual Machine", "Microsoft.Compute/virtualMachines"},
}

var (
	demoCallers = []string{"ana@contoso.com", "deploy-pipeline", "ben@contoso.com", "ana@contoso.com", "deploy-pipeline", "autoscale"}
	demoGroups  = []string{"rg-shop-prod", "rg-shop-prod", "rg-data", "rg-network"}
	demoNames   = []string{"vm-web-01", "app-orders", "stweblogs", "kv-shop-prod", "vm-data-01", "nsg-web"}
)

// DemoEvents are made-up Activity Log events for an activity-log query in
// w: a few operations per bucket, each a Started event and its end.
func DemoEvents(fields json.RawMessage, w data.Window) []az.Event {
	v, _ := decodeQuery(connect.Query{Fields: fields})
	seed := noise.Seed("activity-log", v.Subscription, v.ResourceGroup, v.Status, v.Category)
	g := w.Grain
	if g <= 0 {
		g = time.Minute
	}
	var out []az.Event
	n := 0
	for b := w.Start.Truncate(g); b.Before(w.End) && len(out) < ActivityMaxLimit; b = b.Add(g) {
		h := noise.Seed(fmt.Sprint(seed), fmt.Sprint(b.Unix()))
		for j := range int(h % 3) {
			hj := noise.Seed(fmt.Sprint(h), fmt.Sprint(j))
			at := b.Add(time.Duration(hj%uint64(max(1, g/time.Second))) * time.Second)
			if at.Before(w.Start) || !at.Before(w.End) {
				continue
			}
			op := demoOps[int(hj>>5)%len(demoOps)]
			group := demoGroups[int(hj>>9)%len(demoGroups)]
			if v.ResourceGroup != "" && !strings.Contains(v.ResourceGroup, "${") {
				group = v.ResourceGroup
			}
			name := demoNames[int(hj>>13)%len(demoNames)]
			status, level := "Succeeded", "Informational"
			if (hj>>17)%8 == 0 {
				status, level = "Failed", "Error"
			}
			e := az.Event{OperationID: fmt.Sprintf("op-%d", n), Operation: op.display, OperationName: op.name,
				Caller: demoCallers[int(hj>>21)%len(demoCallers)], Category: "Administrative", ResourceGroup: group, ResourceType: op.rtype,
				ResourceID:    "/subscriptions/<subscription-id>/resourceGroups/" + group + "/providers/" + op.rtype + "/" + name,
				CorrelationID: fmt.Sprintf("corr-%d", n)}
			start := e
			start.Time, start.Status, start.Level, start.EventID = at.Add(-time.Duration(5+hj%50)*time.Second), "Started", "Informational", fmt.Sprintf("ev-%d-a", n)
			end := e
			end.Time, end.Status, end.Level, end.EventID = at, status, level, fmt.Sprintf("ev-%d-b", n)
			out = append(out, end, start)
			n++
		}
	}
	// newest first, as Azure answers
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}
