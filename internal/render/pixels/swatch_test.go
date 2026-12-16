package pixels

import (
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/render"
)

// TestSwatches: a legend's swatches are one image over their cells, placed
// under the text: the swatch cells are blanked, the text between them kept,
// and the image id is the pane's own legend id.
func TestSwatches(t *testing.T) {
	c := New(true, 8, 16)
	cv := render.NewCanvas(40, 4, render.DefaultUI)
	cv.Text(2, 1, "━━ cpu 2.4   ━━ mem 1.8", render.Text, false)
	cv.Text(2, 3, "■", render.Text, false)
	marks := []Swatch{
		{X: 2, Y: 1, Shape: Stroke, Color: render.Accent},
		{X: 15, Y: 1, Shape: Stroke, Color: render.Title},
		{X: 2, Y: 3, Shape: Square, Color: render.Accent},
	}
	c.BeginFrame()
	if !c.Swatches(cv, 3, marks, true) {
		t.Fatal("drawn inline when Send is nil")
	}
	plain := cv.Plain()
	if strings.ContainsAny(plain, "━■") || !strings.Contains(plain, "cpu 2.4") || !strings.Contains(plain, "mem 1.8") {
		t.Errorf("swatch cells blank, text kept:\n%s", plain)
	}
	if len(c.reqs) != 1 {
		t.Fatalf("one image for the legend: %+v", c.reqs)
	}
	r := c.reqs[0]
	if r.id != idBase+swatchBase+3 || r.gr != (render.Rect{X: 2, Y: 1, W: 15, H: 3}) {
		t.Errorf("placement %+v", r)
	}
	if New(false, 8, 16).Swatches(cv, 3, marks, true) {
		t.Error("no image without pixels")
	}
}

// TestRasterSwatches: a stroke is wide and short, a square square, each in
// its color and centered in its cells.
func TestRasterSwatches(t *testing.T) {
	marks := []Swatch{{X: 0, Y: 0, Shape: Stroke, Color: render.Accent}, {X: 3, Y: 0, Shape: Square, Color: render.Accent}}
	img := RasterSwatches(marks, 4, 1, 32, 16, 1, render.DefaultUI)
	extent := func(x0, x1 int) (w, h int) {
		minX, maxX, minY, maxY := 99, -1, 99, -1
		for y := 0; y < 16; y++ {
			for x := x0; x < x1; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if near(render.RGB{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8)}, render.Accent) {
					minX, maxX, minY, maxY = min(minX, x), max(maxX, x), min(minY, y), max(maxY, y)
				}
			}
		}
		return maxX - minX + 1, maxY - minY + 1
	}
	if w, h := extent(0, 16); w < 10 || h > 4 || h < 2 {
		t.Errorf("stroke %d×%d px", w, h)
	}
	if w, h := extent(24, 32); w < 4 || w != h {
		t.Errorf("square %d×%d px", w, h)
	}
}

func near(a, b render.RGB) bool {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return d(a.R, b.R)+d(a.G, b.G)+d(a.B, b.B) < 60
}
