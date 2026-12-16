package azure

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	az "github.com/neilpeterson/termetry/internal/azure"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

const vmID = "/subscriptions/" + subID + "/resourceGroups/rg-web/providers/Microsoft.Compute/virtualMachines/vm-web-01"

// TestCheckActivityLog (#352): a subscription or a resource, filters with
// known values, split only with count, columns only without.
func TestCheckActivityLog(t *testing.T) {
	c := &Connector{}
	ok := []string{
		`{"kind":"activity-log","subscription":"` + subID + `"}`,
		`{"kind":"activity-log","subscription":"${subscription}","resource-group":"${resource-group}"}`,
		`{"kind":"activity-log","subscription":"<subscription-id>","status":"failed","level":"error","category":"administrative"}`,
		`{"kind":"activity-log","resource":"` + vmID + `","operation":"Microsoft.Compute/virtualMachines/*"}`,
		`{"kind":"activity-log","subscription":"` + subID + `","count":true,"split":"resourceGroup","limit":5000}`,
		`{"kind":"activity-log","subscription":"` + subID + `","columns":["time","operation","caller"],"resource-type":"Microsoft.Web"}`,
	}
	for _, q := range ok {
		if err := c.CheckQuery(json.RawMessage(q)); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	bad := map[string]string{
		`{"kind":"activity-log"}`:                       "needs subscription",
		`{"kind":"activity-log","subscription":"prod"}`: "isn't a subscription ID",
		`{"kind":"activity-log","subscription":"` + subID + `","resource":"` + vmID + `"}`:                     "subscription or resource",
		`{"kind":"activity-log","resource":"` + vmID + `","resource-group":"rg"}`:                              "resource-group or resource",
		`{"kind":"activity-log","subscription":"` + subID + `","level":"fatal"}`:                               "Critical, Error",
		`{"kind":"activity-log","subscription":"` + subID + `","category":"Deployments"}`:                      "Administrative",
		`{"kind":"activity-log","subscription":"` + subID + `","split":"status"}`:                              "split needs count",
		`{"kind":"activity-log","subscription":"` + subID + `","count":true,"split":"region"}`:                 "split \"region\"",
		`{"kind":"activity-log","subscription":"` + subID + `","count":true,"columns":["time"]}`:               "columns are for a table",
		`{"kind":"activity-log","subscription":"` + subID + `","columns":["when"]}`:                            "isn't an activity-log column",
		`{"kind":"activity-log","subscription":"` + subID + `","limit":0}`:                                     "limit must be 1 to 5000",
		`{"kind":"activity-log","subscription":"` + subID + `","count":"yes"}`:                                 "count must be true or false",
		`{"kind":"activity-log","subscription":"` + subID + `","kql":"AzureActivity"}`:                         "unknown key \"kql\"",
		`{"kind":"activity-log","subscription":"` + subID + `","columns":"time"}`:                              "columns must be a list",
		`{"kind":"activity-log","subscription":"` + subID + `","status":["Failed","Succeeded"]}`:               "status must be text",
		`{"kind":"activity-log","subscription":"` + subID + `","limit":"many"}`:                                "limit must be a whole number",
		`{"kind":"activity-log","subscription":"` + subID + `","resource-group":"rg","resource-type":"x/y/z"}`: "",
	}
	for q, want := range bad {
		err := c.CheckQuery(json.RawMessage(q))
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", q, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want an error naming %q, got %v", q, want, err)
		}
	}
}

var t0 = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

func ev(op, name, status string, at time.Duration, mods ...func(*az.Event)) az.Event {
	e := az.Event{Time: t0.Add(at), OperationID: op, OperationName: name, Operation: name, Status: status, Level: "Informational",
		Category: "Administrative", ResourceGroup: "rg-web", ResourceType: "Microsoft.Compute/virtualMachines", ResourceID: vmID, EventID: op + status}
	for _, m := range mods {
		m(&e)
	}
	return e
}

