package render

import "testing"

// TestSupersample: a half-plane edge through the middle of a pixel blends
// half and half; covered pixels take the color; cells nothing covers are
// left alone.
func TestSupersample(t *testing.T) {
	c := NewCanvas(4, 2, DefaultUI)
	c.Set(3, 1, 'x', Text, false)
	red := RGB{255, 0, 0}
	// covers x < 1.5 in the top cell row only (y < 2 pixels)
	Supersample(c, Rect{W: 4, H: 2}, DefaultUI.Bg, func(x, y float64) (RGB, float64) {
		if x < 1.5 && y < 2 {
			return red, 1
		}
		return RGB{}, 0
	})
	if a := c.At(0, 0); a.Ch != '▀' || a.FG != red || a.BG != red {
		t.Errorf("covered cell %+v", a)
	}
	if b := c.At(1, 0); b.Ch != '▀' || b.FG != Lerp(DefaultUI.Bg, red, 0.5) {
		t.Errorf("edge cell %+v, want a half blend %v", b, Lerp(DefaultUI.Bg, red, 0.5))
	}
	if d := c.At(2, 0); d.Ch != ' ' {
		t.Errorf("uncovered cell drawn %+v", d)
	}
	if e := c.At(3, 1); e.Ch != 'x' {
		t.Errorf("text under an uncovered cell is kept: %+v", e)
	}
	// the top pixel is foreground and the bottom one background
	c = NewCanvas(1, 1, DefaultUI)
	Supersample(c, Rect{W: 1, H: 1}, DefaultUI.Bg, func(x, y float64) (RGB, float64) {
		if y >= 1 {
			return red, 1
		}
		return RGB{}, 0
	})
	if a := c.At(0, 0); a.FG != DefaultUI.Bg || a.BG != red {
		t.Errorf("halves %+v", a)
	}
}
