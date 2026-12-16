package bar

import (
	"fmt"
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

func f64(v float64) *float64 { return &v }

// table is a summarize-by frame: one label and one value per row.
func table(labels []string, vals []float64) []frame.Frame {
	l := frame.Field{Name: "ApiId", Type: frame.String}
	v := frame.Field{Name: "count_", Type: frame.Number}
	for i := range labels {
		l.Values = append(l.Values, labels[i])
		v.Values = append(v.Values, vals[i])
	}
	return []frame.Frame{{Fields: []frame.Field{l, v}, Meta: frame.Meta{Fetched: now}}}
}

func newPane(t *testing.T, spec config.Pane) *Pane {
	t.Helper()
	spec.Type = "bar"
	w, err := New(spec)
	if err != nil {
		t.Fatal(err)
	}
	return w.(*Pane)
}

func ctx(th theme.Theme) widgets.DrawContext {
	w := data.PresetWindow("4h", now)
	return widgets.DrawContext{Window: w, Theme: th, Hover: -1, Inspect: true, Now: now.Add(time.Hour), Desc: []connect.Description{{Name: "apim", Caption: "logs · ApiManagementGatewayLogs"}}}
}

// draw renders a pane at w×h and returns the canvas.
func draw(p *Pane, fs []frame.Frame, w, h int, c widgets.DrawContext) *render.Canvas {
	p.SetData(c.Window, fs, nil)
	p.arrived[c.Window.Key] = now // grow-in long done (ctx.Now is an hour later)
	cv := render.NewCanvas(w, h, render.DefaultUI)
	p.Draw(cv, render.Rect{W: w, H: h}, c)
	return cv
}

func lines(cv *render.Canvas) []string { return strings.Split(cv.Plain(), "\n") }

func TestAccepts(t *testing.T) {
	if err := Accepts(table([]string{"a"}, []float64{1})); err != nil {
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
}

func TestOptionsCheck(t *testing.T) {
	for _, o := range []Options{{Sort: "size"}, {Limit: 51}, {Limit: -1}} {
		if o.Check() == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	if err := (&Options{Sort: "name", Limit: 50}).Check(); err != nil {
		t.Error(err)
	}
}

// TestDrawLabelsValues: dim labels left, the bars, bright values right,
// largest first, a blank row between bars when they fit.
func TestDrawLabelsValues(t *testing.T) {
	p := newPane(t, config.Pane{Title: "requests by api"})
	cv := draw(p, table([]string{"orders", "users", "cart"}, []float64{100, 300, 50}), 60, 14, ctx(theme.Default))
	ls := lines(cv)
	if !strings.Contains(ls[0], "requests by api · apim") {
		t.Errorf("title: %q", ls[0])
	}
	if !strings.Contains(ls[13], "logs · ApiManagementGatewayLogs") {
		t.Errorf("caption: %q", ls[13])
	}
	want := []string{"users", "", "orders", "", "cart"}
	for i, w := range want {
		l := ls[3+i] // under the padding and the bar's own blank row
		if w == "" {
			if strings.TrimSpace(strings.Trim(l, "│")) != "" {
				t.Errorf("row %d should be blank: %q", 3+i, l)
			}
			continue
		}
		if !strings.HasPrefix(strings.TrimLeft(strings.Trim(l, "│"), " "), w) {
			t.Errorf("row %d: %q, want label %s", 3+i, l, w)
		}
	}
	if !strings.Contains(ls[3], "300   │") || !strings.Contains(ls[7], "50   │") {
		t.Errorf("values right-aligned: %q %q", ls[3], ls[7])
	}
	// longest bar for the largest value; the scale has a nice round top
	if strings.Count(ls[3], "█") <= strings.Count(ls[5], "█") || !strings.Contains(ls[3], "·") {
		t.Errorf("largest bar: %q vs %q", ls[3], ls[5])
	}
	if !strings.Contains(ls[7], "·") {
		t.Errorf("a short bar shows the track: %q", ls[7])
	}
}

// TestSortLimitOther: sort name with a limit sums the rest into a muted
// other bar.
func TestSortLimitOther(t *testing.T) {
	p := newPane(t, config.Pane{Options: map[string]any{"sort": "name", "limit": 2}})
	cv := draw(p, table([]string{"b", "a", "c", "d"}, []float64{5, 1, 9, 2}), 50, 16, ctx(theme.Default))
	text := cv.Plain()
	ia, ib, ic, io := strings.Index(text, " b "), strings.Index(text, " c "), strings.Index(text, " a "), strings.Index(text, "other")
	if ia < 0 || ib < 0 || ia > ib || io < ib || ic >= 0 {
		t.Errorf("want b, c, other (a and d summed):\n%s", text)
	}
	for _, l := range lines(cv) {
		if strings.Contains(l, "other") && !strings.Contains(l, "3 ") {
			t.Errorf("other = 1+2: %q", l)
		}
	}
	// the other bar and value are muted
	for y, l := range lines(cv) {
		if x := strings.Index(l, "other"); x >= 0 {
			if c := cv.At(len([]rune(l[:x])), y); c.FG != render.Dim {
				t.Errorf("other label color %v", c.FG)
			}
		}
	}
}

// TestOverflowScroll: bars that don't fit are counted as +k more and
// scroll with the keys and the wheel.
func TestOverflowScroll(t *testing.T) {
	var ls []string
	var vs []float64
	for i := 0; i < 20; i++ {
		ls = append(ls, fmt.Sprintf("api-%02d", i))
		vs = append(vs, float64(100-i))
	}
	p := newPane(t, config.Pane{Options: map[string]any{"limit": 20}})
	c := ctx(theme.Default)
	cv := draw(p, table(ls, vs), 60, 14, c)
	out := lines(cv)
	// 9 rows inside the blank row: 9 bars, no spacing; 11 more
	if !strings.Contains(out[13], "+11 more") {
		t.Errorf("caption: %q", out[13])
	}
	if !strings.Contains(out[3], "api-00") || !strings.Contains(out[4], "api-01") {
		t.Errorf("no spacing when they don't fit: %q %q", out[3], out[4])
	}
	if h := p.Hints(); len(h) != 1 || h[0].Desc != "bars" {
		t.Errorf("hints %v", h)
	}
	if !p.Key("j") || p.Scroll() != 1 {
		t.Errorf("j scrolls: %d", p.Scroll())
	}
	p.Key("G")
	if p.Scroll() != 11 {
		t.Errorf("G: %d", p.Scroll())
	}
	cv = render.NewCanvas(60, 14, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 14}, c)
	if out := lines(cv); !strings.Contains(out[11], "api-19") {
		t.Errorf("scrolled to the end: %q", out[11])
	}
	if p.Mouse(tea.MouseMsg{X: 10, Y: 5, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress}) {
		t.Error("the wheel at the end passes to the page")
	}
	if !p.Mouse(tea.MouseMsg{X: 10, Y: 5, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress}) || p.Scroll() != 8 {
		t.Errorf("wheel up: %d", p.Scroll())
	}
	p.Key("g")
	if p.Scroll() != 0 {
		t.Errorf("g: %d", p.Scroll())
	}
	// no overflow: the keys pass to the page
	q := newPane(t, config.Pane{})
	draw(q, table([]string{"a"}, []float64{1}), 60, 14, c)
	if q.Key("j") || len(q.Hints()) != 0 {
		t.Error("nothing to scroll")
	}
}

// barColor is the color of the first filled cell on row y.
func barColor(cv *render.Canvas, y int) (render.RGB, bool) {
	for x := 0; x < cv.W; x++ {
		if c := cv.At(x, y); c.Ch == '█' {
			return c.FG, true
		}
	}
	return render.RGB{}, false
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

// TestColors: thresholds make a bar flat warn or critical; status classes
// take their class colors; otherwise the theme's gradient.
func TestColors(t *testing.T) {
	th := theme.Default
	fields := &config.Fields{Defaults: config.FieldConfig{Thresholds: &config.Thresholds{Warn: f64(50), Critical: f64(90)}}}
	p := newPane(t, config.Pane{Fields: fields})
	cv := draw(p, table([]string{"hot", "warm", "cool"}, []float64{95, 60, 12}), 60, 14, ctx(th))
	for label, want := range map[string]render.RGB{"hot": render.StatusError, "warm": render.StatusWarn, "cool": th.G[0]} {
		if got, ok := barColor(cv, rowOf(t, cv, label)); !ok || got != want {
			t.Errorf("%s: %v, want %v", label, got, want)
		}
	}
	// the theme gradient runs along the bar's length
	y := rowOf(t, cv, "hot")
	var first, last render.RGB
	for x := 0; x < cv.W; x++ {
		if c := cv.At(x, y); c.Ch == '█' {
			if first == (render.RGB{}) {
				first = c.FG
			}
			last = c.FG
		}
	}
	if first != last {
		t.Error("a critical bar is flat")
	}
	q := newPane(t, config.Pane{})
	cv = draw(q, table([]string{"2xx", "4xx", "5xx", "3xx"}, []float64{90, 30, 20, 10}), 60, 14, ctx(th))
	for label, want := range map[string]render.RGB{"2xx": render.StatusOK, "4xx": render.StatusWarn, "5xx": render.StatusError, "3xx": render.StatusInfo} {
		if got, ok := barColor(cv, rowOf(t, cv, label)); !ok || got != want {
			t.Errorf("status %s: %v, want %v", label, got, want)
		}
	}
	// status colors are the same in every theme (#111)
	other := theme.ByName("lagoon")
	cv = draw(q, table([]string{"2xx", "4xx"}, []float64{90, 30}), 60, 14, ctx(other))
	if got, _ := barColor(cv, rowOf(t, cv, "4xx")); got != render.StatusWarn {
		t.Errorf("4xx in another theme: %v, want %v", got, render.StatusWarn)
	}
}

// TestNegative: negative values grow left from a zero column.
func TestNegative(t *testing.T) {
	p := newPane(t, config.Pane{})
	cv := draw(p, table([]string{"up", "down"}, []float64{40, -40}), 60, 14, ctx(theme.Default))
	up, down := lines(cv)[rowOf(t, cv, "up")], lines(cv)[rowOf(t, cv, "down")]
	ru, rd := []rune(up), []rune(down)
	firstU, lastD := -1, -1
	for i, r := range ru {
		if r == '█' && firstU < 0 {
			firstU = i
		}
	}
	for i, r := range rd {
		if r == '█' {
			lastD = i
		}
	}
	if firstU < 0 || lastD < 0 || lastD >= firstU {
		t.Errorf("down should end left of where up starts:\n%s\n%s", up, down)
	}
	if !strings.Contains(down, "-40") {
		t.Errorf("negative value: %q", down)
	}
}

// TestHover: the hovered bar's exact value and share of the total.
func TestHover(t *testing.T) {
	p := newPane(t, config.Pane{})
	c := ctx(theme.Default)
	draw(p, table([]string{"orders", "users"}, []float64{12345, 4115}), 60, 16, c)
	y := 3 // the first bar
	p.Mouse(tea.MouseMsg{X: 20, Y: y, Action: tea.MouseActionMotion})
	cv := render.NewCanvas(60, 16, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 16}, c)
	text := cv.Plain()
	if !strings.Contains(text, "12,345") || !strings.Contains(text, "75.0% of total") {
		t.Errorf("tooltip:\n%s", text)
	}
	c.Inspect = false
	cv = render.NewCanvas(60, 16, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 16}, c)
	if strings.Contains(cv.Plain(), "% of total") {
		t.Error("i turns the tooltip off")
	}
	c.Inspect = true
	p.Mouse(tea.MouseMsg{X: 70, Y: 40, Action: tea.MouseActionMotion})
	cv = render.NewCanvas(60, 16, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 16}, c)
	if strings.Contains(cv.Plain(), "% of total") {
		t.Error("no tooltip off the bars")
	}
	if got := widgets.Exact(config.FieldConfig{Unit: "ms"}, 182.456); got != "182.46 ms" {
		t.Errorf("exact ms: %q", got)
	}
}

