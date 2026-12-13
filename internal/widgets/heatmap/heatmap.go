// Package heatmap is the heatmap widget: a distribution over time (counts
// per time bucket and value bucket), read from a metrics split or a long
// KQL frame, drawn as half-block cells or, in pixels, as crisp rounded
// cells.
package heatmap

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

const (
	// DefaultBuckets is the most bucket rows before neighbors merge.
	DefaultBuckets = 24
	// narrow is the pane width under which the y labels drop.
	narrow = 40
	// maxLabel is the widest y label.
	maxLabel = 12
	// keyCells is the color key's width in the legend row.
	keyCells = 8
)

// Options are the heatmap widget's own settings.
type Options struct {
	// Color is log (the default) or linear.
	Color string `yaml:"color" json:"color"`
	// Buckets is the most bucket rows (default 24); neighboring buckets
	// merge above it.
	Buckets *int `yaml:"buckets" json:"buckets"`
}

// Type declares the heatmap widget.
var Type = widgets.Type{
	Name:    "heatmap",
	Options: func() any { return &Options{} },
	Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
		`"color":{"enum":["log","linear"],"description":"color scale: log (default) or linear"},` +
		`"buckets":{"type":"integer","minimum":1,"description":"most bucket rows (default 24); neighboring buckets merge above it"}}}`),
	Accepts:   Accepts,
	New:       New,
	MinHeight: 10,
	MinWidth:  32,
	Data:      true,
}

// Check rejects an unknown color scale or a bucket count under 1.
func (o *Options) Check() error {
	switch o.Color {
	case "", "log", "linear":
	default:
		return fmt.Errorf("color %q: use log or linear", o.Color)
	}
	if o.Buckets != nil && *o.Buckets < 1 {
		return fmt.Errorf("buckets %d: use 1 or more", *o.Buckets)
	}
	return nil
}

// Pane is a heatmap.
type Pane struct {
	spec    config.Pane
	opts    Options
	buckets int // the most bucket rows
	results widgets.Results
	windows map[string]data.Window
	conv    map[string]converted

	graph render.Rect
	tm    chart.Time // the drawn columns' times (Grain = one column)
	mouse struct {
		x, y int
		on   bool
	}
}

type converted struct {
	from *frame.Frame
	g    Grid
}

// New builds a heatmap widget from a pane.
func New(spec config.Pane) (widgets.Widget, error) {
	var o Options
	if len(spec.Options) > 0 {
		b, err := json.Marshal(spec.Options)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &o); err != nil {
			return nil, err
		}
	}
	if o.Color == "" {
		o.Color = "log"
	}
	n := DefaultBuckets
	if o.Buckets != nil && *o.Buckets > 0 {
		n = *o.Buckets
	}
	return &Pane{spec: spec, opts: o, buckets: n, results: widgets.Results{},
		windows: map[string]data.Window{}, conv: map[string]converted{}}, nil
}

func (p *Pane) Key(string) bool       { return false }
func (p *Pane) Hints() []widgets.Hint { return nil }

// Graph is the plot area from the last Draw.
func (p *Pane) Graph() render.Rect { return p.graph }

// TimeAt maps a position across the plot to a time: columns are time
// buckets, so 0 is the first one's start and 1 the last one's end.
func (p *Pane) TimeAt(f float64) (time.Time, bool) {
	if p.tm.N == 0 {
		return time.Time{}, false
	}
	return p.tm.Start.Add(time.Duration(f * float64(time.Duration(p.tm.N)*p.tm.Grain))), true
}

// Mouse tracks the hover (for the bucket under the pointer).
func (p *Pane) Mouse(m tea.MouseMsg) bool {
	if m.Action == tea.MouseActionMotion {
		p.mouse.x, p.mouse.y, p.mouse.on = m.X, m.Y, true
	}
	return false
}

// SetData stores a window's frames.
func (p *Pane) SetData(w data.Window, fs []frame.Frame, err error) {
	p.windows[w.Key] = w
	p.results.Set(w.Key, fs, err)
}

