package picture

import (
	"bytes"
	"fmt"
	"html"
	"strings"
)

// SVG draws the screen. Blocks and box lines are shapes, so they meet
// whatever font the reader has; other text is held to its cells. crop
// starts at the first pane (see Rows).
func (s *Screen) SVG(crop bool) []byte { return s.SVGRows(s.Rows(crop)) }

// SVGRows draws the rows from top up to end.
func (s *Screen) SVGRows(top, end int) []byte {
	bg := s.At(0, 0).Bg
	W, H := s.W*CellW+2*Pad, (end-top)*CellH+2*Pad
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="%s" font-size="15"><rect width="100%%" height="100%%" rx="10" fill="%s"/><g transform="translate(%d %d)">`, W, H, W, H, Mono, bg, Pad, Pad-top*CellH)
	for y := top; y < end; y++ {
		for x := 0; x < s.W; {
			e := s.run(y, x, func(a, b *Cell) bool { return a.Bg == b.Bg })
			if c := s.At(x, y).Bg; c != bg {
				fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" fill="%s" shape-rendering="crispEdges"/>`, x*CellW, y*CellH, (e-x)*CellW, CellH, c)
			}
			x = e
		}
	}
	for _, p := range s.Imgs {
		fmt.Fprintf(&b, `<image x="%d" y="%d" width="%d" height="%d" preserveAspectRatio="none" href="data:image/png;base64,%s"/>`, p.X*CellW, p.Y*CellH, p.W*CellW, p.H*CellH, p.PNG)
	}
	for y := top; y < end; y++ {
		for x := 0; x < s.W; {
			c := s.At(x, y)
			switch {
			case c.Ch == ' ':
				x++
			case isBlock(c.Ch):
				e := s.run(y, x, func(a, b *Cell) bool { return a.Ch == b.Ch && a.Fg == b.Fg })
				block(func(x, y, w, h, op float64) {
					o := ""
					if op < 1 {
						o = fmt.Sprintf(` fill-opacity="%g"`, op)
					}
					fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" fill="%s"%s/>`, x, y, w, h, c.Fg, o)
				}, c.Ch, x, y, e-x)
				x = e
			case lines[c.Ch] != "":
				d, e, width := s.line(x, y)
				fmt.Fprintf(&b, `<path d="%s" transform="translate(%d %d)" fill="none" stroke="%s" stroke-width="%g"/>`, d, x*CellW, y*CellH, c.Fg, width)
				x = e
			default:
				x = s.text(&b, x, y)
			}
		}
	}
	b.WriteString("</g></svg>\n")
	return b.Bytes()
}

// line is the path of the box line at (x, y), the column after it (a run of
// ─ or ━ is one path) and its width.
func (s *Screen) line(x, y int) (string, int, float64) {
	c := s.At(x, y)
	e := x + 1
	if c.Ch == '─' || c.Ch == '━' {
		e = s.run(y, x, func(a, b *Cell) bool { return a.Ch == b.Ch && a.Fg == b.Fg })
	}
	d, width := lines[c.Ch], 1.0
	if e-x > 1 {
		d = fmt.Sprintf("M0 9.5h%d", (e-x)*CellW)
	}
	if c.Ch == '━' {
		width = 2.5
	}
	return d, e, width
}

// text draws the run of text from (x, y) and returns the column after it. A
// symbol is drawn alone, centered in its cell.
func (s *Screen) text(b *bytes.Buffer, x, y int) int {
	c := s.At(x, y)
	e := x + 1
	if ascii(c.Ch) {
		for e < s.W {
			n := s.At(e, y)
			if ascii(n.Ch) && n.Fg == c.Fg && n.Bold == c.Bold {
				e++
				continue
			}
			// one space inside a run keeps words together
			if n.Ch == ' ' && e+1 < s.W && ascii(s.At(e+1, y).Ch) && s.At(e+1, y).Fg == c.Fg && s.At(e+1, y).Bold == c.Bold {
				e += 2
				continue
			}
			break
		}
	}
	var t strings.Builder
	for i := x; i < e; i++ {
		t.WriteRune(s.At(i, y).Ch)
	}
	weight := ""
	if c.Bold {
		weight = ` font-weight="700"`
	}
	base := float64(y*CellH) + 14
	if ascii(c.Ch) {
		fmt.Fprintf(b, `<text x="%d" y="%g" textLength="%d" lengthAdjust="spacingAndGlyphs" fill="%s"%s>%s</text>`, x*CellW, base, (e-x)*CellW, c.Fg, weight, html.EscapeString(t.String()))
	} else {
		fmt.Fprintf(b, `<text x="%g" y="%g" text-anchor="middle" fill="%s"%s>%s</text>`, (float64(x)+.5)*CellW, base, c.Fg, weight, html.EscapeString(t.String()))
	}
	return e
}

