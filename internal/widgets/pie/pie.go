// Package pie is the pie widget: shares by category, read from the same
// frames as bar (a table frame or a time series), drawn as a donut (the
// default, with the total in the center) or a full pie, with a legend
// beside or below it. Text styles draw the circle as supersampled
// half-block pixels; pixels draws a real anti-aliased image.
package pie

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

const (
	// DefaultLimit is how many slices show before the rest are summed into
	// "other".
	DefaultLimit = 5
	// MinRows is the fewest rows the circle is drawn in; below it the pane
	// shows a one-row stacked bar instead.
	MinRows = 6
	// narrow is the content width under which the legend drops labels.
	narrow = 40
	// hole is the donut's inner radius as a share of the outer one.
	hole = 0.58
	// minWedge is the smallest slice, in turns (2°).
	minWedge = 2.0 / 360
)

// ErrNegative is why a pie can't show data with a negative value.
var ErrNegative = errors.New("a pie can't show negative values")

// Options are the pie widget's own settings.
type Options struct {
	// Shape is donut (the default, with the total in the center) or pie.
	Shape string `yaml:"shape" json:"shape"`
	// Limit is how many slices show (2–8, default 5); the rest are summed
	// into a muted "other" slice.
	Limit int `yaml:"limit" json:"limit"`
}

// Type declares the pie widget.
var Type = widgets.Type{
	Name:    "pie",
	Options: func() any { return &Options{} },
	Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
		`"shape":{"enum":["donut","pie"],"description":"donut (default, the total in the center) or pie"},` +
		`"limit":{"type":"integer","minimum":2,"maximum":8,"description":"most slices shown (default 5); the rest are summed into an other slice"}}}`),
	Prepare:   prepare.Series,
	Accepts:   Accepts,
	Lint:      widgets.LintCategories,
	New:       New,
	MinHeight: 10,
	MinWidth:  32,
	Data:      true,
}

// Accepts takes frames the category reader can read, with no negative
// value.
func Accepts(fs []frame.Frame) error {
	cs, err := widgets.ReadCategories(fs, nil)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.Value < 0 {
			return ErrNegative
		}
	}
	return nil
}

// Check rejects a shape or limit out of range (config validation).
func (o *Options) Check() error {
	switch o.Shape {
	case "", "donut", "pie":
	default:
		return fmt.Errorf("shape %q: use donut or pie", o.Shape)
	}
	if o.Limit != 0 && (o.Limit < 2 || o.Limit > 8) {
		return fmt.Errorf("limit %d: use 2–8", o.Limit)
	}
	return nil
}

// Pane is a pie chart.
type Pane struct {
	// colors keeps each category's palette color for the session (#111).
	colors  widgets.Colors
	spec    config.Pane
	opts    Options
	results widgets.Results

	// from the last draw, for hover
	circle render.Rect // the circle's cells (empty in the bar fallback)
	geo    geometry
	strip  render.Rect // the stacked bar's cells (the fallback)
	slices []widgets.Category
	total  float64
	mouse  struct {
		x, y int
		on   bool
	}
}

// New builds a pie widget from a pane.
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
	if o.Shape == "" {
		o.Shape = "donut"
	}
	if o.Limit <= 0 {
		o.Limit = DefaultLimit
	}
	return &Pane{spec: spec, opts: o, results: widgets.Results{}}, nil
}

// SetData stores a window's frames.
func (p *Pane) SetData(w data.Window, fs []frame.Frame, err error) { p.results.Set(w.Key, fs, err) }

// Hints: a pie has no keys of its own.
func (p *Pane) Hints() []widgets.Hint { return nil }

// Key: a pie has no keys of its own.
func (p *Pane) Key(string) bool { return false }

// Mouse tracks the hover; nothing is handled (the page keeps the wheel).
func (p *Pane) Mouse(m tea.MouseMsg) bool {
	if m.Action == tea.MouseActionMotion {
		p.mouse.x, p.mouse.y, p.mouse.on = m.X, m.Y, true
	}
	return false
}

