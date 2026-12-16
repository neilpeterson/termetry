package pie

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

var now = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

// table is a summarize-by frame: one label and one value per row.
func table(labels []string, vals []float64) []frame.Frame {
	l := frame.Field{Name: "StatusCodeCategory", Type: frame.String}
	v := frame.Field{Name: "requests", Type: frame.Number}
	for i := range labels {
		l.Values = append(l.Values, labels[i])
		v.Values = append(v.Values, vals[i])
	}
	return []frame.Frame{{Fields: []frame.Field{l, v}, Meta: frame.Meta{Fetched: now}}}
}

func newPane(t *testing.T, spec config.Pane) *Pane {
	t.Helper()
	spec.Type = "pie"
	w, err := New(spec)
	if err != nil {
		t.Fatal(err)
	}
	return w.(*Pane)
}

func ctx(th theme.Theme) widgets.DrawContext {
	return widgets.DrawContext{Window: data.PresetWindow("4h", now), Theme: th, Hover: -1, Inspect: true, Now: now, Desc: []connect.Description{{Name: "apim", Caption: "logs · ApiManagementGatewayLogs"}}}
}

func draw(p *Pane, fs []frame.Frame, w, h int, c widgets.DrawContext) *render.Canvas {
	p.SetData(c.Window, fs, nil)
	return redraw(p, w, h, c)
}

func redraw(p *Pane, w, h int, c widgets.DrawContext) *render.Canvas {
	cv := render.NewCanvas(w, h, render.DefaultUI)
	p.Draw(cv, render.Rect{W: w, H: h}, c)
	return cv
}

func lines(cv *render.Canvas) []string { return strings.Split(cv.Plain(), "\n") }

// halfBlocks counts the circle's cells.
func halfBlocks(cv *render.Canvas) int { return strings.Count(cv.Plain(), "▀") }

var status = table([]string{"2xx", "3xx", "4xx", "5xx"}, []float64{8000, 900, 600, 120})

func TestAccepts(t *testing.T) {
	if err := Accepts(status); err != nil {
		t.Errorf("a table: %v", err)
	}
	noNum := []frame.Frame{{Fields: []frame.Field{{Name: "a", Type: frame.String, Values: []any{"x"}}}}}
	if err := Accepts(noNum); err == nil || err.Error() != "it has no number field" {
		t.Errorf("no number: %v", err)
	}
	noText := []frame.Frame{{Fields: []frame.Field{{Name: "n", Type: frame.Number, Values: []any{1.0}}}}}
	if err := Accepts(noText); err == nil || err.Error() != "it needs a text column and a number column" {
		t.Errorf("no text: %v", err)
	}
	if err := Accepts(table([]string{"a", "b"}, []float64{5, -1})); err == nil || err.Error() != "a pie can't show negative values" {
		t.Errorf("negative: %v", err)
	}
	// a time series: one slice per split value
	ts := []frame.Frame{{Fields: []frame.Field{
		{Name: "time", Type: frame.Time, Values: []any{now}},
		{Name: "n", Type: frame.Number, Values: []any{3.0}, Labels: map[string]string{"Region": "East US"}},
	}}}
	if err := Accepts(ts); err != nil {
		t.Errorf("time series: %v", err)
	}
}