// TestNarrow: under 30 columns the labels move onto the track.
func TestNarrow(t *testing.T) {
	p := newPane(t, config.Pane{})
	cv := draw(p, table([]string{"orders", "users"}, []float64{100, 20}), 30, 12, ctx(theme.Default))
	y := rowOf(t, cv, "orders")
	l := []rune(lines(cv)[y])
	x := strings.Index(lines(cv)[y], "orders")
	x = len([]rune(lines(cv)[y][:x]))
	if l[x-1] != ' ' || l[x-2] != '│' {
		t.Errorf("the label starts the track (no label column): %q", string(l))
	}
	if c := cv.At(x, y); c.BG == render.DefaultUI.Bg || !c.Bold {
		t.Errorf("a label on a filled cell is dark on the bar: %+v", c)
	}
}

// TestStates: loading, error and stale look like the other panes.
func TestStates(t *testing.T) {
	p := newPane(t, config.Pane{})
	c := ctx(theme.Default)
	cv := render.NewCanvas(60, 14, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 14}, c)
	if !strings.Contains(cv.Plain(), "loading") {
		t.Errorf("loading:\n%s", cv.Plain())
	}
	p.SetData(c.Window, nil, fmt.Errorf("boom"))
	cv = render.NewCanvas(60, 14, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 14}, c)
	if !strings.Contains(cv.Plain(), "error: boom") {
		t.Errorf("error:\n%s", cv.Plain())
	}
	draw(p, table([]string{"a"}, []float64{1}), 60, 14, c)
	p.SetData(c.Window, nil, fmt.Errorf("timeout"))
	cv = render.NewCanvas(60, 14, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 14}, c)
	if !strings.Contains(cv.Plain(), "refresh failed: timeout") || !strings.Contains(cv.Plain(), "█") {
		t.Errorf("stale keeps the bars:\n%s", cv.Plain())
	}
	cv = draw(newPane(t, config.Pane{}), table(nil, nil), 60, 14, c)
	if !strings.Contains(cv.Plain(), "no data for this range") {
		t.Errorf("empty:\n%s", cv.Plain())
	}
}

