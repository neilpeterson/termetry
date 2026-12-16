// Package chart draws line charts into a render.Canvas as text (blocks and
// braille), with the shared data path (monotone interpolation, a min/max
// envelope when points are dense) that the pixels renderer uses too.
package chart

import (
	"math"

	"github.com/neilpeterson/termetry/internal/render"
)

// Line is one series to draw, back to front.
type Line struct {
	Key   string // series key (total, 2xx, 4xx…)
	Label string // legend and tooltip label
	Vals  []float64
	G     render.Gradient // color by height
	Fill  bool            // gradient area fill under the line
	// Error marks an error series (5xx): besides its red, a ! in its legend
	// swatch and last-value tag, so it doesn't rely on color alone (#111).
	Error bool
}

// Scale maps values onto the graph height: Lo at the bottom, Top at the top.
type Scale struct{ Lo, Top float64 }

// Frac returns v's height as 0..1.
func (s Scale) Frac(v float64) float64 {
	if s.Top <= s.Lo {
		return 0
	}
	return (v - s.Lo) / (s.Top - s.Lo)
}

// Draw draws lines into the graph area gr as text: filled series as an
// eighth-block area, others as braille lines on top (#154: the only text
// style; pixels, in render/pixels, falls back to it). It returns each line's
// top dot row (0..gr.H*4-1, braille resolution) per dot column (gr.W*2),
// which the hover markers and value tags use whatever draws the chart.
func Draw(c *render.Canvas, gr render.Rect, lines []Line, sc Scale) [][]int {
	if gr.W <= 0 || gr.H <= 0 || len(lines) == 0 {
		return make([][]int, len(lines))
	}
	return drawBlocks(c, gr, lines, sc)
}

// ---------- shared data path ----------

// Monotone resamples y to n points with monotone cubic (Fritsch-Carlson)
// interpolation: smooth curves that never overshoot the data.
func Monotone(y []float64, n int) []float64 {
	k := len(y)
	out := make([]float64, n)
	if k == 0 || n == 0 {
		return out
	}
	if k == 1 || n == 1 {
		for i := range out {
			out[i] = y[0]
		}
		return out
	}
	d := make([]float64, k-1)
	for i := range d {
		d[i] = y[i+1] - y[i]
	}
	m := make([]float64, k)
	m[0], m[k-1] = d[0], d[k-2]
	for i := 1; i < k-1; i++ {
		if d[i-1]*d[i] > 0 {
			m[i] = (d[i-1] + d[i]) / 2
		}
	}
	for i := range d {
		if d[i] == 0 {
			m[i], m[i+1] = 0, 0
			continue
		}
		a, b := m[i]/d[i], m[i+1]/d[i]
		if s := a*a + b*b; s > 9 {
			t := 3 / math.Sqrt(s)
			m[i], m[i+1] = t*a*d[i], t*b*d[i]
		}
	}
	for x := range out {
		pos := float64(x) * float64(k-1) / float64(n-1)
		i := min(int(pos), k-2)
		t := pos - float64(i)
		t2, t3 := t*t, t*t*t
		out[x] = (2*t3-3*t2+1)*y[i] + (t3-2*t2+t)*m[i] + (-2*t3+3*t2)*y[i+1] + (t3-t2)*m[i+1]
	}
	return out
}

// ToDots maps a series onto n dot columns: smooth interpolation when
// sparse, and a min/max envelope when dense, so spikes never disappear.
func ToDots(v []float64, n int) (mid, lo, hi []float64) {
	if len(v) <= n {
		mid = Monotone(v, n)
		return mid, mid, mid
	}
	mid, lo, hi = make([]float64, n), make([]float64, n), make([]float64, n)
	k := len(v)
	for i := 0; i < n; i++ {
		a, b := i*k/n, max(i*k/n+1, (i+1)*k/n)
		lo[i], hi[i] = math.Inf(1), math.Inf(-1)
		s := 0.0
		for _, x := range v[a:b] {
			s += x
			lo[i], hi[i] = math.Min(lo[i], x), math.Max(hi[i], x)
		}
		mid[i] = s / float64(b-a)
	}
	return
}

