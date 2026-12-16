package check_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/check"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

const res = "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.Cdn/profiles/edge"

// Dashboard is a pane for each outcome check reports.
const Dashboard = `name: checked
range: 1h
panes:
  - title: requests
    type: line
    query: {kind: metrics, resource: ` + res + `, metric: RequestCount, aggregation: sum}
  - title: broken
    type: line
    query: {kind: metrics, resource: ` + res + `, metric: Nope, aggregation: sum}
  - title: quiet
    type: table
    query: {kind: logs, resource: ` + res + `, kql: Empty}
  - title: busy
    type: table
    query: {kind: logs, resource: ` + res + `, kql: Capped}
  - title: words
    type: line
    query: {kind: logs, resource: ` + res + `, kql: Words}
  - title: notes
    type: text
    options: {content: hello}
  - title: unfilled
    type: line
    query: {kind: metrics, resource: /subscriptions/<subscription-id>/resourceGroups/rg/providers/Microsoft.Cdn/profiles/edge, metric: RequestCount, aggregation: sum}
  - title: slow
    type: line
    query: {kind: metrics, resource: ` + res + `, metric: Slow, aggregation: sum}
`

func fields(q connect.Query) (metric, kql string) {
	var v struct{ Metric, KQL string }
	json.Unmarshal(q.Fields, &v)
	return v.Metric, v.KQL
}

func series(w data.Window) []frame.Frame {
	var ts, vs []any
	for t := w.Start; t.Before(w.End); t = t.Add(w.Grain) {
		ts, vs = append(ts, t), append(vs, 1.0)
	}
	return []frame.Frame{{Meta: frame.Meta{Type: frame.Series, Grain: w.Grain}, Fields: []frame.Field{
		{Name: "time", Type: frame.Time, Values: ts},
		{Name: "RequestCount", Type: frame.Number, Values: vs, Config: frame.FieldConfig{Unit: "Count", Aggregation: "sum"}},
	}}}
}

func table(n, capped int) []frame.Frame {
	var ts, ws []any
	for i := range n {
		ts, ws = append(ts, time.Unix(int64(i), 0)), append(ws, "word")
	}
	return []frame.Frame{{Meta: frame.Meta{Type: frame.Table, Capped: capped}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time, Values: ts},
		{Name: "word", Type: frame.String, Values: ws},
	}}}
}

func fake() *connect.Fake {
	return &connect.Fake{Fn: func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		m, kql := fields(q)
		switch {
		case m == "Nope":
			return nil, errors.New(`metric "Nope" isn't defined for this resource`)
		case m == "Slow":
			time.Sleep(30 * time.Millisecond)
			return series(w), nil
		case m != "":
			return series(w), nil
		case kql == "Empty":
			return []frame.Frame{}, nil
		case kql == "Capped":
			return table(200, 200), nil
		default:
			return table(3, 0), nil
		}
	}}
}

