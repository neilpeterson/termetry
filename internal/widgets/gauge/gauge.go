// Package gauge is the gauge widget (#285): each value reduced over the
// window and drawn as an arc from min to max, filled to the value, as
// Grafana's Gauge panel. Threshold markers ring the arc; several values
// draw a grid of gauges.
package gauge

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/widgets"
	"github.com/neilpeterson/termetry/internal/widgets/stat"
)

const (
	// sweep is the arc's half angle in turns: 270° in all, open at the
	// bottom, as Grafana's gauge.
	sweep = 0.375
	// MinRadius is the smallest arc, in columns; below it the pane draws
	// one meter row per value instead.
	MinRadius = 6
	// drop is how far the arc reaches below its center, as a share of the
	// radius (the ends at ±135°).
	drop = 0.70710678
)

// Options are the gauge widget's own settings.
type Options struct {
	// Reduce turns a series into one value, as the stat pane's.
	Reduce stat.Reduce `json:"reduce,omitempty"`
	// Field pins one value: a number field's name, or a split's value.
	Field string `json:"field,omitempty"`
	// ThresholdMarkers draws the thresholds' levels as a thin band around
	// the arc (default true; only with thresholds).
	ThresholdMarkers *bool `json:"thresholdMarkers,omitempty"`
	// ThresholdLabels writes min, the thresholds and max around the arc
	// (default false).
	ThresholdLabels bool `json:"thresholdLabels,omitempty"`
}

var schema = func() json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false,
		"properties": map[string]any{
			"reduce":           map[string]any{"enum": stat.Reductions, "description": "How a series becomes one value: auto (the default) totals sum and count aggregations and takes the last bucket otherwise."},
			"field":            map[string]any{"type": "string", "description": "Show only this number field (or split value); default every one, as a grid of gauges."},
			"thresholdMarkers": map[string]any{"type": "boolean", "description": "A thin band around the arc in the thresholds' colors (default true; only with thresholds)."},
			"thresholdLabels":  map[string]any{"type": "boolean", "description": "Write min, the thresholds and max around the arc (default false)."},
		},
	})
	return b
}()

// Type declares the gauge widget.
var Type = widgets.Type{
	Name:      "gauge",
	Options:   func() any { return &Options{} },
	Schema:    schema,
	Prepare:   prepare.Series,
	Accepts:   stat.Accepts,
	New:       func(spec config.Pane) (widgets.Widget, error) { return New(spec) },
	MinHeight: 7,
	MinWidth:  16,
	Data:      true,
}

// Pane is a gauge pane.
type Pane struct {
	spec    config.Pane
	opt     Options
	results widgets.Results
}

// New builds a gauge widget from the pane's options.
func New(spec config.Pane) (*Pane, error) {
	p := &Pane{spec: spec, results: widgets.Results{}}
	if len(spec.Options) > 0 {
		b, err := json.Marshal(spec.Options)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &p.opt); err != nil {
			return nil, fmt.Errorf("options: %w", err)
		}
	}
	return p, nil
}

func (p *Pane) Key(string) bool         { return false }
func (p *Pane) Mouse(tea.MouseMsg) bool { return false }
func (p *Pane) Hints() []widgets.Hint   { return nil }

// SetData stores a window's frames.
func (p *Pane) SetData(w data.Window, fs []frame.Frame, err error) { p.results.Set(w.Key, fs, err) }

func (p *Pane) markers() bool { return p.opt.ThresholdMarkers == nil || *p.opt.ThresholdMarkers }

// ---------- values ----------

// Gauge is one value and the scale it's drawn on.
type Gauge struct {
	stat.Value
	Lo, Hi float64 // the scale: field min and max, else implied by the unit, else the data's
}

// Frac is where the value sits on the scale, 0..1.
func (g Gauge) Frac() float64 {
	if !g.OK || !(g.Hi > g.Lo) {
		return 0
	}
	return math.Max(0, math.Min(1, (g.V-g.Lo)/(g.Hi-g.Lo)))
}

