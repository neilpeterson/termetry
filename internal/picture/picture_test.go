package picture

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
)

// TestPNG (#286): cells become pixels at twice the picture's size: the
// background, a full block in its color, and text inside its cell.
func TestPNG(t *testing.T) {
	s := New(4, 2)
	for y := range s.H {
		for x := range s.W {
			s.At(x, y).Bg = "#000000"
		}
	}
	*s.At(0, 0) = Cell{Ch: '█', Fg: "#ff0000", Bg: "#000000"}
	*s.At(1, 0) = Cell{Ch: 'A', Fg: "#ffffff", Bg: "#000000"}
	*s.At(2, 0) = Cell{Ch: '─', Fg: "#00ff00", Bg: "#000000"}
	*s.At(3, 0) = Cell{Ch: '┃', Fg: "#0000ff", Bg: "#000000"} // not in Go Mono: drawn as a shape
	b, err := s.PNGRows(0, 2)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds().Size(); got.X != (4*CellW+2*Pad)*2 || got.Y != (2*CellH+2*Pad)*2 {
		t.Fatalf("size %v", got)
	}
	at := func(x, y, dx, dy int) (uint32, uint32, uint32) { // a pixel of cell (x, y), dx/dy along it
		r, g, b, _ := img.At((Pad+x*CellW)*2+dx, (Pad+y*CellH)*2+dy).RGBA()
		return r >> 8, g >> 8, b >> 8
	}
	if r, g, b := at(0, 0, CellW, CellH); r != 255 || g != 0 || b != 0 {
		t.Errorf("the block: %d %d %d", r, g, b)
	}
	if r, g, b := at(3, 1, CellW, CellH); r+g+b != 0 {
		t.Errorf("the background: %d %d %d", r, g, b)
	}
	if _, g, _ := at(2, 0, CellW, 19); g < 200 { // the line's middle row (9.5 at twice)
		t.Errorf("the line: %d", g)
	}
	if _, _, b := at(3, 0, CellW, CellH); b < 200 {
		t.Errorf("┃: %d", b)
	}
	lit := 0
	for dy := range CellH * 2 {
		for dx := range CellW * 2 {
			if r, _, _ := at(1, 0, dx, dy); r > 128 {
				lit++
			}
		}
	}
	if lit < 20 {
		t.Errorf("the A has %d lit pixels", lit)
	}
}

// TestPath: the box lines' path data, curves as segments.
func TestPath(t *testing.T) {
	p := path("M4.5 19v-5q0-4.5 4.5-4.5")
	if len(p) != 1 || len(p[0]) != 10 || p[0][0] != [2]float64{4.5, 19} || p[0][9] != [2]float64{9, 9.5} {
		t.Errorf("a corner: %v", p)
	}
	if p := path("M.5 9.5h2m1 0h2"); len(p) != 2 || p[1][0] != [2]float64{3.5, 9.5} || p[1][1] != [2]float64{5.5, 9.5} {
		t.Errorf("a dashed line: %v", p)
	}
}

// TestSVGEscapes: text is escaped as XML.
func TestSVGEscapes(t *testing.T) {
	s := New(3, 1)
	for x, r := range "<&>" {
		*s.At(x, 0) = Cell{Ch: r, Fg: "#ffffff", Bg: "#000000"}
	}
	if svg := string(s.SVGRows(0, 1)); !strings.Contains(svg, "&lt;&amp;&gt;") {
		t.Errorf("not escaped: %s", svg)
	}
}
