package gauge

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
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

var win = data.Window{Key: "4h", Start: time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC), Grain: 5 * time.Minute, Live: true}

func fptr(v float64) *float64 { return &v }

// series is a metrics answer: a time field and one number field per split
// value ("" = no split), in the order given.
func series(agg, unit string, splits []string, vals ...[]float64) []frame.Frame {
	f := frame.Frame{}
	var ts []any
	for i := range vals[0] {
		ts = append(ts, win.Start.Add(time.Duration(i)*win.Grain))
	}
	f.Fields = append(f.Fields, frame.Field{Name: "time", Type: frame.Time, Values: ts})
	for i, vs := range vals {
		fl := frame.Field{Name: "value", Type: frame.Number, Config: frame.FieldConfig{Unit: unit, Aggregation: agg}}
		for _, x := range vs {
			fl.Values = append(fl.Values, x)
		}
		if splits[i] != "" {
			fl.Labels = map[string]string{"Region": splits[i]}
		}
		f.Fields = append(f.Fields, fl)
	}
	return []frame.Frame{f}
}

func pane(t *testing.T, opts map[string]any, fields *config.Fields) *Pane {
	t.Helper()
	p, err := New(config.Pane{Title: "cpu", Type: "gauge", Options: opts, Fields: fields})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func draw(p *Pane, cw, ch int, px *pixels.Compositor) *render.Canvas {
	c := render.NewCanvas(cw, ch, render.DefaultUI)
	p.Draw(c, render.Rect{W: cw, H: ch}, widgets.DrawContext{Window: win, Theme: theme.Default, Hover: -1, Pixels: px, OnScreen: true})
	return c
}

func limits(warn, crit float64) *config.Fields {
	return &config.Fields{Defaults: config.FieldConfig{Unit: "percent", Thresholds: &config.Thresholds{Warn: fptr(warn), Critical: fptr(crit)}}}
}

// count is how many cells show col (or nearly: half blocks blend their
// edges with the background), as a glyph or a background.
func count(c *render.Canvas, col render.RGB) int {
	near := func(x render.RGB) bool {
		d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		return d(x.R, col.R)+d(x.G, col.G)+d(x.B, col.B) < 30
	}
	n := 0
	for _, cell := range c.Cells {
		if near(cell.FG) || near(cell.BG) {
			n++
		}
	}
	return n
}

func TestScale(t *testing.T) {
	for _, tc := range []struct {
		name     string
		c        config.FieldConfig
		dlo, dhi float64
		lo, hi   float64
	}{
		{"from the data", config.FieldConfig{}, 3, 10, 3, 10},
		{"percent", config.FieldConfig{Unit: "percent"}, 3, 10, 0, 100},
		{"Azure's Percent", config.FieldConfig{Unit: "Percent"}, 3, 10, 0, 100},
		{"ratio", config.FieldConfig{Unit: "ratio"}, 0.2, 0.4, 0, 1},
		{"min and max win", config.FieldConfig{Unit: "percent", Min: fptr(20), Max: fptr(50)}, 3, 10, 20, 50},
		{"max only", config.FieldConfig{Max: fptr(500)}, 3, 10, 3, 500},
		{"one value", config.FieldConfig{}, 42, 42, 0, 42},
		{"one negative value", config.FieldConfig{}, -5, -5, -5, 0},
		{"zero", config.FieldConfig{}, 0, 0, 0, 1},
		{"no data", config.FieldConfig{}, math.NaN(), math.NaN(), 0, 1},
	} {
		lo, hi := Scale(tc.c, tc.dlo, tc.dhi)
		if lo != tc.lo || hi != tc.hi {
			t.Errorf("%s: %v..%v, want %v..%v", tc.name, lo, hi, tc.lo, tc.hi)
		}
	}
}

// TestGauges: values in the data's order (not largest first), on one
// scale from every value loaded and the reduced values.
func TestGauges(t *testing.T) {
	p := pane(t, nil, nil)
	gs := p.Gauges(series("sum", "", []string{"west", "east"}, []float64{1, 2, 3}, []float64{4, 5, 6}), time.Time{}, time.Time{})
	if len(gs) != 2 || gs[0].Label != "west" || gs[1].Label != "east" {
		t.Fatalf("%+v", gs)
	}
	// sums are totalled: 6 and 15; the scale runs from the lowest bucket
	// to the highest total
	if gs[0].V != 6 || gs[1].V != 15 || gs[0].Lo != 1 || gs[0].Hi != 15 || gs[1].Frac() != 1 {
		t.Errorf("%+v", gs)
	}
	if f := gs[0].Frac(); math.Abs(f-5.0/14) > 1e-9 {
		t.Errorf("frac %v", f)
	}
	p = pane(t, map[string]any{"reduce": "last", "field": "east"}, nil)
	gs = p.Gauges(series("avg", "percent", []string{"west", "east"}, []float64{1, 2, 3}, []float64{40, 50, 60}), time.Time{}, time.Time{})
	if len(gs) != 1 || gs[0].V != 60 || gs[0].Frac() != 0.6 {
		t.Errorf("%+v", gs)
	}
}

func TestOptions(t *testing.T) {
	if _, err := New(config.Pane{Options: map[string]any{"reduce": "median"}}); err == nil || !strings.Contains(err.Error(), "reduce") {
		t.Errorf("%v", err)
	}
	p := pane(t, map[string]any{"thresholdMarkers": false, "thresholdLabels": true}, nil)
	if p.markers() || !p.opt.ThresholdLabels {
		t.Errorf("%+v", p.opt)
	}
	if !pane(t, nil, nil).markers() {
		t.Error("markers are on by default")
	}
}

// TestDraw: a gauge in text draws its arc in half blocks, the value in the
// middle, and the threshold markers around it in the status colors.
func TestDraw(t *testing.T) {
	p := pane(t, nil, limits(70, 90))
	p.SetData(win, series("avg", "percent", []string{""}, []float64{20, 40, 75}), nil)
	c := draw(p, 40, 16, nil)
	plain := c.Plain()
	if !strings.Contains(plain, "▄▄▄") || !strings.Contains(plain, "%") { // big digits
		t.Errorf("no value:\n%s", plain)
	}
	if strings.Count(plain, "▀") < 40 {
		t.Errorf("no arc:\n%s", plain)
	}
	// at warn: the value and its fill are amber; the band shows ok, warn
	// and critical
	for _, col := range []render.RGB{render.StatusOK, render.StatusWarn, render.StatusError} {
		if count(c, col) == 0 {
			t.Errorf("no %v cells:\n%s", col, plain)
		}
	}
	// markers off: no ok green
	p = pane(t, map[string]any{"thresholdMarkers": false}, limits(70, 90))
	p.SetData(win, series("avg", "percent", []string{""}, []float64{20, 40, 75}), nil)
	if c := draw(p, 40, 16, nil); count(c, render.StatusOK) != 0 {
		t.Errorf("markers drawn:\n%s", c.Plain())
	}
}

// TestLabels: thresholdLabels writes min, the thresholds and max around
// the arc.
func TestLabels(t *testing.T) {
	p := pane(t, map[string]any{"thresholdLabels": true}, limits(70, 90))
	p.SetData(win, series("avg", "percent", []string{""}, []float64{20, 40, 75}), nil)
	plain := draw(p, 48, 18, nil).Plain()
	for _, s := range []string{"0%", "70%", "90%", "100%"} {
		if !strings.Contains(plain, s) {
			t.Errorf("no %s:\n%s", s, plain)
		}
	}
}

// TestGrid: several values draw side by side when wide, with their names
// above; too many for the pane are counted in the caption.
func TestGrid(t *testing.T) {
	p := pane(t, nil, nil)
	p.SetData(win, series("avg", "", []string{"west", "east", "north"}, []float64{1, 2}, []float64{3, 4}, []float64{5, 6}), nil)
	lines := strings.Split(draw(p, 90, 14, nil).Plain(), "\n")
	row := ""
	for _, l := range lines {
		if strings.Contains(l, "west") {
			row = l
		}
	}
	if !(strings.Index(row, "west") < strings.Index(row, "east") && strings.Index(row, "east") < strings.Index(row, "north")) {
		t.Errorf("not side by side in order:\n%s", strings.Join(lines, "\n"))
	}
	if plain := draw(p, 30, 14, nil).Plain(); !strings.Contains(plain, "+1 more") {
		t.Errorf("no count:\n%s", plain)
	}
}

// TestSmall: too small for an arc, each value is a meter row.
func TestSmall(t *testing.T) {
	p := pane(t, nil, nil)
	p.SetData(win, series("avg", "percent", []string{"west", "east"}, []float64{10, 30}, []float64{50, 60}), nil)
	plain := draw(p, 40, 7, nil).Plain()
	if !strings.Contains(plain, "west") || !strings.Contains(plain, "60%") || !strings.Contains(plain, "·") || strings.Contains(plain, "more") {
		t.Errorf("no meters:\n%s", plain)
	}
}

// TestDefaultHeight (#407): at the type's default height gauges are dials,
// not meter rows: one or several named, with or without threshold labels,
// in square and tall cells.
func TestDefaultHeight(t *testing.T) {
	in := render.Inner(render.Rect{W: 60, H: Type.Height})
	for _, labels := range []bool{false, true} {
		p := pane(t, map[string]any{"thresholdLabels": labels}, limits(70, 90))
		for _, asp := range []float64{0.9, 1, 1.2} {
			for n := 1; n <= 2; n++ {
				if _, shown := p.layout(in, make([]Gauge, n), n > 1, asp); shown != n {
					t.Errorf("%d gauges, labels %v, aspect %v: %d dials", n, labels, asp, shown)
				}
			}
		}
	}
}

func TestStates(t *testing.T) {
	p := pane(t, nil, nil)
	if plain := draw(p, 40, 14, nil).Plain(); !strings.Contains(plain, "loading") {
		t.Errorf("%s", plain)
	}
	p.SetData(win, series("avg", "", []string{""}, []float64{math.NaN()}), nil)
	if plain := draw(p, 40, 14, nil).Plain(); !strings.Contains(plain, "no data") {
		t.Errorf("%s", plain)
	}
	p.SetData(win, series("avg", "", []string{""}, []float64{1, 2}), nil)
	p.SetData(win, nil, errors.New("boom"))
	if plain := draw(p, 40, 14, nil).Plain(); !strings.Contains(plain, "refresh failed: boom") {
		t.Errorf("%s", plain)
	}
}

// TestPaint: the arc's shape and colors, as both the text arc and the
// image draw it: the fill in the value's color, the track past it, the
// markers in the status colors, and open at the bottom.
func TestPaint(t *testing.T) {
	p := pane(t, nil, limits(70, 90))
	p.SetData(win, series("avg", "percent", []string{""}, []float64{20, 40, 50}), nil)
	ctx := widgets.DrawContext{Window: win, Theme: theme.Default, Hover: -1}
	gs, _, _ := p.current(ctx)
	area := render.Rect{X: 1, Y: 1, W: 38, H: 14}
	lay, n := p.layout(area, gs, false, 1)
	if n != 1 {
		t.Fatalf("%d shown", n)
	}
	a := p.arcOf(gs[0], lay.cells[0], area, false, 1, ctx, render.DefaultUI)
	mid := a.cy - (a.ro+a.ri)/2
	// the value is 50%: the fill ends at the top
	if col, cov := paint([]arc{a}, a.cx-0.8, mid, 0.2); cov < 1 || col == render.DefaultUI.Border {
		t.Errorf("left of the top: %v %v", col, cov)
	}
	if col, _ := paint([]arc{a}, a.cx+0.8, mid, 0.2); col != render.DefaultUI.Border {
		t.Errorf("right of the top: %v, want the track", col)
	}
	if col, cov := paint([]arc{a}, a.cx, a.cy-(a.bo+a.bi)/2, 0.2); cov < 1 || col != render.StatusOK {
		t.Errorf("band: %v %v", col, cov)
	}
	if _, cov := paint([]arc{a}, a.cx, a.cy+a.r*0.9, 0.2); cov != 0 {
		t.Error("the arc is closed at the bottom")
	}
}

// TestImage: with pixels on, the arcs and the value are one image under the
// text (#297): no text arc and no text value.
func TestImage(t *testing.T) {
	p := pane(t, nil, limits(70, 90))
	p.SetData(win, series("avg", "percent", []string{""}, []float64{20, 40, 50}), nil)
	c := draw(p, 40, 16, pixels.New(true, 8, 16))
	plain := c.Plain()
	if strings.Contains(plain, "%") || strings.Count(plain, "▀") > 12 {
		t.Errorf("want the arcs and value in an image, none as text:\n%s", plain)
	}
}

// TestCenter: the value is drawn large in the hole, centered, in its
// level's color, and not at all in a hole too small to read.
func TestCenter(t *testing.T) {
	col, _ := widgets.LevelColor(widgets.Critical)
	v := center{Num: "93", Unit: "%", Grad: theme.Default.G, Flat: col, Level: true, UnitCol: render.Dim}
	a := arc{cx: 20, cy: 20, ri: 10}
	buf := pixels.NewBuffer(160, 160, render.DefaultUI.Bg)
	v.draw(buf, a, 4, 4)
	near := func(x render.RGB) bool {
		d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		return d(x.R, col.R)+d(x.G, col.G)+d(x.B, col.B) < 30
	}
	var x0, x1, y0, y1 = 160, 0, 160, 0
	for y := 0; y < 160; y++ {
		for x := 0; x < 160; x++ {
			if near(buf.At(x, y)) {
				x0, x1, y0, y1 = min(x0, x), max(x1, x), min(y0, y), max(y1, y)
			}
		}
	}
	if x1 <= x0 {
		t.Fatal("no value drawn")
	}
	// the hole is 40px of radius around (80, 80): a digit ~25px tall
	if h := y1 - y0; h < 18 || h > 28 {
		t.Errorf("digit height %d px", h)
	}
	if mid := (y0 + y1) / 2; mid < 76 || mid > 84 {
		t.Errorf("not centered vertically: %d", mid)
	}
	if x0 < 80-58 || x0 > 80-10 {
		t.Errorf("number starts at %d", x0)
	}
	small := pixels.NewBuffer(16, 16, render.DefaultUI.Bg)
	v.draw(small, arc{cx: 2, cy: 2, ri: 1}, 4, 4)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			if small.At(x, y) != render.DefaultUI.Bg {
				t.Fatal("a tiny hole shows no value")
			}
		}
	}
	// a value Square can't draw is left to the text layer
	ctx := widgets.DrawContext{Theme: theme.Default}
	if c := centerOf(Gauge{V: math.Inf(1), OK: true}, ctx); c.Num != "" {
		t.Errorf("+Inf in the image: %+v", c)
	}
	if c := centerOf(Gauge{V: 42, OK: true}, ctx); c.Num == "" {
		t.Error("a number is in the image")
	}
}