// Gauges reads frames as gauges, in the data's order (as Grafana's).
// from/to, when set, cut a time series (a zoom preview).
func (p *Pane) Gauges(fs []frame.Frame, from, to time.Time) []Gauge {
	vals := stat.Read(fs, p.spec.Fields, p.opt.Reduce, p.opt.Field, from, to)
	lo, hi := dataRange(vals)
	out := make([]Gauge, len(vals))
	for i, v := range vals {
		out[i] = Gauge{Value: v}
		out[i].Lo, out[i].Hi = Scale(v.Config, lo, hi)
	}
	return out
}

// dataRange is the lowest and highest value in every series loaded (not
// only the reduced ones), as Grafana's automatic min and max, and the
// reduced values too (a total over the range is past every bucket's
// value; Grafana's gauge would pin it full); NaN when there are none.
func dataRange(vals []stat.Value) (lo, hi float64) {
	lo, hi = math.NaN(), math.NaN()
	for _, v := range vals {
		xs := v.Vals
		if v.OK {
			xs = append(xs[:len(xs):len(xs)], v.V)
		}
		for _, x := range xs {
			if math.IsNaN(x) {
				continue
			}
			if math.IsNaN(lo) || x < lo {
				lo = x
			}
			if math.IsNaN(hi) || x > hi {
				hi = x
			}
		}
	}
	return lo, hi
}

// Scale is a gauge's min and max, each first that applies: the field's
// min or max; for percent 0 and 100, and ratio 0 and 1 (a range the
// unit implies, as Grafana's); else the lowest and highest value loaded.
// A scale with no width (one value) runs from 0 to the value.
func Scale(c config.FieldConfig, dlo, dhi float64) (lo, hi float64) {
	lo, hi = dlo, dhi
	switch render.NormalizeUnit(c.Unit) {
	case render.UnitPercent:
		lo, hi = 0, 100
	case render.UnitRatio:
		lo, hi = 0, 1
	}
	if c.Min != nil {
		lo = *c.Min
	}
	if c.Max != nil {
		hi = *c.Max
	}
	if math.IsNaN(lo) || math.IsNaN(hi) {
		return 0, 1
	}
	if !(hi > lo) {
		lo, hi = math.Min(0, lo), math.Max(0, hi)
		if !(hi > lo) {
			hi = lo + 1
		}
	}
	return lo, hi
}

// level is a point's threshold level on the gauge's scale.
func (g Gauge) level(frac float64) widgets.Level {
	return widgets.LevelOf(g.Config, g.Lo+frac*(g.Hi-g.Lo))
}

// ---------- drawing ----------

// current picks the window's frames: its own, else the parent's cut to the
// window (an instant zoom preview).
func (p *Pane) current(ctx widgets.DrawContext) ([]Gauge, widgets.Entry, bool) {
	e, ok := p.results[ctx.Window.Key]
	if ok && e.Frames != nil {
		return p.Gauges(e.Frames, time.Time{}, time.Time{}), e, true
	}
	if ctx.Parent != nil {
		if pe, ok := p.results[ctx.Parent.Key]; ok && pe.Frames != nil {
			return p.Gauges(pe.Frames, ctx.Window.Start, ctx.Window.End), widgets.Entry{}, true
		}
	}
	return nil, e, false
}

