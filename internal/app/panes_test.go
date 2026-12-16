package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/widgets/line"
)

func parse(t *testing.T, src string) *config.Dashboard {
	t.Helper()
	d, err := config.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func open(t *testing.T, o Options) *Model {
	m := New(o)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	run(m, m.load())
	return m
}

// TestSeveralQueries: a line draws every query's series; a table with two
// queries says it can't show them, dim, without fetching less.
func TestSeveralQueries(t *testing.T) {
	d := parse(t, `name: x
panes:
  - title: both
    type: line
    queries:
      - {kind: metrics, resource: `+res+`, metric: Requests}
      - {kind: metrics, resource: `+res+`, metric: Failures}
  - title: two tables
    type: table
    queries:
      - {kind: logs, resource: `+res+`, kql: A}
      - {kind: logs, resource: `+res+`, kql: B}
`)
	f := conn(5)
	m := open(t, Options{Dashboard: d, Connections: conns(f)})
	out := plain(m)
	for _, want := range []string{"Requests", "Failures", "Requests (sum) · Failures (sum)",
		"this table pane can't show this data: 2 queries; a table shows one"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	if f.Count() != 4 {
		t.Errorf("fetched %d queries, want 4", f.Count())
	}
	if _, ok := m.ps[0].Widget.(*line.Pane); !ok {
		t.Error("line widget")
	}
}

// TestSeveralQueriesWait: a pane draws once every query has answered, and
// one failing query shows its error over the others' kept data.
func TestSeveralQueriesWait(t *testing.T) {
	d := parse(t, `name: x
panes:
  - title: both
    type: line
    queries:
      - {kind: metrics, resource: `+res+`, metric: Requests}
      - {kind: metrics, resource: `+res+`, metric: Failures}
`)
	m := New(Options{Dashboard: d, Connections: conns(conn(5))})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	p, w := m.ps[0], m.Window()
	fs, _ := conn(5).Fn(p.srcs[0].Q, w)
	p.set(w, 0, fs, nil)
	if p.Widget.(*line.Pane).Has(w.Key) {
		t.Fatal("drew before the second query answered")
	}
	p.set(w, 1, fs, nil)
	if !p.Widget.(*line.Pane).Has(w.Key) {
		t.Fatal("both answered")
	}
	p.set(w, 1, nil, errors.New("no read access"))
	if out := plain(m); !strings.Contains(out, "refresh failed: no read access") || strings.Contains(out, "loading") {
		t.Errorf("a failed refresh keeps the last good frames\n%s", out)
	}
}

// TestRejected: data a widget can't show is said in the pane, dim, not as
// an error.
func TestRejected(t *testing.T) {
	d := parse(t, `name: x
panes:
  - {title: logs on a line, type: line, query: {kind: logs, resource: `+res+`, kql: T}}
`)
	m := open(t, Options{Dashboard: d, Connections: conns(conn(5))})
	if out := plain(m); !strings.Contains(out, "this line pane can't show this data: it isn't a time series") || strings.Contains(out, "error:") {
		t.Errorf("%s", out)
	}
}

// TestFileConnections: a connection the file declares opens through its
// connector, by name, and its queries go there; one that fails to open
// shows why in its panes (over cached data).
func TestFileConnections(t *testing.T) {
	d := parse(t, `name: x
connections:
  prod: {type: azure}
panes:
  - {title: a, type: line, query: {connection: prod, kind: metrics, resource: `+res+`, metric: Requests}}
  - {title: b, type: line, query: {kind: metrics, resource: `+res+`, metric: Requests}}
`)
	prod, def := conn(5), conn(5)
	prod.N = "prod"
	k := &fakeConnector{conns: map[string]*connect.Fake{"prod": prod, "azure": def}}
	m := open(t, Options{Dashboard: d, Connectors: []connect.Connector{k}})
	if prod.Count() != 1 || def.Count() != 1 || strings.Join(k.opened, ",") != "azure,prod" && strings.Join(k.opened, ",") != "prod,azure" {
		t.Errorf("prod %d azure %d opened %v", prod.Count(), def.Count(), k.opened)
	}
	k.err = errors.New("can't sign in to prod")
	d2 := d.Clone()
	d2.Connections = map[string]config.Connection{"prod": {Type: "azure", Settings: map[string]any{"x": "y"}}}
	run(m, m.apply(d2))
	if out := plain(m); !strings.Contains(out, "refresh failed: can't sign in to prod") {
		t.Errorf("changed settings reopen the connection (cached data stays)\n%s", out)
	}
}

// TestPlaceholderPane: a pane with a <placeholder> fetches nothing and
// says what to fill in.
func TestPlaceholderPane(t *testing.T) {
	d := parse(t, `name: x
panes:
  - {title: a, type: line, query: {kind: metrics, resource: /subscriptions/<subscription-id>/resourceGroups/g/providers/P.X/y/z, metric: M}}
`)
	f := conn(5)
	m := open(t, Options{Dashboard: d, Connections: conns(f)})
	if out := plain(m); !strings.Contains(out, "fill in this pane's <subscription-id> in the dashboard file") || f.Count() != 0 {
		t.Errorf("fetched %d\n%s", f.Count(), out)
	}
}

// fakeConnector opens fake connections by name, or fails with err.
type fakeConnector struct {
	conns  map[string]*connect.Fake
	err    error
	opened []string
}

func (*fakeConnector) Type() string                      { return "azure" }
func (*fakeConnector) ConfigSchema() json.RawMessage     { return json.RawMessage(`{}`) }
func (*fakeConnector) QuerySchema() json.RawMessage      { return json.RawMessage(`{}`) }
func (*fakeConnector) CheckConfig(json.RawMessage) error { return nil }
func (*fakeConnector) CheckQuery(json.RawMessage) error  { return nil }
func (*fakeConnector) Guidance() string                  { return "" }
func (k *fakeConnector) Open(name string, _ json.RawMessage, _ connect.Env) (connect.Connection, error) {
	k.opened = append(k.opened, name)
	if k.err != nil {
		return nil, k.err
	}
	return k.conns[name], nil
}

// TestTextPane: a text pane never fetches or shows a loading or
// placeholder message; its row fits its content; its https link reaches
// the screen as an OSC 8 hyperlink.
func TestTextPane(t *testing.T) {
	d := parse(t, `name: x
panes:
  - title: notes
    type: text
    width: full
    options:
      content: |
        # Section
        See [runbook](https://wiki.example/rb).
  - {title: a, type: line, width: full, query: {kind: metrics, resource: `+res+`, metric: M}}
`)
	f := conn(5)
	m := New(Options{Dashboard: d, Connections: conns(f)})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	if out := plain(m); !strings.Contains(out, "Section") || strings.Count(out, "loading") != 1 {
		t.Errorf("before data, only the line pane is loading:\n%s", out)
	}
	run(m, m.load())
	if f.Count() != 1 {
		t.Errorf("fetched %d queries, want 1 (the line's)", f.Count())
	}
	view := m.View()
	out := m.canvas.Plain()
	for _, bad := range []string{"loading", "fill in", "error"} {
		if strings.Contains(out, bad) {
			t.Errorf("shows %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(view, "\x1b]8;;https://wiki.example/rb\x1b\\") || !strings.Contains(out, "runbook (wiki.example)") {
		t.Error("the link isn't an OSC 8 hyperlink on screen")
	}
	if r := m.frame.tall[0]; r.H != 7 {
		t.Errorf("text row height %d, want its content's 7", r.H)
	}
}

// TestPreviousWindow: only widgets that compare (stat) fetch the previous
// window, cached under its own key, and their delta shows once it lands.
func TestPreviousWindow(t *testing.T) {
	catalog.Use()
	d := parse(t, `name: x
panes:
  - title: chart
    type: line
    query: {kind: metrics, resource: `+res+`, metric: Requests}
  - title: total
    type: stat
    height: 9
    query: {kind: metrics, resource: `+res+`, metric: Failures}
`)
	f := conn(5)
	var mu sync.Mutex
	asked := map[string][]string{} // metric -> window keys
	inner := f.Fn
	f.SetFn(func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		mu.Lock()
		asked[read(q).Metric] = append(asked[read(q).Metric], w.Key)
		mu.Unlock()
		return inner(q, w)
	})
	loader := data.NewLoader("")
	m := open(t, Options{Dashboard: d, Connections: conns(f), Loader: loader})
	w := m.Window()
	if got := strings.Join(asked["Requests"], ","); got != w.Key {
		t.Errorf("line fetched %s, want only %s", got, w.Key)
	}
	if got := strings.Join(asked["Failures"], ","); got != w.Key+","+data.PrevPrefix+w.Key {
		t.Errorf("stat fetched %s, want the window and the previous one", got)
	}
	stat := m.ps[1].srcs[0]
	cur, ok1 := loader.Cached(stat, w)
	prev, ok2 := loader.Cached(stat, data.Previous(w))
	if !ok1 || !ok2 {
		t.Fatal("both windows are cached")
	}
	if t0, _ := prev[0].Fields[0].Time(0); !t0.Equal(data.Previous(w).Start) || len(cur) == 0 {
		t.Errorf("the previous window's data starts at %v", t0)
	}
	if _, ok := loader.Cached(m.ps[0].srcs[0], data.Previous(w)); ok {
		t.Error("the line pane's previous window was fetched")
	}
	if out := plain(m); !strings.Contains(out, "vs prev 4h") {
		t.Errorf("no delta:\n%s", out)
	}
}

// longRows is count by bin(TimeGenerated, _grain), ResultCode over w: 200
// gets 10 a bucket, 500 gets 1, and the last bucket doubles both.
func longRows(w data.Window, ok bool) []frame.Frame {
	var ts, codes, counts []any
	for t := w.Start; t.Before(w.End); t = t.Add(w.Grain) {
		n := 1.0
		if !t.Add(w.Grain).Before(w.End) {
			n = 2
		}
		ts = append(ts, t, t)
		codes = append(codes, "200", "500")
		counts = append(counts, 10*n, 1*n)
	}
	f := frame.Frame{Meta: frame.Meta{Type: frame.SeriesLong, Grain: w.Grain}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time, Values: ts},
		{Name: "ResultCode", Type: frame.String, Values: codes},
		{Name: "count_", Type: frame.Number, Values: counts, Config: frame.FieldConfig{Aggregation: "count"}}, // as the azure connector sets it
	}}
	if !ok { // make-series output: arrays in a column
		nested := make([]any, len(ts))
		for i := range nested {
			nested[i] = "[1]"
		}
		f.Fields = append(f.Fields, frame.Field{Name: "counts", Type: frame.String, Values: nested, Config: frame.FieldConfig{Nested: true}})
	}
	return []frame.Frame{f}
}