// TestOperations: an operation's events become one row with its latest
// status, level and time, newest first; the caller survives an end event
// without one.
func TestOperations(t *testing.T) {
	events := []az.Event{
		ev("b", "Microsoft.Web/sites/write", "Succeeded", 20*time.Minute),
		ev("a", "Microsoft.Compute/virtualMachines/write", "Failed", 12*time.Minute, func(e *az.Event) { e.Level = "Error" }),
		ev("b", "Microsoft.Web/sites/write", "Started", 19*time.Minute, func(e *az.Event) { e.Caller = "ana@contoso.com" }),
		ev("a", "Microsoft.Compute/virtualMachines/write", "Started", 10*time.Minute, func(e *az.Event) { e.Caller = "ben@contoso.com" }),
		ev("a", "Microsoft.Authorization/policies/audit/action", "Succeeded", 10*time.Minute, func(e *az.Event) { e.Category = "Policy" }),
	}
	ops := Operations(events)
	if len(ops) != 3 {
		t.Fatalf("want 3 operations, got %d: %+v", len(ops), ops)
	}
	got := [][3]string{}
	for _, o := range ops {
		got = append(got, [3]string{o.OperationName, o.Status, o.Caller})
	}
	want := [][3]string{
		{"Microsoft.Web/sites/write", "Succeeded", "ana@contoso.com"},
		{"Microsoft.Compute/virtualMachines/write", "Failed", "ben@contoso.com"},
		{"Microsoft.Authorization/policies/audit/action", "Succeeded", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("operations:\n got %v\nwant %v", got, want)
	}
	if ops[1].Level != "Error" || !ops[1].Time.Equal(t0.Add(12*time.Minute)) {
		t.Errorf("the failed operation takes its end event's level and time: %+v", ops[1])
	}
}

func activityQ(fields map[string]any) connect.Query {
	b, _ := json.Marshal(fields)
	return connect.Query{Fields: b}
}

func activityConn(f *az.FakeActivity) *Connection {
	return &Connection{name: "azure", c: az.Clients{Activity: f}}
}

// TestActivityTable: the default columns, filters matched without regard
// to case (operation with *), and a truncated read capped at the limit.
func TestActivityTable(t *testing.T) {
	f := &az.FakeActivity{Truncated: true, Resp: []az.Event{
		ev("b", "Microsoft.Web/sites/write", "Failed", 20*time.Minute, func(e *az.Event) {
			e.ResourceType, e.ResourceID, e.Operation = "Microsoft.Web/sites", "/subscriptions/"+subID+"/resourceGroups/rg-web/providers/Microsoft.Web/sites/app-orders", "Create or Update Web App"
		}),
		ev("a", "Microsoft.Compute/virtualMachines/write", "Failed", 12*time.Minute, func(e *az.Event) { e.Caller = "ben@contoso.com" }),
		ev("c", "Microsoft.Compute/virtualMachines/delete", "Succeeded", 5*time.Minute),
	}}
	w := data.Window{Start: t0, End: t0.Add(time.Hour), Grain: 5 * time.Minute}
	fr, err := activityConn(f).Query(context.Background(), activityQ(map[string]any{"kind": "activity-log", "subscription": subID, "status": "failed", "operation": "microsoft.compute/*", "limit": 50}), w)
	if err != nil {
		t.Fatal(err)
	}
	tb := fr[0]
	if tb.Meta.Type != frame.Table || tb.Meta.Capped != 50 {
		t.Errorf("want a table capped at 50, got %v capped %d", tb.Meta.Type, tb.Meta.Capped)
	}
	var names []string
	for _, fl := range tb.Fields {
		names = append(names, fl.Name)
	}
	if !reflect.DeepEqual(names, ActivityDefaultColumns) {
		t.Errorf("columns: %v", names)
	}
	if n := len(tb.Fields[0].Values); n != 1 {
		t.Fatalf("want 1 failed compute operation, got %d", n)
	}
	if r, c := tb.Fields[3].Values[0], tb.Fields[4].Values[0]; r != "vm-web-01" || c != "ben@contoso.com" {
		t.Errorf("resource and caller: %v %v", r, c)
	}
	if q := f.Calls[0]; q.Subscription != subID || q.Max != 50 || !q.Start.Equal(w.Start) || !q.End.Equal(w.End) {
		t.Errorf("the read: %+v", q)
	}
}

// TestActivityCount: operations counted per grain bucket, split, as a
// series-long frame of count fields.
func TestActivityCount(t *testing.T) {
	f := &az.FakeActivity{Resp: []az.Event{
		ev("a", "x/write", "Succeeded", 1*time.Minute),
		ev("a", "x/write", "Started", 0),
		ev("b", "x/write", "Failed", 3*time.Minute),
		ev("c", "x/write", "Succeeded", 7*time.Minute),
		ev("c", "x/write", "SUCCEEDED", 6*time.Minute, func(e *az.Event) { e.OperationID = "e" }), // Azure varies the case
		ev("d", "x/write", "Succeeded", 61*time.Minute),                                           // after the window
	}}
	w := data.Window{Start: t0, End: t0.Add(time.Hour), Grain: 5 * time.Minute}
	fr, err := activityConn(f).Query(context.Background(), activityQ(map[string]any{"kind": "activity-log", "subscription": subID, "count": true, "split": "status"}), w)
	if err != nil {
		t.Fatal(err)
	}
	c := fr[0]
	if c.Meta.Type != frame.SeriesLong || c.Meta.Grain != 5*time.Minute {
		t.Fatalf("want series-long at 5m, got %v %v", c.Meta.Type, c.Meta.Grain)
	}
	got := []string{}
	for i := range c.Fields[0].Values {
		tm, _ := c.Fields[0].Time(i)
		n, _ := c.Fields[2].Float(i)
		got = append(got, tm.Format("15:04")+" "+c.Fields[1].Values[i].(string)+" "+strings.TrimSuffix(strings.TrimSuffix(fmtF(n), ".0"), ".00"))
	}
	want := []string{"10:00 Failed 1", "10:00 Succeeded 1", "10:05 Succeeded 2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("counts:\n got %v\nwant %v", got, want)
	}
	if c.Fields[2].Config.Aggregation != "count" || c.Fields[2].Config.Unit != "count" {
		t.Errorf("count field config: %+v", c.Fields[2].Config)
	}
	if f.Calls[0].Max != ActivityCountLimit {
		t.Errorf("a count reads %d events by default, got %d", ActivityCountLimit, f.Calls[0].Max)
	}
}

func fmtF(n float64) string { b, _ := json.Marshal(n); return string(b) }

// TestActivityRead: the server filter takes a resource, else a resource
// group, else the provider of resource-type; the start never reaches back
// past Azure's 90 days.
func TestActivityRead(t *testing.T) {
	w := data.Window{Start: t0.Add(-120 * 24 * time.Hour), End: t0}
	q := activityQuery(query{Subscription: subID, ResourceType: "Microsoft.Web/sites"}, w)
	if q.Provider != "Microsoft.Web" || !q.Start.Equal(t0.Add(-ActivityRetention)) {
		t.Errorf("provider and start: %+v", q)
	}
	if q := activityQuery(query{Subscription: subID, ResourceGroup: "rg", ResourceType: "Microsoft.Web/sites"}, w); q.Provider != "" || q.ResourceGroup != "rg" {
		t.Errorf("a resource group wins over the provider: %+v", q)
	}
	got := az.ActivityFilter(az.ActivityQuery{Start: t0, End: t0.Add(time.Hour), ResourceGroup: "o'neil"})
	want := "eventTimestamp ge '2026-12-15T10:00:00Z' and eventTimestamp le '2026-12-15T11:00:00Z' and resourceGroupName eq 'o''neil'"
	if got != want {
		t.Errorf("filter:\n got %s\nwant %s", got, want)
	}
}

// TestActivityDescribe: named for the narrowest scope, captioned with the
// filters and the split.
func TestActivityDescribe(t *testing.T) {
	c := activityConn(&az.FakeActivity{})
	cases := map[string]map[string]any{
		"00000000 · activity log":                       {"kind": "activity-log", "subscription": subID},
		"rg-web · activity log · Failed by operation":   {"kind": "activity-log", "subscription": subID, "resource-group": "rg-web", "status": "Failed", "count": true, "split": "operation"},
		"vm-web-01 · activity log · Administrative":     {"kind": "activity-log", "resource": vmID, "category": "Administrative"},
		"subscription-id · activity log · Error · ana@": {"kind": "activity-log", "subscription": "<subscription-id>", "level": "Error", "caller": "ana@"},
	}
	for want, fields := range cases {
		d := c.Describe(activityQ(fields))
		if got := d.Name + " · " + d.Caption; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if d.Empty != "no activity in this range" || d.Snapshot {
			t.Errorf("%v: %+v", fields, d)
		}
	}
}

// TestActivityDemo: demo events are a function of the query and window,
// and every operation is counted once.
func TestActivityDemo(t *testing.T) {
	fields := activityQ(map[string]any{"kind": "activity-log", "subscription": subID, "count": true}).Fields
	w := data.Window{Start: t0, End: t0.Add(4 * time.Hour), Grain: 5 * time.Minute}
	a, b := DemoEvents(fields, w), DemoEvents(fields, w)
	if len(a) == 0 || !reflect.DeepEqual(a, b) {
		t.Fatalf("demo events: %d, same twice: %v", len(a), reflect.DeepEqual(a, b))
	}
	fr := ActivityFrames(fields, a, w, t0)
	total := 0.0
	for i := range fr[0].Fields[1].Values {
		n, _ := fr[0].Fields[1].Float(i)
		total += n
	}
	if int(total)*2 != len(a) {
		t.Errorf("%d events should be %d operations, counted %v", len(a), len(a)/2, total)
	}
}

// TestActivityCappedCount: a count that ran out of events starts at its
// first whole bucket (Meta.From), dropping the partial one, so the time it
// didn't read isn't charted as 0.
func TestActivityCappedCount(t *testing.T) {
	f := &az.FakeActivity{Truncated: true, Resp: []az.Event{
		ev("a", "x/write", "Succeeded", 50*time.Minute),
		ev("b", "x/write", "Succeeded", 31*time.Minute),
		ev("c", "x/write", "Succeeded", 27*time.Minute), // the partial 25m bucket
	}}
	w := data.Window{Start: t0, End: t0.Add(time.Hour), Grain: 5 * time.Minute}
	fr, err := activityConn(f).Query(context.Background(), activityQ(map[string]any{"kind": "activity-log", "subscription": subID, "count": true, "limit": 3}), w)
	if err != nil {
		t.Fatal(err)
	}
	c := fr[0]
	if !c.Meta.From.Equal(t0.Add(30*time.Minute)) || c.Meta.Capped != 3 {
		t.Errorf("from %v capped %d", c.Meta.From, c.Meta.Capped)
	}
	if n := len(c.Fields[0].Values); n != 2 {
		t.Errorf("want the 30m and 50m buckets, got %d rows", n)
	}
	p, err := frame.Pivot(c, w.Start)
	if err != nil {
		t.Fatal(err)
	}
	if first, _ := p.Fields[0].Time(0); !first.Equal(t0.Add(30 * time.Minute)) {
		t.Errorf("the pivot's grid starts at %v", first)
	}
	f.Truncated = false
	fr, _ = activityConn(f).Query(context.Background(), activityQ(map[string]any{"kind": "activity-log", "subscription": subID, "count": true}), w)
	if !fr[0].Meta.From.IsZero() {
		t.Errorf("a whole read has no From: %v", fr[0].Meta.From)
	}
}