// Draw renders the gauges.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	gs, e, have := p.current(ctx)
	in := c.Box(r, widgets.Title(p.spec.Title, ctx.Name()), "")
	widgets.Border(c, r, ctx)
	caption := ctx.Caption()
	defer func() { widgets.Footer(c, r, caption) }()
	if in.W < 4 || in.H < 1 {
		return
	}
	if widgets.Waiting(c, in, ctx, have, e.Err) {
		return
	}
	some := false
	for _, g := range gs {
		some = some || g.OK
	}
	if !some {
		widgets.Center(c, in, "no data for this range", render.Dim)
		return
	}
	area := in
	if e.Err != nil { // a failed refresh keeps the last values, marked
		c.Text(in.X+2, in.Y, render.Clip(widgets.StaleText(e.Err), in.W-4), render.Accent, false)
		area.Y, area.H = area.Y+1, area.H-1
	}
	if area.H < 1 {
		return
	}

	asp := aspect(ctx)
	single := len(gs) == 1
	labels := make([]string, len(gs))
	named := false
	for i, g := range gs {
		labels[i] = stat.TileLabel(g.Value, single)
		named = named || labels[i] != ""
	}
	lay, shown := p.layout(area, gs, named, asp)
	if shown == 0 {
		shown = p.meters(c, area, gs, labels, ctx)
	}
	if more := len(gs) - shown; more > 0 {
		caption = widgets.Title(caption, fmt.Sprintf("+%d more", more))
	}
	if lay.cells == nil {
		return
	}
	gs, labels = gs[:shown], labels[:shown]
	arcs := make([]arc, shown)
	for i, g := range gs {
		arcs[i] = p.arcOf(g, lay.cells[i], area, named, asp, ctx)
	}
	vals := make([]center, shown)
	for i, g := range gs {
		vals[i] = centerOf(g, ctx)
	}
	drawn := false
	if ctx.Pixels != nil && ctx.Pixels.Enabled {
		drawn = drawImage(c, ctx, area, asp, arcs, vals)
	}
	if !drawn {
		render.Supersample(c, area, render.Bg, func(x, y float64) (render.RGB, float64) {
			return paint(arcs, x, y*asp, 0.2)
		})
	}
	for i, g := range gs {
		p.text(c, g, labels[i], lay.cells[i], arcs[i], area, asp, ctx, drawn && vals[i].Num != "")
	}
}

// aspect is a half-block pixel's height over its width: 1 when cells are
// twice as tall as wide (or their size is unknown), as the pie's.
func aspect(ctx widgets.DrawContext) float64 {
	if ctx.Pixels == nil || ctx.Pixels.CellW <= 0 || ctx.Pixels.CellH <= 0 {
		return 1
	}
	a := float64(ctx.Pixels.CellH) / 2 / float64(ctx.Pixels.CellW)
	return math.Max(0.6, math.Min(1.6, a))
}

// grid is where the gauges go: one cell each, in rows.
type grid struct {
	cells  []render.Rect
	radius float64
}

// layout lays out as many gauges as fit at MinRadius, in the columns and
// rows that make them biggest (Grafana's auto orientation: side by side
// when wide, stacked when tall, rows and columns when there are many).
// shown 0 means even one doesn't fit.
func (p *Pane) layout(area render.Rect, gs []Gauge, named bool, asp float64) (grid, int) {
	for n := len(gs); n > 0; n-- {
		best := grid{}
		for cols := 1; cols <= n; cols++ {
			rows := (n + cols - 1) / cols
			if area.H/rows < 3 || area.W/cols < 2*MinRadius {
				continue
			}
			cells := make([]render.Rect, n)
			for i := range cells {
				row, col := i/cols, i%cols
				// the last row's gauges are centered under the others
				inRow := min(cols, n-row*cols)
				x0 := area.X + area.W*col/cols + (cols-inRow)*area.W/cols/2
				x1 := area.X + area.W*(col+1)/cols + (cols-inRow)*area.W/cols/2
				y0, y1 := area.Y+area.H*row/rows, area.Y+area.H*(row+1)/rows
				cells[i] = render.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			}
			rad := math.Inf(1)
			for _, cell := range cells {
				rad = math.Min(rad, p.radius(cell, named, asp))
			}
			if rad > best.radius {
				best = grid{cells: cells, radius: rad}
			}
		}
		if best.radius >= MinRadius {
			return best, n
		}
	}
	return grid{}, 0
}

// labelRoom is the columns a threshold label takes beside the arc.
const labelRoom = 5

// radius is the biggest arc a cell holds, in columns: under the name row
// (when any gauge has a name), with room for threshold labels.
func (p *Pane) radius(cell render.Rect, named bool, asp float64) float64 {
	w, h := float64(cell.W-2), float64(cell.H)
	if named {
		h--
	}
	if p.opt.ThresholdLabels {
		w -= 2 * labelRoom
		h -= 2 // a row above the arc and one below
	}
	return math.Min(w/2, h*2*asp/(1+drop))
}