// Has reports whether the pane has data for window key k.
func (p *Pane) Has(k string) bool { e, ok := p.results[k]; return ok && e.Frames != nil }

// read is window k's frames as a grid (read once per fetch).
func (p *Pane) read(k string, fs []frame.Frame) Grid {
	var from *frame.Frame
	if len(fs) > 0 {
		from = &fs[0]
	}
	if c, ok := p.conv[k]; ok && c.from == from {
		return c.g
	}
	g, _ := Read(fs, p.windows[k].Start, p.spec.Fields)
	p.conv[k] = converted{from, g}
	return g
}

// grid picks the data for the window: its own, else the parent's sliced
// (a zoom's instant preview).
func (p *Pane) grid(ctx widgets.DrawContext) (Grid, widgets.Entry, bool) {
	e, ok := p.results[ctx.Window.Key]
	if ok && e.Frames != nil {
		return p.read(ctx.Window.Key, e.Frames), e, true
	}
	if ctx.Parent != nil {
		if pe, ok := p.results[ctx.Parent.Key]; ok && pe.Frames != nil {
			return p.read(ctx.Parent.Key, pe.Frames).Slice(ctx.Window.Start, ctx.Window.End), widgets.Entry{}, true
		}
	}
	return Grid{}, e, false
}

// Draw renders the legend, the cells, the y labels, the time axis and the
// hover overlay.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	in := c.Box(r, widgets.Title(p.spec.Title, ctx.Name()), p.caption(ctx))
	widgets.Border(c, r, ctx)
	p.graph, p.tm = render.Rect{}, chart.Time{}

	g, e, ok := p.grid(ctx)
	if widgets.Waiting(c, in, ctx, ok, e.Err) {
		return
	}
	total := 0.0
	for _, b := range g.Buckets {
		total += b.Total
	}
	if g.N == 0 || len(g.Buckets) == 0 {
		widgets.Center(c, in, "no data for this range", render.Dim)
		return
	}

	// like a line pane: three blank columns each side; a blank row under
	// the title, the legend, a blank row, the chart, a blank row and the
	// time axis; a short pane drops the blank rows
	side := 3
	labels := r.W >= narrow
	legendY := in.Y + 1
	top, bottom := in.Y+3, in.Y+in.H-2 // the chart's rows [top, bottom)
	axisY := in.Y + in.H - 1
	if in.H < 12 {
		legendY, top, bottom = in.Y, in.Y+1, in.Y+in.H-1
	}
	rows := bottom - top
	if rows < 1 || in.W-2*side < 4 {
		return
	}

	// buckets per row half: at most opts.Buckets rows, at most two per
	// text row; each bucket gets the same number of half rows
	maxB := min(p.buckets, 2*rows)
	probe := g.Fit(maxB, 1)
	half := max(1, 2*rows/len(probe.Buckets))
	// the buckets sit on the time axis; rows they don't need stay blank
	used := min(rows, (len(probe.Buckets)*half+1)/2)
	top, rows = bottom-used, used

	// y labels: the bucket starting at a row's bottom half
	lw := 0
	var ylabels []ylabel
	if labels {
		ylabels = yLabels(probe.Buckets, g, half, rows)
		for _, l := range ylabels {
			lw = max(lw, render.Width(l.text))
		}
		lw = min(lw, maxLabel)
	}
	x0 := in.X + side
	if lw > 0 {
		x0 += lw + 2
	}
	gr := render.Rect{X: x0, Y: top, W: in.X + in.W - side - x0, H: rows}
	if gr.W < 4 {
		return
	}
	v := g.Fit(maxB, gr.W)
	p.graph = gr
	p.tm = chart.Time{Start: g.Start, Grain: time.Duration(v.K) * g.Grain, N: v.M}

	lo, hi := p.scale(g, v)
	col := func(x float64) render.RGB { return Color(ctx.Theme, p.frac(x, lo, hi), x <= 0) }

	// legend: the total, and the color key on the right
	if e.Err != nil {
		c.Text(in.X+side, legendY+1, render.Clip(widgets.StaleText(e.Err), in.W-2*side), render.Accent, false)
	}
	p.legend(c, in, legendY, side, total, g, lo, hi, ctx)

	for _, l := range ylabels {
		c.RightText(gr.X-2, gr.Y+gr.H-1-l.row, render.Clip(l.text, lw), render.Dim, false)
	}

	pix := ctx.Pixels != nil && ctx.Pixels.Enabled
	drawn := false
	if pix {
		drawn = p.image(c, ctx, gr, v, half, lo, hi)
	}
	if !drawn {
		cells(c, gr, v, half, col)
	}
	chart.TimeAxis(c, gr, axisY, in.X+in.W-1, chart.Time{Start: g.Start, Grain: p.tm.Grain, N: v.M + 1})

	if ctx.Drag != nil {
		chart.Selection(c, gr, ctx.Drag[0], ctx.Drag[1], chart.Time{Start: g.Start, Grain: p.tm.Grain, N: v.M + 1}, ctx.Theme.G[0])
	} else if ctx.Hover >= 0 && ctx.Inspect {
		box := p.overlay(c, gr, ctx.Hover, g, v, half, pix, drawn)
		if pix && ctx.Occlude != nil && !box.Empty() {
			ctx.Occlude(box)
		}
	}
}

