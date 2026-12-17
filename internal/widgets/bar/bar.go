// Package bar is the bar widget: horizontal bars by category, read from a
// table frame (a label and a value per row) or a time series (one category
// per series), drawn as per-cell gradient meters or, in pixels, as
// anti-aliased rounded bars.
package bar

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

const (
	// DefaultLimit is how many bars show before the rest are summed into
	// "other".
	DefaultLimit = 10
	// narrow is the content width under which labels move onto the track.
	narrow = 30
)

// Options are the bar widget's own settings.
type Options struct {
	// Sort is value (largest first, the default), name or query (the
	// frames' own order).
	Sort string `yaml:"sort" json:"sort"`
	// Limit is how many bars show (1–50, default 10); the rest are summed
	// into a muted "other" bar.
	Limit int `yaml:"limit" json:"limit"`
	// Stack splits each bar into one segment per series (#386): none (the
	// default), normal (segments sized by value) or percent (every bar
	// fills the track, segments sized by their share).
	Stack string `yaml:"stack" json:"stack"`
}

// Type declares the bar widget.
var Type = widgets.Type{
	Name:    "bar",
	Options: func() any { return &Options{} },
	Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
		`"sort":{"enum":["value","name","query"],"description":"bar order: value (largest first, default), name, or query (the query's own order)"},` +
		`"limit":{"type":"integer","minimum":1,"maximum":50,"description":"most bars shown (default 10); the rest are summed into an other bar"},` +
		`"stack":{"enum":["none","normal","percent"],"description":"split each bar into one segment per series: none (default), normal, or percent (every bar fills the track)"}}}`),
	Prepare:   prepare.Series,
	Accepts:   Accepts,
	Lint:      widgets.LintCategories,
	New:       New,
	MinHeight: 10,
	MinWidth:  32,
	Data:      true,
}

// Accepts takes frames the category reader can read.
func Accepts(fs []frame.Frame) error {
	_, err := widgets.ReadCategories(fs, nil)
	return err
}

// Pane is a bar chart.
type Pane struct {
	spec    config.Pane
	opts    Options
	results widgets.Results
	arrived map[string]time.Time // first data per window, for the grow-in

	// colors keeps each series' palette color for the session (#111)
	colors widgets.Colors
	// from the last stacked draw, for hover
	stacks []stackRow
	series []string
	looks  []render.Gradient
	pct    bool

	scroll    int
	maxScroll int
	page      int
	area      render.Rect // where bars were drawn (labels, track, values)
	rows      []row       // the bars on screen
	mouse     struct {
		x, y int
		on   bool
	}
}

// row is a bar drawn on screen, for hover.
type row struct {
	y     int
	c     widgets.Category
	total float64
}

// New builds a bar widget from a pane.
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
	if o.Sort == "" {
		o.Sort = "value"
	}
	if o.Limit <= 0 {
		o.Limit = DefaultLimit
	}
	if o.Stack == "" {
		o.Stack = "none"
	}
	return &Pane{spec: spec, opts: o, results: widgets.Results{}, arrived: map[string]time.Time{}}, nil
}

// SetData stores a window's frames; the scroll offset is kept (clamped on
// draw).
func (p *Pane) SetData(w data.Window, fs []frame.Frame, err error) {
	if _, ok := p.arrived[w.Key]; !ok && fs != nil {
		p.arrived[w.Key] = time.Now()
	}
	p.results.Set(w.Key, fs, err)
}

// Arrived is when the window's first data landed (the app animates the
// grow-in until it's done).
func (p *Pane) Arrived(w data.Window) time.Time { return p.arrived[w.Key] }

// Has reports whether the pane has data for window key k.
func (p *Pane) Has(k string) bool { e, ok := p.results[k]; return ok && e.Frames != nil }

// Scroll is the first bar shown.
func (p *Pane) Scroll() int { return p.scroll }

// Hints while selected: scrolling when bars overflow.
func (p *Pane) Hints() []widgets.Hint {
	if p.maxScroll > 0 {
		return []widgets.Hint{{Key: "↑↓", Desc: "bars"}}
	}
	return nil
}

// Key scrolls the bars while selected, when they overflow.
func (p *Pane) Key(k string) bool {
	if p.maxScroll <= 0 {
		return false
	}
	switch k {
	case "up", "k":
		p.scrollBy(-1)
	case "down", "j":
		p.scrollBy(1)
	case "pgup":
		p.scrollBy(-max(1, p.page))
	case "pgdown", " ":
		p.scrollBy(max(1, p.page))
	case "g", "home":
		p.scroll = 0
	case "G", "end":
		p.scroll = p.maxScroll
	default:
		return false
	}
	return true
}

