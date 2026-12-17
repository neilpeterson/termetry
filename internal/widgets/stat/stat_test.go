package stat

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

var now = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

func fptr(v float64) *float64 { return &v }

// series is a metrics answer: a time field and one number field per split
// value ("" = no split), each with vals.
func series(w data.Window, agg string, vals map[string][]float64) []frame.Frame {
	f := frame.Frame{Meta: frame.Meta{Fetched: now, Grain: w.Grain}}
	n := 0
	for _, v := range vals {
		n = len(v)
	}
	var ts []any
	for i := range n {
		ts = append(ts, w.Start.Add(time.Duration(i)*w.Grain))
	}
	f.Fields = append(f.Fields, frame.Field{Name: "time", Type: frame.Time, Values: ts})
	for _, k := range sortedKeys(vals) {
		fl := frame.Field{Name: "Requests", Type: frame.Number, Config: frame.FieldConfig{Unit: "Count", Aggregation: agg}}
		for _, x := range vals[k] {
			fl.Values = append(fl.Values, x)
		}
		if k != "" {
			fl.Labels = map[string]string{"Region": k}
		}
		f.Fields = append(f.Fields, fl)
	}
	return []frame.Frame{f}
}

func sortedKeys(m map[string][]float64) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func oneRow(name string, v float64) []frame.Frame {
	return []frame.Frame{{Fields: []frame.Field{{Name: name, Type: frame.Number, Values: []any{v}}}}}
}

