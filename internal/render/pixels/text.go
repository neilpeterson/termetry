package pixels

import (
	"math"

	"github.com/neilpeterson/termetry/internal/render"
)

// Square is the face big values are drawn in (the stat's value, the
// gauge's center, #296): digits and the letters units use, drawn from
// solid rectangles with square corners, so no font file is embedded.
// Geometry is in cap units: a digit is 1 tall, y runs down from its top.
// Sizes passed in are the em in pixels; a digit is 0.72 of it.

const capOfEm = 0.72 // a digit's height over the em

const (
	sqW  = 0.56    // a digit's width
	sqT  = 0.19    // the stroke
	sqH  = sqT / 2 // half the stroke
	sqXH = 0.38    // where lowercase letters start (x-height 0.62)
	sqWW = 0.8     // the width of m and M
	sqSp = 0.16    // the space after each glyph
	sqR  = 0.015   // corner radius, just off sharp
	sqMd = 0.5     // a digit's middle
	sqXM = 0.69    // a lowercase letter's middle
)

// glyph is one drawn rune: its advance and its rectangles.
type glyph struct {
	adv    float64
	shapes []RoundRect
}

func rect(x0, y0, x1, y1 float64) RoundRect { return RoundRect{X0: x0, Y0: y0, X1: x1, Y1: y1, R: sqR} }

// stairs is a diagonal from bottom left to top right, as n steps, over
// width w and rows y0..y1.
func stairs(x0, y0, w, y1 float64, n int) []RoundRect {
	var out []RoundRect
	sw, sh := w/float64(n), (y1-y0)/float64(n)
	for i := range n {
		out = append(out, rect(x0+float64(i)*sw, y1-float64(i+1)*sh, x0+float64(i+1)*sw, y1-float64(i)*sh))
	}
	return out
}

// segs are the digits as a seven-segment display lights them: a top, b top
// right, c bottom right, d bottom, e bottom left, f top left, g middle.
var segs = map[rune]string{
	'0': "abcdef", '2': "abged", '3': "abgcd", '4': "fgbc",
	'5': "afgcd", '6': "afgedc", '7': "abc", '8': "abcdefg", '9': "abcdfg",
	'-': "g", '–': "g", 'S': "afgcd",
}

var segRects = map[byte]RoundRect{
	'a': rect(0, 0, sqW, sqT), 'g': rect(0, sqMd-sqH, sqW, sqMd+sqH), 'd': rect(0, 1-sqT, sqW, 1),
	'f': rect(0, 0, sqT, sqMd+sqH), 'b': rect(sqW-sqT, 0, sqW, sqMd+sqH),
	'e': rect(0, sqMd-sqH, sqT, 1), 'c': rect(sqW-sqT, sqMd-sqH, sqW, 1),
}

// letters are the unit letters and signs: ms, s, %, B KB MB GB TB, /s, and
// the k, M, B of a count's scale.
var letters = map[rune]glyph{
	'.': {sqT, []RoundRect{rect(0, 1-sqT, sqT, 1)}},
	',': {sqT, []RoundRect{rect(0, 1-sqT, sqT, 1)}},
	'1': {0.36, []RoundRect{rect(0.36-sqT, 0, 0.36, 1), rect(0.36-sqT-0.16, 0, 0.36, sqT)}},
	'K': {sqW, []RoundRect{rect(0, 0, sqT, 1), rect(sqT, sqMd-sqH, sqW-sqT, sqMd+sqH),
		rect(sqW-sqT, 0, sqW, sqMd-sqH), rect(sqW-sqT, sqMd+sqH, sqW, 1)}},
	'M': {sqWW, []RoundRect{rect(0, 0, sqT, 1), rect(sqWW-sqT, 0, sqWW, 1), rect(0, 0, sqWW, sqT),
		rect(sqWW/2-sqH, 0, sqWW/2+sqH, 0.62)}},
	'B': {sqW, []RoundRect{rect(0, 0, sqT, 1), rect(0, 0, sqW, sqT), rect(0, 1-sqT, sqW, 1),
		rect(0, sqMd-sqH, sqW-sqT, sqMd+sqH), rect(sqW-sqT, 0, sqW, sqMd-sqH), rect(sqW-sqT, sqMd+sqH, sqW, 1)}},
	'G': {sqW, []RoundRect{rect(0, 0, sqW, sqT), rect(0, 0, sqT, 1), rect(0, 1-sqT, sqW, 1),
		rect(sqW-sqT, sqMd-sqH, sqW, 1), rect(sqW/2, sqMd-sqH, sqW, sqMd+sqH)}},
	'T': {sqW, []RoundRect{rect(0, 0, sqW, sqT), rect(sqW/2-sqH, 0, sqW/2+sqH, 1)}},
	'm': {sqWW, []RoundRect{rect(0, sqXH, sqWW, sqXH+sqT), rect(0, sqXH, sqT, 1),
		rect(sqWW/2-sqH, sqXH, sqWW/2+sqH, 1), rect(sqWW-sqT, sqXH, sqWW, 1)}},
	's': {sqW, []RoundRect{rect(0, sqXH, sqW, sqXH+sqT), rect(0, sqXH, sqT, sqXM+sqH),
		rect(0, sqXM-sqH, sqW, sqXM+sqH), rect(sqW-sqT, sqXM-sqH, sqW, 1), rect(0, 1-sqT, sqW, 1)}},
	'k': {sqW, []RoundRect{rect(0, 0, sqT, 1), rect(sqT, sqXM-sqH, sqW-sqT, sqXM+sqH),
		rect(sqW-sqT, sqXH, sqW, sqXM-sqH), rect(sqW-sqT, sqXM+sqH, sqW, 1)}},
	'%': {0.72, append([]RoundRect{rect(0, 0, 0.24, 0.26), rect(0.72-0.24, 0.74, 0.72, 1)}, stairs(0, 0, 0.72, 1, 5)...)},
	'/': {0.5, stairs(0, 0, 0.5, 1, 5)},
}