// Slices reads frames as the slices to draw: categories, largest first,
// limited (the rest summed into a muted other slice last).
func (p *Pane) Slices(fs []frame.Frame) ([]widgets.Category, error) {
	cs, err := widgets.ReadCategories(fs, p.spec.Fields)
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		if c.Value < 0 {
			return nil, ErrNegative
		}
	}
	widgets.SortCategories(cs, "value")
	return widgets.LimitCategories(cs, p.opts.Limit), nil
}

// Draw renders the circle (or the stacked bar), the legend and the hover.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	p.circle, p.strip, p.slices, p.total = render.Rect{}, render.Rect{}, nil, 0
	e, ok := p.results[ctx.Window.Key]
	if (!ok || e.Frames == nil) && ctx.Parent != nil {
		// a zoom shows the parent window's slices until its own data lands
		if pe, pok := p.results[ctx.Parent.Key]; pok && pe.Frames != nil {
			e, ok = widgets.Entry{Frames: pe.Frames}, true
		}
	}
	have := ok && e.Frames != nil
	var slices []widgets.Category
	var bad error
	if have {
		slices, bad = p.Slices(e.Frames)
	}

	in := c.Box(r, widgets.Title(p.spec.Title, ctx.Name()), "")
	widgets.Border(c, r, ctx)
	caption := ctx.Caption()
	defer func() { widgets.Footer(c, r, caption) }()
	if widgets.Waiting(c, in, ctx, have, e.Err) {
		return
	}
	if bad != nil {
		widgets.Center(c, in, bad.Error(), render.Dim)
		return
	}
	total := 0.0
	for _, s := range slices {
		total += s.Value
	}
	if len(slices) == 0 || !(total > 0) {
		widgets.Center(c, in, "no data for this range", render.Dim)
		return
	}

	side := 3
	if in.W < narrow {
		side = 1
	}
	top := in.Y
	if in.H >= 12 {
		top++ // a blank row under the title
	}
	if e.Err != nil {
		c.Text(in.X+side, in.Y, render.Clip(widgets.StaleText(e.Err), in.W-2*side), render.Accent, false)
		top = max(top, in.Y+1)
	}
	area := render.Rect{X: in.X + side, Y: top, W: in.W - 2*side, H: in.Y + in.H - top}
	if area.W < 8 || area.H < 1 {
		return
	}
	p.slices, p.total = slices, total

	looks := Colors(slices, ctx.Theme, &p.colors)
	leg := newLegend(slices, total, in.W >= narrow)
	aspect := pixelAspect(ctx)
	turns := Turns(slices)

	// the circle beside the legend, or above it, whichever is bigger
	gap := 3
	right := min(area.H, int(float64(area.W-leg.w-gap)/(2*aspect)))
	below := min(area.H-len(slices)-1, int(float64(area.W)/(2*aspect)))
	var circle render.Rect
	var lx, ly, lh int
	switch {
	case right >= MinRows && right >= below:
		cw := int(math.Round(float64(2*right) * aspect))
		x := area.X + max(0, (area.W-cw-gap-leg.w)/2)
		circle = render.Rect{X: x, Y: area.Y + (area.H-right)/2, W: cw, H: right}
		lx, lh = x+cw+gap, area.H
		ly = area.Y + max(0, (area.H-leg.rows(area.H))/2)
	case below >= MinRows:
		cw := int(math.Round(float64(2*below) * aspect))
		circle = render.Rect{X: area.X + (area.W-cw)/2, Y: area.Y, W: cw, H: below}
		lx = area.X + max(0, (area.W-leg.w)/2)
		ly, lh = area.Y+below+1, area.H-below-1
	}

	var hover int
	if circle.Empty() {
		// too small for a circle: a one-row 100% stacked bar, the legend below
		p.strip = render.Rect{X: area.X, Y: area.Y, W: area.W, H: 1}
		lx, ly, lh = area.X, area.Y+1, area.H-1
		if lh > len(slices) {
			ly, lh = ly+1, lh-1
		}
		leg.fit(area.W, lh)
		hover = p.hovered(ctx, leg, lx, ly)
		p.drawStrip(c, turns, looks, hover)
	} else {
		p.circle = circle
		p.geo = newGeometry(circle, aspect, p.opts.Shape == "donut", turns)
		leg.fit(area.X+area.W-lx, lh)
		hover = p.hovered(ctx, leg, lx, ly)
		drawn := false
		if ctx.Pixels != nil && ctx.Pixels.Enabled {
			drawn = p.image(c, ctx, circle, turns, looks, hover)
		}
		if !drawn {
			p.drawCircle(c, looks, hover)
		}
		if p.opts.Shape == "donut" {
			p.center(c, widgets.Format(slices[0].Settings, total))
		}
	}
	if hidden := leg.draw(c, lx, ly, looks, hover); hidden > 0 {
		caption = widgets.Title(caption, fmt.Sprintf("+%d more", hidden))
	}
	if ctx.Pixels != nil && ctx.Pixels.Enabled {
		ctx.Pixels.Swatches(c, ctx.ID, leg.swatches(lx, ly, looks), ctx.OnScreen)
	}
	if hover >= 0 {
		if box := p.tooltip(c, in, hover); ctx.Pixels != nil && ctx.Pixels.Enabled && ctx.Occlude != nil && !box.Empty() {
			ctx.Occlude(box)
		}
	}
}