func flat(n int, v float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func draw(t *testing.T, p *Pane, w data.Window, cw, ch int) *render.Canvas {
	t.Helper()
	c := render.NewCanvas(cw, ch, render.DefaultUI)
	p.Draw(c, render.Rect{W: cw, H: ch}, widgets.DrawContext{Window: w, Theme: theme.Default, Hover: -1})
	return c
}

func mustNew(t *testing.T, spec config.Pane) *Pane {
	t.Helper()
	p, err := New(spec)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// colored counts cells (glyph or background) in color col.
func colored(c *render.Canvas, col render.RGB, glyphs string) int {
	n := 0
	for _, cell := range c.Cells {
		if strings.ContainsRune(glyphs, cell.Ch) && (cell.FG == col || cell.BG == col) {
			n++
		}
	}
	return n
}

func TestAccepts(t *testing.T) {
	w := data.PresetWindow("4h", now)
	cases := []struct {
		fs   []frame.Frame
		want string
	}{
		{series(w, "sum", map[string][]float64{"": {1, 2}}), ""},
		{oneRow("n", 3), ""},
		{[]frame.Frame{{Fields: []frame.Field{{Name: "n", Type: frame.Number, Values: []any{1.0, 2.0, 3.0}}}}}, "3 rows; summarize to one row"},
		{[]frame.Frame{{Fields: []frame.Field{{Name: "s", Type: frame.String, Values: []any{"a"}}}}}, "it has no number field"},
		{[]frame.Frame{{Fields: []frame.Field{{Name: "n", Type: frame.Number}}}}, ""}, // no rows: no data
	}
	for i, c := range cases {
		err := Accepts(c.fs)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
}

func TestReduce(t *testing.T) {
	nan := math.NaN()
	vals := []float64{4, nan, 1, 3, nan}
	cases := []struct {
		r    Reduce
		agg  string
		want float64
	}{
		{"auto", "sum", 8}, {"", "count", 8}, {"auto", "avg", 3}, {"auto", "", 3},
		{"last", "sum", 3}, {"total", "avg", 8}, {"avg", "sum", 8.0 / 3}, {"min", "", 1}, {"max", "", 4},
	}
	for _, c := range cases {
		got, ok := Reduced(c.r, c.agg, vals)
		if !ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s/%s: %v %v, want %v", c.r, c.agg, got, ok, c.want)
		}
	}
	if _, ok := Reduced("auto", "sum", []float64{nan, nan}); ok {
		t.Error("all missing has no value")
	}
}

func TestOptions(t *testing.T) {
	if _, err := New(config.Pane{Options: map[string]any{"reduce": "median"}}); err == nil || !strings.Contains(err.Error(), "reduce") {
		t.Errorf("bad reduce: %v", err)
	}
	if _, err := New(config.Pane{Options: map[string]any{"delta": "yesterday"}}); err == nil {
		t.Error("bad delta accepted")
	}
	p := mustNew(t, config.Pane{Options: map[string]any{"reduce": "max", "sparkline": false, "delta": "none", "field": "x"}})
	if p.opt.Reduce != "max" || p.sparkline() || p.opt.Delta != "none" || p.opt.Field != "x" {
		t.Errorf("%+v", p.opt)
	}
}

// TestTiles: a split draws tiles largest first, at least MinTile wide; the
// rest are counted in the caption.
func TestTiles(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{Title: "regions", Type: "stat"})
	p.SetData(w, series(w, "sum", map[string][]float64{
		"a": flat(48, 1), "b": flat(48, 5), "c": flat(48, 3), "d": flat(48, 4), "e": flat(48, 2),
	}), nil)
	vs := p.Values(p.results[w.Key].Frames, time.Time{}, time.Time{})
	var order []string
	for _, v := range vs {
		order = append(order, v.Label)
	}
	if strings.Join(order, " ") != "b d c e a" {
		t.Errorf("order %v", order)
	}
	c := draw(t, p, w, 60, 11) // 58 inside: 3 tiles
	out := c.Plain()
	if !strings.Contains(out, "+2 more") {
		t.Errorf("no +2 more:\n%s", out)
	}
	for _, l := range []string{"b", "d", "c"} {
		if !strings.Contains(out, " "+l+" ") {
			t.Errorf("tile %s missing:\n%s", l, out)
		}
	}
	// field pins one value
	p = mustNew(t, config.Pane{Options: map[string]any{"field": "c"}})
	p.SetData(w, series(w, "sum", map[string][]float64{"a": flat(4, 1), "c": flat(4, 3)}), nil)
	if vs := p.Values(p.results[w.Key].Frames, time.Time{}, time.Time{}); len(vs) != 1 || vs[0].Label != "c" || vs[0].V != 12 {
		t.Errorf("pinned: %+v", vs)
	}
}

func TestChange(t *testing.T) {
	low := config.FieldConfig{Thresholds: &config.Thresholds{Warn: fptr(1)}}
	high := config.FieldConfig{Thresholds: &config.Thresholds{Good: "high", Warn: fptr(1)}}
	cases := []struct {
		cur, prev float64
		ok        bool
		c         config.FieldConfig
		text      string
		bad, good bool
	}{
		{112.4, 100, true, config.FieldConfig{}, "▲ 12.4%", false, false},
		{96.9, 100, true, config.FieldConfig{}, "▼ 3.1%", false, false},
		{110, 100, true, low, "▲ 10.0%", true, false},
		{90, 100, true, low, "▼ 10.0%", false, true},
		{110, 100, true, high, "▲ 10.0%", false, true},
		{90, 100, true, high, "▼ 10.0%", true, false},
		{5, 0, true, low, "new", false, false},
		{5, 0, false, low, "new", false, false},
	}
	for _, c := range cases {
		text, bad, good := Change(c.cur, c.prev, c.ok, c.c)
		if text != c.text || bad != c.bad || good != c.good {
			t.Errorf("%v vs %v: %q %v %v, want %q %v %v", c.cur, c.prev, text, bad, good, c.text, c.bad, c.good)
		}
	}
}

// TestDelta: the delta shows once the previous window is in, in the warn
// color when worse; a failed previous fetch hides only the delta; none
// hides it.
func TestDelta(t *testing.T) {
	w := data.PresetWindow("4h", now)
	spec := config.Pane{Title: "req", Type: "stat", Fields: &config.Fields{Defaults: config.FieldConfig{Thresholds: &config.Thresholds{Warn: fptr(1e9)}}}}
	p := mustNew(t, spec)
	p.SetData(w, series(w, "sum", map[string][]float64{"": flat(48, 10)}), nil)
	if out := draw(t, p, w, 40, 11).Plain(); strings.Contains(out, "vs prev") || strings.Contains(out, "total") {
		t.Errorf("delta before the previous window:\n%s", out)
	}
	p.SetPrevious(w.Key, series(data.Previous(w), "sum", map[string][]float64{"": flat(48, 8)}), nil)
	c := draw(t, p, w, 40, 11)
	if out := c.Plain(); !strings.Contains(out, "▲ 25.0%") || !strings.Contains(out, "vs prev 4h") {
		t.Errorf("no delta:\n%s", out)
	}
	if colored(c, render.StatusWarn, "▲") == 0 {
		t.Error("a worse change is in the warn color")
	}
	p.SetPrevious(w.Key, series(data.Previous(w), "sum", map[string][]float64{"": flat(48, 0)}), nil)
	if out := draw(t, p, w, 40, 11).Plain(); !strings.Contains(out, "new") {
		t.Errorf("a previous 0 is new:\n%s", out)
	}
	p.SetPrevious(w.Key, nil, errors.New("boom"))
	if out := draw(t, p, w, 40, 11).Plain(); strings.Contains(out, "vs prev") || strings.Contains(out, "boom") || strings.Contains(out, "total") {
		t.Errorf("a failed previous fetch hides only the delta:\n%s", out)
	}
	p = mustNew(t, config.Pane{Options: map[string]any{"delta": "none"}})
	p.SetData(w, series(w, "sum", map[string][]float64{"": flat(48, 10)}), nil)
	p.SetPrevious(w.Key, series(data.Previous(w), "sum", map[string][]float64{"": flat(48, 8)}), nil)
	if out := draw(t, p, w, 40, 11).Plain(); strings.Contains(out, "vs prev") {
		t.Errorf("delta: none:\n%s", out)
	}
	z := data.ZoomWindow(w.Start, w.Start.Add(150*time.Minute))
	if got := spanLabel(z); got != "2h30m" {
		t.Errorf("zoom span %q", got)
	}
}

// TestThresholdColors: a value at warn or critical draws its digits flat in
// that color; ok keeps the gradient.
func TestThresholdColors(t *testing.T) {
	w := data.PresetWindow("4h", now)
	th := &config.Thresholds{Warn: fptr(50), Critical: fptr(90)}
	for _, c := range []struct {
		v   float64
		col render.RGB
	}{{60, render.StatusWarn}, {95, render.StatusError}} {
		p := mustNew(t, config.Pane{Fields: &config.Fields{Defaults: config.FieldConfig{Thresholds: th}}})
		p.SetData(w, oneRow("pct", c.v), nil)
		cv := draw(t, p, w, 40, 11)
		if colored(cv, c.col, "▀▄") == 0 {
			t.Errorf("%v: digits not in the level color", c.v)
		}
	}
	p := mustNew(t, config.Pane{Fields: &config.Fields{Defaults: config.FieldConfig{Thresholds: th}}})
	p.SetData(w, oneRow("pct", 10), nil)
	cv := draw(t, p, w, 40, 11)
	if colored(cv, render.StatusWarn, "▀▄") != 0 || colored(cv, render.StatusError, "▀▄") != 0 {
		t.Error("an ok value keeps the gradient")
	}
}

// TestCompact: under 7 rows of content (inside the box's padding), the
// value is one bold line.
func TestCompact(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{Title: "n", Type: "stat"})
	p.SetData(w, oneRow("errors", 1234), nil)
	c := draw(t, p, w, 40, 7)
	out := c.Plain()
	if !strings.Contains(out, "1.2k") || strings.Contains(out, "errors") || strings.ContainsAny(out, "▀▄") {
		t.Fatalf("compact:\n%s", out)
	}
	bold := false
	for _, cell := range c.Cells {
		bold = bold || cell.Bold && cell.Ch == 'k'
	}
	if !bold {
		t.Error("the value is bold")
	}
	if out := draw(t, p, w, 40, 11).Plain(); !strings.ContainsAny(out, "▀▄") {
		t.Errorf("7 rows of content draws big digits:\n%s", out)
	}
}

