package heatmap

import (
	"errors"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

var now = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

// long is a KQL answer: time, bucket and count rows, every (time, bucket)
// from vals (nil = no row).
func long(w data.Window, buckets []any, val func(i, b int) any) frame.Frame {
	typ := frame.Number
	if _, ok := buckets[0].(string); ok {
		typ = frame.String
	}
	f := frame.Frame{Meta: frame.Meta{Type: frame.SeriesLong, Grain: w.Grain}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time},
		{Name: "bucket", Type: typ},
		{Name: "count_", Type: frame.Number},
	}}
	start := w.Start.Truncate(w.Grain)
	for i := 0; start.Add(time.Duration(i) * w.Grain).Before(w.End); i++ {
		for b, bv := range buckets {
			v := val(i, b)
			if v == nil {
				continue
			}
			f.Fields[0].Values = append(f.Fields[0].Values, start.Add(time.Duration(i)*w.Grain))
			f.Fields[1].Values = append(f.Fields[1].Values, bv)
			f.Fields[2].Values = append(f.Fields[2].Values, v)
		}
	}
	return f
}

// split is a metrics split: a time field and one number field per value.
func split(w data.Window, labels []string, val func(i, b int) float64) frame.Frame {
	f := frame.Frame{Meta: frame.Meta{Type: frame.Series, Grain: w.Grain}}
	n := int(w.End.Sub(w.Start) / w.Grain)
	times := make([]any, n)
	for i := range times {
		times[i] = w.Start.Add(time.Duration(i) * w.Grain)
	}
	f.Fields = append(f.Fields, frame.Field{Name: "time", Type: frame.Time, Values: times})
	for b, l := range labels {
		vs := make([]any, n)
		for i := range vs {
			vs[i] = val(i, b)
		}
		f.Fields = append(f.Fields, frame.Field{Name: "Requests", Type: frame.Number, Values: vs,
			Labels: map[string]string{"Size": l}, Config: frame.FieldConfig{Aggregation: "sum"}})
	}
	return f
}

func latency(i, b int) any {
	return math.Round(1000 * math.Exp(-math.Pow(float64(b)-3-math.Sin(float64(i)/6), 2)/3))
}

func ctxFor(w data.Window) widgets.DrawContext {
	return widgets.DrawContext{Window: w, Theme: theme.Named[0], Hover: -1, Now: now}
}

func draw(t *testing.T, spec config.Pane, w data.Window, fs []frame.Frame, cw, ch int, ctx widgets.DrawContext) (*Pane, *render.Canvas) {
	t.Helper()
	wd, err := New(spec)
	if err != nil {
		t.Fatal(err)
	}
	p := wd.(*Pane)
	p.SetData(w, fs, nil)
	c := render.NewCanvas(cw, ch, render.DefaultUI)
	p.Draw(c, render.Rect{W: cw, H: ch}, ctx)
	if os.Getenv("HEATMAP_SHOW") != "" {
		os.Stdout.WriteString(c.String() + "\n")
	}
	return p, c
}