// pixelAspect is a half-block pixel's height over its width: 1 when cells
// are twice as tall as wide (or their size is unknown).
func pixelAspect(ctx widgets.DrawContext) float64 {
	if ctx.Pixels == nil || ctx.Pixels.CellW <= 0 || ctx.Pixels.CellH <= 0 {
		return 1
	}
	a := float64(ctx.Pixels.CellH) / 2 / float64(ctx.Pixels.CellW)
	return math.Max(0.6, math.Min(1.6, a))
}

// Colors are the slices' looks: the categorical palette (largest first),
// the class colors for status categories, and muted for other.
func Colors(slices []widgets.Category, t theme.Theme, cs *widgets.Colors) []render.Gradient {
	if cs == nil {
		cs = &widgets.Colors{}
	}
	status := widgets.StatusCategories(slices)
	out := make([]render.Gradient, len(slices))
	for i, s := range slices {
		switch {
		case s.Other:
			out[i] = render.Flat(widgets.Other(t))
		case status:
			out[i] = widgets.ClassColor(s.Label)
		default:
			out[i] = cs.For(s.Label)
		}
	}
	return out
}

// shade is a slice's color at t (0..1) along its arc: a gradient look runs
// over its lower third, so the first slice stays apart from the rest of the
// palette.
func shade(g render.Gradient, t float64) render.RGB { return g.At(float64(0.3 * t)) }

// Turns are where the slices start and end, in turns clockwise from the
// top: len(slices)+1 bounds. A positive slice is at least 2°; the others
// shrink to make room. A slice of 0 has no width.
func Turns(slices []widgets.Category) []float64 {
	total := 0.0
	for _, s := range slices {
		total += s.Value
	}
	share := make([]float64, len(slices))
	small, rest := 0, 0.0
	for i, s := range slices {
		if total > 0 {
			share[i] = s.Value / total
		}
		if share[i] > 0 && share[i] < minWedge {
			small++
		} else {
			rest += share[i]
		}
	}
	scale := 1.0
	if small > 0 && rest > 0 {
		scale = (1 - float64(small)*minWedge) / rest
	}
	out := make([]float64, len(slices)+1)
	for i := range slices {
		w := share[i]
		if w > 0 && w < minWedge {
			w = minWedge
		} else {
			w = float64(w * scale)
		}
		out[i+1] = out[i] + w
	}
	out[len(slices)] = 1
	return out
}

// geometry places the circle in pixel units: x across the cells, y down
// the half-block rows (scaled by the pixel aspect to x units).
type geometry struct {
	cx, cy, aspect float64
	r, in          float64 // outer and inner (0 for a pie) radius
	turns          []float64
	single         bool // one slice: a full ring, no gap
}