// TestPixels: in pixels the bars are an image over the track, labels and
// values stay text, and the title names no style.
func TestPixels(t *testing.T) {
	p := newPane(t, config.Pane{Title: "t"})
	c := ctx(theme.Default)
	c.OnScreen = true
	c.Pixels = pixels.New(true, 8, 16)
	cv := draw(p, table([]string{"orders", "users"}, []float64{100, 20}), 60, 14, c)
	text := cv.Plain()
	if strings.Contains(text, "█") || strings.Contains(text, "pixels") {
		t.Errorf("pixels draws no text bars and no style name:\n%s", text)
	}
	if !strings.Contains(text, "orders") || !strings.Contains(text, "100") {
		t.Errorf("labels and values stay text:\n%s", text)
	}
}

// TestRasterize: the bar image is the track's pixel size, with the bar's
// gradient color where the bar is and the background past its end.
func TestRasterize(t *testing.T) {
	th := theme.Default
	p := newPane(t, config.Pane{})
	comp := pixels.New(true, 8, 16)
	shown := []widgets.Category{{Label: "a", Value: 50}}
	cv := render.NewCanvas(40, 4, render.DefaultUI)
	track := render.Rect{X: 0, Y: 0, W: 40, H: 2}
	c := widgets.DrawContext{Pixels: comp, OnScreen: true, ID: 3}
	// draw through a recording compositor: raster runs inline (Send nil)
	if !p.image(cv, c, track, shown, []render.Gradient{th.G}, 1, 0, 100) {
		t.Fatal("no image")
	}
	pic := Raster(render.DefaultUI, track, shown, []render.Gradient{th.G}, 1, 0, 100)(40*8, 2*16, 1)
	b := pic.Bounds()
	if b.Dx() != 320 || b.Dy() != 32 {
		t.Errorf("size %v", b)
	}
	// row 0's center: inside the bar near its start the gradient's bottom
	// color; past the half-way end, the background (or the faint track)
	r, g, bl, _ := pic.At(12, 8).RGBA()
	near := func(a uint32, b uint8) bool { d := int(a>>8) - int(b); return d > -40 && d < 40 }
	if !near(r, th.G[0].R) || !near(g, th.G[0].G) || !near(bl, th.G[0].B) {
		t.Errorf("bar start %d,%d,%d, want near %v", r>>8, g>>8, bl>>8, th.G[0])
	}
	r, g, bl, _ = pic.At(300, 8).RGBA()
	if int(r>>8)+int(g>>8)+int(bl>>8) > 3*60 {
		t.Errorf("past the bar's end should be dark: %d,%d,%d", r>>8, g>>8, bl>>8)
	}
	// the second row has no bar: background
	r, g, bl, _ = pic.At(100, 28).RGBA()
	if uint8(r>>8) != render.DefaultUI.Bg.R || uint8(g>>8) != render.DefaultUI.Bg.G || uint8(bl>>8) != render.DefaultUI.Bg.B {
		t.Errorf("empty row: %d,%d,%d", r>>8, g>>8, bl>>8)
	}
}