// TestSparkline: one row under the value; cells at warn take its color;
// none for a one-row frame or sparkline: false.
func TestSparkline(t *testing.T) {
	w := data.PresetWindow("4h", now)
	vals := flat(48, 1)
	for i := 40; i < 48; i++ {
		vals[i] = 10
	}
	spec := config.Pane{Fields: &config.Fields{Defaults: config.FieldConfig{Thresholds: &config.Thresholds{Warn: fptr(5)}}}, Options: map[string]any{"reduce": "min"}}
	p := mustNew(t, spec)
	p.SetData(w, series(w, "avg", map[string][]float64{"": vals}), nil)
	c := draw(t, p, w, 40, 11)
	if n := colored(c, render.StatusWarn, string(bars)); n == 0 {
		t.Errorf("no warn cells:\n%s", c.Plain())
	}
	if n := colored(c, render.StatusWarn, "▀▄"); n != 0 {
		t.Error("the value (min 1) is ok")
	}
	if !strings.ContainsAny(c.Plain(), "▁█") {
		t.Errorf("no sparkline:\n%s", c.Plain())
	}
	spec.Options = map[string]any{"sparkline": false}
	p = mustNew(t, spec)
	p.SetData(w, series(w, "avg", map[string][]float64{"": vals}), nil)
	if strings.ContainsAny(draw(t, p, w, 40, 11).Plain(), "▁█") {
		t.Error("sparkline: false")
	}
}