func ascii(r rune) bool { return r > ' ' && r < 0x7f }

func isBlock(r rune) bool { return r >= 0x2580 && r <= 0x259f }

// block draws n block elements in a row from cell (x, y), as rects in the
// picture's units (op is the fill's opacity).
func block(rect func(x, y, w, h, op float64), ch rune, x, y, n int) {
	X, Y, W, H := float64(x*CellW), float64(y*CellH), float64(n*CellW), float64(CellH)
	each := func(f func(x float64)) { // not mergeable across cells
		for i := range n {
			f(X + float64(i*CellW))
		}
	}
	switch {
	case ch == 0x2580: // ▀
		rect(X, Y, W, H/2, 1)
	case ch >= 0x2581 && ch <= 0x2588: // ▁ to █
		h := H * float64(ch-0x2580) / 8
		rect(X, Y+H-h, W, h, 1)
	case ch >= 0x2589 && ch <= 0x258f: // ▉ to ▏
		w := float64(CellW) * float64(0x2590-ch) / 8
		each(func(x float64) { rect(x, Y, w, H, 1) })
	case ch == 0x2590: // ▐
		each(func(x float64) { rect(x+CellW/2., Y, CellW/2., H, 1) })
	case ch >= 0x2591 && ch <= 0x2593: // ░ ▒ ▓
		rect(X, Y, W, H, .25*float64(ch-0x2590))
	case ch == 0x2594: // ▔
		rect(X, Y, W, H/8, 1)
	case ch == 0x2595: // ▕
		each(func(x float64) { rect(x+CellW*7/8., Y, CellW/8., H, 1) })
	default: // quadrants, as upper left, upper right, lower left, lower right
		q := []string{"0010", "0001", "1000", "1011", "1001", "1110", "1101", "0100", "0110", "0111"}[ch-0x2596]
		each(func(x float64) {
			for i := range 4 {
				if q[i] == '1' {
					rect(x+float64(i%2)*CellW/2., Y+float64(i/2)*H/2, CellW/2., H/2, 1)
				}
			}
		})
	}
}

// lines are the box-drawing characters, as paths in a 9 by 19 cell.
var lines = map[rune]string{
	'─': "M0 9.5h9", '━': "M0 9.5h9", '│': "M4.5 0v19",
	'╭': "M4.5 19v-5q0-4.5 4.5-4.5", '╮': "M4.5 19v-5q0-4.5-4.5-4.5",
	'╰': "M4.5 0v5q0 4.5 4.5 4.5", '╯': "M4.5 0v5q0 4.5-4.5 4.5",
	'⎿': "M4.5 0v12.5h4.5",
	'┌': "M4.5 19v-9.5h4.5", '┐': "M4.5 19v-9.5h-4.5", '└': "M4.5 0v9.5h4.5", '┘': "M4.5 0v9.5h-4.5",
	'├': "M4.5 0v19M4.5 9.5h4.5", '┤': "M4.5 0v19M4.5 9.5h-4.5",
	'┬': "M0 9.5h9M4.5 9.5v9.5", '┴': "M0 9.5h9M4.5 9.5v-9.5", '┼': "M0 9.5h9M4.5 0v19",
	'┄': "M.5 9.5h2m1 0h2m1 0h2", '┈': "M1 9.5h1m2 0h1m2 0h1", '╌': "M.5 9.5h3m2 0h3", '┊': "M4.5 1v3m0 2v3m0 2v3m0 2v3",
}
