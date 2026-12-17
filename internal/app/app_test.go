package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/history"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
	"github.com/neilpeterson/termetry/internal/widgets/line"
	"github.com/neilpeterson/termetry/internal/widgets/table"
)

const res = "/subscriptions/s/resourceGroups/g/providers/Microsoft.ApiManagement/service/apim"

// azq is an azure query's fields.
type azq struct{ Kind, Resource, Metric, Aggregation, Split, KQL string }

func read(q connect.Query) azq {
	var v azq
	json.Unmarshal(q.Fields, &v)
	return v
}

// kind reads a query's kind (metrics or logs).
func kind(q connect.Query) string { return read(q).Kind }

// describe says what the azure connection would about q.
func describe(q connect.Query) connect.Description {
	v := read(q)
	name := v.Resource[strings.LastIndex(v.Resource, "/")+1:]
	if v.Kind == "logs" {
		return connect.Description{Name: name, Caption: "logs · " + strings.Fields(v.KQL)[0], From: "Log Analytics"}
	}
	agg := v.Aggregation
	if agg == "" {
		agg = "sum"
	}
	c := v.Metric + " (" + agg + ")"
	if v.Split != "" {
		c += " by " + v.Split
	}
	return connect.Description{Name: name, Caption: c, From: "Azure Monitor"}
}

// conn is the default connection: a 2xx/4xx split (or one total) for
// metrics, n rows for logs.
func conn(n int) *connect.Fake {
	return &connect.Fake{Desc: describe, Fn: func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		if kind(q) == "logs" {
			return logRows(n), nil
		}
		mq := read(q)
		var times, two, four []any
		for t, i := w.Start, 0; t.Before(w.End); t, i = t.Add(w.Grain), i+1 {
			times = append(times, t)
			two = append(two, 1000+300*math.Sin(float64(i)/4))
			four = append(four, 90+60*math.Sin(float64(i)/2))
		}
		f := frame.Frame{Meta: frame.Meta{Type: frame.Series, Fetched: time.Now(), Grain: w.Grain}, Fields: []frame.Field{{Name: "time", Type: frame.Time, Values: times}}}
		unit := frame.FieldConfig{Unit: "Count", Aggregation: "sum"} // metrics: wide, not long rows
		if mq.Split == "" {
			f.Fields = append(f.Fields, frame.Field{Name: mq.Metric, Type: frame.Number, Values: two, Config: unit})
		} else {
			f.Fields = append(f.Fields,
				frame.Field{Name: mq.Metric, Type: frame.Number, Values: two, Config: unit, Labels: map[string]string{mq.Split: "2xx"}},
				frame.Field{Name: mq.Metric, Type: frame.Number, Values: four, Config: unit, Labels: map[string]string{mq.Split: "4xx"}})
		}
		return []frame.Frame{f}, nil
	}}
}

func logRows(n int) []frame.Frame {
	now := time.Now().UTC()
	var ts, urls, codes, durs []any
	for i := range n {
		ts = append(ts, now.Add(-time.Duration(i)*time.Second))
		urls = append(urls, "https://x.azure-api.net/orders/"+string(rune('a'+i%26)))
		codes = append(codes, float64([]int{200, 404, 500}[i%3]))
		durs = append(durs, float64(10+i))
	}
	return []frame.Frame{{Meta: frame.Meta{Type: frame.Table, Fetched: now}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time, Values: ts},
		{Name: "url_s", Type: frame.String, Values: urls},
		{Name: "responseCode_d", Type: frame.Number, Values: codes},
		{Name: "DurationMs", Type: frame.Number, Values: durs},
	}}}
}

// conns is the connection set for the app.
func conns(c *connect.Fake) map[string]connect.Connection {
	return map[string]connect.Connection{"azure": c}
}

func sample(t *testing.T) *config.Dashboard {
	d, err := config.Load(filepath.Join("..", "..", "testdata", "dashboards", "edge.yaml"), catalog.Catalog{})
	if err != nil && d == nil {
		t.Fatal(err)
	}
	for i := range d.Panes { // fill the placeholders
		d.Panes[i].Query.Set("resource", res)
	}
	return d
}