// TestPreparedSeries: stat, bar and pie over a KQL series by _grain read
// it as a line does, one value per split, and a frame that can't be
// pivoted says why rather than "no data".
func TestPreparedSeries(t *testing.T) {
	src := `name: x
panes:
  - {title: s, type: stat, query: {kind: logs, resource: ` + res + `, kql: T}}
  - {title: b, type: bar, query: {kind: logs, resource: ` + res + `, kql: T}}
  - {title: p, type: pie, query: {kind: logs, resource: ` + res + `, kql: T}}
`
	for _, ok := range []bool{true, false} {
		f := &connect.Fake{Desc: describe, Fn: func(q connect.Query, w data.Window) ([]frame.Frame, error) {
			return longRows(w, ok), nil
		}}
		m := open(t, Options{Dashboard: parse(t, src), Connections: conns(f)})
		// n buckets: n-1 of 10 and a last of 20 (the 500s a tenth of
		// that). The window starts on a grain boundary, so n depends on
		// the clock: 48 or 49 for 4h.
		w := m.Window()
		n := int((w.End.Sub(w.Start) + w.Grain - 1) / w.Grain)
		ok200, ok500 := fmt.Sprintf("200  %d", 10*(n+1)), fmt.Sprintf("500  %d", n+1)
		if out := plain(m); ok && (!strings.Contains(out, ok200) || !strings.Contains(out, ok500)) {
			t.Errorf("one value per split\n%s", out)
		}
		for _, p := range m.ps {
			why := p.rejected[m.Window().Key]
			if ok && why != nil {
				t.Errorf("%s rejected: %v", p.spec.Type, why)
			}
			if !ok && (why == nil || !strings.Contains(why.Error(), "this "+p.spec.Type+" pane can't show this data: use summarize")) {
				t.Errorf("%s: %v", p.spec.Type, why)
			}
		}
	}
}

