package pixels

import (
	"math"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
)

// Sparkline draws a small line chart in the box x0..x1, y0..y1 (pixels):
// fr are the values as fractions of the box's height (0 = bottom, 1 = top;
// NaN = missing, bridged), oldest first, drawn as a monotone curve with an
// anti-aliased stroke, a faint glow and a gradient area under it that fades
// toward the bottom, as the line pane's. col is the color at pixel (x, y);
// s scales the stroke (1 at 16px-tall cells).
func (b *Buffer) Sparkline(x0, y0, x1, y1 float64, fr []float64, s float64, col func(x, y int) render.RGB) {
	vals := bridge(fr)
	if len(vals) == 0 || x1-x0 < 2 || y1-y0 < 2 {
		return
	}
	hw := 0.85 * s // half stroke width
	pad := hw + 0.5
	top, bot := y0+pad, y1-pad
	W := int(math.Ceil(x1 - x0))
	ys := chart.Monotone(vals, W)
	if len(vals) > W {
		ys, _, _ = chart.ToDots(vals, W)
	}
	py := make([]float64, W)
	for i, v := range ys {
		py[i] = bot - math.Max(0, math.Min(1, v))*(bot-top)
	}
	// the area: brighter toward the line, nearly gone at the bottom
	for i := 0; i < W; i++ {
		x := int(x0) + i
		for y := int(py[i]); y < int(math.Ceil(y1)); y++ {
			edge := math.Min(float64(y)+1-py[i], 1)
			if edge <= 0 {
				continue
			}
			near := 1 - (float64(y)-py[i])/math.Max(1, y1-py[i])
			b.Blend(x, y, col(x, y), edge*(0.04+0.34*near*near*near))
		}
	}
	// the stroke and its glow, from the distance to the curve's segments
	gr := 3.5 * s
	X0, X1 := int(math.Floor(x0-gr)), int(math.Ceil(x1+gr))
	Y0, Y1 := int(math.Floor(y0-gr)), int(math.Ceil(y1+gr))
	for y := max(0, Y0); y < min(b.H, Y1); y++ {
		qy := float64(y) + 0.5
		for x := max(0, X0); x < min(b.W, X1); x++ {
			qx := float64(x) + 0.5
			d := math.Inf(1)
			i := int(qx - x0)
			for j := max(0, i-int(gr)-2); j < min(W-1, i+int(gr)+2); j++ {
				ax, ay := x0+float64(j)+0.5, py[j]
				bx, by := ax+1, py[j+1]
				dx, dy := bx-ax, by-ay
				t := math.Max(0, math.Min(1, ((qx-ax)*dx+(qy-ay)*dy)/(dx*dx+dy*dy)))
				ex, ey := qx-(ax+t*dx), qy-(ay+t*dy)
				d = math.Min(d, math.Hypot(ex, ey))
			}
			if W == 1 {
				d = math.Abs(qy - py[0])
			}
			if d >= gr {
				continue
			}
			c := col(x, y)
			f := 1 - d/gr
			b.Blend(x, y, c, f*f*0.14)
			if cov := hw + 0.5 - d; cov > 0 {
				b.Blend(x, y, c, cov)
			}
		}
	}
}

// bridge fills missing values with the nearest earlier one (the first
// with the nearest later one); all missing is none.
func bridge(fr []float64) []float64 {
	out := make([]float64, len(fr))
	last, seen := math.NaN(), false
	for i, v := range fr {
		if !math.IsNaN(v) {
			last, seen = v, true
		}
		out[i] = last
	}
	if !seen {
		return nil
	}
	for i := len(out) - 1; i >= 0; i-- {
		if math.IsNaN(out[i]) {
			out[i] = out[i+1]
		}
	}
	return out
}