func newGeometry(cells render.Rect, aspect float64, donut bool, turns []float64) geometry {
	g := geometry{cx: float64(cells.W) / 2, cy: float64(cells.H), aspect: aspect, turns: turns}
	g.r = math.Min(float64(cells.W)/2, float64(float64(cells.H)*aspect)) - 0.25
	if donut {
		g.in = float64(g.r * hole)
	}
	n := 0
	for i := 1; i < len(turns); i++ {
		if turns[i] > turns[i-1] {
			n++
		}
	}
	g.single = n <= 1
	return g
}

// polar is a point's radius and angle (turns clockwise from the top).
func (g geometry) polar(x, y float64) (r, a float64) {
	dx, dy := x-g.cx, float64((y-g.cy)*g.aspect)
	a = math.Atan2(dx, -dy) / (2 * math.Pi)
	if a < 0 {
		a++
	}
	return math.Hypot(dx, dy), a
}

// slice finds the slice at angle a and how far along it (0..1) a is.
func (g geometry) slice(a float64) (int, float64) {
	for i := 0; i+1 < len(g.turns); i++ {
		if a < g.turns[i+1] && g.turns[i+1] > g.turns[i] {
			return i, (a - g.turns[i]) / (g.turns[i+1] - g.turns[i])
		}
	}
	return len(g.turns) - 2, 1
}

// edge is the distance (x units) from a point at radius r and angle a in
// slice i to the nearer of the slice's two sides.
func (g geometry) edge(i int, r, a float64) float64 {
	d := math.Min(a-g.turns[i], g.turns[i+1]-a) * 2 * math.Pi
	return float64(r * math.Sin(math.Min(d, math.Pi/2)))
}

// at is the slice under a point and whether the point is on the ring
// (inside the circle and outside the hole, clear of a gap of width gap).
func (g geometry) at(x, y, gap float64) (int, float64, bool) {
	r, a := g.polar(x, y)
	if r > g.r || r < g.in {
		return -1, 0, false
	}
	i, t := g.slice(a)
	if !g.single && g.edge(i, r, a) < gap/2 {
		return i, t, false
	}
	return i, t, true
}

// lit brightens the hovered slice.
func lit(col render.RGB, on bool) render.RGB {
	if on {
		return render.Lerp(col, render.Title, 0.35)
	}
	return col
}

// drawCircle draws the ring or disc as 4×4 supersampled half-block pixels.
func (p *Pane) drawCircle(c *render.Canvas, looks []render.Gradient, hover int) {
	g := p.geo
	render.Supersample(c, p.circle, render.Bg, func(x, y float64) (render.RGB, float64) {
		i, t, ok := g.at(x, y, 0.3)
		if !ok {
			return render.RGB{}, 0
		}
		return lit(shade(looks[i], t), i == hover), 1
	})
}

// drawStrip draws the fallback: one row split by the slices' shares.
func (p *Pane) drawStrip(c *render.Canvas, turns []float64, looks []render.Gradient, hover int) {
	w := float64(p.strip.W)
	g := geometry{turns: turns}
	render.Supersample(c, p.strip, render.Bg, func(x, _ float64) (render.RGB, float64) {
		i, t := g.slice(x / w)
		return lit(shade(looks[i], t), i == hover), 1
	})
}

// center writes the donut's total in its hole, when it fits.
func (p *Pane) center(c *render.Canvas, total string) {
	g := p.geo
	rows := float64(g.in / g.aspect) // the hole's half height in half-block rows
	y := p.circle.Y + p.circle.H/2
	if rows < 1.5 {
		return
	}
	// the hole's chord on that row, in columns
	dy := float64((float64(2*(y-p.circle.Y)+1) - g.cy) * g.aspect)
	chord := 2 * math.Sqrt(math.Max(0, g.in*g.in-dy*dy))
	if float64(render.Width(total)) > chord-1 {
		return
	}
	x := p.circle.X + int(math.Round(g.cx-float64(render.Width(total))/2))
	c.Text(x, y, total, render.Title, true)
}