// TestFetchCost: a waiting pane counts the seconds its fetch has run, and
// a pane whose last full fetch took over 10s says so in its caption (#112).
func TestFetchCost(t *testing.T) {
	d := parse(t, `name: x
panes:
  - {title: a, type: line, width: full, query: {kind: metrics, resource: `+res+`, metric: M}}
`)
	clock := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	f := conn(5)
	m := New(Options{Dashboard: d, Connections: conns(f), Now: func() time.Time { return clock }})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
	cmd := m.load() // started, not run: the pane waits
	clock = clock.Add(35 * time.Second)
	if out := plain(m); !strings.Contains(out, "loading 4h from") || !strings.Contains(out, "… 35s") {
		t.Errorf("waiting pane doesn't count:\n%s", out)
	}
	run(m, cmd)
	if out := plain(m); strings.Contains(out, "slow") {
		t.Errorf("fast fetch marked slow:\n%s", out)
	}
	src, w := m.ps[0].srcs[0], m.Window()
	fs, _ := m.o.Loader.Cached(src, w)
	m.Update(data.Msg{Source: src.ID(), Window: w, Frames: fs, Full: true, Took: 43 * time.Second})
	if out := plain(m); !strings.Contains(out, "· slow (43s)") {
		t.Errorf("slow fetch not in the caption:\n%s", out)
	}
	// an incremental refresh doesn't change what the caption says
	m.Update(data.Msg{Source: src.ID(), Window: w, Frames: fs, Took: time.Second})
	if out := plain(m); !strings.Contains(out, "· slow (43s)") {
		t.Errorf("incremental refresh cleared the slow mark:\n%s", out)
	}
	m.Update(data.Msg{Source: src.ID(), Window: w, Frames: fs, Full: true, Took: 2 * time.Second})
	if out := plain(m); strings.Contains(out, "slow") {
		t.Errorf("fast full fetch kept the slow mark:\n%s", out)
	}
}