// run executes a command tree synchronously, feeding results back in (ticks
// are skipped).
// timerMsg is what a timer answers in tests: at once, and nothing reads it,
// so run waits for every other command however slow, and drops timers by
// what they are, not how long they take (#242).
type timerMsg struct{}

func init() {
	tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd {
		return func() tea.Msg { return timerMsg{} }
	}
}

// run runs cmd to completion and feeds the messages the app reads back in,
// with the commands they return; timers (timerMsg) are dropped.
func run(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			run(m, c)
		}
	case data.Msg, ReloadMsg, ApplyMsg, choicesMsg, editorRunMsg, exportMsg:
		_, next := m.Update(msg)
		run(m, next)
	}
}

func newModel(t *testing.T, w, h, rows int) *Model {
	m := New(Options{Dashboard: sample(t), Connections: conns(conn(rows))})
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	run(m, m.load())
	return m
}

func key(m *Model, k string) {
	var msg tea.KeyMsg
	switch k {
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	case "shift+left":
		msg = tea.KeyMsg{Type: tea.KeyShiftLeft}
	case "shift+right":
		msg = tea.KeyMsg{Type: tea.KeyShiftRight}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
	}
	_, cmd := m.Update(msg)
	run(m, cmd)
}

func plain(m *Model) string {
	m.View()
	return m.canvas.Plain()
}