func TestOptionsCheck(t *testing.T) {
	for _, o := range []Options{{Shape: "ring"}, {Limit: 1}, {Limit: 9}, {Limit: -1}} {
		if o.Check() == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	for _, o := range []Options{{}, {Shape: "pie", Limit: 2}, {Shape: "donut", Limit: 8}} {
		if err := o.Check(); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// TestDonutTotal: the default donut has the total in its hole and a
// legend to the right, largest first, with values and percents.
func TestDonutTotal(t *testing.T) {
	p := newPane(t, config.Pane{Title: "status mix"})
	cv := draw(p, status, 60, 16, ctx(theme.Default))
	ls := lines(cv)
	if !strings.Contains(ls[0], "status mix · apim") || !strings.Contains(ls[15], "logs · ApiManagementGatewayLogs") {
		t.Errorf("title and caption:\n%s", cv.Plain())
	}
	if p.circle.Empty() || p.circle.W != 2*p.circle.H {
		t.Fatalf("circle %+v: twice as wide as tall (square pixels)", p.circle)
	}
	// the total in the middle row of the circle, bright and bold
	mid := ls[p.circle.Y+p.circle.H/2]
	x := strings.Index(mid, "9.6k")
	if x < 0 {
		t.Fatalf("no total in the hole: %q\n%s", mid, cv.Plain())
	}
	if c := cv.At(len([]rune(mid[:x])), p.circle.Y+p.circle.H/2); c.FG != render.Title || !c.Bold {
		t.Errorf("total style %+v", c)
	}
	// legend right of the circle, largest first
	order := []string{"2xx", "3xx", "4xx", "5xx"}
	last := -1
	for _, lab := range order {
		y := rowOf(t, cv, lab)
		if y <= last {
			t.Errorf("%s out of order", lab)
		}
		last = y
		if col := strings.Index(ls[y], lab); len([]rune(ls[y][:col])) < p.circle.X+p.circle.W {
			t.Errorf("legend should be right of the circle: %q", ls[y])
		}
	}
	y := rowOf(t, cv, "2xx")
	if !strings.Contains(ls[y], "8.0k") || !strings.Contains(ls[y], "83%") {
		t.Errorf("value and percent: %q", ls[y])
	}
	if y5 := rowOf(t, cv, "5xx"); !strings.Contains(ls[y5], "1.2%") {
		t.Errorf("5xx percent: %q", ls[y5])
	}
}

// TestShapePie: shape pie fills the center and shows no total.
func TestShapePie(t *testing.T) {
	d := newPane(t, config.Pane{})
	dc := draw(d, status, 60, 16, ctx(theme.Default))
	p := newPane(t, config.Pane{Options: map[string]any{"shape": "pie"}})
	pc := draw(p, status, 60, 16, ctx(theme.Default))
	if strings.Contains(pc.Plain(), "9.6k") {
		t.Error("a pie has no total")
	}
	if halfBlocks(pc) <= halfBlocks(dc) {
		t.Errorf("a pie fills more cells than a donut: %d vs %d", halfBlocks(pc), halfBlocks(dc))
	}
	// the circle's center cell is filled in a pie, empty in a donut
	cx, cy := p.circle.X+p.circle.W/2, p.circle.Y+p.circle.H/2
	if c := pc.At(cx, cy); c.Ch != '▀' {
		t.Errorf("pie center %q", c.Ch)
	}
	if c := dc.At(d.circle.X+d.circle.W/2, d.circle.Y+d.circle.H/2-2); c.Ch == '▀' {
		t.Errorf("donut hole is filled")
	}
}

// TestLimitOther: past the limit, the rest is summed into a muted other
// slice, last.
func TestLimitOther(t *testing.T) {
	p := newPane(t, config.Pane{Options: map[string]any{"limit": 2}})
	cv := draw(p, table([]string{"a", "b", "c", "d"}, []float64{50, 30, 15, 5}), 60, 16, ctx(theme.Default))
	text := cv.Plain()
	if strings.Contains(text, " c ") || strings.Contains(text, " d ") {
		t.Errorf("c and d go into other:\n%s", text)
	}
	y := rowOf(t, cv, "other")
	if y <= rowOf(t, cv, "b") || !strings.Contains(lines(cv)[y], "20") || !strings.Contains(lines(cv)[y], "20%") {
		t.Errorf("other = 20, last: %q", lines(cv)[y])
	}
	if len(p.slices) != 3 || !p.slices[2].Other {
		t.Errorf("slices %+v", p.slices)
	}
	looks := Colors(p.slices, theme.Default, nil)
	if looks[2] != render.Flat(widgets.Other(theme.Default)) {
		t.Errorf("other is muted: %v", looks[2])
	}
	// default limit 5
	q := newPane(t, config.Pane{})
	draw(q, table([]string{"a", "b", "c", "d", "e", "f", "g"}, []float64{7, 6, 5, 4, 3, 2, 1}), 60, 20, ctx(theme.Default))
	if len(q.slices) != 6 || q.slices[5].Label != "other" || q.slices[5].Value != 3 {
		t.Errorf("default limit: %+v", q.slices)
	}
}

// TestSmallFallback: under 6 rows for the circle, a one-row stacked bar
// with the legend below.
func TestSmallFallback(t *testing.T) {
	p := newPane(t, config.Pane{})
	cv := draw(p, status, 50, 7, ctx(theme.Default))
	if !p.circle.Empty() || p.strip.Empty() {
		t.Fatalf("circle %+v strip %+v", p.circle, p.strip)
	}
	ls := lines(cv)
	bar := ls[p.strip.Y]
	if n := strings.Count(bar, "▀"); n != p.strip.W {
		t.Errorf("the bar spans the row: %d of %d\n%s", n, p.strip.W, cv.Plain())
	}
	// the bar's share: 2xx takes 83% of it, from the left
	if c := cv.At(p.strip.X+2, p.strip.Y); !near(c.FG, render.StatusOK) {
		t.Errorf("2xx starts the bar: %v", c.FG)
	}
	if c := cv.At(p.strip.X+p.strip.W-1, p.strip.Y); near(c.FG, render.StatusOK) {
		t.Errorf("the bar ends in another slice")
	}
	if rowOf(t, cv, "2xx") <= p.strip.Y {
		t.Error("the legend is below the bar")
	}
	if strings.Contains(cv.Plain(), "9.6k ") && strings.Index(cv.Plain(), "9.6k") < strings.Index(cv.Plain(), "2xx") {
		t.Error("no donut total in the fallback")
	}
}

// TestNegative: a negative value shows the rejection message.
func TestNegative(t *testing.T) {
	p := newPane(t, config.Pane{})
	fs := table([]string{"up", "down"}, []float64{40, -10})
	c := ctx(theme.Default)
	c.Rejected = Accepts(fs)
	cv := draw(p, fs, 60, 14, c)
	if !strings.Contains(cv.Plain(), "a pie can't show negative values") {
		t.Errorf("rejected:\n%s", cv.Plain())
	}
	// drawn even without the app's check
	cv = draw(newPane(t, config.Pane{}), fs, 60, 14, ctx(theme.Default))
	if !strings.Contains(cv.Plain(), "a pie can't show negative values") || halfBlocks(cv) > 0 {
		t.Errorf("negative draws no circle:\n%s", cv.Plain())
	}
}

// TestMinWedge: a slice under 1% still gets 2°.
func TestMinWedge(t *testing.T) {
	cs := []widgets.Category{{Label: "a", Value: 9999}, {Label: "b", Value: 1}, {Label: "c", Value: 0}}
	ts := Turns(cs)
	if w := ts[2] - ts[1]; math.Abs(w-2.0/360) > 1e-9 {
		t.Errorf("sliver %.5f turns, want 2°", w)
	}
	if ts[3] != 1 || ts[3]-ts[2] != 0 {
		t.Errorf("0 has no width, ends at 1: %v", ts)
	}
	if got := Percent(1, 10000); got != "0.01%" {
		t.Errorf("sliver percent %q", got)
	}
	for v, want := range map[float64]string{0: "0%", 940: "9.4%", 8320: "83%", 6: "0.06%", 999: "10%"} {
		if got := Percent(v, 10000); got != want {
			t.Errorf("Percent(%v) = %q, want %q", v, got, want)
		}
	}
	// the sliver is on the circle: the middle of its wedge, near the rim,
	// is its slice
	p := newPane(t, config.Pane{Options: map[string]any{"shape": "pie"}})
	draw(p, table([]string{"a", "b"}, []float64{9999, 1}), 80, 24, ctx(theme.Default))
	g := p.geo
	a := (g.turns[1] + g.turns[2]) / 2 * 2 * math.Pi
	r := 0.9 * g.r
	if i, _, ok := g.at(g.cx+r*math.Sin(a), g.cy-r*math.Cos(a)/g.aspect, 0.3); !ok || i != 1 {
		t.Errorf("sliver at the rim: slice %d, %v", i, ok)
	}
}

func near(a, b render.RGB) bool {
	d := func(x, y uint8) int { v := int(x) - int(y); return v * v }
	return d(a.R, b.R)+d(a.G, b.G)+d(a.B, b.B) < 40*40
}

// TestOneCategory: one category is a full ring, 100%.
func TestOneCategory(t *testing.T) {
	p := newPane(t, config.Pane{})
	cv := draw(p, table([]string{"2xx"}, []float64{42}), 60, 16, ctx(theme.Default))
	if !p.geo.single {
		t.Error("one slice is single")
	}
	if !strings.Contains(cv.Plain(), "100%") {
		t.Errorf("100%%:\n%s", cv.Plain())
	}
	// no gap at the top: the cell above the center at the ring is solid
	x := p.circle.X + p.circle.W/2
	if c := cv.At(x, p.circle.Y); c.Ch != '▀' || c.BG == render.DefaultUI.Bg {
		t.Errorf("the ring is closed at the top: %+v", c)
	}
	// total 0 is no data
	cv = draw(newPane(t, config.Pane{}), table([]string{"a"}, []float64{0}), 60, 16, ctx(theme.Default))
	if !strings.Contains(cv.Plain(), "no data for this range") {
		t.Errorf("zero total:\n%s", cv.Plain())
	}
}

// TestLegendPlacement: right of the circle when wide; below in a tall
// narrow pane; under 40 columns the labels go.
func TestLegendPlacement(t *testing.T) {
	p := newPane(t, config.Pane{})
	cv := draw(p, status, 34, 26, ctx(theme.Default))
	y := -1
	for i, l := range lines(cv) {
		if strings.Contains(l, "83%") {
			y = i
		}
	}
	if y <= p.circle.Y+p.circle.H-1 {
		t.Errorf("legend below the circle (circle %+v, legend row %d):\n%s", p.circle, y, cv.Plain())
	}
	if strings.Contains(cv.Plain(), "2xx") {
		t.Errorf("narrow: no labels:\n%s", cv.Plain())
	}
	// wide: right, with labels
	cv = draw(p, status, 60, 16, ctx(theme.Default))
	if y := rowOf(t, cv, "2xx"); y > p.circle.Y+p.circle.H {
		t.Errorf("legend right: %d", y)
	}
	// narrow and short: right, no labels
	cv = draw(p, status, 34, 12, ctx(theme.Default))
	if strings.Contains(cv.Plain(), "2xx") || !strings.Contains(cv.Plain(), "83%") || p.circle.Empty() {
		t.Errorf("narrow legend:\n%s", cv.Plain())
	}
}

// TestHover: hovering a slice lights it and its legend row and shows its
// value and percent.
func TestHover(t *testing.T) {
	p := newPane(t, config.Pane{Options: map[string]any{"shape": "pie"}})
	c := ctx(theme.Default)
	before := draw(p, status, 60, 16, c)
	// the right half of the circle is 2xx (it starts at the top, 83%)
	mx, my := p.circle.X+p.circle.W*3/4, p.circle.Y+p.circle.H/2
	p.Mouse(tea.MouseMsg{X: mx, Y: my, Action: tea.MouseActionMotion})
	cv := redraw(p, 60, 16, c)
	text := cv.Plain()
	if !strings.Contains(text, "8,000") || !strings.Contains(text, "83.2% of total") {
		t.Errorf("tooltip:\n%s", text)
	}
	cx := p.circle.X + p.circle.W - 3
	if a, b := before.At(cx, my), cv.At(cx, my); a.FG == b.FG {
		t.Errorf("the hovered slice lights: %v", b.FG)
	}
	y := rowOf(t, cv, "2xx")
	x := len([]rune(lines(cv)[y][:strings.Index(lines(cv)[y], "2xx")]))
	if cl := cv.At(x, y); cl.FG != render.Title || !cl.Bold {
		t.Errorf("legend row lit: %+v", cl)
	}
	// hovering a legend row lights its slice
	p.Mouse(tea.MouseMsg{X: x, Y: rowOf(t, cv, "3xx"), Action: tea.MouseActionMotion})
	if cv = redraw(p, 60, 16, c); !strings.Contains(cv.Plain(), "9.4% of total") {
		t.Errorf("legend hover:\n%s", cv.Plain())
	}
	// i turns it off; no keys
	c.Inspect = false
	if strings.Contains(redraw(p, 60, 16, c).Plain(), "% of total") {
		t.Error("i turns the tooltip off")
	}
	if p.Key("j") || len(p.Hints()) != 0 {
		t.Error("a pie has no keys")
	}
}

// TestColors: status classes take their fixed status colors in every theme;
// other categories take the shared palette, each keeping its color (#111).
func TestColors(t *testing.T) {
	th := theme.Default
	looks := Colors([]widgets.Category{{Label: "2xx"}, {Label: "4xx"}, {Label: "5xx"}}, th, nil)
	if looks[0] != render.Flat(render.StatusOK) || looks[1] != render.Flat(render.StatusWarn) || looks[2] != render.Flat(render.StatusError) {
		t.Errorf("status looks %v", looks)
	}
	cs := []widgets.Category{{Label: "a"}, {Label: "b"}, {Label: "c"}}
	var keep widgets.Colors
	for i, g := range Colors(cs, th, &keep) {
		if g != render.Flat(widgets.Palette[i]) {
			t.Errorf("palette %d: %v", i, g)
		}
	}
	// re-ranked on a refresh: each slice keeps its color
	again := Colors([]widgets.Category{{Label: "c"}, {Label: "a"}, {Label: "b"}}, th, &keep)
	if again[0] != render.Flat(widgets.Palette[2]) || again[1] != render.Flat(widgets.Palette[0]) {
		t.Errorf("colors follow the slice, not its rank: %v", again)
	}
	p := newPane(t, config.Pane{})
	other := theme.ByName("lagoon")
	cv := draw(p, status, 60, 16, ctx(other))
	y := rowOf(t, cv, "4xx")
	x := strings.Index(lines(cv)[y], "■")
	if c := cv.At(len([]rune(lines(cv)[y][:x])), y); c.FG != render.StatusWarn {
		t.Errorf("recolor: %v, want %v", c.FG, render.StatusWarn)
	}
}

// TestStates: loading, error and stale look like the other panes.
func TestStates(t *testing.T) {
	p := newPane(t, config.Pane{})
	c := ctx(theme.Default)
	if !strings.Contains(redraw(p, 60, 16, c).Plain(), "loading") {
		t.Error("loading")
	}
	p.SetData(c.Window, nil, fmt.Errorf("boom"))
	if !strings.Contains(redraw(p, 60, 16, c).Plain(), "error: boom") {
		t.Error("error")
	}
	draw(p, status, 60, 16, c)
	p.SetData(c.Window, nil, fmt.Errorf("timeout"))
	if cv := redraw(p, 60, 16, c); !strings.Contains(cv.Plain(), "refresh failed: timeout") || halfBlocks(cv) == 0 {
		t.Errorf("stale keeps the pie:\n%s", cv.Plain())
	}
	if cv := draw(newPane(t, config.Pane{}), table(nil, nil), 60, 16, c); !strings.Contains(cv.Plain(), "no data for this range") {
		t.Error("empty")
	}
}

// TestPixels: in pixels the circle is an image; the legend and the total
// stay text.
func TestPixels(t *testing.T) {
	p := newPane(t, config.Pane{})
	c := ctx(theme.Default)
	c.OnScreen = true
	c.Pixels = pixels.New(true, 8, 16)
	cv := draw(p, status, 60, 16, c)
	if halfBlocks(cv) > 0 || !strings.Contains(cv.Plain(), "9.6k") || !strings.Contains(cv.Plain(), "2xx") {
		t.Errorf("pixels:\n%s", cv.Plain())
	}
}

// TestRasterize: the image is the circle's pixel size: a slice's color on
// the ring, the background in the hole and the corners, a gap between
// slices.
func TestRasterize(t *testing.T) {
	th := theme.Default
	cs := []widgets.Category{{Label: "a", Value: 3}, {Label: "b", Value: 1}}
	looks := Colors(cs, th, nil)
	img := Raster(render.DefaultUI, true, Turns(cs), looks, -1)(160, 160, 1)
	if b := img.Bounds(); b.Dx() != 160 || b.Dy() != 160 {
		t.Fatalf("size %v", img.Bounds())
	}
	at := func(x, y int) render.RGB {
		r, g, b, _ := img.At(x, y).RGBA()
		return render.RGB{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8)}
	}
	// ring: R = 80-6 = 74, hole 0.58R ≈ 43; at radius 60 on the right (a)
	// and on the left (b, the last quarter)
	if c := at(140, 80); !near(c, shade(looks[0], 0.33)) {
		t.Errorf("a on the ring %v", c)
	}
	if c := at(38, 38); !near(c, looks[1].At(0)) {
		t.Errorf("b on the ring %v", c)
	}
	if c := at(80, 80); c != render.DefaultUI.Bg {
		t.Errorf("hole %v", c)
	}
	if c := at(1, 1); c != render.DefaultUI.Bg {
		t.Errorf("corner %v", c)
	}
	// the gap at the top between b and a: darker than either side
	gap, side := at(80, 20), at(84, 20)
	if int(gap.R)+int(gap.G)+int(gap.B) >= int(side.R)+int(side.G)+int(side.B) {
		t.Errorf("gap %v vs %v", gap, side)
	}
	// a faint glow just outside the circle
	if c := at(80+76, 80); c == render.DefaultUI.Bg {
		t.Error("no glow")
	}
}

// rowOf finds the row a label is on.
func rowOf(t *testing.T, cv *render.Canvas, label string) int {
	t.Helper()
	for y, l := range lines(cv) {
		if strings.Contains(l, label) {
			return y
		}
	}
	t.Fatalf("no row %q:\n%s", label, cv.Plain())
	return -1
}

// TestDisplayName (#214): the legend shows the field's displayName
// (${value} the category's name); "" drops the legend's labels but keeps
// value and percent.
func TestDisplayName(t *testing.T) {
	name := func(s string) *config.Fields { return &config.Fields{Defaults: config.FieldConfig{DisplayName: &s}} }
	p := newPane(t, config.Pane{Fields: name("${value} replies")})
	cv := draw(p, status, 60, 16, ctx(theme.Default))
	if y := rowOf(t, cv, "2xx replies"); !strings.Contains(lines(cv)[y], "83%") {
		t.Errorf("renamed legend row: %q", lines(cv)[y])
	}
	q := newPane(t, config.Pane{Fields: name("")})
	cv = draw(q, status, 60, 16, ctx(theme.Default))
	if out := cv.Plain(); strings.Contains(out, "2xx") || !strings.Contains(out, "83%") || !strings.Contains(out, "8.0k") {
		t.Errorf("hidden labels:\n%s", out)
	}
}
