package bar

import (
	"fmt"
	"hash/fnv"
	"image"
	"math"

	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// stackRow is a stacked bar drawn on screen, for hover.
type stackRow struct {
	y int
	s widgets.Stack
}

// Stacks reads frames as the stacked bars to draw: bars sorted (by total)
// and limited, the rest summed series by series into "other".
func (p *Pane) Stacks(fs []frame.Frame) (widgets.Stacks, error) {
	st, err := widgets.ReadStacks(fs, p.spec.Fields)
	if err != nil {
		return widgets.Stacks{}, err
	}
	widgets.SortStacks(st.Bars, p.opts.Sort)
	st.Bars = widgets.LimitStacks(st.Bars, p.opts.Limit)
	return st, nil
}

// SeriesColors are the series' looks: the categorical palette (largest
// first, kept for the session in cs), the class colors when the series
// read as HTTP status classes, and slate for the summed "other" series.
// The theme never colors a segment (#111).
func SeriesColors(st widgets.Stacks, t theme.Theme, cs *widgets.Colors) []render.Gradient {
	if cs == nil {
		cs = &widgets.Colors{}
	}
	cats := make([]widgets.Category, len(st.Series))
	for i, n := range st.Series {
		cats[i] = widgets.Category{Label: n, Other: st.OtherSeries && i == len(st.Series)-1}
		if len(st.Bars) > 0 {
			cats[i].Settings = st.Bars[0].Settings
		}
	}
	status := widgets.StatusCategories(cats)
	out := make([]render.Gradient, len(cats))
	for i, c := range cats {
		switch {
		case c.Other:
			out[i] = render.Flat(widgets.Other(t))
		case status:
			out[i] = widgets.ClassColor(c.Label)
		default:
			out[i] = cs.For(c.Label)
		}
	}
	return out
}

// Ends are a stacked bar's segment bounds across the track (0..1):
// len(parts)+1 values from 0. In normal mode a part's length is its value
// over hi; in percent mode, its share of the bar's total (scaled by grow,
// the grow-in's progress, 0..1).
func Ends(parts []float64, total, hi float64, pct bool, grow float64) []float64 {
	out := make([]float64, len(parts)+1)
	den := hi
	if pct {
		den = total
	}
	if !(den > 0) {
		return out
	}
	cum := 0.0
	for i, v := range parts {
		cum += v
		out[i+1] = math.Min(1, cum/den*grow)
	}
	return out
}

// drawStacked renders stacked bars (#386): segments end to end in series
// order, each bar's total bright on the right, segment values inside the
// segments that fit them, and a legend of the series under the bars.
func (p *Pane) drawStacked(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	p.series, p.looks, p.pct = nil, nil, p.opts.Stack == "percent"
	e, have := p.entry(ctx)
	var st widgets.Stacks
	var bad error
	if have {
		st, bad = p.Stacks(e.Frames)
	}

	side := 3
	if r.W-2 < narrow+6 {
		side = 1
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
	bars := st.Bars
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
	looks := SeriesColors(st, ctx.Theme, &p.colors)
	p.series, p.looks = st.Series, looks

	// the legend under the bars, a blank row above it, when a bar still fits
	leg := legendLines(st.Series, area.W)
	if lh := len(leg); lh > 0 && area.H >= lh+2 {
		area.H -= lh + 1
		p.legend(c, ctx, area.X, area.Y+area.H+1, area.X+area.W, leg, looks)
	}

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

	// the scale: 0 to a nice round top over the largest total (the field
	// settings' max fixes it); percent bars fill the track
	hi := 0.0
	for _, b := range bars {
		hi = math.Max(hi, b.Value)
	}
	if hi > 0 {
		hi, _ = render.NiceZero(hi)
	}
	if set := bars[0].Settings; set.Max != nil && *set.Max > 0 {
		hi = *set.Max
	}

	pix := ctx.Pixels != nil && ctx.Pixels.Enabled
	ends := make([][]float64, len(shown))
	for i, b := range shown {
		g := 1.0
		if at, ok := p.arrived[ctx.Window.Key]; ok && !pix && b.Value > 0 {
			g = chart.Grow([]float64{b.Value}, 0, ctx.Now.Sub(at))[0] / b.Value
		}
		ends[i] = Ends(b.Parts, b.Value, hi, p.pct, g)
	}

	drawn := false
	if pix {
		drawn = p.stackImage(c, ctx, track, ends, looks, step)
	}
	for i, b := range shown {
		y := area.Y + i*step
		p.stacks = append(p.stacks, stackRow{y: y, s: b})
		if !drawn {
			stackMeter(c, track.X, y, track.W, ends[i], looks)
		}
		if !onTrack {
			p.segmentValues(c, track.X, y, track.W, b, ends[i], looks, drawn)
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
		if box := p.stackTooltip(c, in); pix && ctx.Occlude != nil && !box.Empty() {
			ctx.Occlude(box)
		}
	}
}

// stackMeter draws one stacked bar along the track in text: each segment
// in its series' color, a cell shared by two segments split at the
// boundary with an eighth block (the left one's color over the right
// one's), an eighth-block partial cell at the end, and the dim dotted track
// for the rest.
func stackMeter(c *render.Canvas, x, y, w int, ends []float64, looks []render.Gradient) {
	for i := 0; i < w; i++ {
		c.Set(x+i, y, '·', c.UI.Border, false)
	}
	n := len(ends) - 1
	at := func(k int) float64 { return ends[k] * float64(w) }
	end := at(n)
	// seg is the segment covering position pos (zero-width segments never do)
	seg := func(pos float64) int {
		for k := 0; k < n; k++ {
			if pos < at(k+1) {
				return k
			}
		}
		return n - 1
	}
	for i := 0; i < w && float64(i) < end; i++ {
		a := seg(float64(i))
		colA := looks[a].At(0)
		bnd := at(a + 1)
		if float64(i+1) <= bnd {
			c.Set(x+i, y, '█', colA, false)
			continue
		}
		k := int((bnd - float64(i)) * 8)
		if bnd >= end {
			if k > 0 {
				c.Set(x+i, y, eighths[k], colA, false)
			}
			continue
		}
		colB := looks[seg(bnd)].At(0)
		if k == 0 {
			c.Set(x+i, y, '█', colB, false)
			continue
		}
		c.Set(x+i, y, eighths[k], colA, false)
		c.Paint(x+i, y, colB)
	}
}

// segmentValues writes each segment's value (its share, stacked by
// percent) inside it, centered, dark on the segment's color, when the
// segment's whole cells hold it with a cell to spare on each side; else it
// is left to hover. Over an image only the text is written.
func (p *Pane) segmentValues(c *render.Canvas, x, y, w int, b widgets.Stack, ends []float64, looks []render.Gradient, image bool) {
	for k, v := range b.Parts {
		if v <= 0 {
			continue
		}
		t := widgets.Format(b.Settings, v)
		if p.pct {
			t = widgets.Percent(v, b.Value)
		}
		a, e := int(math.Ceil(ends[k]*float64(w))), int(math.Floor(ends[k+1]*float64(w)))
		tw := render.Width(t)
		if e-a < tw+2 {
			continue
		}
		col := looks[k].At(0)
		sx := x + a + (e-a-tw)/2
		for i, ch := range []rune(t) {
			c.Set(sx+i, y, ch, c.UI.Bg, true)
			if !image {
				c.Paint(sx+i, y, col)
			}
		}
	}
}

// stackImage places the stacked bars as a pixels image over the track;
// false while it isn't ready (text bars are drawn meanwhile).
func (p *Pane) stackImage(c *render.Canvas, ctx widgets.DrawContext, track render.Rect, ends [][]float64, looks []render.Gradient, step int) bool {
	h := fnv.New64a()
	fmt.Fprint(h, "stack", track.H, step)
	for _, e := range ends {
		for _, v := range e {
			fmt.Fprint(h, math.Float64bits(v))
		}
		fmt.Fprint(h, ";")
	}
	for _, l := range looks {
		fmt.Fprint(h, l)
	}
	return ctx.Pixels.Image(c, ctx.ID, track, h.Sum64(), StackRaster(c.UI, track, ends, looks, step), ctx.OnScreen)
}

// StackRaster draws stacked bars over a track of track.H cell rows: each
// bar one anti-aliased shape with rounded outer ends and the plain bars'
// soft glow, colored segment by segment with a thin dark seam at each join,
// thicker than a plain bar so segment values read on it. Bar i sits on row
// i*step, its segment bounds ends[i] (0..1 across the track).
func StackRaster(ui render.UI, track render.Rect, ends [][]float64, looks []render.Gradient, step int) pixels.Raster {
	rows := track.H
	return func(W, H int, s float64) image.Image {
		buf := pixels.NewBuffer(W, H, ui.Bg)
		cellH := float64(H) / float64(rows)
		thick := math.Max(3, 0.8*cellH)
		pad := math.Max(1, thick/2)
		x0, x1 := pad, float64(W)-pad
		px := func(f float64) float64 { return x0 + f*(x1-x0) }
		for i, e := range ends {
			n := len(e) - 1
			cy := (float64(i*step) + 0.5) * cellH
			buf.Track(x0, x1, cy, ui.Grid, s)
			a, b := px(e[0]), px(e[n])
			if b-a < 0.5 {
				continue
			}
			b = math.Max(b, a+thick)
			col := func(x int) render.RGB {
				f := (float64(x) + 0.5 - x0) / (x1 - x0)
				for k := 0; k < n; k++ {
					if f < e[k+1] {
						return looks[k].At(0)
					}
				}
				for k := n - 1; k >= 0; k-- { // past the end: the last segment
					if e[k+1] > e[k] {
						return looks[k].At(0)
					}
				}
				return looks[0].At(0)
			}
			q := pixels.RoundRect{X0: a, Y0: cy - thick/2, X1: b, Y1: cy + thick/2, R: thick / 2}
			buf.Fill(q, col, 5*s, 0.35)
			// a dark seam where one segment meets the next
			sw := math.Max(1, s)
			for k := 1; k < n; k++ {
				if e[k] <= e[0] || e[k] >= e[n] || e[k] == e[k-1] {
					continue
				}
				sx := px(e[k])
				for y := int(q.Y0); y <= int(q.Y1); y++ {
					for x := int(sx - sw/2); x < int(math.Ceil(sx+sw/2)); x++ {
						if d := q.Dist(float64(x)+0.5, float64(y)+0.5); d < 0.5 {
							buf.Blend(x, y, ui.Bg, math.Min(1, 0.5-d))
						}
					}
				}
			}
		}
		return buf.Image()
	}
}

// legendLines lays the series' legend entries (a swatch and the name) out
// in rows of w columns, 3 columns apart; each row lists the entries' index
// and column offset.
func legendLines(series []string, w int) [][][2]int {
	var out [][][2]int
	var line [][2]int
	x := 0
	for i, n := range series {
		ew := min(2+render.Width(n), w)
		if len(line) > 0 && x+3+ew > w {
			out, line, x = append(out, line), nil, 0
		}
		if len(line) > 0 {
			x += 3
		}
		line = append(line, [2]int{i, x})
		x += ew
	}
	if len(line) > 0 {
		out = append(out, line)
	}
	return out
}

// legend draws the series' legend at (x, y): a ■ swatch in the series'
// color and its name, dim; in pixels the swatches are square images.
func (p *Pane) legend(c *render.Canvas, ctx widgets.DrawContext, x, y, right int, lines [][][2]int, looks []render.Gradient) {
	var marks []pixels.Swatch
	for r, line := range lines {
		for _, ent := range line {
			i, ex := ent[0], x+ent[1]
			c.Set(ex, y+r, '■', looks[i].At(0), false)
			marks = append(marks, pixels.Swatch{X: ex, Y: y + r, Shape: pixels.Square, Color: looks[i].At(0)})
			c.Text(ex+2, y+r, render.Clip(p.series[i], right-ex-2), render.Dim, false)
		}
	}
	if ctx.Pixels != nil && ctx.Pixels.Enabled {
		ctx.Pixels.Swatches(c, ctx.ID, marks, ctx.OnScreen)
	}
}

// stackTooltip shows the hovered bar's name, each segment's swatch, series,
// exact value and share of the bar, and the total; it returns the box drawn
// (empty when nothing is hovered).
func (p *Pane) stackTooltip(c *render.Canvas, in render.Rect) render.Rect {
	if !p.area.Contains(p.mouse.x, p.mouse.y) {
		return render.Rect{}
	}
	for _, rw := range p.stacks {
		if rw.y != p.mouse.y {
			continue
		}
		b := rw.s
		type line struct {
			k         int
			name, val string
			pct       string
		}
		var ls []line
		nw, vw, pw := 0, 0, 0
		for k, v := range b.Parts {
			if v <= 0 {
				continue
			}
			l := line{k: k, name: p.series[k], val: widgets.Exact(b.Settings, v), pct: widgets.Percent(v, b.Value)}
			ls = append(ls, l)
			nw, vw, pw = max(nw, render.Width(l.name)), max(vw, render.Width(l.val)), max(pw, render.Width(l.pct))
		}
		total := widgets.Exact(b.Settings, b.Value)
		vw = max(vw, render.Width(total))
		nw = max(nw, render.Width("total")-2)
		rowW := 2 + nw + 2 + vw + 2 + pw
		w := min(max(render.Width(b.Name()), rowW)+4, in.W)
		h := 2 + 1 + len(ls) + 1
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
		c.Text(x+2, y+1, render.Clip(b.Name(), w-4), render.Title, true)
		for i, l := range ls {
			ly := y + 2 + i
			c.Set(x+2, ly, '■', p.looks[l.k].At(0), false)
			c.Text(x+4, ly, render.Clip(l.name, nw), render.Dim, false)
			c.RightText(x+4+nw+2+vw, ly, l.val, render.Text, false)
			c.RightText(x+4+nw+2+vw+2+pw, ly, l.pct, render.Dim, false)
		}
		ty := y + 2 + len(ls)
		c.Text(x+2, ty, "total", render.Dim, false)
		c.RightText(x+4+nw+2+vw, ty, total, render.Title, true)
		return box
	}
	return render.Rect{}
}
