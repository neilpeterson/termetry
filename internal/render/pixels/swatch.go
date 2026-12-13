package pixels

import (
	"fmt"
	"hash/fnv"
	"image"
	"math"

	"github.com/neilpeterson/termetry/internal/render"
)

// swatchBase offsets a pane's legend image id from its chart image id.
const swatchBase = 100000

// Shape is a legend swatch's shape.
type Shape int

const (
	// Stroke is a short rounded line over two cells: a line series.
	Stroke Shape = iota
	// Square is a rounded square in one cell: a slice, a bar, a color.
	Square
)

// Swatch is one legend mark at cell (X, Y) of the canvas.
type Swatch struct {
	X, Y  int
	Shape Shape
	Color render.RGB
	// W is the width in cells; 0 is the shape's own (a stroke two, a
	// square one).
	W int
}

// Cells is how many cells wide the swatch is.
func (s Swatch) Cells() int {
	if s.W > 0 {
		return s.W
	}
	if s.Shape == Stroke {
		return 2
	}
	return 1
}

// Swatches draws a pane's legend marks as one image under the text layer:
// the cells the marks sit on are blanked, the text between them is kept. It
// reports false when there is no image to show yet (the caller draws the
// text glyphs meanwhile).
func (c *Compositor) Swatches(cv *render.Canvas, id int, marks []Swatch, onScreen bool) bool {
	if c == nil || !c.Enabled || len(marks) == 0 {
		return false
	}
	x0, y0, x1, y1 := math.MaxInt, math.MaxInt, math.MinInt, math.MinInt
	for _, m := range marks {
		x0, y0 = min(x0, m.X), min(y0, m.Y)
		x1, y1 = max(x1, m.X+m.Cells()), max(y1, m.Y+1)
	}
	area := render.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	h := fnv.New64a()
	local := make([]Swatch, len(marks))
	for i, m := range marks {
		local[i] = m
		local[i].X, local[i].Y = m.X-x0, m.Y-y0
		fmt.Fprint(h, local[i])
	}
	if !c.image(cv, idBase+swatchBase+id, area, h.Sum64(), func(W, H int, s float64) image.Image {
		return RasterSwatches(local, area.W, area.H, W, H, s, render.CurrentUI())
	}, onScreen, false, false) {
		return false
	}
	for _, m := range marks {
		for dx := 0; dx < m.Cells(); dx++ {
			cv.Set(m.X+dx, m.Y, ' ', render.Text, false)
		}
	}
	return true
}

// RasterSwatches draws marks (in cells of a cols×rows area) at W×H pixels.
func RasterSwatches(marks []Swatch, cols, rows, W, H int, s float64, ui render.UI) image.Image {
	buf := NewBuffer(W, H, ui.Bg)
	cw, ch := float64(W)/float64(cols), float64(H)/float64(rows)
	for _, m := range marks {
		cx, cy := (float64(m.X)+float64(m.Cells())/2)*cw, (float64(m.Y)+0.5)*ch
		var q RoundRect
		switch m.Shape {
		case Stroke:
			hw, hh := float64(m.Cells())*cw/2-1.5*s, 1.5*s
			q = RoundRect{X0: cx - hw, Y0: cy - hh, X1: cx + hw, Y1: cy + hh, R: hh}
		default:
			r := math.Min(cw, ch) * 0.4
			q = RoundRect{X0: cx - r, Y0: cy - r, X1: cx + r, Y1: cy + r, R: r * 0.4}
		}
		col := m.Color
		buf.Fill(q, func(int) render.RGB { return col }, 3*s, 0.18)
	}
	return buf.Image()
}