// hovered is the slice under the mouse (on the circle, the strip or a
// legend row), or -1.
func (p *Pane) hovered(ctx widgets.DrawContext, leg legend, lx, ly int) int {
	if !ctx.Inspect || !p.mouse.on || ctx.Drag != nil {
		return -1
	}
	mx, my := p.mouse.x, p.mouse.y
	switch {
	case p.circle.Contains(mx, my):
		// either half of the cell
		for _, half := range []float64{0.5, 1.5} {
			x, y := float64(mx-p.circle.X)+0.5, float64(2*(my-p.circle.Y))+half
			if i, _, ok := p.geo.at(x, y, 0); ok {
				return i
			}
		}
	case p.strip.Contains(mx, my):
		i, _ := geometry{turns: Turns(p.slices)}.slice((float64(mx-p.strip.X) + 0.5) / float64(p.strip.W))
		return i
	case mx >= lx && mx < lx+leg.w:
		if i, ok := leg.rowAt(my - ly); ok {
			return i
		}
	}
	return -1
}

// image places the circle as a pixels image; false while it isn't ready
// (the text circle is drawn meanwhile).
func (p *Pane) image(c *render.Canvas, ctx widgets.DrawContext, cells render.Rect, turns []float64, looks []render.Gradient, hover int) bool {
	h := fnv.New64a()
	fmt.Fprint(h, "pie", p.opts.Shape, hover, turns, looks)
	return ctx.Pixels.Image(c, ctx.ID, cells, h.Sum64(), Raster(p.opts.Shape == "donut", turns, looks, hover), ctx.OnScreen)
}

// Raster draws the circle as a real image: an anti-aliased disc or ring
// with a 1-pixel gap between slices and a faint glow around it.
func Raster(donut bool, turns []float64, looks []render.Gradient, hover int) pixels.Raster {
	ui := render.CurrentUI() // taken now: the closure runs in the background (#266)
	return func(W, H int, s float64) image.Image {
		buf := pixels.NewBuffer(W, H, ui.Bg)
		glow := 6 * s
		g := geometry{cx: float64(W) / 2, cy: float64(H) / 2, aspect: 1, turns: turns}
		g.r = math.Min(float64(W), float64(H))/2 - glow
		if donut {
			g.in = float64(g.r * hole)
		}
		g.single = newGeometry(render.Rect{W: 1, H: 1}, 1, false, turns).single
		gap := 1 * s
		clamp := func(v float64) float64 { return math.Max(0, math.Min(1, v)) }
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				r, a := g.polar(float64(x)+0.5, float64(y)+0.5)
				i, t := g.slice(a)
				col := lit(shade(looks[i], t), i == hover)
				// a faint glow outside the circle and inside the hole
				if d := math.Max(r-g.r, g.in-r); d > 0 && d < glow && (donut || r > g.r) {
					f := 1 - d/glow
					buf.Blend(x, y, col, float64(f*f)*0.22)
				}
				cov := clamp(g.r - r + 0.5)
				if donut {
					cov *= clamp(r - g.in + 0.5)
				}
				if !g.single {
					cov *= clamp(g.edge(i, r, a) - gap/2 + 0.5)
				}
				buf.Blend(x, y, col, cov)
			}
		}
		return buf.Image()
	}
}

// legend is the slices' rows: a swatch, the label (dropped when narrow),
// the value bright and right-aligned, and the percent.
type legend struct {
	labels, vals, pcts []string
	other              []bool
	lw, vw, pw, w      int
	// set by fit
	spaced bool // a blank row between entries
	shown  int  // entries that fit
}

func newLegend(slices []widgets.Category, total float64, labels bool) legend {
	var l legend
	for _, s := range slices {
		l.vals = append(l.vals, widgets.Format(s.Settings, s.Value))
		l.pcts = append(l.pcts, Percent(s.Value, total))
		l.labels = append(l.labels, s.Text())
		l.other = append(l.other, s.Other)
		l.vw = max(l.vw, render.Width(l.vals[len(l.vals)-1]))
		l.pw = max(l.pw, render.Width(l.pcts[len(l.pcts)-1]))
		if labels {
			l.lw = max(l.lw, render.Width(s.Text()))
		}
	}
	l.lw = min(l.lw, 24)
	l.width()
	return l
}

func (l *legend) width() {
	l.w = 2 + l.vw + 2 + l.pw
	if l.lw > 0 {
		l.w += l.lw + 2
	}
}

