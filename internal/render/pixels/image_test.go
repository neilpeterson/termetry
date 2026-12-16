package pixels

import (
	"image"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
)

// TestImage: any widget's raster is run at the rect's real pixel size,
// placed under the text, and rerun only when its key changes.
func TestImage(t *testing.T) {
	c := New(true, 8, 16)
	runs := 0
	var size [2]int
	raster := func(W, H int, s float64) image.Image {
		runs++
		size = [2]int{W, H}
		b := NewBuffer(W, H, render.DefaultUI.Bg)
		b.Fill(RoundRect{X0: 2, Y0: 2, X1: float64(W - 2), Y1: float64(H - 2), R: 4}, func(int) render.RGB { return render.Accent }, 0, 0)
		return b.Image()
	}
	gr := render.Rect{X: 3, Y: 4, W: 10, H: 2}
	cv := render.NewCanvas(40, 10, render.DefaultUI)
	cv.Text(3, 4, "xxxx", render.Text, false)
	c.BeginFrame()
	if !c.Image(cv, 7, gr, 1, raster, true) {
		t.Fatal("drawn inline when Send is nil")
	}
	if size != [2]int{80, 32} || runs != 1 {
		t.Errorf("size %v runs %d", size, runs)
	}
	if strings.Contains(cv.Plain(), "xxxx") {
		t.Error("the image's cells are blanked")
	}
	if len(c.reqs) != 1 || c.reqs[0].id != idBase+7 {
		t.Errorf("placement %+v", c.reqs)
	}
	c.BeginFrame()
	c.Image(cv, 7, gr, 1, raster, true)
	c.BeginFrame()
	c.Image(cv, 7, gr, 2, raster, true)
	if runs != 2 {
		t.Errorf("rerun only on a new key: %d runs", runs)
	}
	if c.Image(cv, 8, gr, 1, raster, false); runs != 2 {
		t.Error("off screen renders nothing")
	}
	// the line chart goes through Image too
	lines := []chart.Line{{Key: "total", Vals: []float64{1, 2}, G: render.Flat(render.Accent), Fill: true}}
	if _, ok := c.Draw(cv, 9, gr, lines, chart.Scale{Lo: 0, Top: 2}, true); !ok || c.pics[idBase+9] == nil {
		t.Error("line image")
	}
}

// TestBufferFill: anti-aliased edges, solid inside, background outside.
func TestBufferFill(t *testing.T) {
	b := NewBuffer(40, 10, render.DefaultUI.Bg)
	b.Fill(RoundRect{X0: 5, Y0: 2, X1: 35, Y1: 8, R: 3}, func(int) render.RGB { return render.Title }, 3, 0.4)
	if b.At(20, 5) != render.Title {
		t.Errorf("inside %v", b.At(20, 5))
	}
	if b.At(0, 0) != render.DefaultUI.Bg {
		t.Errorf("far outside %v", b.At(0, 0))
	}
	if g := b.At(20, 0); g == render.DefaultUI.Bg || g == render.Title {
		t.Errorf("glow just outside: %v", g)
	}
}