// LineTops gives each line's top dot row per braille dot column.
func LineTops(gr render.Rect, lines []Line, sc Scale) [][]int {
	n, dots := gr.W*2, gr.H*4
	out := make([][]int, len(lines))
	for li, l := range lines {
		_, _, hi := ToDots(l.Vals, n)
		out[li] = make([]int, n)
		for x := range hi {
			out[li][x] = max(0, min(dots-1, int(math.Round(sc.Frac(hi[x])*float64(dots-1)))))
		}
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// ---------- braille ----------

var (
	leftBits  = [4]rune{0x01, 0x02, 0x04, 0x40} // braille dot rows, top → bottom
	rightBits = [4]rune{0x08, 0x10, 0x20, 0x80}
)

// braille turns a cell's dots (rows top to bottom) into its braille rune.
func braille(on [2][4]bool) rune {
	var bits rune
	for r := 0; r < 4; r++ {
		if on[0][r] {
			bits |= leftBits[r]
		}
		if on[1][r] {
			bits |= rightBits[r]
		}
	}
	return 0x2800 + bits
}

// drawBraille is the dot-grid renderer: 2 dot columns and 4 dot rows per
// cell.
func drawBraille(c *render.Canvas, gr render.Rect, lines []Line, sc Scale) [][]int {
	const sub = 4
	n, dots := gr.W*2, gr.H*sub
	owner := make([][]int8, n)
	for x := range owner {
		owner[x] = make([]int8, dots)
		for d := range owner[x] {
			owner[x][d] = -1
		}
	}
	toY := func(v float64) int {
		return max(0, min(dots-1, int(math.Round(sc.Frac(v)*float64(dots-1)))))
	}
	tops := make([][]int, len(lines))
	for li, l := range lines {
		mid, lo, hi := ToDots(l.Vals, n)
		tops[li] = make([]int, n)
		px, py := -1, 0
		for x := 0; x < n; x++ {
			y := toY(mid[x])
			tops[li][x] = toY(hi[x])
			for d := toY(lo[x]); d <= toY(hi[x]); d++ {
				owner[x][d] = int8(li)
			}
			if px >= 0 { // Bresenham from the previous point
				x0, y0, x1, y1 := px, py, x, y
				dx, dy := x1-x0, -abs(y1-y0)
				sy := 1
				if y0 > y1 {
					sy = -1
				}
				e := dx + dy
				for {
					owner[x0][y0] = int8(li)
					if x0 == x1 && y0 == y1 {
						break
					}
					if e2 := 2 * e; e2 >= dy {
						e += dy
						x0++
					} else {
						e += dx
						y0 += sy
					}
				}
			}
			px, py = x, y
		}
	}

	// gradient area fill: background fades from the line down to the axis
	for li, l := range lines {
		if !l.Fill {
			continue
		}
		for cx := 0; cx < gr.W; cx++ {
			ld := max(tops[li][cx*2], tops[li][cx*2+1])
			lineRow, part := ld/sub, float64(ld%sub+1)/float64(sub+1)
			for row := 0; row <= lineRow && row < gr.H; row++ {
				near := float64(row+1) / float64(lineRow+1)
				col := l.G.At((float64(row) + 0.5) / float64(gr.H))
				a := 0.04 + 0.26*near*near
				if row == lineRow {
					a *= part // the line's cell is only partly under it
				}
				c.Paint(gr.X+cx, gr.Y+gr.H-1-row, render.Lerp(c.UI.Bg, col, a))
			}
		}
	}

	// glyphs: the front-most line owning most dots colors the cell
	for cx := 0; cx < gr.W; cx++ {
		for row := 0; row < gr.H; row++ {
			var on [2][4]bool
			any := false
			votes := make([]int, len(lines))
			for k := 0; k < sub; k++ {
				d := row*sub + k
				for i := 0; i < 2; i++ {
					if o := owner[cx*2+i][d]; o >= 0 {
						on[i][sub-1-k] = true
						votes[o]++
						any = true
					}
				}
			}
			if !any {
				continue
			}
			best := -1
			for li, v := range votes {
				if v > 0 && (best < 0 || v >= votes[best]) {
					best = li
				}
			}
			c.Set(gr.X+cx, gr.Y+gr.H-1-row, braille(on), lines[best].G.At((float64(row)+0.5)/float64(gr.H)), false)
		}
	}
	for li := range tops { // overlays work in braille dot rows
		for x := range tops[li] {
			tops[li][x] = tops[li][x] * 4 / sub
		}
	}
	return tops
}

// ---------- blocks ----------

var eighths = []rune(" ▁▂▃▄▅▆▇█")

// drawBlocks draws filled series as an eighth-block area (bright at the top
// edge, fading toward the axis); other series as braille lines on top.
func drawBlocks(c *render.Canvas, gr render.Rect, lines []Line, sc Scale) [][]int {
	var rest []Line
	for _, l := range lines {
		if !l.Fill {
			rest = append(rest, l)
			continue
		}
		vals := Monotone(l.Vals, gr.W)
		if len(l.Vals) > gr.W {
			vals, _, _ = ToDots(l.Vals, gr.W)
		}
		for cx, v := range vals {
			h := int(math.Round(math.Max(0, sc.Frac(v)) * float64(gr.H*8)))
			full, frac := h/8, h%8
			for row := 0; row <= min(full, gr.H-1); row++ {
				ch := '█'
				if row == full {
					if frac == 0 {
						break
					}
					ch = eighths[frac]
				}
				t := (float64(row) + 0.5) / float64(gr.H)
				near := float64(row+1) / float64(full+1)
				col := render.Lerp(c.UI.Bg, l.G.At(t), 0.25+0.75*near*near)
				y := gr.Y + gr.H - 1 - row
				c.Set(gr.X+cx, y, ch, col, false)
				if ch == '█' {
					c.Paint(gr.X+cx, y, col) // lines drawn over it keep the area behind them
				}
			}
		}
	}
	if len(rest) > 0 {
		drawBraille(c, gr, rest, sc)
	}
	return LineTops(gr, lines, sc)
}
