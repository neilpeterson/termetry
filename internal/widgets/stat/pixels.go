package stat

import (
	"fmt"
	"hash/fnv"
	"image"
	"math"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// art is what one tile's part of the pane's image shows: the fill, the
// value and the sparkline. Rows are relative to the image's top.
type art struct {
	X, W         int // the tile's columns, relative to the image
	Y, H         int // the tile's rows
	ValY, ValH   int // the value's rows
	SparkY, SpkH int // the sparkline's rows (SpkH 0 = none)
	Num, Unit    string
	Fill         *render.RGB
	Grad         render.Gradient // the value's colors, top to bottom (At 1 → 0.2)
	Flat         *render.RGB     // the value in one color (a level, or a fill's ink)
	UnitCol      render.RGB
	Spark        []float64 // fractions of the sparkline's height
	SparkG       render.Gradient
	SparkFlat    *render.RGB
}

// unitRatio is the unit's size against the value's, as Grafana's stat
// draws a unit smaller beside the number.
const unitRatio = 0.6

// pixTile is one tile in pixels: its part of the image and the text drawn
// over it.
type pixTile struct {
	art            art
	labelY, deltaY int // rows of the label and the delta (-1 = none)
	// text is the value as terminal text (bold, in textCol, on row textY)
	// when Square can't draw it, such as a value mapping's text; "" = the
	// value is in the image.
	text    string
	textCol render.RGB
	textY   int
}

// tileArt lays out one tile for pixels: the label on its top row and the
// delta on its bottom row stay text; between them, the value over the
// sparkline. ok is false when the tile has no room for a value.
func (p *Pane) tileArt(t render.Rect, img render.Rect, v Value, label string, d delta, fill *render.RGB, ctx widgets.DrawContext) (pt pixTile, ok bool) {
	pt.labelY, pt.deltaY = -1, -1
	y0, y1 := t.Y, t.Y+t.H
	if label != "" {
		pt.labelY = y0
		y0++
	}
	if d.text != "" {
		y1--
		pt.deltaY = y1
	}
	mid := y1 - y0
	if mid < 1 {
		return pt, false
	}
	spark := p.sparkline() && v.Series && len(v.Vals) > 1
	sh := 0
	if spark && mid >= 4 { // under that the value takes every row
		sh = int(math.Round(float64(mid) * 0.4))
	}
	a := art{X: t.X - img.X, W: t.W, Y: t.Y - img.Y, H: t.H, ValY: y0 - img.Y, ValH: mid - sh, Fill: fill}
	if sh > 0 {
		a.SparkY, a.SpkH = y1-sh-img.Y, sh
	}
	lvl := widgets.LevelOf(v.Config, v.V)
	if !v.OK {
		lvl = widgets.NoLevel
	}
	a.Num, a.Unit = Split(widgets.Format(v.Config, v.V))
	if a.Num == "" { // a unit Split can't take apart (a mapped value): all of it big
		a.Num, a.Unit = widgets.Format(v.Config, v.V), ""
	}
	if !v.OK {
		a.Num, a.Unit = "–", ""
	}
	a.Grad, a.SparkG, a.UnitCol = ctx.Theme.G, ctx.Theme.G, render.Dim
	if col, ok := widgets.LevelColor(lvl); ok {
		a.Flat, a.SparkFlat = &col, &col
	}
	if !v.OK {
		dim := render.Dim
		a.Flat = &dim
	}
	if fill != nil {
		ink := render.Ink(*fill)
		soft := render.Lerp(ink, *fill, 0.3)
		a.Flat, a.SparkFlat, a.UnitCol = &ink, &soft, soft
	}
	if sh > 0 {
		a.Spark = sparkFractions(v)
	}
	if !pixels.Covers(a.Num + a.Unit) {
		pt.text = a.Num
		if a.Unit != "" {
			pt.text += " " + a.Unit
		}
		pt.textCol = valueColor(ctx, lvl)
		if fill != nil {
			pt.textCol = render.Ink(*fill)
		}
		pt.textY = y0 + (a.ValH-1)/2
		a.Num, a.Unit = "", ""
	}
	pt.art = a
	return pt, true
}

// sparkFractions is v's series on the sparkline's scale: the field's min
// and max when set, else from 0 for sums and counts (from the lowest value
// otherwise) to the highest; a flat series sits mid-height.
func sparkFractions(v Value) []float64 {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, x := range v.Vals {
		if !math.IsNaN(x) {
			lo, hi = math.Min(lo, x), math.Max(hi, x)
		}
	}
	if math.IsInf(lo, 1) {
		return nil
	}
	if (v.Agg == "sum" || v.Agg == "count") && lo >= 0 {
		lo = 0
	}
	out := make([]float64, len(v.Vals))
	for i, x := range v.Vals {
		switch {
		case math.IsNaN(x):
			out[i] = x
		case !(hi > lo) && v.Config.Min == nil && v.Config.Max == nil:
			out[i] = 0.5
		default:
			out[i] = widgets.Scale(v.Config, x, lo, hi)
		}
	}
	return out
}

// drawArt draws the tiles' fills, values and sparklines as one image over
// area; false while it isn't ready (the text look is drawn meanwhile).
func drawArt(c *render.Canvas, ctx widgets.DrawContext, area render.Rect, arts []art) bool {
	h := fnv.New64a()
	fmt.Fprint(h, "stat", area.W, area.H)
	for _, a := range arts {
		b := a
		b.Fill, b.Flat, b.SparkFlat = nil, nil, nil // hashed by value below
		fmt.Fprintf(h, "%+v", b)
		if a.Fill != nil {
			fmt.Fprint(h, *a.Fill)
		}
		if a.Flat != nil {
			fmt.Fprint(h, *a.Flat)
		}
		if a.SparkFlat != nil {
			fmt.Fprint(h, *a.SparkFlat)
		}
	}
	ui := render.CurrentUI() // taken now: the closure runs in the background (#266)
	cols, rows := area.W, area.H
	return ctx.Pixels.Image(c, ctx.ID, area, h.Sum64(), func(W, H int, s float64) image.Image {
		buf := pixels.NewBuffer(W, H, ui.Bg)
		kx, ky := float64(W)/float64(cols), float64(H)/float64(rows)
		for _, a := range arts {
			paintArt(buf, a, kx, ky, s, ui)
		}
		return buf.Image()
	}, ctx.OnScreen)
}

// paintArt paints one tile at kx×ky pixels per cell.
func paintArt(buf *pixels.Buffer, a art, kx, ky, s float64, ui render.UI) {
	tx0, tx1 := float64(a.X)*kx, float64(a.X+a.W)*kx
	if a.Fill != nil { // as paintFill, a column free at each side
		fx0, fx1 := int(math.Round(tx0+kx)), int(math.Round(tx1-kx))
		fy0, fy1 := int(math.Round(float64(a.Y)*ky)), int(math.Round(float64(a.Y+a.H)*ky))
		for x := fx0; x < fx1; x++ {
			f := float64(x-fx0) / float64(max(1, fx1-fx0-1))
			shade := render.Lerp(render.Lerp(*a.Fill, ui.Bg, 0.12), render.Lerp(*a.Fill, render.Hex("#ffffff"), 0.12), f)
			for y := fy0; y < fy1; y++ {
				buf.Blend(x, y, shade, 1)
			}
		}
	}

	// the value, as big as its rows and the tile's width allow
	vy0, vh := float64(a.ValY)*ky, float64(a.ValH)*ky
	room := (tx1 - tx0) - 2*kx - 2*s*2
	size := vh * 0.72 / (pixels.CapHeight(100) / 100)
	gap := func(sz float64) float64 { return 0.12 * sz }
	width := func(sz float64) float64 {
		w := pixels.TextWidth(a.Num, sz)
		if a.Unit != "" {
			w += gap(sz) + pixels.TextWidth(a.Unit, sz*unitRatio)
		}
		return w
	}
	if w := width(size); w > room && w > 0 {
		size *= room / w
	}
	if size >= 4 && a.Num != "" {
		capH := pixels.CapHeight(size)
		base := vy0 + (vh+capH)/2
		x := (tx0+tx1)/2 - width(size)/2
		col := func(_, y int) render.RGB {
			if a.Flat != nil {
				return *a.Flat
			}
			f := (base - float64(y)) / math.Max(1, capH)
			return a.Grad.At(0.2 + 0.8*f)
		}
		buf.Text(x, base, a.Num, size, col)
		if a.Unit != "" {
			ux := x + pixels.TextWidth(a.Num, size) + gap(size)
			buf.Text(ux, base, a.Unit, size*unitRatio, func(int, int) render.RGB { return a.UnitCol })
		}
	}

	if a.SpkH > 0 && len(a.Spark) > 1 {
		sy0, sy1 := float64(a.SparkY)*ky, float64(a.SparkY+a.SpkH)*ky
		sx0, sx1 := tx0+kx, tx1-kx
		buf.Sparkline(sx0, sy0, sx1, sy1, a.Spark, s, func(_, y int) render.RGB {
			if a.SparkFlat != nil {
				return *a.SparkFlat
			}
			return a.SparkG.At((sy1 - float64(y)) / math.Max(1, sy1-sy0))
		})
	}
}