// arc is one gauge's shape, in columns from the area's top left (y scaled
// to columns by the cell aspect).
type arc struct {
	cx, cy float64
	r      float64 // the outer radius, markers included
	ro, ri float64 // the value ring
	bo, bi float64 // the markers band (0 = none)
	frac   float64
	fill   func(t float64) render.RGB // the value's color at t along the arc
	band   func(t float64) render.RGB
	track  render.RGB // the ring past the value
}

// arcOf places g's arc in its cell.
func (p *Pane) arcOf(g Gauge, cell, area render.Rect, named bool, asp float64, ctx widgets.DrawContext) arc {
	rad := p.radius(cell, named, asp)
	top := float64(cell.Y-area.Y) * 2 * asp
	h := float64(cell.H) * 2 * asp
	if named {
		top += 2 * asp
		h -= 2 * asp
	}
	if p.opt.ThresholdLabels {
		top += 2 * asp
		h -= 4 * asp
	}
	a := arc{cx: float64(cell.X-area.X) + float64(cell.W)/2, r: rad, frac: g.Frac()}
	a.cy = top + rad + math.Max(0, h-rad*(1+drop))/2
	// Grafana's proportions: the ring is about a third of the radius
	// (less with labels), the markers a fifth of the ring, set off by a
	// hairline gap
	ring := 0.36 * rad
	if p.opt.ThresholdLabels {
		ring = 0.26 * rad
	}
	a.ro = rad
	if p.markers() && thresholds(g.Config) {
		// in text, at least a pixel and a half of band and a whole one of
		// gap, so the band reads as its own colors
		bw, gap := ring/5, 0.05*rad
		if ctx.Pixels == nil || !ctx.Pixels.Enabled {
			bw, gap = math.Max(bw, 1.5), math.Max(gap, 1)
		}
		a.bo, a.bi = rad, rad-bw
		a.ro = a.bi - gap
	}
	a.ri = a.ro - ring
	a.fill, a.track = fillColor(g, ctx), render.Border
	a.band = func(t float64) render.RGB {
		switch g.level(t) {
		case widgets.Critical:
			return render.StatusError
		case widgets.Warn:
			return render.StatusWarn
		}
		return render.StatusOK
	}
	return a
}

// thresholds reports whether a field has a warn or critical threshold.
func thresholds(c config.FieldConfig) bool {
	t := c.Thresholds
	return t != nil && (t.Warn != nil || t.Critical != nil)
}

// fillColor is the value's color along the arc: at warn or critical the
// status color, flat (Grafana colors the gauge by its threshold); else the
// field's named color; else the theme's gradient along the arc, as a
// meter's.
func fillColor(g Gauge, ctx widgets.DrawContext) func(float64) render.RGB {
	if g.OK {
		if col, ok := widgets.LevelColor(widgets.LevelOf(g.Config, g.V)); ok {
			return func(float64) render.RGB { return col }
		}
	}
	if col, ok := widgets.NamedColor(g.Config.Color); ok {
		return func(float64) render.RGB { return col }
	}
	grad := ctx.Theme.G
	return func(t float64) render.RGB { return grad.At(t) }
}

// paint is the color and coverage at (x, y) over every arc, in columns; aa
// is the width of an anti-aliased edge.
func paint(arcs []arc, x, y, aa float64) (render.RGB, float64) {
	cover := func(d float64) float64 { return math.Max(0, math.Min(1, d/aa+0.5)) }
	for _, a := range arcs {
		dx, dy := x-a.cx, y-a.cy
		r := math.Hypot(dx, dy)
		if r > a.r+aa || r < a.ri-aa {
			continue
		}
		turn := math.Atan2(dx, -dy) / (2 * math.Pi) // clockwise from the top, -0.5..0.5
		end := (sweep - math.Abs(turn)) * 2 * math.Pi * r
		if end < -aa {
			continue
		}
		t := (turn + sweep) / (2 * sweep)
		if r >= a.ri-aa && r <= a.ro+aa {
			on := cover((a.frac - t) * 2 * sweep * 2 * math.Pi * r)
			if a.frac <= 0 {
				on = 0
			}
			col := render.Lerp(a.track, a.fill(math.Min(t, a.frac)), on)
			return col, cover(math.Min(math.Min(r-a.ri, a.ro-r), end))
		}
		if a.bo > 0 && r >= a.bi-aa {
			return a.band(t), cover(math.Min(math.Min(r-a.bi, a.bo-r), end))
		}
	}
	return render.RGB{}, 0
}

