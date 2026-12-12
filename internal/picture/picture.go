// Package picture turns a frame termetry drew into a picture: SVG or PNG.
// The docs site's pictures and exports (#286) both come from here.
//
// A frame is the text a terminal would receive: truecolor SGR, cursor
// positions and Kitty images. Parse reads it into a Screen of cells; SVG
// and PNG draw the cells. Blocks and box lines are drawn as shapes, so they
// don't depend on a font; chart images are embedded as they were drawn.
package picture

import (
	"fmt"
	"strconv"
	"strings"
)

// The size of a terminal cell in a picture. Charts are drawn at twice it,
// so they stay sharp.
const CellW, CellH = 9, 19

// Pad is the space around a picture's cells.
const Pad = 8

// Mono is the SVG pictures' fonts.
const Mono = "ui-monospace,SFMono-Regular,Menlo,Consolas,'DejaVu Sans Mono',monospace"

// Screen is a frame as a terminal would show it: cells, and the images
// under their text.
type Screen struct {
	W, H  int
	Cells [][]Cell // rows
	Imgs  []Image
}

// Cell is one character cell: colors are "#rrggbb".
type Cell struct {
	Ch     rune
	Fg, Bg string
	Bold   bool
}

// Image is a PNG over the cells from (X, Y), W by H of them.
type Image struct {
	X, Y, W, H int
	PNG        string // base64
}

// New is a blank screen w by h.
func New(w, h int) *Screen {
	s := &Screen{W: w, H: h, Cells: make([][]Cell, h)}
	for y := range s.Cells {
		s.Cells[y] = make([]Cell, w)
		for x := range s.Cells[y] {
			s.Cells[y][x].Ch = ' '
		}
	}
	return s
}

// At is the cell at (x, y).
func (s *Screen) At(x, y int) *Cell { return &s.Cells[y][x] }

// Parse reads the escapes termetry's frames use: truecolor SGR, cursor
// positions, OSC 8 links (dropped) and Kitty images.
func Parse(frame string, w, h int) (*Screen, error) {
	s := New(w, h)
	var pen Cell
	x, y, savedX, savedY := 0, 0, 0, 0
	pngs := map[string]*strings.Builder{}
	last := "" // the image a chunk without an id continues
	r := []rune(frame)
	until := func(i int) (string, int) { // the text to the next ST (ESC \)
		for j := i; j+1 < len(r); j++ {
			if r[j] == 0x1b && r[j+1] == '\\' {
				return string(r[i:j]), j + 2
			}
		}
		return string(r[i:]), len(r)
	}
	for i := 0; i < len(r); {
		if r[i] != 0x1b {
			switch {
			case r[i] == '\n':
				x, y = 0, y+1
			case x < w && y < h:
				c := pen
				c.Ch = r[i]
				*s.At(x, y) = c
				x++
			}
			i++
			continue
		}
		if i+1 >= len(r) {
			break
		}
		switch r[i+1] {
		case '7':
			savedX, savedY = x, y
			i += 2
		case '8':
			x, y = savedX, savedY
			i += 2
		case ']':
			_, i = until(i + 2)
		case '_':
			var body string
			body, i = until(i + 3) // past the G
			ctl, payload, _ := strings.Cut(body, ";")
			kv := map[string]string{}
			for _, p := range strings.Split(ctl, ",") {
				k, v, _ := strings.Cut(p, "=")
				kv[k] = v
			}
			num := func(k string) int { n, _ := strconv.Atoi(kv[k]); return n }
			switch {
			case kv["a"] == "t":
				last = kv["i"]
				pngs[last] = &strings.Builder{}
				pngs[last].WriteString(payload)
			case kv["a"] == "" && last != "":
				pngs[last].WriteString(payload)
			case kv["a"] == "p":
				p := pngs[kv["i"]]
				if p == nil {
					return nil, fmt.Errorf("image %s placed but not sent", kv["i"])
				}
				if kv["x"] != "0" || kv["y"] != "0" {
					return nil, fmt.Errorf("a cropped image: the picture is too short for its panes")
				}
				s.Imgs = append(s.Imgs, Image{X: x, Y: y, W: num("c"), H: num("r"), PNG: p.String()})
			}
		case '[':
			j := i + 2
			for j < len(r) && (r[j] < '@' || r[j] > '~') {
				j++
			}
			if j >= len(r) {
				return nil, fmt.Errorf("an unfinished escape")
			}
			a := strings.Split(string(r[i+2:j]), ";")
			switch r[j] {
			case 'H':
				row, _ := strconv.Atoi(a[0])
				col, _ := strconv.Atoi(a[len(a)-1])
				x, y = col-1, row-1
			case 'm':
				if len(a) == 11 { // the canvas's one form: bold, fg, bg
					pen.Bold = a[0] == "1"
					pen.Fg, pen.Bg = hex(a[3:6]), hex(a[8:11])
				}
			}
			i = j + 1
		default:
			return nil, fmt.Errorf("an escape the picture doesn't know: %q", r[i+1])
		}
	}
	return s, nil
}

func hex(rgb []string) string {
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(rgb[i])
	}
	return fmt.Sprintf("#%02x%02x%02x", v[0], v[1], v[2])
}

// Plain is the screen's text, a line per row.
func (s *Screen) Plain() string {
	var b strings.Builder
	for y := range s.H {
		for x := range s.W {
			b.WriteRune(s.At(x, y).Ch)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Rows is the picture's first row and the one after its last: from the
// first pane when crop is set, without the blank rows at the bottom.
func (s *Screen) Rows(crop bool) (int, int) {
	has := func(y int, any string) bool {
		for x := range s.W {
			if ch := s.At(x, y).Ch; ch != ' ' && (any == "" || strings.ContainsRune(any, ch)) {
				return true
			}
		}
		return false
	}
	top, end := 0, s.H
	for end > 1 && !has(end-1, "") {
		end--
	}
	for crop && top < end-1 && !has(top, "╭") {
		top++
	}
	return top, end
}

// run is where the run of cells like (x, y) ends on its row.
func (s *Screen) run(y, x int, same func(a, b *Cell) bool) int {
	e := x + 1
	for e < s.W && same(s.At(x, y), s.At(e, y)) {
		e++
	}
	return e
}