// scale is the color range: 0 to the largest cell; the count field's
// min and max pin it.
func (p *Pane) scale(g Grid, v View) (lo, hi float64) {
	lo, hi = 0, v.Max
	if g.Count.Min != nil {
		lo = *g.Count.Min
	}
	if g.Count.Max != nil {
		hi = *g.Count.Max
	}
	if !(hi > lo) {
		hi = lo + 1
	}
	return lo, hi
}

// frac is where a count sits on the color scale, 0..1: log (the default)
// or linear.
func (p *Pane) frac(x, lo, hi float64) float64 {
	return Frac(p.opts.Color, x, lo, hi)
}

// Frac is where count x sits between lo and hi, 0..1, on a log or linear
// scale (clamped).
func Frac(scale string, x, lo, hi float64) float64 {
	if !(hi > lo) || math.IsNaN(x) {
		return 0
	}
	d := math.Max(0, x-lo)
	var f float64
	if scale == "linear" {
		f = d / (hi - lo)
	} else {
		f = math.Log1p(d) / math.Log1p(hi-lo)
	}
	return math.Max(0, math.Min(1, f))
}

// Color is a cell's color: the background for an empty cell, else from the
// theme's bottom color, faint, through its middle to its top color at f=1.
func Color(t theme.Theme, f float64, empty bool) render.RGB {
	if empty {
		return render.Bg
	}
	faint := render.Lerp(render.Bg, t.G[0], 0.3)
	// The explicit float64 conversions stop arm64 fusing multiply and add.
	switch {
	case f < 1.0/3:
		return render.Lerp(faint, t.G[0], float64(3*f))
	case f < 2.0/3:
		return render.Lerp(t.G[0], t.G[1], float64(3*f)-1)
	}
	return render.Lerp(t.G[1], t.G[2], float64(3*f)-2)
}

// bucketAt is the bucket drawn at half row h (from the bottom), or -1.
func bucketAt(v View, h, half int) int {
	if i := h / half; i < len(v.Buckets) {
		return i
	}
	return -1
}

// colAt is the column drawn at cell x of a w-wide plot.
func colAt(v View, x, w int) int {
	return min(v.M-1, int(float64(float64(x)+0.5)*float64(v.M)/float64(w)))
}

// cells draws the plot in half blocks: ▀ with the upper bucket as the
// foreground and the lower as the background.
func cells(c *render.Canvas, gr render.Rect, v View, half int, col func(float64) render.RGB) {
	for x := 0; x < gr.W; x++ {
		j := colAt(v, x, gr.W)
		for row := 0; row < gr.H; row++ {
			y := gr.Y + gr.H - 1 - row
			lo, up := bucketAt(v, 2*row, half), bucketAt(v, 2*row+1, half)
			bot, topc := render.Bg, render.Bg
			if lo >= 0 {
				bot = col(v.Buckets[lo].Vals[j])
			}
			if up >= 0 {
				topc = col(v.Buckets[up].Vals[j])
			}
			if bot == render.Bg && topc == render.Bg {
				c.Set(gr.X+x, y, ' ', render.Text, false)
				c.Paint(gr.X+x, y, render.Bg)
				continue
			}
			c.Set(gr.X+x, y, '▀', topc, false)
			c.Paint(gr.X+x, y, bot)
		}
	}
}