// Mouse: the wheel over the bars scrolls them (passing to the page at the
// ends); motion tracks the hover.
func (p *Pane) Mouse(m tea.MouseMsg) bool {
	switch {
	case m.Action == tea.MouseActionMotion:
		p.mouse.x, p.mouse.y, p.mouse.on = m.X, m.Y, true
		return false
	case m.Button == tea.MouseButtonWheelUp && p.area.Contains(m.X, m.Y):
		return p.scrollBy(-3)
	case m.Button == tea.MouseButtonWheelDown && p.area.Contains(m.X, m.Y):
		return p.scrollBy(3)
	}
	return false
}

func (p *Pane) scrollBy(d int) bool {
	n := max(0, min(p.maxScroll, p.scroll+d))
	moved := n != p.scroll
	p.scroll = n
	return moved
}

// Bars reads frames as the bars to draw: categories, sorted, limited.
func (p *Pane) Bars(fs []frame.Frame) ([]widgets.Category, error) {
	cs, err := widgets.ReadCategories(fs, p.spec.Fields)
	if err != nil {
		return nil, err
	}
	widgets.SortCategories(cs, p.opts.Sort)
	return widgets.LimitCategories(cs, p.opts.Limit), nil
}

// Draw renders the bars, labels, values and hover tooltip.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	p.area, p.rows, p.stacks = render.Rect{}, nil, nil
	if p.opts.Stack != "none" {
		p.drawStacked(c, r, ctx)
		return
	}
	e, have := p.entry(ctx)
	var bars []widgets.Category
	if have {
		bars, _ = p.Bars(e.Frames)
	}

	side := 3
	if r.W-2 < narrow+6 {
		side = 1
	}
	// the caption and +k more are known only after layout; draw the box
	// first and the caption after
	in := c.Box(r, widgets.Title(p.spec.Title, ctx.Name()), "")
	widgets.Border(c, r, ctx)
	caption := ctx.Caption()
	defer func() { widgets.Footer(c, r, caption) }()
	if widgets.Waiting(c, in, ctx, have, e.Err) {
		return
	}
	if len(bars) == 0 {
		widgets.Center(c, in, "no data for this range", render.Dim)
		return
	}

	top := in.Y
	if in.H >= 8 {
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

	// rows: a blank row between bars when they all fit that way
	n := len(bars)
	step, visible := 1, min(n, area.H)
	if 2*n-1 <= area.H {
		step, visible = 2, n
	}
	p.maxScroll = n - visible
	p.page = visible
	p.scroll = max(0, min(p.scroll, p.maxScroll))
	if hidden := n - visible; hidden > 0 {
		caption = widgets.Title(caption, fmt.Sprintf("+%d more", hidden))
	}
	shown := bars[p.scroll : p.scroll+visible]

	// columns: dim labels, the track, bright right-aligned values
	set := bars[0].Settings
	vals := make([]string, n)
	vw := 0
	for i, b := range bars {
		vals[i] = widgets.Format(b.Settings, b.Value)
		vw = max(vw, render.Width(vals[i]))
	}
	onTrack := area.W < narrow
	lw := 0
	if !onTrack {
		for _, b := range bars {
			lw = max(lw, render.Width(b.Text()))
		}
		lw = min(lw, int(0.35*float64(area.W)))
	}
	tx := area.X
	if lw > 0 {
		tx += lw + 2
	}
	track := render.Rect{X: tx, Y: area.Y, W: area.X + area.W - vw - 1 - tx, H: area.H}
	if track.W < 3 {
		return
	}
	p.area = area

	lo, hi := scale(bars, set)
	total := 0.0
	for _, b := range bars {
		total += math.Abs(b.Value)
	}

	pix := ctx.Pixels != nil && ctx.Pixels.Enabled
	grown := make([]float64, len(shown))
	for i, b := range shown {
		grown[i] = b.Value
	}
	if at, ok := p.arrived[ctx.Window.Key]; ok && !pix {
		grown = chart.Grow(grown, 0, ctx.Now.Sub(at))
	}
	looks := make([]render.Gradient, len(shown))
	status := widgets.StatusCategories(bars)
	for i, b := range shown {
		looks[i] = color(b, status, ctx.Theme)
	}

	drawn := false
	if pix {
		drawn = p.image(c, ctx, track, shown, looks, step, lo, hi)
	}
	for i, b := range shown {
		y := area.Y + i*step
		p.rows = append(p.rows, row{y: y, c: b, total: total})
		if !drawn {
			meter(c, track.X, y, track.W, grown[i], lo, hi, b.Settings, looks[i])
		}
		vcol := render.Title
		if b.Other {
			vcol = render.Dim
		}
		c.RightText(area.X+area.W, y, vals[p.scroll+i], vcol, false)
		switch {
		case onTrack:
			labelOnTrack(c, track.X, y, track.W, b.Text())
		case lw > 0:
			c.Text(area.X, y, render.Clip(b.Text(), lw), render.Dim, false)
		}
	}

	if ctx.Inspect && p.mouse.on && ctx.Drag == nil {
		if box := p.tooltip(c, in); pix && ctx.Occlude != nil && !box.Empty() {
			ctx.Occlude(box)
		}
	}
}