// TestBorderOverrides (#143): subtitle and caption replace the connection's
// border text on every widget type, "" hides them, and warnings stay.
func TestBorderOverrides(t *testing.T) {
	q := `{kind: metrics, resource: ` + res + `, metric: M}`
	lq := `{kind: logs, resource: ` + res + `, kql: T}`
	for _, typ := range []string{"line", "stat", "bar", "pie", "heatmap", "table"} {
		qq := q
		if typ == "table" {
			qq = lq
		}
		d := parse(t, `name: x
panes:
  - {title: a, type: `+typ+`, width: full, query: `+qq+`}
  - {title: b, type: `+typ+`, width: full, subtitle: prod db, caption: my words, query: `+qq+`}
  - {title: c, type: `+typ+`, width: full, subtitle: "", caption: "", query: `+qq+`}
`)
		m := New(Options{Dashboard: d, Connections: conns(conn(5))})
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 80})
		run(m, m.load())
		out := plain(m)
		def := m.ps[0].desc[0]
		if !strings.Contains(out, "a · "+def.Name) || !strings.Contains(out, def.Caption) {
			t.Errorf("%s: default border text changed:\n%s", typ, out)
		}
		if !strings.Contains(out, "b · prod db ") || !strings.Contains(out, "─ my words") {
			t.Errorf("%s: overrides not drawn:\n%s", typ, out)
		}
		if strings.Count(out, def.Name) != 1 && typ != "table" {
			t.Errorf("%s: the source name shows on an overridden pane:\n%s", typ, out)
		}
		if !regexp.MustCompile(`╭─ c ──`).MatchString(out) {
			t.Errorf("%s: hidden subtitle still drawn:\n%s", typ, out)
		}
		if !regexp.MustCompile(`╰─{4}|╰─ 5 rows · query order ─`).MatchString(out[strings.LastIndex(out, "╰"):]) {
			t.Errorf("%s: hidden caption still drawn:\n%s", typ, out)
		}
		if m.ps[2].name() != "c" || m.ps[1].name() != "b · prod db" {
			t.Errorf("%s: breadcrumb names %q %q", typ, m.ps[1].name(), m.ps[2].name())
		}
	}
	// warnings stay with the caption hidden
	d := parse(t, `name: x
panes:
  - {title: c, type: line, width: full, caption: "", query: {kind: metrics, resource: `+res+`, metric: M}}
`)
	m := New(Options{Dashboard: d, Connections: conns(conn(5))})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
	run(m, m.load())
	src, w := m.ps[0].srcs[0], m.Window()
	fs, _ := m.o.Loader.Cached(src, w)
	m.Update(data.Msg{Source: src.ID(), Window: w, Frames: fs, Full: true, Took: 43 * time.Second})
	if out := plain(m); !strings.Contains(out, "╰─ slow (43s) ─") {
		t.Errorf("slow mark gone with the caption hidden:\n%s", out)
	}
}