// drawImage draws the arcs as one real image over the area; false while it
// isn't ready (the text arcs are drawn meanwhile).
func drawImage(c *render.Canvas, ctx widgets.DrawContext, area render.Rect, asp float64, arcs []arc, vals []center) bool {
	h := fnv.New64a()
	fmt.Fprint(h, "gauge", asp, vals)
	for _, a := range arcs {
		fmt.Fprint(h, a.cx, a.cy, a.r, a.ro, a.ri, a.bo, a.bi, a.frac, a.track)
		for i := 0; i <= 16; i++ {
			fmt.Fprint(h, a.fill(float64(i)/16), a.band(float64(i)/16))
		}
	}
	cols, rows := float64(area.W), float64(area.H)*2*asp
	ui := render.CurrentUI() // taken now: the closure runs in the background (#266)
	return ctx.Pixels.Image(c, ctx.ID, area, h.Sum64(), func(W, H int, s float64) image.Image {
		buf := pixels.NewBuffer(W, H, ui.Bg)
		kx, ky := float64(W)/cols, float64(H)/rows
		for py := 0; py < H; py++ {
			for px := 0; px < W; px++ {
				col, cov := paint(arcs, (float64(px)+0.5)/kx, (float64(py)+0.5)/ky, 1/kx)
				if cov > 0 {
					buf.Blend(px, py, col, cov)
				}
			}
		}
		for i, v := range vals {
			v.draw(buf, arcs[i], kx, ky)
		}
		return buf.Image()
	}, ctx.OnScreen)
}

// text writes a gauge's name above it, its value in the middle and, with
// thresholdLabels, min, the thresholds and max around it.
func (p *Pane) text(c *render.Canvas, g Gauge, label string, cell render.Rect, a arc, area render.Rect, asp float64, ctx widgets.DrawContext, imaged bool) {
	if label != "" {
		// right above the arc (and its top threshold label), so a name
		// stays with its gauge in a tall cell
		y := area.Y + int(math.Floor((a.cy-a.r)/(2*asp))) - 1
		if p.opt.ThresholdLabels {
			y--
		}
		l := render.Clip(label, cell.W-2)
		c.Text(cell.X+max(1, (cell.W-render.Width(l))/2), max(cell.Y, y), l, render.Dim, false)
	}
	cx := area.X + int(math.Round(a.cx))
	cy := area.Y + int(a.cy/(2*asp))
	room := int(2*a.ri) - 2 // the hole's width
	num, unit := stat.Split(widgets.Format(g.Config, g.V))
	if !g.OK {
		num, unit = "–", ""
	}
	lvl := widgets.LevelOf(g.Config, g.V)
	if !g.OK {
		lvl = widgets.NoLevel
	}
	if !imaged { // in pixels the value is in the gauge's image
		p.value(c, g, num, unit, lvl, cx, cy, room, a, asp, ctx)
	}
	if !p.opt.ThresholdLabels {
		return
	}
	marks := []float64{g.Lo}
	if t := g.Config.Thresholds; t != nil {
		for _, v := range []*float64{t.Warn, t.Critical} {
			if v != nil && *v > g.Lo && *v < g.Hi {
				marks = append(marks, *v)
			}
		}
	}
	marks = append(marks, g.Hi)
	var taken []render.Rect
	for _, v := range marks {
		t := (v - g.Lo) / (g.Hi - g.Lo)
		turn := (t*2 - 1) * sweep * 2 * math.Pi
		r := a.r + 1
		x := float64(area.X) + a.cx + r*math.Sin(turn)
		y := area.Y + int(math.Round((a.cy-r*math.Cos(turn))/(2*asp)-0.5))
		s := shortValue(g.Config, v)
		w := render.Width(s)
		var x0 int
		switch s := math.Sin(turn); {
		case s < -0.3:
			x0 = int(math.Round(x)) - w
		case s > 0.3:
			x0 = int(math.Round(x)) + 1
		default:
			x0 = int(math.Round(x - float64(w)/2))
		}
		box := render.Rect{X: x0 - 1, Y: y, W: w + 2, H: 1}
		if !cell.Contains(x0, y) || !cell.Contains(x0+w-1, y) || overlaps(box, taken) {
			continue
		}
		taken = append(taken, box)
		c.Text(x0, y, s, render.Dim, false)
	}
}