// entry is the window's data, or a zoom's parent window's until its own
// lands.
func (p *Pane) entry(ctx widgets.DrawContext) (widgets.Entry, bool) {
	e, ok := p.results[ctx.Window.Key]
	if (!ok || e.Frames == nil) && ctx.Parent != nil {
		if pe, pok := p.results[ctx.Parent.Key]; pok && pe.Frames != nil {
			e, ok = widgets.Entry{Frames: pe.Frames}, true
		}
	}
	return e, ok && e.Frames != nil
}

// scale is the bars' range: from 0 (or a nice round negative low) to a
// nice round top; the field settings' min and max fix it.
func scale(bars []widgets.Category, set config.FieldConfig) (lo, hi float64) {
	mn, mx := 0.0, 0.0
	for _, b := range bars {
		mn, mx = math.Min(mn, b.Value), math.Max(mx, b.Value)
	}
	if mx > 0 {
		hi, _ = render.NiceZero(mx)
	}
	if mn < 0 {
		l, _ := render.NiceZero(-mn)
		lo = -l
	}
	if set.Min != nil {
		lo = *set.Min
	}
	if set.Max != nil {
		hi = *set.Max
	}
	if !(hi > lo) {
		hi = lo + 1
	}
	return lo, hi
}

// color is a bar's look: flat warn or critical at a threshold level, the
// class color for status categories, muted for other, else the theme's
// gradient.
func color(b widgets.Category, status bool, t theme.Theme) render.Gradient {
	if b.Other {
		return render.Flat(widgets.Other(t))
	}
	if col, ok := widgets.LevelColor(widgets.LevelOf(b.Settings, b.Value)); ok {
		return render.Flat(col)
	}
	if status {
		return widgets.ClassColor(b.Label)
	}
	return t.G
}

var (
	eighths = []rune(" ▏▎▍▌▋▊▉")
	// rightEighths are partial cells for bars growing left (a negative
	// value): the cell's right part filled.
	rightEighths = []rune(" ▕▕▕▐▐▐▐")
)

// zeroCol is the track column where 0 sits (bars grow from it).
func zeroCol(w int, lo, hi float64) int {
	return int(math.Round(math.Max(0, math.Min(1, (0-lo)/(hi-lo))) * float64(w)))
}

// meter draws one bar along the track: a per-cell gradient from the zero
// column outward, an eighth-block partial cell at the end, and a dim dotted
// track for the rest (a dim rule at 0 when the scale goes negative).
func meter(c *render.Canvas, x, y, w int, v, lo, hi float64, set config.FieldConfig, g render.Gradient) {
	z := zeroCol(w, lo, hi)
	end := widgets.Scale(set, v, lo, hi) * float64(w)
	for i := 0; i < w; i++ {
		c.Set(x+i, y, '·', c.UI.Border, false)
		if lo < 0 && i == z && z < w {
			c.Set(x+i, y, '│', c.UI.Border, false)
		}
	}
	if v > 0 {
		span := float64(max(1, w-z-1))
		for i := z; i < w; i++ {
			col := g.At(float64(i-z) / span)
			switch {
			case float64(i+1) <= end:
				c.Set(x+i, y, '█', col, false)
			case float64(i) < end:
				if k := int((end - float64(i)) * 8); k > 0 {
					c.Set(x+i, y, eighths[k], col, false)
				}
			}
		}
	} else if v < 0 {
		span := float64(max(1, z-1))
		for i := z - 1; i >= 0; i-- {
			col := g.At(float64(z-1-i) / span)
			switch {
			case float64(i) >= end:
				c.Set(x+i, y, '█', col, false)
			case float64(i+1) > end:
				if k := int((float64(i+1) - end) * 8); k > 0 {
					c.Set(x+i, y, rightEighths[k], col, false)
				}
			}
		}
	}
}

// labelOnTrack writes a label over the start of a bar (narrow panes): dark
// on filled cells, plain text on the track.
func labelOnTrack(c *render.Canvas, x, y, w int, label string) {
	for i, ch := range []rune(render.Clip(label, w)) {
		cell := c.At(x+i, y)
		if cell == nil {
			continue
		}
		if cell.Ch == '█' {
			bg := cell.FG
			c.Set(x+i, y, ch, c.UI.Bg, true)
			c.Paint(x+i, y, bg)
			continue
		}
		c.Set(x+i, y, ch, render.Text, false)
	}
}