func TestSampleDashboard(t *testing.T) {
	m := newModel(t, 160, 50, 40)
	out := plain(m)
	for _, want := range []string{"termetry  ›  sample", "front door", "apim requests", "RequestCount (sum)", "Requests (sum) by GatewayResponseCodeCategory",
		"logs · AzureDiagnostics · 40 rows", "1h", "30d", "updated"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	// two charts side by side, the table a full-width row below; a blank row
	// under the header, one-column screen margins, gaps between panes
	f := m.frame.screen
	if f[0].Y != 2 || f[0].Y != f[1].Y || f[0].X != 1 || f[1].X != f[0].X+f[0].W+2 ||
		f[1].X+f[1].W != 159 || f[2].X != 1 || f[2].W != 158 || f[2].Y != f[0].Y+f[0].H+1 {
		t.Errorf("layout %+v", f)
	}
	if testing.Verbose() {
		t.Log("\n" + out)
	}
}

// TestHintsToggle: the header starts with only "? commands"; . shows the
// hints and hides them again (#151).
func TestHintsToggle(t *testing.T) {
	m := newModel(t, 160, 50, 10)
	header := func() string { return strings.SplitN(plain(m), "\n", 2)[0] }
	if h := header(); strings.Contains(h, "theme:") || !strings.Contains(h, "? commands") {
		t.Fatalf("hidden by default: %q", h)
	}
	key(m, ".")
	if !strings.Contains(header(), "theme:") {
		t.Errorf("shown: %q", header())
	}
	key(m, ".")
	if h := header(); strings.Contains(h, "theme:") || !strings.Contains(h, "? commands") {
		t.Errorf("hidden again: %q", h)
	}
}

// TestHelpSpacing: in the ? fly-out a blank row sits between each group title
// and its keys, and another separates groups.
func TestHelpSpacing(t *testing.T) {
	m := newModel(t, 160, 60, 10)
	m.help.open, m.help.t = true, 1
	var panel []string // the fly-out's 52 columns, inside its border
	for _, l := range strings.Split(plain(m), "\n") {
		r := []rune(l)
		if len(r) < 52 {
			panel = append(panel, "")
			continue
		}
		panel = append(panel, strings.TrimSpace(string(r[len(r)-51:len(r)-1])))
	}
	for i, l := range panel[:len(panel)-2] {
		if l == "time" {
			if panel[i+1] != "" || !strings.HasPrefix(panel[i+2], "1-6") {
				t.Errorf("want a blank row, then 1-6, under the title: %q %q %q", l, panel[i+1], panel[i+2])
			}
			for j := i + 1; j < len(panel); j++ {
				if panel[j] == "panes" {
					if panel[j-1] != "" {
						t.Errorf("want a blank row before panes: %q", panel[j-1])
					}
					return
				}
			}
			t.Error("panes group not found")
			return
		}
	}
	t.Errorf("time group not found: %q", panel)
}

func TestTooSmall(t *testing.T) {
	m := newModel(t, 52, 30, 5)
	if out := plain(m); !strings.Contains(out, "terminal too small: 52x30, need 60x18") {
		t.Errorf("expected too-small message with the size:\n%s", out)
	}
	m.Update(tea.WindowSizeMsg{Width: MinW, Height: MinH})
	if strings.Contains(plain(m), "terminal too small") {
		t.Error("the minimum size is usable")
	}
}

func TestSelectionAndFullScreen(t *testing.T) {
	m := newModel(t, 160, 50, 120)
	plain(m)
	key(m, "]")
	if !m.sel.on || m.sel.pos != 0 {
		t.Fatal("first ] selects pane 1")
	}
	key(m, "[")
	if m.sel.pos != len(m.ps)-1 {
		t.Fatalf("[ wraps to the last pane, pos %d", m.sel.pos)
	}
	key(m, "]")
	key(m, "]")
	key(m, "]")
	if m.sel.pos != 2 {
		t.Fatalf("table should be third, pos %d", m.sel.pos)
	}
	plain(m)
	key(m, "down") // the table takes the scroll keys
	tp := m.ps[2].Widget.(*table.Pane)
	if tp.Scroll() != 1 {
		t.Errorf("table rows: %d", tp.Scroll())
	}
	key(m, "o")
	if c, _ := tp.SortCol(); c != 1 {
		t.Error("o should sort the selected table")
	}
	key(m, "enter")
	out := plain(m)
	if !m.sel.full || !strings.Contains(out, "›  apim requests · apim") || strings.Contains(out, "RequestCount (sum)") {
		t.Errorf("full screen should show only the table with a breadcrumb\n%s", out)
	}
	key(m, "]") // flips panes while full screen
	if out = plain(m); !strings.Contains(out, "RequestCount (sum)") {
		t.Error("] in full screen should wrap to the first chart")
	}
	key(m, "esc")
	if m.sel.full || !m.sel.on {
		t.Error("esc leaves full screen, keeping the selection")
	}
	key(m, "esc")
	if m.sel.on {
		t.Error("esc again clears the selection")
	}
}

func TestRangesThemes(t *testing.T) {
	m := newModel(t, 160, 50, 10)
	key(m, ".") // show the header hints
	f := m.o.Connections["azure"].(*connect.Fake)
	n := f.Count()
	key(m, "1")
	if w := m.Window(); w.Key != "15m" || w.End.Sub(w.Start) != 15*time.Minute || w.Grain != time.Minute || f.Count() <= n {
		t.Errorf("1 should switch to 15m at 1 min and fetch: %+v", w)
	}
	key(m, "6")
	if m.Window().Key != "30d" {
		t.Errorf("6 = 30d: %s", m.Window().Key)
	}
	key(m, "2")
	if m.Window().Key != "1h" {
		t.Errorf("2 = 1h: %s", m.Window().Key)
	}
	key(m, "right")
	if m.Window().Key != "4h" {
		t.Error("→ = next range")
	}
	for _, k := range []string{"tab"} { // no longer a range key (l and t were; now dashboards and theme)
		key(m, k)
		if m.Window().Key != "4h" {
			t.Errorf("%s should not change the range", k)
		}
	}
	key(m, "esc") // tab selected a pane; clear it
	key(m, "left")
	key(m, "left")
	if m.Window().Key != "15m" {
		t.Errorf("15m is first: %s", m.Window().Key)
	}
	key(m, "left")
	if m.Window().Key != "30d" {
		t.Errorf("← wraps: %s", m.Window().Key)
	}
	key(m, "s") // no longer a key: charts have one style (#154)
	if out := plain(m); strings.Contains(out, "style:") || strings.Contains(out, "mixed") {
		t.Error("s shows no style")
	}
	key(m, "c") // no longer a key: t is the theme (#111)
	if m.baseTheme().Name != "ember" {
		t.Errorf("c changed the theme: %s", m.baseTheme().Name)
	}
	key(m, "t")
	if m.baseTheme().Name != "tide" || !strings.Contains(plain(m), "t theme: tide 2/5") {
		t.Errorf("t: %s", m.baseTheme().Name)
	}
	if m.canvas.UI.Bg != theme.ByName("tide").Bg {
		t.Errorf("the theme sets the background: %v", m.canvas.UI.Bg)
	}
	key(m, "d") // disco mode was removed (#111)
	if out := plain(m); strings.Contains(out, "DISCO") || m.baseTheme().Name != "tide" {
		t.Error("d does nothing")
	}
	key(m, "i")
	if out := plain(m); !strings.Contains(out, "inspect off") {
		t.Errorf("inspect hint\n%s", strings.SplitN(out, "\n", 2)[0])
	}
}

func TestDragZoom(t *testing.T) {
	m := newModel(t, 160, 50, 10)
	plain(m)
	gr := m.ps[0].Widget.(widgets.Chart).Graph()
	y := gr.Y + m.frame.dy + gr.H/2
	m.Update(tea.MouseMsg{X: gr.X + gr.W/2, Y: y, Action: tea.MouseActionMotion})
	if m.hover < 0.4 || m.hover > 0.6 {
		t.Errorf("hover %v", m.hover)
	}
	if out := plain(m); !strings.Contains(out, "per 5m") {
		t.Error("tooltip")
	}
	m.Update(tea.MouseMsg{X: gr.X + gr.W/4, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m.Update(tea.MouseMsg{X: gr.X + gr.W*3/4, Y: y, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	plain(m)
	_, cmd := m.Update(tea.MouseMsg{X: gr.X + gr.W*3/4, Y: y, Action: tea.MouseActionRelease})
	if len(m.zooms) != 1 || m.Window().Live || m.Window().Grain != time.Minute {
		t.Fatalf("zoom: %+v", m.zooms)
	}
	out := plain(m) // instant preview from the parent's data
	if strings.Contains(out, "loading") && !strings.Contains(out, "Log Analytics") {
		t.Errorf("chart should preview the zoom\n%s", out)
	}
	run(m, cmd)
	if !strings.Contains(plain(m), "⌕") {
		t.Error("zoom badge")
	}
	key(m, "esc")
	if len(m.zooms) != 0 {
		t.Error("esc pops the zoom")
	}
}

func TestScrollAndWheel(t *testing.T) {
	m := newModel(t, 160, 30, 120) // 3 rows of 16 > 29: scrolls
	plain(m)
	if m.maxScroll == 0 {
		t.Fatal("expected scrolling")
	}
	key(m, "G")
	plain(m)
	if m.scroll != m.maxScroll {
		t.Error("G")
	}
	// wheel over the table scrolls its rows, not the page
	tr := m.frame.screen[2]
	before := m.scroll
	m.Update(tea.MouseMsg{X: tr.X + 5, Y: tr.Y + tr.H - 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	if m.ps[2].Widget.(*table.Pane).Scroll() != 3 || m.scroll != before {
		t.Errorf("wheel: table %d page %d→%d", m.ps[2].Widget.(*table.Pane).Scroll(), before, m.scroll)
	}
	// wheel elsewhere scrolls the page
	m.Update(tea.MouseMsg{X: 5, Y: 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	if m.scroll != before-3 {
		t.Errorf("page wheel %d", m.scroll)
	}
}

// TestTableColumnScroll (#183): shift+→ on a selected table scrolls its
// columns without changing the range; a sideways wheel over the table
// scrolls them too, and leaves the page alone.
func TestTableColumnScroll(t *testing.T) {
	m := newModel(t, 60, 50, 40) // too narrow for every column
	plain(m)
	tp := m.ps[2].Widget.(*table.Pane)
	if _, _, hr := tp.Left(); hr == 0 {
		t.Fatalf("expected hidden columns at 60 wide\n%s", plain(m))
	}
	for range 3 {
		key(m, "]")
	}
	if m.sel.pos != 2 {
		t.Fatalf("table should be third, pos %d", m.sel.pos)
	}
	rng := m.rangeIdx
	key(m, "shift+right")
	plain(m)
	if l, _, _ := tp.Left(); l != 1 || m.rangeIdx != rng {
		t.Fatalf("shift+right: left %d, range %d→%d", l, rng, m.rangeIdx)
	}
	key(m, "shift+left")
	plain(m)
	if l, _, _ := tp.Left(); l != 0 {
		t.Fatalf("shift+left: left %d", l)
	}
	tr, before := m.frame.screen[2], m.scroll
	m.Update(tea.MouseMsg{X: tr.X + 5, Y: tr.Y + tr.H - 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelRight})
	plain(m)
	if l, _, _ := tp.Left(); l != 1 || m.scroll != before {
		t.Fatalf("wheel right: left %d, page %d→%d", l, before, m.scroll)
	}
	m.Update(tea.MouseMsg{X: tr.X + 5, Y: tr.Y + tr.H - 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp, Shift: true})
	if l, _, _ := tp.Left(); l != 0 || m.scroll != before {
		t.Fatalf("shift+wheel up: left %d, page %d→%d", l, before, m.scroll)
	}
}

// TestEscNeverQuits: esc only backs out; on the plain dashboard it does
// nothing, and q quits.
func TestEscNeverQuits(t *testing.T) {
	m := newModel(t, 160, 50, 10)
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Fatal("esc on the plain dashboard must not quit")
		}
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q quits")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("expected quit")
	}
}

func TestReloadAndErrors(t *testing.T) {
	m := newModel(t, 160, 50, 10)
	plain(m)
	d := m.dash.Clone()
	d.Panes[0].Title = "edge"
	_, cmd := m.Update(ReloadMsg{Dashboard: d})
	run(m, cmd)
	out := plain(m)
	if !strings.Contains(out, "edge") || m.flash[0].IsZero() {
		t.Error("reload should show and flash the changed pane")
	}
	if m.ps[1] == nil || m.ps[2].Widget.(*table.Pane).Has(m.Window().Key) == false {
		t.Error("unchanged panes keep their data")
	}
	m.Update(ReloadMsg{Err: errors.New("line 4: bad key")})
	if out = plain(m); !strings.Contains(out, "file error") || !strings.Contains(out, "edge") {
		t.Errorf("an invalid file keeps the last good dashboard\n%s", out)
	}
	// a failed refresh keeps data
	f := m.o.Connections["azure"].(*connect.Fake)
	f.SetFn(func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		if kind(q) == "logs" {
			return logRows(5), nil
		}
		return nil, errors.New("no read access to apim")
	})
	key(m, "r")
	if out = plain(m); !strings.Contains(out, "refresh failed: no read access") {
		t.Error("refresh failure should show above kept data")
	}
}

func TestUndoHistory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "d.yaml")
	d := sample(t)
	raw, _ := config.Marshal(d)
	os.WriteFile(path, raw, 0o644)
	st := &history.Store{Dir: filepath.Join(dir, "state"), Catalog: catalog.Catalog{}}
	st.SaveBytes(path, raw, history.ByStart, "opened")
	m := New(Options{Path: path, Dashboard: d, Connections: conns(conn(5)), History: st})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	d2 := d.Clone()
	d2.Range = "1d"
	raw2, _ := config.Marshal(d2)
	st.WriteFile(path, raw2)
	st.SaveBytes(path, raw2, history.ByFile, "range 1d")
	_, cmd := m.Update(ApplyMsg{Dashboard: d2, Note: "agent: range 1d"})
	run(m, cmd)
	if m.Window().Key != "1d" {
		t.Error("a range change in the file switches the view")
	}
	key(m, "u")
	if m.dash.Range != "4h" || m.Window().Key != "4h" || !strings.Contains(plain(m), "undid: range 1d") {
		t.Errorf("undo: %s", m.dash.Range)
	}
	key(m, "U")
	if m.dash.Range != "1d" {
		t.Error("redo")
	}
	key(m, "h")
	out := plain(m)
	if !m.hist.open || !strings.Contains(out, "history") || !strings.Contains(out, "range 1d") || !strings.Contains(out, "file") {
		t.Errorf("history list\n%s", out)
	}
	key(m, "j") // the older version
	key(m, "enter")
	if m.dash.Range != "4h" || m.hist.open {
		t.Error("restoring goes back")
	}
	if vs, _, _ := st.List(path); len(vs) != 3 {
		t.Errorf("restore saves a new version: %d", len(vs))
	}
}

// TestDiscoBall: b shows the hidden disco ball and keeps its beat; b again
// or t stops it; it never changes a theme, and b is not in the ? fly-out.
// Disco mode (d) was removed in #111.
func TestDiscoBall(t *testing.T) {
	m := newModel(t, 140, 44, 10)
	before := m.themeFor(0)
	key(m, "b")
	if m.ballPane() < 0 || !m.animating() {
		t.Fatalf("b shows the ball: %d", m.ballPane())
	}
	beat := m.discoBeat
	m.Update(discoMsg{gen: m.discoGen})
	if m.discoBeat != beat+1 {
		t.Error("the ball's beat should keep ticking")
	}
	if m.themeFor(0) != before {
		t.Error("the ball must not change a theme")
	}
	key(m, "b")
	if m.ballPane() != -1 {
		t.Error("b again drops the ball")
	}
	if cmd := m.onDisco(discoMsg{gen: m.discoGen}); cmd != nil {
		t.Error("the beat stops with the ball")
	}
	key(m, "b")
	key(m, "t")
	if m.ball {
		t.Error("t turns the ball off")
	}
	for _, s := range helpSections {
		for _, k := range s.keys {
			if k[0] == "b" || strings.Contains(k[1], "ball") {
				t.Errorf("b is a secret, but ? lists %v", k)
			}
		}
	}
}

// TestDiscoBallPinned: the ball stays on the first chart, whatever is
// selected, and skips a table at the top.
func TestDiscoBallPinned(t *testing.T) {
	m := newModel(t, 140, 44, 10)
	key(m, "b")
	first := m.ballPane()
	if first < 0 || m.ps[first].spec.Type != "line" {
		t.Fatalf("ball pane %d", first)
	}
	key(m, "]")
	key(m, "]")
	key(m, "enter")
	if m.ballPane() != first {
		t.Errorf("ball moved to %d with the selection", m.ballPane())
	}
	d := *m.dash
	d.Panes = append([]config.Pane(nil), d.Panes...)
	last := d.Panes[len(d.Panes)-1]
	if last.Type == "line" {
		t.Fatal("sample's last pane should be the table")
	}
	d.Panes = append([]config.Pane{last}, d.Panes[:len(d.Panes)-1]...)
	run(m, m.apply(&d))
	if i := m.ballPane(); i != 1 || m.ps[i].spec.Type != "line" {
		t.Errorf("with a table first, the ball should hang in pane 1, got %d", i)
	}
}

// TestHelpScrollsAtMinimum: at the minimum size every key in the ? panel is
// reachable by scrolling, markers say what's hidden, and nothing draws over
// the footer.
func TestHelpScrollsAtMinimum(t *testing.T) {
	m := newModel(t, MinW, MinH, 10)
	key(m, "?")
	m.help.t = 1
	panel := func() []string {
		var out []string
		for _, l := range strings.Split(plain(m), "\n") {
			r := []rune(l)
			// inside the frame, which sits panelPadX in from a card that
			// stops a cell short of the right edge
			if right := 1 + panelPadX + 1; len(r) >= helpW+right {
				out = append(out, strings.TrimSpace(string(r[len(r)-right-helpW+2:len(r)-right])))
			}
		}
		return out
	}
	seen := map[string]bool{}
	for step := 0; step < 200; step++ {
		p := panel()
		foot := p[len(p)-2-panelPadY-1] // above the frame, the inset and the row under the card
		if !strings.HasSuffix(foot, "? or esc to close") || !strings.HasPrefix(foot, "↑↓ scroll") {
			t.Fatalf("step %d: footer overdrawn: %q", step, foot)
		}
		if step == 0 && !strings.Contains(strings.Join(p, "\n"), "↓") {
			t.Error("a ↓ more marker at the top of a long list")
		}
		for _, l := range p {
			seen[l] = true
		}
		if m.help.scroll == m.help.max {
			break
		}
		m.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	p := panel()
	ti := 0
	for i, l := range p {
		if strings.Contains(l, "? commands") {
			ti = i
		}
	}
	if m.help.max == 0 || !strings.Contains(p[ti+1], "↑") { // the row under the panel title
		t.Errorf("scrolled to the end with an ↑ marker (max %d)", m.help.max)
	}
	all := strings.Join(mapKeys(seen), "\n")
	for _, s := range helpSections {
		for _, k := range s.keys {
			if !strings.Contains(all, k[1]) {
				t.Errorf("%s %q never shown", s.title, k[1])
			}
		}
	}
	for _, s := range helpSections {
		for _, k := range s.keys {
			if n := render.Width(k[1]); n > 52-23 {
				t.Errorf("%q is %d wide; the panel fits %d", k[1], n, 52-23)
			}
		}
	}
	before := m.scroll
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.help.scroll != m.help.max-1 || m.scroll != before {
		t.Error("↑ scrolls the panel, not the page")
	}
	key(m, "?")
	key(m, "?")
	if m.help.scroll != 0 {
		t.Error("reopening starts at the top")
	}
}

func mapKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestDiscoBallLinePane: the ball hangs only in the first line pane, never a
// stat, heatmap (also a chart) or table above it; with no line pane there is no ball, but the light
// still shows.
func TestDiscoBallLinePane(t *testing.T) {
	m := newModel(t, 140, 44, 10)
	d := *m.dash
	var line, table config.Pane
	for _, p := range d.Panes {
		switch p.Type {
		case "line":
			line = p
		case "table":
			table = p
		}
	}
	stat, heat := line, line
	stat.Type, stat.Title = "stat", "tile"
	heat.Type, heat.Title = "heatmap", "heat"
	d.Panes = []config.Pane{stat, heat, table, line, line}
	run(m, m.apply(&d))
	key(m, "b")
	if i := m.ballPane(); i != 3 {
		t.Fatalf("the ball should hang in the first line pane (3), got %d", i)
	}

	d.Panes = []config.Pane{stat, heat, table}
	run(m, m.apply(&d))
	if i := m.ballPane(); i != -1 {
		t.Fatalf("no line pane, no ball; got %d", i)
	}
	sparkles := func() int {
		return strings.Count(plain(m), "✦") + strings.Count(plain(m), "+") + strings.Count(plain(m), "·")
	}
	lit := sparkles()
	key(m, "b") // ball off: no light
	if dark := sparkles(); lit <= dark {
		t.Errorf("with no line pane the light should still show: %d sparkles lit, %d without", lit, dark)
	}
}

// TestLegendIsolate (#94): a click on a line chart's legend selects the pane
// and isolates the series (never a drag), f cycles, and esc shows all before
// it clears the selection.
func TestLegendIsolate(t *testing.T) {
	m := newModel(t, 160, 50, 10)
	key(m, ".") // show the header hints
	plain(m)
	pi := -1
	for i, p := range m.ps {
		if lp, ok := p.Widget.(*line.Pane); ok && len(lp.Hints()) > 0 {
			pi = i
			break
		}
	}
	if pi < 0 {
		t.Fatal("no line pane with two series")
	}
	lp := m.ps[pi].Widget.(*line.Pane)
	var x, y int
	found := false
	for yy := 0; yy < 50 && !found; yy++ {
		for xx := 0; xx < 160; xx++ {
			if lp.Hit(xx, yy) {
				x, y, found = xx+1, yy, true
				break
			}
		}
	}
	if !found {
		t.Fatal("legend not found")
	}
	m.Update(tea.MouseMsg{X: x, Y: y + m.frame.dy, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if !m.sel.on || m.sel.pos != pi || m.drag.on || !lp.Isolated() {
		t.Fatalf("legend click: sel %v/%d drag %v isolated %v", m.sel.on, m.sel.pos, m.drag.on, lp.Isolated())
	}
	if !strings.Contains(plain(m), "esc all series") {
		t.Error("isolated hint")
	}
	key(m, "esc")
	if lp.Isolated() || !m.sel.on {
		t.Error("esc shows all series first, keeping the selection")
	}
	key(m, "f")
	if !lp.Isolated() {
		t.Error("f isolates a series on the selected line pane")
	}
}

// TestHeaderNarrow (#171): from the minimum width up, the header never
// overlaps itself. The status goes first, then the range tabs shrink to the
// selected one, then the zoom; termetry › <name> stays, the full-screen
// pane's name clipped before the dashboard's.
func TestHeaderNarrow(t *testing.T) {
	for _, zoomed := range []bool{false, true} {
		for _, full := range []bool{false, true} {
			m := newModel(t, 160, 30, 5)
			m.dash.Name = "payments platform production"
			if full {
				key(m, "]")
				key(m, "enter")
			}
			if zoomed {
				win := m.Window()
				m.zooms = append(m.zooms, data.ZoomWindow(win.Start.Add(win.End.Sub(win.Start)/2), win.End))
			}
			for w := MinW; w <= 160; w += 4 {
				m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
				head := firstLines(plain(m), 1)
				name := fmt.Sprintf("w=%d zoomed=%v full=%v", w, zoomed, full)
				if render.Width(head) > w {
					t.Errorf("%s: header wider than the screen:\n%s", name, head)
				}
				rest, ok := strings.CutPrefix(head, "  termetry  ›  ")
				if !ok {
					t.Fatalf("%s: no brand:\n%s", name, head)
				}
				// the name, whole or clipped with …, then a gap
				if !strings.HasPrefix(rest, "payments platform production  ") && !strings.Contains(strings.SplitN(rest, "  ", 2)[0], "…") {
					t.Errorf("%s: name overlapped:\n%s", name, head)
				}
				end := strings.TrimSpace(head)
				if !strings.HasSuffix(end, "30d") && !strings.HasSuffix(end, "▸") {
					t.Errorf("%s: range tabs missing:\n%s", name, head)
				}
				if i := strings.Index(head, "updated "); i >= 0 && !regexp.MustCompile(`updated \d+:\d\d:\d\d [AP]M`).MatchString(head[i:]) {
					t.Errorf("%s: status overlapped:\n%s", name, head)
				}
				if zoomed && strings.HasSuffix(end, "30d") && !strings.Contains(head, "⌕") {
					t.Errorf("%s: zoom dropped while the full tabs show:\n%s", name, head)
				}
			}
		}
	}
	// at the minimum, the tabs are compact
	m := newModel(t, MinW, 30, 5)
	m.dash.Name = "payments platform production"
	if head := strings.TrimSpace(firstLines(plain(m), 1)); !strings.HasSuffix(head, "◂  4h  ▸") {
		t.Errorf("compact tabs at %d: %q", MinW, head)
	}
}
