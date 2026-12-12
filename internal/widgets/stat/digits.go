package stat

import (
	"math"
	"strings"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// glyphs are the big digits: 5 pixel rows each, drawn 3 rows tall in
// half-blocks (two pixels per cell, with a blank pixel row on top so they
// sit on the unit's baseline).
var glyphs = map[rune][5]string{
	'0': {"###", "#.#", "#.#", "#.#", "###"},
	'1': {".#.", "##.", ".#.", ".#.", "###"},
	'2': {"###", "..#", "###", "#..", "###"},
	'3': {"###", "..#", ".##", "..#", "###"},
	'4': {"#.#", "#.#", "###", "..#", "..#"},
	'5': {"###", "#..", "###", "..#", "###"},
	'6': {"###", "#..", "###", "#.#", "###"},
	'7': {"###", "..#", "..#", "..#", "..#"},
	'8': {"###", "#.#", "###", "#.#", "###"},
	'9': {"###", "#.#", "###", "..#", "###"},
	'.': {".", ".", ".", ".", "#"},
	',': {".", ".", ".", ".", "#"},
	'-': {"...", "...", "###", "...", "..."},
	'k': {"#..", "#.#", "##.", "#.#", "#.#"},
	'M': {"#...#", "##.##", "#.#.#", "#...#", "#...#"},
	'B': {"##.", "#.#", "##.", "#.#", "##."},
}

// Split separates a formatted value into what's drawn big (the number and
// a k, M or B magnitude) and the unit drawn dim beside it.
func Split(s string) (num, unit string) {
	i := 0
	for _, r := range s {
		if _, ok := glyphs[r]; !ok {
			break
		}
		i += len(string(r))
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// BigWidth is the columns num takes in big digits (a column between glyphs).
func BigWidth(num string) int {
	w := 0
	for i, r := range []rune(num) {
		if i > 0 {
			w++
		}
		w += len(glyphs[r][0])
	}
	return w
}

// fits reports whether v's big digits and unit fit in w columns.
func fits(v Value, w int) bool {
	num, unit := Split(widgets.Format(v.Config, v.V))
	if !v.OK {
		return true
	}
	if num == "" {
		return false
	}
	need := BigWidth(num)
	if unit != "" {
		need += 1 + render.Width(unit)
	}
	return need <= w
}

// DrawBig draws num in big digits from (x, y), three rows tall: a vertical
// theme gradient, or flat in the warn or critical color at that level.
func DrawBig(c *render.Canvas, x, y int, num string, ctx widgets.DrawContext, l widgets.Level) {
	flat, isFlat := widgets.LevelColor(l)
	drawBigIn(c, x, y, num, func(row int) render.RGB {
		if isFlat {
			return flat
		}
		return ctx.Theme.G.At(1 - 0.8*float64(row)/5)
	}, render.Dim)
}

// drawBigIn draws num in big digits, each pixel row (0..5, top to bottom)
// in px's color; dash colors the "–" of no value.
func drawBigIn(c *render.Canvas, x, y int, num string, px func(row int) render.RGB, dash render.RGB) {
	if num == "–" { // no value
		c.Text(x, y+1, "–", dash, false)
		return
	}
	for _, r := range num {
		g := glyphs[r]
		on := func(row, col int) bool { // row in 0..5; row 0 is the blank top
			return row > 0 && g[row-1][col] == '#'
		}
		for col := range len(g[0]) {
			for cy := range 3 {
				top, bot := on(2*cy, col), on(2*cy+1, col)
				cx, cyy := x+col, y+cy
				switch {
				case top && bot:
					c.Set(cx, cyy, '▀', px(2*cy), false)
					c.Paint(cx, cyy, px(2*cy+1))
				case top:
					c.Set(cx, cyy, '▀', px(2*cy), false)
				case bot:
					c.Set(cx, cyy, '▄', px(2*cy+1), false)
				}
			}
		}
		x += len(g[0]) + 1
	}
}

var bars = []rune("▁▂▃▄▅▆▇█")

// drawSpark draws v's series as one row of w bars from x: each cell is the
// mean of its points, its height on the field's scale (from 0 for sums and
// counts, else from the lowest value), its color along the theme gradient,
// or the warn or critical color when the cell is at that level.
// On a filled tile, on is the one color every cell takes.
func drawSpark(c *render.Canvas, x, y, w int, v Value, on *render.RGB, ctx widgets.DrawContext) {
	if w <= 0 {
		return
	}
	n := len(v.Vals)
	cells := make([]float64, w)
	lo, hi := math.Inf(1), math.Inf(-1)
	for j := range cells {
		a, b := j*n/w, max(j*n/w+1, (j+1)*n/w)
		s, k := 0.0, 0
		for _, x := range v.Vals[a:min(b, n)] {
			if !math.IsNaN(x) {
				s += x
				k++
			}
		}
		cells[j] = math.NaN()
		if k > 0 {
			cells[j] = s / float64(k)
			lo, hi = math.Min(lo, cells[j]), math.Max(hi, cells[j])
		}
	}
	if math.IsInf(lo, 1) {
		return
	}
	if (v.Agg == "sum" || v.Agg == "count") && lo >= 0 {
		lo = 0
	}
	for j, cv := range cells {
		if math.IsNaN(cv) {
			continue
		}
		f := widgets.Scale(v.Config, cv, lo, hi)
		if !(hi > lo) && v.Config.Min == nil && v.Config.Max == nil {
			f = 0.5 // a flat series sits mid-height
		}
		col := ctx.Theme.G.At(float64(j) / float64(max(1, w-1)))
		if lc, ok := widgets.LevelColor(widgets.LevelOf(v.Config, cv)); ok {
			col = lc
		}
		if on != nil {
			col = *on
		}
		c.Set(x+j, y, bars[int(math.Round(f*float64(len(bars)-1)))], col, false)
	}
}