// TestStates: loading, no data and a stale refresh look like other panes.
func TestStates(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{Title: "n", Type: "stat"})
	if out := draw(t, p, w, 40, 9).Plain(); !strings.Contains(out, "loading 4h") {
		t.Errorf("loading:\n%s", out)
	}
	p.SetData(w, []frame.Frame{{Fields: []frame.Field{{Name: "n", Type: frame.Number}}}}, nil)
	if out := draw(t, p, w, 40, 9).Plain(); !strings.Contains(out, "no data for this range") {
		t.Errorf("no data:\n%s", out)
	}
	p.SetData(w, oneRow("n", 5), nil)
	p.SetData(w, nil, errors.New("timeout"))
	if out := draw(t, p, w, 40, 11).Plain(); !strings.Contains(out, "refresh failed") || !strings.ContainsAny(out, "▀▄") {
		t.Errorf("stale:\n%s", out)
	}
}

// TestRecolor: the digits and sparkline follow the theme they're drawn
// with, so C and disco recolor them.
func TestRecolor(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{})
	p.SetData(w, series(w, "sum", map[string][]float64{"": {1, 5, 3, 8}}), nil)
	for _, th := range theme.Named[:3] {
		c := render.NewCanvas(40, 11, render.DefaultUI)
		p.Draw(c, render.Rect{W: 40, H: 11}, widgets.DrawContext{Window: w, Theme: th, Hover: -1})
		if colored(c, th.G.At(1-0.8/5), "▀▄") == 0 || colored(c, th.G.At(0), string(bars)) == 0 {
			t.Errorf("%s: not drawn in the theme's colors", th.Name)
		}
	}
}

// threeRow is one row with three number fields, as a SQL scorecard returns.
func threeRow(a, b, c float64) []frame.Frame {
	return []frame.Frame{{Fields: []frame.Field{
		{Name: "Non Compliant", Type: frame.Number, Values: []any{a}},
		{Name: "Missed SLA", Type: frame.Number, Values: []any{b}},
		{Name: "Approaching SLA", Type: frame.Number, Values: []any{c}},
	}}}
}

// fillAt is the background of the first cell of the tile whose label is
// label (a filled tile's color, shaded at its left edge).
func fillAt(c *render.Canvas, x, y int) render.RGB { return c.At(x, y).BG }

// TestFill (#205): color: background fills each tile; thresholds win, then
// a named color, then the theme spread; the digits take the fill's ink.
func TestFill(t *testing.T) {
	if _, err := New(config.Pane{Options: map[string]any{"color": "rainbow"}}); err == nil || !strings.Contains(err.Error(), "color") {
		t.Errorf("bad color accepted: %v", err)
	}
	w := data.PresetWindow("4h", now)
	spec := config.Pane{Title: "scorecard", Type: "stat", Options: map[string]any{"color": "background", "sparkline": false, "delta": "none"},
		Fields: &config.Fields{Overrides: []config.FieldOverride{
			{Match: "Missed SLA", FieldConfig: config.FieldConfig{Thresholds: &config.Thresholds{Critical: fptr(1)}}},
			{Match: "Approaching SLA", FieldConfig: config.FieldConfig{Color: "teal"}},
		}}}
	p := mustNew(t, spec)
	p.SetData(w, threeRow(6459, 264, 434), nil)
	vals := p.Values(threeRow(6459, 264, 434), time.Time{}, time.Time{})
	ctx := widgets.DrawContext{Window: w, Theme: theme.Default, Hover: -1}
	// teal is named: it takes no slot
	if n := p.SpreadTiles(ctx, 90); n != 2 {
		t.Errorf("SpreadTiles = %d, want 2", n)
	}
	// at 40 columns two tiles fit, largest first: Non Compliant and the
	// teal one
	if n := p.SpreadTiles(ctx, 40); n != 1 {
		t.Errorf("SpreadTiles at 40 = %d, want 1 (what fits)", n)
	}
	want := map[string]render.RGB{
		"Non Compliant":   theme.Default.G.At(0), // slot 0 of 2
		"Missed SLA":      render.StatusError,    // past critical
		"Approaching SLA": widgets.Palette[1],    // teal
	}
	for i, v := range vals {
		if got := p.fillColor(v, ctx.Spread.Slot(i, 2), ctx); got != want[v.Label] {
			t.Errorf("%s: fill %v, want %v", v.Label, got, want[v.Label])
		}
	}
	cv := render.NewCanvas(90, 11, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 90, H: 11}, ctx)
	// the tiles are filled: the middle of each third has a non-background fill
	for i := range 3 {
		if bg := fillAt(cv, 1+88*i/3+15, 3); bg == render.DefaultUI.Bg {
			t.Errorf("tile %d not filled", i)
		}
	}
	// the red tile's digits are drawn in its ink
	if colored(cv, render.Ink(render.StatusError), "▀▄") == 0 {
		t.Error("no digits in the fill's ink")
	}
	// the labels take the full ink too (#387): the red tile's "Missed SLA"
	if n := labelIn(cv, "Missed SLA"); n == nil || n.FG != render.Ink(render.StatusError) {
		t.Errorf("label not in the fill's ink: %+v", n)
	}
	// color: value (the default) fills nothing
	spec.Options = nil
	q := mustNew(t, spec)
	q.SetData(w, threeRow(6459, 264, 434), nil)
	if q.SpreadTiles(ctx, 90) != 0 {
		t.Error("an unfilled pane takes spread slots")
	}
}

