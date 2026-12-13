package pixels

import (
	"image"
	"math"

	"github.com/neilpeterson/termetry/internal/render"
)

// Buffer is a float RGB image that widget rasterizers paint into, starting
// from the owned background; Image converts it for transmitting.
type Buffer struct {
	W, H int
	px   []float64
}

// NewBuffer returns a W×H buffer filled with bg.
func NewBuffer(W, H int, bg render.RGB) *Buffer {
	b := &Buffer{W: W, H: H, px: make([]float64, W*H*3)}
	for i := 0; i < W*H; i++ {
		b.px[i*3], b.px[i*3+1], b.px[i*3+2] = float64(bg.R), float64(bg.G), float64(bg.B)
	}
	return b
}

// Blend mixes color c into pixel (x, y) with alpha a (0..1).
func (b *Buffer) Blend(x, y int, c render.RGB, a float64) {
	if a <= 0 || x < 0 || y < 0 || x >= b.W || y >= b.H {
		return
	}
	a = math.Min(a, 1)
	i := (y*b.W + x) * 3
	// The explicit float64 conversions stop arm64 fusing multiply and add,
	// so images are the same on every platform.
	b.px[i] = float64(b.px[i] + float64((float64(c.R)-b.px[i])*a))
	b.px[i+1] = float64(b.px[i+1] + float64((float64(c.G)-b.px[i+1])*a))
	b.px[i+2] = float64(b.px[i+2] + float64((float64(c.B)-b.px[i+2])*a))
}

// At is pixel (x, y)'s color.
func (b *Buffer) At(x, y int) render.RGB {
	i := (y*b.W + x) * 3
	f := func(v float64) uint8 { return uint8(math.Max(0, math.Min(255, v+0.5))) }
	return render.RGB{R: f(b.px[i]), G: f(b.px[i+1]), B: f(b.px[i+2])}
}

// Image is the buffer as an opaque image.
func (b *Buffer) Image() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, b.W, b.H))
	for y := 0; y < b.H; y++ {
		for x := 0; x < b.W; x++ {
			c := b.At(x, y)
			i := (y*b.W + x) * 4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
		}
	}
	return img
}

// RoundRect is a rectangle with fully rounded ends (a capsule when r is
// half its height), in pixels.
type RoundRect struct{ X0, Y0, X1, Y1, R float64 }

// Dist is the signed distance from (px, py) to the shape's edge: negative
// inside.
func (q RoundRect) Dist(px, py float64) float64 {
	r := math.Min(q.R, math.Min(q.X1-q.X0, q.Y1-q.Y0)/2)
	cx, cy := (q.X0+q.X1)/2, (q.Y0+q.Y1)/2
	hx, hy := (q.X1-q.X0)/2-r, (q.Y1-q.Y0)/2-r
	dx, dy := math.Abs(px-cx)-hx, math.Abs(py-cy)-hy
	out := math.Hypot(math.Max(dx, 0), math.Max(dy, 0))
	return float64(out + math.Min(math.Max(dx, dy), 0) - r)
}

// Fill paints the shape anti-aliased, each pixel colored by col(x) (a
// gradient along its length), with a soft glow of radius glow pixels and
// peak strength around it (glow 0 = none).
func (b *Buffer) Fill(q RoundRect, col func(x int) render.RGB, glow, strength float64) {
	pad := glow + 1
	for y := max(0, int(q.Y0-pad)); y < min(b.H, int(q.Y1+pad)+1); y++ {
		for x := max(0, int(q.X0-pad)); x < min(b.W, int(q.X1+pad)+1); x++ {
			d := q.Dist(float64(x)+0.5, float64(y)+0.5)
			c := col(x)
			if glow > 0 && d > 0 && d < glow {
				f := 1 - d/glow
				b.Blend(x, y, c, float64(f*f)*strength)
			}
			if cov := 0.5 - d; cov > 0 {
				b.Blend(x, y, c, cov)
			}
		}
	}
}

// Track paints a meter's faint track: a thin rounded line from x0 to x1
// centered on cy, in col (the grid color). s scales it.
func (b *Buffer) Track(x0, x1, cy float64, col render.RGB, s float64) {
	b.Fill(RoundRect{X0: x0, Y0: cy - 1.5*s, X1: x1, Y1: cy + 1.5*s, R: 1.5 * s},
		func(int) render.RGB { return col }, 0, 0)
}

// Bar paints a meter's bar from x a to e, thick pixels tall and centered
// on cy: anti-aliased with rounded ends, g's gradient along the bar's own
// length from where it starts (a, or e when left: a negative value growing
// left from 0), and a soft glow. A bar shorter than it is thick is a round
// dot; one under half a pixel isn't drawn. The bar and table panes share it.
func (b *Buffer) Bar(a, e, cy, thick float64, left bool, g render.Gradient, s float64) {
	if e-a < 0.5 {
		return
	}
	if e-a < thick {
		if left {
			a = e - thick
		} else {
			e = a + thick
		}
	}
	from, span := a, math.Max(1, e-a)
	if left {
		from, span = e, -math.Max(1, e-a)
	}
	col := func(x int) render.RGB { return g.At((float64(x) + 0.5 - from) / span) }
	b.Fill(RoundRect{X0: a, Y0: cy - thick/2, X1: e, Y1: cy + thick/2, R: thick / 2}, col, 5*s, 0.35)
}