func TestAccepts(t *testing.T) {
	w := data.PresetWindow("4h", now)
	ok := long(w, []any{0.0, 100.0}, latency)
	if err := Accepts([]frame.Frame{ok, split(w, []string{"a"}, func(int, int) float64 { return 1 })}); err != nil {
		t.Errorf("good frames: %v", err)
	}
	noCount := frame.Frame{Meta: frame.Meta{Type: frame.SeriesLong, Grain: w.Grain}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time}, {Name: "count_", Type: frame.Number}}}
	noTime := frame.Frame{Meta: frame.Meta{Type: frame.Table}, Fields: []frame.Field{{Name: "ApiId", Type: frame.String}, {Name: "n", Type: frame.Number}}}
	noGrain := ok
	noGrain.Meta.Grain = 0
	nested := ok
	nested.Fields = append([]frame.Field(nil), ok.Fields...)
	nested.Fields[2].Config.Nested = true
	for name, c := range map[string]struct {
		f    frame.Frame
		want error
	}{
		"no count":               {noCount, ErrShape},
		"no time":                {noTime, ErrShape},
		"no grain":               {noGrain, frame.ErrNoGrain},
		"nested":                 {nested, frame.ErrNested},
		"metrics with no number": {frame.Frame{Meta: frame.Meta{Type: frame.Series, Grain: w.Grain}, Fields: []frame.Field{{Name: "t", Type: frame.Time}}}, ErrShape},
	} {
		if err := Accepts([]frame.Frame{c.f}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if ErrShape.Error() != "it needs a time, a bucket and a count" {
		t.Error(ErrShape)
	}
}

// TestReadLong: a KQL frame; gaps in time and missing numeric steps are 0;
// numeric buckets ascend from the bottom.
func TestReadLong(t *testing.T) {
	w := data.PresetWindow("1h", now)
	f := long(w, []any{300.0, 0.0, 100.0}, func(i, b int) any {
		if i == 3 {
			return nil // a gap in time
		}
		return float64(b + 1)
	})
	g, err := Read([]frame.Frame{f}, w.Start, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Numeric || len(g.Buckets) != 4 || g.Grain != w.Grain || !g.Start.Equal(w.Start.Truncate(w.Grain)) {
		t.Fatalf("grid %+v", g)
	}
	var los []float64
	for _, b := range g.Buckets {
		los = append(los, b.Lo)
	}
	if !equal(los, []float64{0, 100, 200, 300}) || g.Buckets[2].Total != 0 || g.Buckets[0].Hi != 100 || g.Buckets[3].Hi != 400 {
		t.Errorf("buckets %v, filled %+v", los, g.Buckets[2])
	}
	if g.Buckets[0].Vals[3] != 0 || g.Buckets[0].Vals[2] != 2 || g.Buckets[3].Vals[0] != 1 {
		t.Errorf("values %v / %v", g.Buckets[0].Vals, g.Buckets[3].Vals)
	}
}

// TestReadText: text buckets by total, largest at the bottom; a metrics
// split's fields are the buckets; several queries are joined.
func TestReadText(t *testing.T) {
	w := data.PresetWindow("4h", now)
	f := split(w, []string{"small", "large", "medium"}, func(i, b int) float64 { return float64([]int{1, 5, 3}[b]) })
	g, err := Read([]frame.Frame{f}, w.Start, nil)
	if err != nil {
		t.Fatal(err)
	}
	if g.Numeric || names(g) != "large,medium,small" {
		t.Errorf("order %s", names(g))
	}
	more := split(w, []string{"small"}, func(int, int) float64 { return 10 })
	g, _ = Read([]frame.Frame{f, more}, w.Start, nil)
	if names(g) != "small,large,medium" {
		t.Errorf("joined %s", names(g))
	}
	// metrics labels that are numbers order numerically
	num := split(w, []string{"1000", "250", "500"}, func(int, int) float64 { return 1 })
	g, _ = Read([]frame.Frame{num}, w.Start, nil)
	if !g.Numeric || g.Buckets[0].Lo != 250 || g.Buckets[len(g.Buckets)-1].Lo != 1000 {
		t.Errorf("numeric split %s", names(g))
	}
	// a string bucket field from KQL, with an empty value as None
	kq := long(w, []any{"eu", "", "us"}, func(i, b int) any { return float64(3 - b) })
	g, _ = Read([]frame.Frame{kq}, w.Start, nil)
	if names(g) != "eu,None,us" {
		t.Errorf("kql text %s", names(g))
	}
}

func names(g Grid) string {
	var s []string
	for _, b := range g.Buckets {
		s = append(s, b.Label)
	}
	return strings.Join(s, ",")
}

func equal(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestFit: neighboring buckets merge above the row limit and time buckets
// are summed when they outnumber the columns.
func TestFit(t *testing.T) {
	w := data.PresetWindow("4h", now) // 49 five-minute buckets
	var bs []any
	for k := range 10 {
		bs = append(bs, float64(k*50))
	}
	g, _ := Read([]frame.Frame{long(w, bs, func(int, int) any { return 1.0 })}, w.Start, nil)
	v := g.Fit(4, 20)
	if len(v.Buckets) != 4 || v.Buckets[0].Lo != 0 || v.Buckets[0].Hi != 150 || v.Buckets[3].Lo != 450 {
		t.Errorf("merged buckets %+v", v.Buckets)
	}
	if v.K != 3 || v.M != (g.N+2)/3 || v.Buckets[0].Vals[0] != 9 || v.Max != 9 {
		t.Errorf("columns k=%d m=%d first %v max %v", v.K, v.M, v.Buckets[0].Vals[0], v.Max)
	}
	all := g.Fit(24, 200)
	if len(all.Buckets) != 10 || all.K != 1 || all.M != g.N {
		t.Errorf("no merge: %d buckets, k=%d", len(all.Buckets), all.K)
	}
	txt, _ := Read([]frame.Frame{split(w, []string{"a", "b", "c"}, func(i, b int) float64 { return float64(3 - b) })}, w.Start, nil)
	if tv := txt.Fit(2, 10); tv.Buckets[0].Label != "a +1" || tv.Buckets[1].Label != "c" {
		t.Errorf("text merge %+v", tv.Buckets)
	}
}

// TestColor: log is the default; linear spreads evenly; empty cells are
// the background; min and max pin the range.
func TestColor(t *testing.T) {
	if f := Frac("log", 10, 0, 1000); math.Abs(f-math.Log1p(10)/math.Log1p(1000)) > 1e-12 {
		t.Errorf("log %v", f)
	}
	if f := Frac("linear", 250, 0, 1000); f != 0.25 {
		t.Errorf("linear %v", f)
	}
	if Frac("linear", 2000, 0, 1000) != 1 || Frac("log", -5, 0, 10) != 0 {
		t.Error("not clamped")
	}
	th := theme.Named[0]
	if Color(render.DefaultUI, th, 0.5, true) != render.DefaultUI.Bg || Color(render.DefaultUI, th, 1, false) != th.G[2] || Color(render.DefaultUI, th, 0, false) == render.DefaultUI.Bg {
		t.Error("color ends")
	}
	if Color(render.DefaultUI, th, 1.0/3, false) != th.G[0] {
		t.Errorf("bottom color at a third: %v", Color(render.DefaultUI, th, 1.0/3, false))
	}

	w := data.PresetWindow("1h", now)
	fs := []frame.Frame{long(w, []any{0.0, 100.0}, func(i, b int) any { return float64(10 * (b + 1)) })}
	lo, hi := 5.0, 40.0
	spec := config.Pane{Type: "heatmap", Options: map[string]any{"color": "linear"},
		Fields: &config.Fields{Overrides: []config.FieldOverride{{Match: "count_", FieldConfig: config.FieldConfig{Min: &lo, Max: &hi}}}}}
	p, c := draw(t, spec, w, fs, 60, 16, ctxFor(w))
	g := p.read(w.Key, fs)
	if l, h := p.scale(g, g.Fit(24, 40)); l != 5 || h != 40 {
		t.Errorf("min/max: %v %v", l, h)
	}
	// the bottom bucket (10 → 5/35 of the way) is faint, the top (20) brighter
	v := g.Fit(min(p.buckets, 2*p.graph.H), p.graph.W)
	want := Color(render.DefaultUI, th, Frac("linear", v.Buckets[0].Vals[0], 5, 40), false)
	if !hasColor(c, p.graph, want) {
		t.Errorf("no cell colored %v", want)
	}
}

func hasColor(c *render.Canvas, r render.Rect, col render.RGB) bool {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			if cl := c.At(x, y); cl != nil && (cl.FG == col && cl.Ch == '▀' || cl.BG == col) {
				return true
			}
		}
	}
	return false
}

// TestDraw: labels, legend, time axis and half-block cells.
func TestDraw(t *testing.T) {
	w := data.PresetWindow("4h", now)
	var bs []any
	for k := range 8 {
		bs = append(bs, float64(k*100))
	}
	spec := config.Pane{Title: "latency", Type: "heatmap",
		Fields: &config.Fields{Overrides: []config.FieldOverride{{Match: "bucket", FieldConfig: config.FieldConfig{Unit: "ms"}}}}}
	p, c := draw(t, spec, w, []frame.Frame{long(w, bs, latency)}, 80, 22, ctxFor(w))
	out := c.Plain()
	for _, want := range []string{"latency", "total", "log", "0ms", "200ms", "UTC"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "▀") || p.graph.Empty() {
		t.Errorf("no cells:\n%s", out)
	}
	// 8 buckets in 12 rows: 3 half rows each, so the plot is 12 rows
	if p.graph.H != 12 {
		t.Errorf("graph %+v", p.graph)
	}
}

// TestNarrowShort: under 40 columns the y labels drop; a short pane merges
// buckets into its rows.
func TestNarrowShort(t *testing.T) {
	w := data.PresetWindow("4h", now)
	var bs []any
	for k := range 24 {
		bs = append(bs, float64(k*10))
	}
	fs := []frame.Frame{long(w, bs, latency)}
	spec := config.Pane{Type: "heatmap"}
	p, c := draw(t, spec, w, fs, 36, 16, ctxFor(w))
	if p.graph.X != 4 || strings.Contains(c.Plain(), "100") {
		t.Errorf("narrow keeps labels:\n%s", c.Plain())
	}
	p, c = draw(t, spec, w, fs, 60, 12, ctxFor(w))
	if p.graph.H != 6 {
		t.Fatalf("short graph %+v\n%s", p.graph, c.Plain())
	}
	v := p.read(w.Key, fs).Fit(min(p.buckets, 2*p.graph.H), p.graph.W)
	if len(v.Buckets) != 12 {
		t.Errorf("short pane: %d buckets", len(v.Buckets))
	}
	spec.Options = map[string]any{"buckets": 6}
	p, _ = draw(t, spec, w, fs, 60, 22, ctxFor(w))
	if v := p.read(w.Key, fs).Fit(min(p.buckets, 2*p.graph.H), p.graph.W); len(v.Buckets) != 6 {
		t.Errorf("buckets option: %d", len(v.Buckets))
	}
}

// TestStates: loading, error, stale and no data look like other panes.
func TestStates(t *testing.T) {
	w := data.PresetWindow("4h", now)
	wd, _ := New(config.Pane{Type: "heatmap"})
	p := wd.(*Pane)
	c := render.NewCanvas(60, 16, render.DefaultUI)
	p.Draw(c, render.Rect{W: 60, H: 16}, ctxFor(w))
	if !strings.Contains(c.Plain(), "loading") {
		t.Error("no loading")
	}
	p.SetData(w, nil, errors.New("boom"))
	c = render.NewCanvas(60, 16, render.DefaultUI)
	p.Draw(c, render.Rect{W: 60, H: 16}, ctxFor(w))
	if !strings.Contains(c.Plain(), "error: boom") {
		t.Error("no error")
	}
	p.SetData(w, []frame.Frame{long(w, []any{0.0}, latency)}, nil)
	p.SetData(w, nil, errors.New("boom"))
	c = render.NewCanvas(60, 16, render.DefaultUI)
	p.Draw(c, render.Rect{W: 60, H: 16}, ctxFor(w))
	if !strings.Contains(c.Plain(), "refresh failed: boom") || !strings.Contains(c.Plain(), "▀") {
		t.Errorf("stale:\n%s", c.Plain())
	}
	empty := frame.Frame{Meta: frame.Meta{Grain: w.Grain}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time}, {Name: "bucket", Type: frame.Number}, {Name: "count_", Type: frame.Number}}}
	_, c = draw(t, config.Pane{Type: "heatmap"}, w, []frame.Frame{empty}, 60, 16, ctxFor(w))
	if !strings.Contains(c.Plain(), "no data for this range") {
		t.Error("no empty state")
	}
}