// rows is how many rows the legend takes in h rows: spaced when it fits.
func (l legend) rows(h int) int {
	if n := len(l.vals); 2*n-1 <= h {
		return 2*n - 1
	}
	return min(len(l.vals), h)
}

// fit lays the legend out in w columns and h rows: labels shrink (or go)
// to fit the width, entries are spaced when they fit twice over.
func (l *legend) fit(w, h int) {
	if over := l.w - w; over > 0 && l.lw > 0 {
		l.lw -= over
		if l.lw < 3 {
			l.lw = 0
		}
		l.width()
	}
	n := len(l.vals)
	l.spaced = n > 1 && 2*n-1 <= h
	l.shown = min(n, max(0, h))
}

// rowAt is the slice on legend row dy.
func (l legend) rowAt(dy int) (int, bool) {
	step := 1
	if l.spaced {
		step = 2
	}
	if dy < 0 || dy%step != 0 || dy/step >= l.shown {
		return 0, false
	}
	return dy / step, true
}

// draw writes the fitted legend at (x, y); it returns how many entries
// didn't fit.
func (l legend) draw(c *render.Canvas, x, y int, looks []render.Gradient, hover int) int {
	step := 1
	if l.spaced {
		step = 2
	}
	for i := 0; i < l.shown; i++ {
		ry := y + i*step
		on := i == hover
		c.Set(x, ry, '■', looks[i].At(0), false)
		lx := x + 2
		if l.lw > 0 {
			col := render.Dim
			if on {
				col = render.Title
			}
			c.Text(lx, ry, render.Clip(l.labels[i], l.lw), col, on)
			lx += l.lw + 2
		}
		vcol := render.Title
		if l.other[i] {
			vcol = render.Dim
		}
		c.RightText(lx+l.vw, ry, l.vals[i], vcol, on)
		c.RightText(lx+l.vw+2+l.pw, ry, l.pcts[i], render.Dim, false)
	}
	return len(l.vals) - l.shown
}

// swatches are the fitted legend's marks at (x, y), as pixels swatches.
func (l legend) swatches(x, y int, looks []render.Gradient) []pixels.Swatch {
	step := 1
	if l.spaced {
		step = 2
	}
	out := make([]pixels.Swatch, l.shown)
	for i := range out {
		out[i] = pixels.Swatch{X: x, Y: y + i*step, Shape: pixels.Square, Color: looks[i].At(0)}
	}
	return out
}

// Percent is a share for the legend: whole percents from 10%, one
// decimal below, and a sliver to its first significant digit (0.04%).
func Percent(v, total float64) string {
	if !(total > 0) || v <= 0 {
		return "0%"
	}
	p := float64(v / total * 100)
	switch {
	case p >= 9.95:
		return strconv.FormatFloat(math.Round(p), 'f', 0, 64) + "%"
	case p >= 0.095:
		return strconv.FormatFloat(p, 'f', 1, 64) + "%"
	}
	return strconv.FormatFloat(p, 'g', 1, 64) + "%"
}

// tooltip shows the hovered slice's label, exact value and share; it
// returns the box drawn.
func (p *Pane) tooltip(c *render.Canvas, in render.Rect, i int) render.Rect {
	s := p.slices[i]
	val := widgets.Exact(s.Settings, s.Value)
	share := strconv.FormatFloat(s.Value/p.total*100, 'f', 1, 64) + "% of total"
	w := min(max(render.Width(s.Name()), render.Width(val), render.Width(share))+4, in.W)
	h := 5
	x := p.mouse.x + 2
	if x+w > in.X+in.W {
		x = max(in.X, p.mouse.x-w-1)
	}
	y := p.mouse.y + 1
	if y+h > in.Y+in.H {
		y = max(in.Y, p.mouse.y-h)
	}
	box := render.Rect{X: x, Y: y, W: w, H: h}
	c.Fill(box, render.TipBg)
	c.Frame(box, render.Border)
	c.Text(x+2, y+1, render.Clip(s.Name(), w-4), render.Title, true)
	c.Text(x+2, y+2, render.Clip(val, w-4), render.Text, false)
	c.Text(x+2, y+3, render.Clip(share, w-4), render.Dim, false)
	return box
}