// value writes a gauge's value as text in the arc's hole: big digits when
// they fit, else a line.
func (p *Pane) value(c *render.Canvas, g Gauge, num, unit string, lvl widgets.Level, cx, cy, room int, a arc, asp float64, ctx widgets.DrawContext) {
	big := stat.BigWidth(num)
	if unit != "" {
		big += 1 + render.Width(unit)
	}
	// the big digits are 3 rows: the hole is narrower at their top and
	// bottom rows than at its middle
	dy := 1.5 * 2 * asp
	bigRoom := int(2*math.Sqrt(math.Max(0, a.ri*a.ri-dy*dy))) - 2
	if num != "" && big <= bigRoom && a.ri/(2*asp) >= 2.5 {
		x := cx - big/2
		stat.DrawBig(c, x, cy-1, num, ctx, lvl)
		if unit != "" {
			c.Text(x+stat.BigWidth(num)+1, cy+1, unit, render.Dim, false)
		}
	} else {
		val := widgets.Format(g.Config, g.V)
		if !g.OK {
			val = "–"
		}
		col := ctx.Theme.G.At(0.85)
		if c2, ok := widgets.LevelColor(lvl); ok {
			col = c2
		}
		val = render.Clip(val, max(room, 3))
		c.Text(cx-render.Width(val)/2, cy, val, col, true)
	}
}

// shortValue is a threshold label: the value by its field's unit, without
// a space before the unit when that keeps it short.
func shortValue(c config.FieldConfig, v float64) string {
	return strings.ReplaceAll(widgets.Format(c, v), " ", "")
}

func overlaps(b render.Rect, taken []render.Rect) bool {
	for _, t := range taken {
		if b.Y == t.Y && b.X < t.X+t.W && t.X < b.X+b.W {
			return true
		}
	}
	return false
}

// meters is the fallback when not even one arc fits: one row per value,
// its name dim, a meter on its scale and the value bright, as a table's
// meter column. It returns how many rows it drew.
func (p *Pane) meters(c *render.Canvas, area render.Rect, gs []Gauge, labels []string, ctx widgets.DrawContext) int {
	n := min(len(gs), area.H)
	lw := 0
	for _, l := range labels[:n] {
		lw = max(lw, render.Width(l))
	}
	lw = min(lw, area.W/3)
	vw := 0
	vals := make([]string, n)
	for i, g := range gs[:n] {
		vals[i] = "–"
		if g.OK {
			vals[i] = widgets.Format(g.Config, g.V)
		}
		vw = max(vw, render.Width(vals[i]))
	}
	y := area.Y + max(0, (area.H-n)/2)
	for i, g := range gs[:n] {
		x := area.X + 1
		if lw > 0 {
			c.Text(x, y+i, render.Clip(labels[i], lw), render.Dim, false)
			x += lw + 2
		}
		mw := area.X + area.W - 1 - vw - 1 - x
		if mw >= 3 {
			grad := ctx.Theme.G
			if col, ok := widgets.LevelColor(widgets.LevelOf(g.Config, g.V)); ok && g.OK {
				grad = render.Flat(col)
			} else if col, ok := widgets.NamedColor(g.Config.Color); ok {
				grad = render.Flat(col)
			}
			c.Meter(x, y+i, mw, g.Frac(), grad)
			x += mw + 1
		}
		c.Text(x+vw-render.Width(vals[i]), y+i, vals[i], render.Title, true)
	}
	return n
}