func isLetter(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '%' || r == '/'
}

// squareGlyph is r's glyph; false for a rune Square doesn't draw.
func squareGlyph(r rune) (glyph, bool) {
	if g, ok := letters[r]; ok {
		return g, true
	}
	on, ok := segs[r]
	if !ok {
		return glyph{}, false
	}
	shapes := make([]RoundRect, 0, len(on))
	for i := 0; i < len(on); i++ {
		shapes = append(shapes, segRects[on[i]])
	}
	return glyph{adv: sqW, shapes: shapes}, true
}

// Covers reports whether Square draws every rune of s (a space counts):
// a value it can't draw (a value mapping's text) is drawn as terminal text.
func Covers(s string) bool {
	for _, r := range s {
		if _, ok := squareGlyph(r); !ok && r != ' ' {
			return false
		}
	}
	return true
}

// space is a space's advance, in cap units.
const space = 0.3

// TextWidth is how wide s is at size px (its em, in pixels). Runes Square
// doesn't draw take no room.
func TextWidth(s string, px float64) float64 {
	cap := px * capOfEm
	w := 0.0
	for _, r := range s {
		if g, ok := squareGlyph(r); ok {
			w += (g.adv + sqSp) * cap
		} else if r == ' ' {
			w += space * cap
		}
	}
	return w
}

// CapHeight is a digit's height at size px: what to center numbers on.
func CapHeight(px float64) float64 { return px * capOfEm }

// Text draws s anti-aliased with its left end at x and its baseline at y
// (pixels), size px, each pixel colored by col(x, y). Runes Square doesn't
// draw are skipped (check Covers first).
func (b *Buffer) Text(x, y float64, s string, px float64, col func(x, y int) render.RGB) {
	cap := px * capOfEm
	top := y - cap
	for _, r := range s {
		g, ok := squareGlyph(r)
		if !ok {
			if r == ' ' {
				x += space * cap
			}
			continue
		}
		x0, y0 := x, top
		ix0, iy0 := max(0, int(x0)-2), max(0, int(y0)-2)
		ix1, iy1 := min(b.W, int(x0+g.adv*cap)+3), min(b.H, int(y0+cap)+3)
		for py := iy0; py < iy1; py++ {
			for px := ix0; px < ix1; px++ {
				d := math.Inf(1)
				for _, q := range g.shapes {
					q := RoundRect{X0: x0 + q.X0*cap, Y0: y0 + q.Y0*cap, X1: x0 + q.X1*cap, Y1: y0 + q.Y1*cap, R: q.R * cap}
					d = math.Min(d, q.Dist(float64(px)+0.5, float64(py)+0.5))
				}
				if cov := math.Max(0, math.Min(1, 0.5-d)); cov > 0 {
					b.Blend(px, py, col(px, py), cov)
				}
			}
		}
		x += (g.adv + sqSp) * cap
	}
}