type ylabel struct {
	row  int // from the bottom
	text string
}

// yLabels labels the rows where a bucket starts: numeric buckets with
// their lower end (every other row at most), text buckets with their name.
func yLabels(bs []Bucket, g Grid, half, rows int) []ylabel {
	var out []ylabel
	var nums []string
	if g.Numeric { // one scale and decimals for every label, as a line's axis (#251)
		los := make([]float64, len(bs))
		for i, b := range bs {
			los[i] = b.Lo
		}
		nums = render.AxisLabels(los, g.Unit, -1)
	}
	lastRow := -2
	for i, b := range bs {
		h := i * half
		row := h / 2
		if row >= rows {
			break
		}
		if h%2 == 1 && half == 1 && g.Numeric {
			continue // the upper half of a row: its lower bucket labels it
		}
		if row == lastRow || (g.Numeric && row-lastRow < 2) {
			continue
		}
		text := b.Label
		if g.Numeric {
			text = nums[i]
		}
		out = append(out, ylabel{row, text})
		lastRow = row
	}
	return out
}

// legend writes the total on the left and the color key on the right: the
// scale, its low end, a gradient of cells and its high end.
func (p *Pane) legend(c *render.Canvas, in render.Rect, y, side int, total float64, g Grid, lo, hi float64, ctx widgets.DrawContext) {
	t := ctx.Theme
	hiS, loS := widgets.Format(g.Count, hi), widgets.Format(g.Count, lo)
	keyW := render.Width(p.opts.Color) + 2 + render.Width(loS) + 1 + keyCells + 1 + render.Width(hiS)
	x := in.X + in.W - side - keyW
	tot := widgets.Format(g.Count, total)
	if in.X+side+render.Width(tot)+8 < x {
		entries := []chart.LegendEntry{{Label: "total", Value: tot, Color: t.G[2]}}
		_, spans := chart.LegendSpans(c, in.X+side, y, x-2, entries)
		if ctx.Pixels != nil && ctx.Pixels.Enabled {
			ctx.Pixels.Swatches(c, ctx.ID, widgets.LegendSwatches(entries, spans), ctx.OnScreen)
		}
	}
	if x < in.X+side {
		return
	}
	x = c.Text(x, y, p.opts.Color, render.Dim, false) + 2
	x = c.Text(x, y, loS, render.Dim, false) + 1
	for i := 0; i < keyCells; i++ {
		c.Set(x+i, y, '█', Color(t, float64(i+1)/keyCells, false), false)
	}
	c.Text(x+keyCells+1, y, hiS, render.Title, true)
}

