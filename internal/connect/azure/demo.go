package azure

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// The azure connector's demo data (#358): metrics as time series shaped by
// the metric's name and split (demo_values.go), logs read loosely from the
// KQL (demo_kql.go), resource-graph inventory, and activity-log
// operations. The demo connection also sends here what no other connector
// accepts, so it reads queries loosely and ignores keys it doesn't know.

var _ connect.Demoer = (*Connector)(nil)

// demoQuery is the keys the demo reads from a query; the rest are ignored.
type demoQuery struct {
	Kind        string
	Resource    string
	Workspace   string
	Metric      string
	Aggregation string
	Split       string
	KQL         string
}

// readDemo reads q loosely: a key that is missing or not text is "".
func readDemo(q connect.Query) demoQuery {
	var raw map[string]any
	json.Unmarshal(q.Fields, &raw)
	s := func(k string) string {
		v, _ := raw[k].(string)
		return v
	}
	return demoQuery{Kind: s("kind"), Resource: s("resource"), Workspace: s("workspace"), Metric: s("metric"),
		Aggregation: s("aggregation"), Split: s("split"), KQL: s("kql")}
}

// Demo answers q for w: a metrics query (one with a metric) as a time
// series, a logs query read loosely from its KQL, resource-graph and
// activity-log queries as those kinds do, anything else as a generic
// table.
func (*Connector) Demo(q connect.Query, w data.Window, s connect.DemoState) ([]frame.Frame, error) {
	v := readDemo(q)
	switch {
	case isList(v.Kind):
		return []frame.Frame{demoList(v.Kind, s.Now)}, nil
	case v.Kind == "resource-graph":
		return []frame.Frame{inventoryFrame(v, s.Now)}, nil
	case v.Kind == "activity-log":
		a, _ := decodeQuery(q)
		return activityFrames(a, demoEvents(q.Fields, w), w, s.Now, 0), nil
	case v.Metric != "" || v.Kind == "metrics":
		return []frame.Frame{demoMetrics(v, w, s.Now)}, nil
	}
	f := demoLogs(v, w, s.Now)
	connect.AggregationsFromNames(&f) // as a logs query's frame is
	return []frame.Frame{f}, nil
}

// DemoDescribe names a query by its resource or workspace, without the
// <placeholder> brackets, captioned as the connection would.
func (*Connector) DemoDescribe(q connect.Query) connect.Description {
	v := readDemo(q)
	name := demoShortName(v.Resource)
	if name == "" {
		name = demoShortName(v.Workspace)
	}
	if v.Kind == "resource-graph" {
		return connect.Description{Name: "all subscriptions", Caption: graphCaption(v.KQL), Snapshot: true}
	}
	if v.Kind == "activity-log" {
		a, _ := decodeQuery(q)
		return activityDescription(a)
	}
	if isList(v.Kind) {
		return connect.Description{Name: "demo", Caption: strings.ReplaceAll(v.Kind, "-", " "), Snapshot: true}
	}
	caption := v.Kind
	switch {
	case v.Metric != "":
		caption = metricsCaption(v.Metric, v.Aggregation, v.Split)
	case v.KQL != "":
		caption = logsCaption(v.KQL)
	}
	return connect.Description{Name: name, Caption: caption}
}

// demoShortName is the last segment of a resource or workspace ID, without
// <placeholder> brackets.
func demoShortName(id string) string {
	id = strings.Trim(id, "/ ")
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	return strings.NewReplacer("<", "", ">", "").Replace(id)
}

// inventoryWindow is the fixed window a resource-graph query's made-up
// rows come from: inventory doesn't change with the range or the clock.
var inventoryWindow = data.Window{Start: time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 5, 9, 15, 0, 0, time.UTC), Grain: time.Minute, Key: "inventory"}

// inventoryNames are made-up resource names for a name column.
var inventoryNames = []string{"vm-web-01", "vm-web-02", "disk-web-01-os", "nic-web-01", "stweblogs", "app-orders", "kv-shop-prod", "pip-gateway", "vm-data-01", "appi-shop"}

// inventoryFrame answers a resource-graph query: its KQL read as a logs
// query's is, over a fixed window, with resource names (#350).
func inventoryFrame(v demoQuery, now time.Time) frame.Frame {
	f := demoLogs(v, inventoryWindow, now)
	connect.AggregationsFromNames(&f)
	for i := range f.Fields {
		if fl := &f.Fields[i]; strings.EqualFold(fl.Name, "name") && fl.Type == frame.String {
			for r := range fl.Values {
				fl.Values[r] = inventoryNames[r%len(inventoryNames)]
			}
		}
	}
	f.Meta.Fetched = now
	return f
}

// DemoSubscriptions, DemoResourceGroups and DemoResourceTypes are what
// demo mode lists for the subscriptions, resource-groups and
// resource-types kinds (#241): made-up names and placeholder-shaped IDs,
// never real ones. Every subscription has the same groups and types.
var (
	DemoSubscriptions = []connect.Choice{
		{Value: "00000000-0000-0000-0000-000000000001", Label: "demo-production"},
		{Value: "00000000-0000-0000-0000-000000000002", Label: "demo-staging"},
		{Value: "00000000-0000-0000-0000-000000000003", Label: "demo-sandbox"},
	}
	DemoResourceGroups = []string{"rg-web", "rg-data", "rg-network", "rg-monitoring"}
	DemoResourceTypes  = []string{"Microsoft.Network/frontDoors", "Microsoft.Sql/servers/databases", "Microsoft.Web/sites"}
)

// demoList answers a list kind from the demo lists.
func demoList(kind string, now time.Time) frame.Frame {
	switch kind {
	case "subscriptions":
		var ids, names []string
		for _, s := range DemoSubscriptions {
			ids, names = append(ids, s.Value), append(names, s.Label)
		}
		return listFrame(kind, ids, names, now)
	case "resource-groups":
		return listFrame(kind, DemoResourceGroups, nil, now)
	}
	return listFrame(kind, DemoResourceTypes, nil, now)
}
