package picture

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// scale is a PNG's pixels per picture unit: twice the SVG's, the size the
// charts are drawn at.
const scale = 2

// PNG draws the screen as SVG does, at twice its size, with Go Mono for
// text (the SVG leaves the font to its reader). crop starts at the first
// pane (see Rows).
func (s *Screen) PNG(crop bool) ([]byte, error) { return s.PNGRows(s.Rows(crop)) }

// PNGRows draws the rows from top up to end.
func (s *Screen) PNGRows(top, end int) ([]byte, error) {
	fonts, err := monoFonts()
	if err != nil {
		return nil, err
	}
	faces := [2]font.Face{}
	for i, f := range fonts {
		if faces[i], err = opentype.NewFace(f, &opentype.FaceOptions{Size: 15 * scale, DPI: 72, Hinting: font.HintingNone}); err != nil {
			return nil, err
		}
		defer faces[i].Close()
	}
	W, H := (s.W*CellW+2*Pad)*scale, ((end-top)*CellH+2*Pad)*scale
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	bg := rgb(s.At(0, 0).Bg)
	xdraw.Draw(img, img.Bounds(), image.NewUniform(bg), image.Point{}, xdraw.Src)
	// picture units: (ox, oy) is cell (0, 0)'s corner
	ox, oy := float64(Pad), float64(Pad-top*CellH)
	rect := func(x, y, w, h float64, col color.RGBA) {
		x, y = (ox+x)*scale, (oy+y)*scale
		w, h = w*scale, h*scale
		fill(img, [][][2]float64{{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}}, col)
	}
	for y := top; y < end; y++ {
		for x := 0; x < s.W; {
			e := s.run(y, x, func(a, b *Cell) bool { return a.Bg == b.Bg })
			if c := s.At(x, y).Bg; c != s.At(0, 0).Bg {
				rect(float64(x*CellW), float64(y*CellH), float64((e-x)*CellW), CellH, rgb(c))
			}
			x = e
		}
	}
	for _, p := range s.Imgs {
		raw, err := base64.StdEncoding.DecodeString(p.PNG)
		if err != nil {
			return nil, err
		}
		src, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		x0, y0 := int((ox+float64(p.X*CellW))*scale), int((oy+float64(p.Y*CellH))*scale)
		dst := image.Rect(x0, y0, x0+p.W*CellW*scale, y0+p.H*CellH*scale)
		xdraw.CatmullRom.Scale(img, dst, src, src.Bounds(), xdraw.Over, nil)
	}
	var buf sfnt.Buffer
	for y := top; y < end; y++ {
		for x := 0; x < s.W; {
			c := s.At(x, y)
			switch {
			case c.Ch == ' ':
				x++
			case isBlock(c.Ch):
				e := s.run(y, x, func(a, b *Cell) bool { return a.Ch == b.Ch && a.Fg == b.Fg })
				col := rgb(c.Fg)
				block(func(x, y, w, h, op float64) { rect(x, y, w, h, fade(col, op)) }, c.Ch, x, y, e-x)
				x = e
			case lines[c.Ch] != "":
				d, e, width := s.line(x, y)
				stroke(img, path(d), (ox+float64(x*CellW))*scale, (oy+float64(y*CellH))*scale, width*scale, rgb(c.Fg))
				x = e
			case symbols[c.Ch] != nil:
				at := func(p [][2]float64) [][2]float64 { // cell units to pixels
					out := make([][2]float64, len(p))
					for i, v := range p {
						out[i] = [2]float64{(ox + float64(x*CellW) + v[0]) * scale, (oy + float64(y*CellH) + v[1]) * scale}
					}
					return out
				}
				col := rgb(c.Fg)
				symbols[c.Ch](func(pl [][2]float64, w float64) {
					stroke(img, [][][2]float64{pl}, (ox+float64(x*CellW))*scale, (oy+float64(y*CellH))*scale, w*scale, col)
				}, func(p [][2]float64) { fill(img, [][][2]float64{at(p)}, col) })
				x++
			case c.Ch >= 0x2800 && c.Ch <= 0x28ff: // braille: drawn as dots, as no Go font has them
				for i, d := range [8][2]float64{{0, 0}, {0, 1}, {0, 2}, {1, 0}, {1, 1}, {1, 2}, {0, 3}, {1, 3}} {
					if (c.Ch-0x2800)&(1<<i) != 0 {
						cx, cy := float64(x*CellW)+2.25+d[0]*4.5, float64(y*CellH)+2.4+d[1]*4.75
						rect(cx-1.1, cy-1.1, 2.2, 2.2, rgb(c.Fg))
					}
				}
				x++
			default:
				i := 0
				if c.Bold {
					i = 1
				}
				if g, err := fonts[i].GlyphIndex(&buf, c.Ch); err == nil && g != 0 {
					d := font.Drawer{Dst: img, Src: image.NewUniform(rgb(c.Fg)), Face: faces[i]}
					left := (ox + float64(x*CellW)) * scale
					if !ascii(c.Ch) { // a symbol is centered in its cell, as in the SVG
						adv, _ := faces[i].GlyphAdvance(c.Ch)
						left += (CellW*scale - float64(adv)/64) / 2
					}
					d.Dot = fixed.Point26_6{X: fixed.Int26_6(left * 64), Y: fixed.Int26_6((oy + float64(y*CellH) + 14) * scale * 64)}
					d.DrawString(string(c.Ch))
				}
				x++
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// symbols are the characters termetry draws that Go Mono lacks, as shapes
// in a 9 by 19 cell: a stroke (polyline, width) or a filled polygon.
var symbols = map[rune]func(stroke func(pl [][2]float64, w float64), fill func(p [][2]float64)){
	'┃': func(s func([][2]float64, float64), _ func([][2]float64)) { s([][2]float64{{4.5, 0}, {4.5, 19}}, 2.5) },
	'▸': func(_ func([][2]float64, float64), f func([][2]float64)) {
		f([][2]float64{{2.5, 6}, {7, 9.5}, {2.5, 13}})
	},
	'◂': func(_ func([][2]float64, float64), f func([][2]float64)) {
		f([][2]float64{{6.5, 6}, {2, 9.5}, {6.5, 13}})
	},
	'✦': func(_ func([][2]float64, float64), f func([][2]float64)) {
		var p [][2]float64
		for i := range 8 {
			r := 4.2
			if i%2 == 1 {
				r = 1.3
			}
			a := float64(i) * math.Pi / 4
			p = append(p, [2]float64{4.5 + r*math.Sin(a), 9.5 - r*math.Cos(a)})
		}
		f(p)
	},
	'⌕': func(s func([][2]float64, float64), _ func([][2]float64)) { // a magnifier, its handle down left
		var ring [][2]float64
		for i := range 25 {
			a := float64(i) * math.Pi / 12
			ring = append(ring, [2]float64{5.3 + 2.6*math.Cos(a), 8.7 + 2.6*math.Sin(a)})
		}
		s(ring, 1.2)
		s([][2]float64{{3.5, 10.5}, {1.2, 12.8}}, 1.4)
	},
}

// monoFonts are Go Mono and Go Mono Bold, parsed once.
var monoFonts = sync.OnceValues(func() ([2]*sfnt.Font, error) {
	var fs [2]*sfnt.Font
	for i, ttf := range [][]byte{gomono.TTF, gomonobold.TTF} {
		f, err := opentype.Parse(ttf)
		if err != nil {
			return fs, err
		}
		fs[i] = f
	}
	return fs, nil
})

// rgb reads "#rrggbb"; anything else is black.
func rgb(s string) color.RGBA {
	v, err := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	if err != nil || len(s) != 7 {
		return color.RGBA{A: 255}
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

// fade is col at opacity op, premultiplied.
func fade(col color.RGBA, op float64) color.RGBA {
	if op >= 1 {
		return col
	}
	m := func(v uint8) uint8 { return uint8(float64(v)*op + .5) }
	return color.RGBA{R: m(col.R), G: m(col.G), B: m(col.B), A: m(col.A)}
}

// fill draws the polygons (pixels) in col, anti-aliased. Overlapping
// polygons of one call don't darken their overlap.
func fill(dst *image.RGBA, polys [][][2]float64, col color.RGBA) {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range polys {
		for _, v := range p {
			minX, minY = math.Min(minX, v[0]), math.Min(minY, v[1])
			maxX, maxY = math.Max(maxX, v[0]), math.Max(maxY, v[1])
		}
	}
	b := image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY))).Intersect(dst.Bounds())
	if b.Empty() {
		return
	}
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	for _, p := range polys {
		for i, v := range p {
			x, y := float32(v[0]-float64(b.Min.X)), float32(v[1]-float64(b.Min.Y))
			if i == 0 {
				r.MoveTo(x, y)
			} else {
				r.LineTo(x, y)
			}
		}
		r.ClosePath()
	}
	r.Draw(dst, b, image.NewUniform(col), image.Point{})
}

// stroke draws the polylines (picture units, from (x, y) in pixels) w
// pixels wide.
func stroke(dst *image.RGBA, polylines [][][2]float64, x, y, w float64, col color.RGBA) {
	var quads [][][2]float64
	for _, pl := range polylines {
		for i := 1; i < len(pl); i++ {
			ax, ay := x+pl[i-1][0]*scale, y+pl[i-1][1]*scale
			bx, by := x+pl[i][0]*scale, y+pl[i][1]*scale
			l := math.Hypot(bx-ax, by-ay)
			if l == 0 {
				continue
			}
			nx, ny := -(by-ay)/l*w/2, (bx-ax)/l*w/2
			quads = append(quads, [][2]float64{{ax + nx, ay + ny}, {bx + nx, by + ny}, {bx - nx, by - ny}, {ax - nx, ay - ny}})
		}
	}
	if len(quads) > 0 {
		fill(dst, quads, col)
	}
}

var number = regexp.MustCompile(`-?(?:\d+\.?\d*|\.\d+)`)

// path reads the SVG path data the box lines use (M, m, h, v, q) into
// polylines, curves as eight segments.
func path(d string) [][][2]float64 {
	var out [][][2]float64
	var cur [][2]float64
	x, y := 0.0, 0.0
	nums := func(s string) []float64 { // numbers like "4.5-4.5" and ".5 9.5"
		var v []float64
		for _, n := range number.FindAllString(s, -1) {
			f, _ := strconv.ParseFloat(n, 64)
			v = append(v, f)
		}
		return v
	}
	for i := 0; i < len(d); {
		cmd := d[i]
		j := i + 1
		for j < len(d) && !strings.ContainsRune("MmHhVvLlQq", rune(d[j])) {
			j++
		}
		a := nums(d[i+1 : j])
		i = j
		switch cmd {
		case 'M', 'm':
			if len(cur) > 1 {
				out = append(out, cur)
			}
			if cmd == 'M' {
				x, y = a[0], a[1]
			} else {
				x, y = x+a[0], y+a[1]
			}
			cur = [][2]float64{{x, y}}
			continue
		case 'h':
			x += a[0]
		case 'H':
			x = a[0]
		case 'v':
			y += a[0]
		case 'V':
			y = a[0]
		case 'l':
			x, y = x+a[0], y+a[1]
		case 'L':
			x, y = a[0], a[1]
		case 'q', 'Q':
			cx, cy, ex, ey := a[0], a[1], a[2], a[3]
			if cmd == 'q' {
				cx, cy, ex, ey = x+cx, y+cy, x+ex, y+ey
			}
			for k := 1; k <= 8; k++ {
				t := float64(k) / 8
				u := 1 - t
				cur = append(cur, [2]float64{u*u*x + 2*u*t*cx + t*t*ex, u*u*y + 2*u*t*cy + t*t*ey})
			}
			x, y = ex, ey
			continue
		default:
			panic(fmt.Sprintf("picture: path command %q", cmd))
		}
		cur = append(cur, [2]float64{x, y})
	}
	if len(cur) > 1 {
		out = append(out, cur)
	}
	return out
}