func sp(s string) *string { return &s }

// TestDisplayName (#213): bars show the field's displayName (${value} the
// category's name) but keep their status colors; "" drops the label column
// so the bars take the width, and hover still names the bar.
func TestDisplayName(t *testing.T) {
	th := theme.Default
	p := newPane(t, config.Pane{Fields: &config.Fields{Defaults: config.FieldConfig{DisplayName: sp("${value} responses")}}})
	cv := draw(p, table([]string{"2xx", "5xx"}, []float64{90, 20}), 60, 14, ctx(th))
	if got, ok := barColor(cv, rowOf(t, cv, "2xx responses")); !ok || got != render.StatusOK {
		t.Errorf("renamed 2xx keeps its class color: %v", got)
	}
	if !strings.Contains(cv.Plain(), "5xx responses") {
		t.Error("5xx not renamed")
	}

	width := func(name *string) int {
		q := newPane(t, config.Pane{Fields: &config.Fields{Defaults: config.FieldConfig{DisplayName: name}}})
		cv := draw(q, table([]string{"orders", "users"}, []float64{100, 100}), 60, 14, ctx(th))
		return strings.Count(lines(cv)[3], "█")
	}
	if shown, hidden := width(nil), width(sp("")); hidden <= shown {
		t.Errorf("hidden labels: bar %d cells, with labels %d", hidden, shown)
	}
	q := newPane(t, config.Pane{Fields: &config.Fields{Defaults: config.FieldConfig{DisplayName: sp("")}}})
	cv = draw(q, table([]string{"orders", "users"}, []float64{100, 50}), 60, 14, ctx(th))
	if strings.Contains(cv.Plain(), "orders") {
		t.Errorf("hidden label drawn:\n%s", cv.Plain())
	}
	q.Mouse(tea.MouseMsg{X: 30, Y: 3, Action: tea.MouseActionMotion})
	cv = render.NewCanvas(60, 14, render.DefaultUI)
	q.Draw(cv, render.Rect{W: 60, H: 14}, ctx(th))
	if !strings.Contains(cv.Plain(), "orders") {
		t.Errorf("hover names the bar:\n%s", cv.Plain())
	}
}