// labelIn is the first cell of the first place s is written on c, or nil.
func labelIn(c *render.Canvas, s string) *render.Cell {
	rs := []rune(s)
	for y := range c.H {
		for x := 0; x+len(rs) <= c.W; x++ {
			ok := true
			for i, r := range rs {
				if c.At(x+i, y).Ch != r {
					ok = false
					break
				}
			}
			if ok {
				return c.At(x, y)
			}
		}
	}
	return nil
}

// TestInks (#387): on a filled tile the label and digits take the ink, and
// the softened ink (unit, sparkline, delta) still reads at 3:1 on every
// fill a tile can take (palette, status colors, every theme's gradient),
// across the tile's shading.
func TestInks(t *testing.T) {
	type fill struct {
		name    string
		col, bg render.RGB
	}
	var fills []fill
	for i, col := range widgets.Palette {
		fills = append(fills, fill{config.Colors[i], col, theme.Default.Bg})
	}
	for _, n := range []string{"ok", "info", "warn", "error"} {
		col, _ := widgets.NamedColor(n)
		fills = append(fills, fill{n, col, theme.Default.Bg})
	}
	for _, th := range theme.Named {
		for i := 0; i <= 20; i++ {
			fills = append(fills, fill{th.Name, th.G.At(float64(i) / 20), th.Bg})
		}
	}
	white := render.Hex("#ffffff")
	for _, f := range fills {
		ink, soft := inks(f.col)
		if ink != render.Ink(f.col) {
			t.Errorf("%s: ink %v, want %v", f.name, ink, render.Ink(f.col))
		}
		for _, sh := range []render.RGB{render.Lerp(f.col, f.bg, 0.12), f.col, render.Lerp(f.col, white, 0.12)} {
			if c := render.Contrast(soft, sh); c < 3 {
				t.Errorf("%s %v: softened ink %v on %v is %.2f, want 3", f.name, f.col, soft, sh, c)
			}
		}
	}
}

// TestSpreadSlot: the dashboard's filled tiles are evenly spaced from the
// first stop to the last; one alone takes the middle; a pane on its own
// spreads over its own tiles.
func TestSpreadSlot(t *testing.T) {
	cases := []struct {
		s    widgets.Spread
		i, n int
		want float64
	}{
		{widgets.Spread{At: 0, Of: 4}, 0, 3, 0},
		{widgets.Spread{At: 0, Of: 4}, 2, 3, 2.0 / 3},
		{widgets.Spread{At: 3, Of: 4}, 0, 1, 1},
		{widgets.Spread{At: 0, Of: 1}, 0, 1, 0.5},
		{widgets.Spread{}, 1, 3, 0.5},
		{widgets.Spread{}, 0, 1, 0.5},
	}
	for _, c := range cases {
		if got := c.s.Slot(c.i, c.n); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%+v.Slot(%d, %d) = %v, want %v", c.s, c.i, c.n, got, c.want)
		}
	}
}

