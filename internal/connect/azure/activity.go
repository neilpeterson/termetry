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

// activityKeys are an activity-log query's keys.
var activityKeys = []string{"kind", "subscription", "resource-group", "resource", "resource-type", "status", "level", "category", "operation", "caller", "count", "split", "columns", "limit"}

// activityLevels and activityCategories are the values Azure gives an
// event's level and category.
var (
	activityLevels     = []string{"Critical", "Error", "Warning", "Informational", "Verbose"}
	activityCategories = []string{"Administrative", "ServiceHealth", "ResourceHealth", "Alert", "Autoscale", "Recommendation", "Security", "Policy"}
)

// activityRetention is how far back Azure keeps the Activity Log.
const activityRetention = 90 * 24 * time.Hour

// Activity limits: events read, by default for a table and for a count,
// and at most.
const (
	activityTableLimit = 200
	activityCountLimit = 2000
	activityMaxLimit   = 5000
)

// operation is one Activity Log operation: its events grouped, with the
// latest event's time, status, sub-status and level.
type operation struct{ az.Event }

// operations groups events into operations (by operation ID and name; an
// event without an operation ID is its own), newest first. The latest
// event gives the time, status, sub-status and level; the caller is the
// latest event's that names one.
func operations(events []az.Event) []operation {
	idx := map[string]int{}
	var out []operation
	for _, e := range events {
		k := strings.ToLower(e.OperationID + "|" + e.OperationName)
		if e.OperationID == "" {
			k = "event|" + e.EventID + "|" + e.Time.String()
		}
		i, ok := idx[k]
		if !ok {
			idx[k] = len(out)
			out = append(out, operation{e})
			continue
		}
		o := &out[i]
		if e.Time.After(o.Time) {
			o.Time, o.Status, o.SubStatus, o.Level = e.Time, e.Status, e.SubStatus, e.Level
			if e.Caller != "" {
				o.Caller = e.Caller
			}
		} else if o.Caller == "" {
			o.Caller = e.Caller
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// activityColumn is one table column of an activity-log query.
type activityColumn = connect.Column[operation]

func text(s string) any {
	if s == "" {
		return nil
	}
	return s
}

var activityColumns = []activityColumn{
	connect.Col("time", frame.Time, func(o operation) any { return o.Time }),
	connect.Col("operation", frame.String, func(o operation) any { return text(o.Operation) }),
	connect.Col("operationName", frame.String, func(o operation) any { return text(o.OperationName) }),
	connect.Col("status", frame.String, func(o operation) any { return text(o.Status) }),
	connect.Col("subStatus", frame.String, func(o operation) any { return text(o.SubStatus) }),
	connect.Col("caller", frame.String, func(o operation) any { return text(o.Caller) }),
	connect.Col("level", frame.String, func(o operation) any { return text(o.Level) }),
	connect.Col("category", frame.String, func(o operation) any { return text(o.Category) }),
	connect.Col("resource", frame.String, func(o operation) any { return text(resourceNameOf(o.ResourceID)) }),
	connect.Col("resourceGroup", frame.String, func(o operation) any { return text(o.ResourceGroup) }),
	connect.Col("resourceType", frame.String, func(o operation) any { return text(o.ResourceType) }),
	connect.Col("resourceId", frame.String, func(o operation) any { return text(o.ResourceID) }),
	connect.Col("correlationId", frame.String, func(o operation) any { return text(o.CorrelationID) }),
}

// activityDefaultColumns are what a table shows when its query names none.
var activityDefaultColumns = []string{"time", "operation", "status", "resource", "caller"}

// activityColumnNames are every column an activity-log table has, in order.
var activityColumnNames = connect.ColumnNames(activityColumns)

// activitySplits are what a count can split by.
var activitySplits = []string{"status", "operation", "caller", "level", "category", "resource", "resourceGroup", "resourceType"}

func resourceNameOf(id string) string {
	if id == "" {
		return ""
	}
	return resourceName(id)
}

// splitValue is the value an operation counts under for split.
func splitValue(split string, o operation) string {
	i := slices.IndexFunc(activityColumns, func(c activityColumn) bool { return c.Name == split })
	if i < 0 {
		return "none"
	}
	if s, ok := activityColumns[i].Get(o).(string); ok && s != "" {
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
		return activityCountLimit
	}
	return activityTableLimit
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
	if err := oneOf("level", v.Level, activityLevels); err != nil {
		return err
	}
	if err := oneOf("category", v.Category, activityCategories); err != nil {
		return err
	}
	switch {
	case v.Split != "" && !v.Count:
		return errors.New("split needs count: true (a table shows every column)")
	case len(v.Columns) > 0 && v.Count:
		return errors.New("columns are for a table: drop count, or drop columns")
	case v.Split != "" && !slices.Contains(activitySplits, v.Split):
		return fmt.Errorf("split %q: use one of %s", v.Split, strings.Join(activitySplits, ", "))
	}
	for _, c := range v.Columns {
		if !slices.Contains(activityColumnNames, c) {
			return fmt.Errorf("columns: %q isn't an activity-log column: use %s", c, strings.Join(activityColumnNames, ", "))
		}
	}
	if _, ok := raw["limit"]; ok && (v.Limit < 1 || v.Limit > activityMaxLimit) {
		return fmt.Errorf("limit must be 1 to %d (events read)", activityMaxLimit)
	}
	return nil
}

// checkActivityTypes checks each key's type: count is true or false, limit
// a number, columns a list, the rest text.
func checkActivityTypes(raw map[string]json.RawMessage) error {
	for _, k := range activityKeys {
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
	if oldest := w.End.Add(-activityRetention); q.Start.Before(oldest) {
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
	var ops []operation
	for _, o := range operations(events) {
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
func (v query) keeps(o operation) bool {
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
func activityTable(names []string, ops []operation) frame.Frame {
	if len(names) == 0 {
		names = activityDefaultColumns
	}
	return connect.Table(activityColumns, names, ops)
}

// activityCount counts operations per bucket of the window's grain,
// split when asked: a series-long frame of time, the split and count.
// Azure varies the case of a value (RG-WEB, rg-web): it's one split value,
// spelled as the newest operation spells it.
func activityCount(v query, ops []operation, w data.Window) frame.Frame {
	return connect.Count[operation]{
		At:       func(o operation) time.Time { return o.Time },
		Split:    v.Split,
		Values:   func(o operation) []string { return []string{splitValue(v.Split, o)} },
		FoldCase: true,
	}.Frame(ops, w)
}

// ActivityDescription describes an activity-log query: named for its
// resource, resource group or subscription; captioned with its filters
// and split.
func ActivityDescription(fields json.RawMessage) connect.Description {
	v, _ := decodeQuery(connect.Query{Fields: fields})
	return activityDescription(v)
}

func activityDescription(v query) connect.Description {
	d := connect.Description{Caption: activityCaption(v),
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

// activityCaption is an activity-log query's caption: activity log, then
// its filters, then by its split (activity log · Failed by operation).
func activityCaption(v query) string {
	parts := []string{"activity log"}
	for _, f := range []string{v.Status, v.Level, v.Category, v.Operation, v.ResourceType, v.Caller} {
		if f != "" {
			parts = append(parts, f)
		}
	}
	c := strings.Join(parts, " · ")
	if v.Split != "" {
		c += " by " + v.Split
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
	for b := w.Start.Truncate(g); b.Before(w.End) && len(out) < activityMaxLimit; b = b.Add(g) {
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