// overlay draws the shared crosshair at frac and a tooltip: the column's
// time, the bucket range and count under the pointer (else the column's
// total) and the grain. It returns the tooltip's rectangle.
func (p *Pane) overlay(c *render.Canvas, gr render.Rect, frac float64, g Grid, v View, half int, pix, drawn bool) render.Rect {
	if v.M == 0 || gr.W <= 0 {
		return render.Rect{}
	}
	cx := gr.X + min(gr.W-1, int(frac*float64(gr.W)))
	j := colAt(v, cx-gr.X, gr.W)
	for y := gr.Y; y < gr.Y+gr.H; y++ {
		cell := c.At(cx, y)
		if cell == nil {
			continue
		}
		if cell.Ch == ' ' || (pix && drawn) {
			cell.Ch, cell.FG = '│', render.Cross
			continue
		}
		// a filled cell: lighten it so the column reads as the crosshair
		cell.FG = render.Lerp(cell.FG, render.Title, 0.3)
		cell.BG = render.Lerp(cell.BG, render.Title, 0.12)
	}

	when := g.Start.Add(time.Duration(j) * p.tm.Grain).Local().Format("Mon Jan 2  3:04 PM")
	var rows [][2]string
	if p.mouse.on && gr.Contains(p.mouse.x, p.mouse.y) {
		row := gr.Y + gr.H - 1 - p.mouse.y
		for _, h := range []int{2*row + 1, 2 * row} {
			i := bucketAt(v, h, half)
			if i < 0 || (len(rows) > 0 && rows[len(rows)-1][0] == rangeLabel(v.Buckets[i], g)) {
				continue
			}
			rows = append(rows, [2]string{rangeLabel(v.Buckets[i], g), widgets.Format(g.Count, v.Buckets[i].Vals[j])})
		}
	}
	if len(rows) == 0 {
		t := 0.0
		for _, b := range v.Buckets {
			t += b.Vals[j]
		}
		rows = append(rows, [2]string{"total", widgets.Format(g.Count, t)})
	}
	return chart.Tip(c, gr, cx, gr.Y, when, rows, nil, p.tm.Grain)
}

// rangeLabel is a bucket for the tooltip: a numeric range (100 – 200 ms)
// or its name.
func rangeLabel(b Bucket, g Grid) string {
	if !g.Numeric {
		return b.Label
	}
	if b.Hi > b.Lo {
		return render.AxisValue(b.Lo, g.Unit) + " – " + render.AxisValue(b.Hi, g.Unit)
	}
	return render.AxisValue(b.Lo, g.Unit)
}

// image places the cells as a pixels image over the plot; false while it
// isn't ready (text cells are drawn meanwhile).
func (p *Pane) image(c *render.Canvas, ctx widgets.DrawContext, gr render.Rect, v View, half int, lo, hi float64) bool {
	cols := make([][]render.RGB, len(v.Buckets))
	h := fnv.New64a()
	fmt.Fprint(h, "heatmap", gr.H, half, v.M)
	for i, b := range v.Buckets {
		cols[i] = make([]render.RGB, v.M)
		for j, x := range b.Vals {
			cols[i][j] = Color(ctx.Theme, p.frac(x, lo, hi), x <= 0)
			fmt.Fprint(h, cols[i][j])
		}
	}
	return ctx.Pixels.Image(c, ctx.ID, gr, h.Sum64(), Raster(cols, half, gr.H), ctx.OnScreen)
}

// Raster draws cells over a plot rows cell rows tall: cols[i][j] is bucket
// i's (from the bottom) color in column j, each bucket half half rows tall.
// Cells are crisp, with 1-pixel gaps and lightly rounded corners, no blur;
// empty cells (the background color) are left out.
func Raster(cols [][]render.RGB, half, rows int) pixels.Raster {
	ui := render.CurrentUI() // taken now: the closure runs in the background (#266)
	return func(W, H int, s float64) image.Image {
		buf := pixels.NewBuffer(W, H, ui.Bg)
		if len(cols) == 0 || len(cols[0]) == 0 {
			return buf.Image()
		}
		m := len(cols[0])
		cw := float64(W) / float64(m)
		bh := float64(half) * float64(H) / float64(2*rows)
		rad := math.Min(1.5*s, math.Min(cw, bh)/4)
		for i, row := range cols {
			y1 := float64(H) - float64(i)*bh
			y0 := y1 - bh
			for j, col := range row {
				if col == ui.Bg {
					continue
				}
				x0 := float64(j) * cw
				q := pixels.RoundRect{X0: x0 + 0.5, Y0: y0 + 0.5, X1: x0 + cw - 0.5, Y1: y1 - 0.5, R: rad}
				buf.Fill(q, func(int) render.RGB { return col }, 0, 0)
			}
		}
		return buf.Image()
	}
}

// caption is the queries' captions, ending "(truncated)" when a query hit
// its row cap.
func (p *Pane) caption(ctx widgets.DrawContext) string { return widgets.CappedCaption(ctx, p.results) }

// The heatmap's optional capabilities.
var _ widgets.Chart = (*Pane)(nil)