func sptr(s string) *string { return &s }

// TestDisplayName (#209): displayName replaces a tile's label, "" hides it
// (the digits move up), and ${value} is the split value.
func TestDisplayName(t *testing.T) {
	w := data.PresetWindow("4h", now)
	// a lone series: "total" becomes the display name
	p := mustNew(t, config.Pane{Title: "n", Type: "stat", Fields: &config.Fields{Defaults: config.FieldConfig{DisplayName: sptr("requests (4h)")}}})
	p.SetData(w, series(w, "sum", map[string][]float64{"": flat(10, 5)}), nil)
	if out := draw(t, p, w, 40, 11).Plain(); !strings.Contains(out, "requests (4h)") || strings.Contains(out, "total") {
		t.Errorf("lone series:\n%s", out)
	}
	// a split: ${value} per tile
	p = mustNew(t, config.Pane{Title: "n", Type: "stat", Fields: &config.Fields{Defaults: config.FieldConfig{DisplayName: sptr("${value} calls")}}})
	p.SetData(w, series(w, "sum", map[string][]float64{"east": flat(10, 5), "west": flat(10, 3)}), nil)
	if out := draw(t, p, w, 60, 11).Plain(); !strings.Contains(out, "east calls") || !strings.Contains(out, "west calls") {
		t.Errorf("split:\n%s", out)
	}
	// one row, one field renamed by an override, one hidden
	p = mustNew(t, config.Pane{Title: "n", Type: "stat", Fields: &config.Fields{Overrides: []config.FieldOverride{
		{Match: "Non Compliant", FieldConfig: config.FieldConfig{DisplayName: sptr("open")}},
		{Match: "Missed SLA", FieldConfig: config.FieldConfig{DisplayName: sptr("")}},
	}}, Options: map[string]any{"sparkline": false, "delta": "none"}})
	p.SetData(w, threeRow(6459, 264, 434), nil)
	out := draw(t, p, w, 90, 11).Plain()
	if !strings.Contains(out, "open") || strings.Contains(out, "Non Compliant") || strings.Contains(out, "Missed SLA") || !strings.Contains(out, "Approaching SLA") {
		t.Errorf("one row:\n%s", out)
	}
	// a hidden label frees its row: the digits start one row higher
	top := func(c *render.Canvas, x0, x1 int) int {
		for y := 0; y < c.H; y++ {
			for x := x0; x < x1; x++ {
				if strings.ContainsRune("▀▄", c.At(x, y).Ch) {
					return y
				}
			}
		}
		return -1
	}
	one := func(name *string) int {
		q := mustNew(t, config.Pane{Title: "n", Type: "stat", Fields: &config.Fields{Defaults: config.FieldConfig{DisplayName: name}}, Options: map[string]any{"sparkline": false, "delta": "none"}})
		q.SetData(w, oneRow("n", 42), nil)
		return top(draw(t, q, w, 40, 11), 0, 40)
	}
	if shown, hidden := one(sptr("answers")), one(sptr("")); hidden != shown-1 || hidden < 0 {
		t.Errorf("digits at row %d with a label, %d without", shown, hidden)
	}
	// a lone tile has no label: the value takes its row
	if lone := one(nil); lone != one(sptr("")) {
		t.Errorf("a lone tile's digits at row %d, want %d", lone, one(sptr("")))
	}
}

// TestGap: a blank row separates the big digits from the sparkline and
// delta under them, when the tile has a row to spare.
func TestGap(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{Title: "n", Type: "stat"})
	p.SetData(w, series(w, "sum", map[string][]float64{"": flat(48, 10)}), nil)
	p.SetPrevious(w.Key, series(data.Previous(w), "sum", map[string][]float64{"": flat(48, 8)}), nil)
	lines := strings.Split(draw(t, p, w, 40, 11).Plain(), "\n")
	last, spark := -1, -1
	for i, l := range lines {
		if strings.ContainsAny(l, "▀▄") {
			last = i
		}
		if spark < 0 && strings.ContainsAny(l, "▁▂▃▅▆▇█") && !strings.ContainsAny(l, "▀▄") {
			spark = i
		}
	}
	if last < 0 || spark != last+2 || strings.TrimSpace(strings.Trim(lines[last+1], "│ ")) != "" {
		t.Errorf("digits end at row %d, sparkline at %d; want a blank row between:\n%s", last, spark, strings.Join(lines, "\n"))
	}
}