// TestChart: the crosshair and tooltip, drag-to-zoom times and the zoom
// preview by slicing.
func TestChart(t *testing.T) {
	w := data.PresetWindow("4h", now)
	fs := []frame.Frame{long(w, []any{0.0, 100.0, 200.0}, latency)}
	var _ widgets.Chart = (*Pane)(nil)
	spec := config.Pane{Type: "heatmap", Fields: &config.Fields{Overrides: []config.FieldOverride{{Match: "bucket", FieldConfig: config.FieldConfig{Unit: "ms"}}}}}
	p, _ := draw(t, spec, w, fs, 80, 16, ctxFor(w))
	start, _ := p.TimeAt(0)
	end, _ := p.TimeAt(1)
	if !start.Equal(w.Start.Truncate(w.Grain)) || !end.Equal(start.Add(time.Duration(p.tm.N)*p.tm.Grain)) {
		t.Errorf("TimeAt: %v – %v", start, end)
	}

	// hover over the bottom row: time, both buckets in the cell and their counts
	gr := p.graph
	p.Mouse(tea.MouseMsg{X: gr.X + 2, Y: gr.Y + gr.H - 1, Action: tea.MouseActionMotion})
	ctx := ctxFor(w)
	ctx.Hover, ctx.Inspect = 0.05, true
	c := render.NewCanvas(80, 16, render.DefaultUI)
	p.Draw(c, render.Rect{W: 80, H: 16}, ctx)
	out := c.Plain()
	if !strings.Contains(out, "Tue Dec 1") || !strings.Contains(out, "per 5m") || !strings.Contains(out, "0ms – 100ms") {
		t.Errorf("tooltip:\n%s", out)
	}
	// the shared crosshair from another pane: the column's total
	p.mouse.on = false
	c = render.NewCanvas(80, 16, render.DefaultUI)
	p.Draw(c, render.Rect{W: 80, H: 16}, ctx)
	if !strings.Contains(c.Plain(), "total") {
		t.Errorf("crosshair tooltip:\n%s", c.Plain())
	}

	// drag
	ctx = ctxFor(w)
	ctx.Drag = &[2]float64{0.2, 0.5}
	c = render.NewCanvas(80, 16, render.DefaultUI)
	p.Draw(c, render.Rect{W: 80, H: 16}, ctx)
	if !strings.Contains(c.Plain(), "│") {
		t.Errorf("selection:\n%s", c.Plain())
	}

	// zoom: the parent's data sliced until the zoom's own lands
	a, _ := p.TimeAt(0.5)
	z := data.ZoomWindow(a, a.Add(time.Hour))
	ctx = ctxFor(z)
	ctx.Parent = &w
	c = render.NewCanvas(80, 16, render.DefaultUI)
	p.Draw(c, render.Rect{W: 80, H: 16}, ctx)
	if p.tm.N != 12 || p.tm.Start.Before(a.Add(-w.Grain)) {
		t.Errorf("preview: %+v", p.tm)
	}
	g := p.read(w.Key, fs).Slice(a, a.Add(time.Hour))
	if g.N != 12 || g.Buckets[0].Total == 0 {
		t.Errorf("slice: n=%d", g.N)
	}
}