// image places the bars as a pixels image over the track; false while it
// isn't ready (text bars are drawn meanwhile).
func (p *Pane) image(c *render.Canvas, ctx widgets.DrawContext, track render.Rect, shown []widgets.Category, looks []render.Gradient, step int, lo, hi float64) bool {
	h := fnv.New64a()
	fmt.Fprint(h, "bar", track.H, lo, hi, step)
	for i, b := range shown {
		fmt.Fprint(h, math.Float64bits(widgets.Scale(b.Settings, b.Value, lo, hi)), looks[i])
	}
	return ctx.Pixels.Image(c, ctx.ID, track, h.Sum64(), Raster(c.UI, track, shown, looks, step, lo, hi), ctx.OnScreen)
}

// Raster draws bars over a track of track.H cell rows: anti-aliased bars
// with rounded ends on a faint rounded track, the same gradient as the text
// bars (from 0 outward) and a soft glow, and a hairline at 0 when the scale
// goes negative. Bar i sits on row i*step.
func Raster(ui render.UI, track render.Rect, shown []widgets.Category, looks []render.Gradient, step int, lo, hi float64) pixels.Raster {
	type bar struct {
		row  int
		frac [2]float64 // from, to across the track (0..1)
		g    render.Gradient
	}
	z := math.Max(0, math.Min(1, (0-lo)/(hi-lo)))
	bars := make([]bar, len(shown))
	for i, b := range shown {
		f := widgets.Scale(b.Settings, b.Value, lo, hi)
		bars[i] = bar{row: i * step, frac: [2]float64{math.Min(z, f), math.Max(z, f)}, g: looks[i]}
	}
	rows, neg := track.H, lo < 0
	return func(W, H int, s float64) image.Image {
		buf := pixels.NewBuffer(W, H, ui.Bg)
		cellH := float64(H) / float64(rows)
		thick := math.Max(3, float64(0.58*cellH))
		pad := math.Max(1, thick/2)
		x0, x1 := pad, float64(W)-pad
		for _, b := range bars {
			cy := (float64(b.row) + 0.5) * cellH
			buf.Track(x0, x1, cy, ui.Grid, s)
			a, e := x0+b.frac[0]*(x1-x0), x0+b.frac[1]*(x1-x0)
			buf.Bar(a, e, cy, thick, b.frac[0] < z, b.g, s) // a negative bar grows left from 0
		}
		if neg {
			zx := int(x0 + z*(x1-x0))
			for y := 0; y < H; y++ {
				buf.Blend(zx, y, ui.Border, 1)
			}
		}
		return buf.Image()
	}
}

// tooltip shows the hovered bar's label, exact value and share of the
// total; it returns the box drawn (empty when nothing is hovered).
func (p *Pane) tooltip(c *render.Canvas, in render.Rect) render.Rect {
	if !p.area.Contains(p.mouse.x, p.mouse.y) {
		return render.Rect{}
	}
	for _, rw := range p.rows {
		if rw.y != p.mouse.y {
			continue
		}
		val := widgets.Exact(rw.c.Settings, rw.c.Value)
		share := ""
		if rw.total > 0 {
			share = strconv.FormatFloat(math.Abs(rw.c.Value)/rw.total*100, 'f', 1, 64) + "% of total"
		}
		w := max(render.Width(rw.c.Name()), render.Width(val), render.Width(share)) + 4
		w = min(w, in.W)
		h := 4
		if share != "" {
			h = 5
		}
		x := p.mouse.x + 2
		if x+w > in.X+in.W {
			x = max(in.X, p.mouse.x-w-1)
		}
		y := rw.y + 1
		if y+h > in.Y+in.H {
			y = max(in.Y, rw.y-h)
		}
		box := render.Rect{X: x, Y: y, W: w, H: h}
		c.Fill(box, c.UI.TipBg)
		c.Frame(box, c.UI.Border)
		c.Text(x+2, y+1, render.Clip(rw.c.Name(), w-4), render.Title, true)
		c.Text(x+2, y+2, render.Clip(val, w-4), render.Text, false)
		if share != "" {
			c.Text(x+2, y+3, render.Clip(share, w-4), render.Dim, false)
		}
		return box
	}
	return render.Rect{}
}

// Check rejects a sort or limit out of range (config validation).
func (o *Options) Check() error {
	switch o.Sort {
	case "", "value", "name", "query":
	default:
		return fmt.Errorf("sort %q: use value, name or query", o.Sort)
	}
	if o.Limit != 0 && (o.Limit < 1 || o.Limit > 50) {
		return fmt.Errorf("limit %d: use 1–50", o.Limit)
	}
	switch o.Stack {
	case "", "none", "normal", "percent":
	default:
		return fmt.Errorf("stack %q: use none, normal or percent", o.Stack)
	}
	return nil
}

// The bar chart's optional capabilities.
var _ widgets.Animator = (*Pane)(nil)