func run(t *testing.T, timeout time.Duration) check.Report {
	t.Helper()
	d, err := config.Parse([]byte(Dashboard), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	w := data.PresetWindow("1h", time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
	return check.Run(context.Background(), d, check.Options{
		File: "checked.yaml", Window: w, Timeout: timeout,
		Connections: map[string]connect.Connection{"azure": fake()},
	})
}

// TestRun: each pane gets the outcome its pane would show (#167).
func TestRun(t *testing.T) {
	r := run(t, 0)
	want := []struct {
		status  check.Status
		problem string
	}{
		{check.OK, ""},
		{check.Error, `metric "Nope" isn't defined`},
		{check.Warn, "no data"},
		{check.Warn, "200-row cap"},
		{check.Error, "this line pane can't show this data"},
		{check.OK, ""},
		{check.Warn, "not run: fill in <subscription-id>"},
		{check.OK, ""},
	}
	if len(r.Panes) != len(want) {
		t.Fatalf("panes: %d", len(r.Panes))
	}
	for i, w := range want {
		p := r.Panes[i]
		if p.Status != w.status || w.problem == "" && len(p.Problems) > 0 || w.problem != "" && !strings.Contains(strings.Join(p.Problems, "; "), w.problem) {
			t.Errorf("pane %d %q: %s %q, want %s %q", p.Index, p.Title, p.Status, p.Problems, w.status, w.problem)
		}
	}
	if p := r.Panes[0]; p.Rows != 60 || p.Series != 1 || p.Queries[0].First == nil || !p.Queries[0].First.Equal(r.Start) {
		t.Errorf("rows, series and span: %+v", p.Queries[0])
	}
	if r.Status != check.Error || r.OK != 3 || r.Warnings != 3 || r.Errors != 2 {
		t.Errorf("totals: %s %d/%d/%d", r.Status, r.OK, r.Warnings, r.Errors)
	}
}

// TestTimeout: a query that runs past the limit is an error that says
// so, even when its connection doesn't stop.
func TestTimeout(t *testing.T) {
	p := run(t, 10*time.Millisecond).Panes[7]
	if p.Status != check.Error || !strings.Contains(strings.Join(p.Problems, ""), "timed out after 10ms") {
		t.Fatalf("%+v", p)
	}
}

// reacher is a fake connection that says where it goes.
type reacher struct {
	*connect.Fake
	r connect.Reach
}

func (c reacher) Reach() connect.Reach { return c.r }

// TestReach (#365): the report lists each connection the panes use, once,
// in the order the file first uses it, with its hosts and sign-in; a
// connection that contacts nothing has no hosts, one that doesn't say has
// null; a text pane's isn't listed.
func TestReach(t *testing.T) {
	d, err := config.Parse([]byte(`name: reach
connections:
  prom: {type: prometheus, url: https://prom.example.com}
  sample: {type: demo}
panes:
  - {title: a, type: line, query: {connection: prom, kind: range, promql: up}}
  - {title: b, type: table, query: {connection: sample, kind: logs, kql: T}}
  - {title: c, type: line, query: {connection: prom, kind: range, promql: up}}
  - {title: d, type: line, query: {kind: metrics, resource: `+res+`, metric: RequestCount, aggregation: sum}}
  - {title: e, type: text, options: {content: hi}}
`), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	w := data.PresetWindow("1h", time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
	r := check.Run(context.Background(), d, check.Options{
		File: "reach.yaml", Window: w, Connectors: catalog.Connectors(),
		Connections: map[string]connect.Connection{
			"azure": fake(),
			"prom":  reacher{fake(), connect.Reach{Hosts: []string{"prom.example.com"}}},
		},
	})
	got, _ := json.Marshal(r.Connections)
	want := `[{"name":"prom","type":"prometheus","hosts":["prom.example.com"]},{"name":"sample","type":"demo","hosts":[]},{"name":"azure","type":"azure","hosts":null}]`
	if string(got) != want {
		t.Errorf("connections:\n got %s\nwant %s", got, want)
	}
}

type detailed struct{}

func (detailed) Error() string       { return "bad request: BadArgumentError" }
func (detailed) ErrorDetail() string { return "Query could not be parsed at '#' on line [2,0]" }

// TestDescribeDetail: a query's error carries the source's own reason.
func TestDescribeDetail(t *testing.T) {
	q := check.Describe(check.Query{}, nil, detailed{}, 0)
	if q.Error != "bad request: BadArgumentError: Query could not be parsed at '#' on line [2,0]" {
		t.Errorf("%q", q.Error)
	}
}

// TestJudgeLint (#213): a bar or pie whose categories would all show one
// displayName is a warning; distinct names are fine.
func TestJudgeLint(t *testing.T) {
	w := data.PresetWindow("1h", time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
	fs := []frame.Frame{{Meta: frame.Meta{Type: frame.Table}, Fields: []frame.Field{
		{Name: "ApiId", Type: frame.String, Values: []any{"orders", "users"}},
		{Name: "count_", Type: frame.Number, Values: []any{3.0, 4.0}},
	}}}
	name := func(s string) *config.Fields { return &config.Fields{Defaults: config.FieldConfig{DisplayName: &s}} }
	for _, typ := range []string{"bar", "pie"} {
		k, _ := catalog.Type(typ)
		p := check.Pane{Status: check.OK, Queries: []check.Query{{Rows: 2}}}
		got := check.Judge(p, k, name("requests"), [][]frame.Frame{fs}, w)
		if got.Status != check.Warn || !strings.Contains(strings.Join(got.Problems, " "), `every category shows "requests"`) {
			t.Errorf("%s same text: %s %v", typ, got.Status, got.Problems)
		}
		got = check.Judge(p, k, name("${value} api"), [][]frame.Frame{fs}, w)
		if got.Status != check.OK {
			t.Errorf("%s template: %s %v", typ, got.Status, got.Problems)
		}
	}
}

// TestCappedOf: a cap on the records a source makes rows from (events,
// items) is named as such, not as rows the pane doesn't have (#379).
func TestCappedOf(t *testing.T) {
	d, err := config.Parse([]byte(`name: events
panes:
  - title: operations
    type: table
    query: {kind: logs, resource: `+res+`, kql: Events}
`), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	conn := &connect.Fake{Fn: func(connect.Query, data.Window) ([]frame.Frame, error) {
		fs := table(69, 200)
		fs[0].Meta.CappedOf = "events"
		return fs, nil
	}}
	r := check.Run(context.Background(), d, check.Options{
		File: "events.yaml", Window: data.PresetWindow("1h", time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)),
		Connections: map[string]connect.Connection{"azure": conn},
	})
	p := r.Panes[0]
	want := "stopped at 200 events (the query's limit): the pane leaves out the rest"
	if p.Status != check.Warn || len(p.Problems) != 1 || p.Problems[0] != want || p.Queries[0].CappedOf != "events" {
		t.Errorf("got %s %q (capped of %q), want warn %q", p.Status, p.Problems, p.Queries[0].CappedOf, want)
	}
}