// TestRasterize: the pixels image has crisp cells with gaps and leaves
// empty cells as the background.
func TestRasterize(t *testing.T) {
	th := theme.Named[0]
	cols := [][]render.RGB{{th.G[2], render.DefaultUI.Bg}, {th.G[0], th.G[1]}}
	img := Raster(render.DefaultUI, cols, 2, 2)(40, 32, 1)
	at := func(x, y int) render.RGB {
		r, g, b, _ := img.At(x, y).RGBA()
		return render.RGB{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8)}
	}
	// bucket 0 (bottom half), column 0: the top color in the middle
	if got := at(10, 24); got != th.G[2] {
		t.Errorf("cell: %v", got)
	}
	if got := at(30, 24); got != render.DefaultUI.Bg {
		t.Errorf("empty cell: %v", got)
	}
	if got := at(10, 8); got != th.G[0] {
		t.Errorf("upper cell: %v", got)
	}
	// the gap between columns and the rounded corner stay dark
	if got := at(20, 8); got == th.G[0] || got == th.G[1] {
		t.Errorf("no gap: %v", got)
	}
	if got := at(0, 0); got == th.G[0] {
		t.Errorf("square corner: %v", got)
	}

	// through the compositor, inline
	w := data.PresetWindow("4h", now)
	px := pixels.New(true, 8, 16)
	ctx := ctxFor(w)
	ctx.Pixels, ctx.OnScreen = px, true
	p, c := draw(t, config.Pane{Type: "heatmap"}, w, []frame.Frame{long(w, []any{0.0, 100.0}, latency)}, 60, 14, ctx)
	if strings.Contains(c.Plain(), "▀") || p.graph.Empty() {
		t.Errorf("pixels drew text cells:\n%s", c.Plain())
	}
}