// TestFilledTilesSpread (#205): stat panes with color: background share one
// spread of the theme's gradient in file order, from the first stop to the
// last; a pane that colors its value takes no slot.
func TestFilledTilesSpread(t *testing.T) {
	pane := func(title, color string) string {
		s := "  - title: " + title + "\n    type: stat\n    width: 1/4\n    query: {kind: metrics, resource: " + res + ", metric: Requests}\n"
		if color != "" {
			s += "    options: {color: " + color + "}\n"
		}
		return s
	}
	d := parse(t, "name: x\npanes:\n"+pane("a", "background")+pane("b", "background")+pane("c", "")+pane("d", "background"))
	m := open(t, Options{Dashboard: d, Connections: conns(conn(5))})
	m.View()
	th := m.themeFor(0)
	// a filled tile's leftmost fill column is its color shaded toward the
	// background
	fill := func(i int) render.RGB {
		r := m.frame.screen[i]
		y := r.Y + r.H/2
		for x := r.X + 1; x < r.X+r.W-1; x++ {
			if bg := m.canvas.At(x, y).BG; bg != m.canvas.UI.Bg {
				return bg
			}
		}
		return m.canvas.UI.Bg
	}
	for i, slot := range map[int]float64{0: 0, 1: 0.5, 3: 1} {
		if want := render.Lerp(th.G.At(slot), m.canvas.UI.Bg, 0.12); fill(i) != want {
			t.Errorf("pane %d: fill %v, want %v (slot %v)", i, fill(i), want, slot)
		}
	}
	if got := fill(2); got != m.canvas.UI.Bg {
		t.Errorf("color: value pane is filled: %v", got)
	}

	// a pane with its own theme spreads over that theme on its own: two
	// dusk tiles take dusk's first and last stops, and the ember tiles keep
	// their slots
	d = parse(t, "name: x\npanes:\n"+pane("a", "background")+pane("b", "background")+
		pane("c", "background")+"    theme: dusk\n"+pane("d", "background")+"    theme: dusk\n")
	m = open(t, Options{Dashboard: d, Connections: conns(conn(5))})
	m.View()
	ember, dusk := m.themeFor(0), m.themeFor(2)
	for i, want := range []render.RGB{ember.G.At(0), ember.G.At(1), dusk.G.At(0), dusk.G.At(1)} {
		if got := fill(i); got != render.Lerp(want, m.canvas.UI.Bg, 0.12) {
			t.Errorf("own theme, pane %d: fill %v, want %v", i, got, render.Lerp(want, m.canvas.UI.Bg, 0.12))
		}
	}
}

// TestSnapshotNoPrevious (#350): a stat over a query whose result doesn't
// depend on the window (an inventory) fetches no previous window.
func TestSnapshotNoPrevious(t *testing.T) {
	catalog.Use()
	d := parse(t, `name: x
panes:
  - title: resources
    type: stat
    height: 9
    query: {kind: metrics, resource: `+res+`, metric: Inventory}
  - title: total
    type: stat
    height: 9
    query: {kind: metrics, resource: `+res+`, metric: Failures}
`)
	f := conn(5)
	f.Desc = func(q connect.Query) connect.Description {
		desc := describe(q)
		desc.Snapshot = read(q).Metric == "Inventory"
		return desc
	}
	m := open(t, Options{Dashboard: d, Connections: conns(f), Loader: data.NewLoader("")})
	if m.ps[0].compare || !m.ps[1].compare {
		t.Errorf("compare: snapshot %v, metrics %v", m.ps[0].compare, m.ps[1].compare)
	}
}