// TestOptions: bad options are refused.
func TestOptions(t *testing.T) {
	zero := 0
	for _, o := range []Options{{Color: "rainbow"}, {Buckets: &zero}} {
		if o.Check() == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	twelve := 12
	if (&Options{Color: "linear", Buckets: &twelve}).Check() != nil {
		t.Error("good options refused")
	}
}

// TestTheme: another theme recolors the cells.
func TestTheme(t *testing.T) {
	w := data.PresetWindow("4h", now)
	fs := []frame.Frame{long(w, []any{0.0, 100.0}, latency)}
	_, a := draw(t, config.Pane{Type: "heatmap"}, w, fs, 60, 16, ctxFor(w))
	ctx := ctxFor(w)
	ctx.Theme = theme.Named[1]
	_, b := draw(t, config.Pane{Type: "heatmap"}, w, fs, 60, 16, ctx)
	if a.String() == b.String() || a.Plain() != b.Plain() {
		t.Error("theme didn't recolor only")
	}
}

// TestYLabelsSmall (#251): numeric buckets under 1 are labeled distinctly
// at the same decimals (0.05 0.15 0.25, every other row), not 0.1 0.1 0.2.
func TestYLabelsSmall(t *testing.T) {
	var bs []Bucket
	for i := 1; i <= 6; i++ {
		v := float64(i) * 0.05
		bs = append(bs, Bucket{Lo: v, Hi: v + 0.05})
	}
	var got []string
	for _, l := range yLabels(bs, Grid{Numeric: true, Unit: render.UnitCount}, 2, 20) {
		got = append(got, l.text)
	}
	if strings.Join(got, " ") != "0.05 0.15 0.25" {
		t.Errorf("labels: %q", got)
	}
}
