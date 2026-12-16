package render

import "testing"

func TestDiscoBall(t *testing.T) {
	c := NewCanvas(120, 30, DefaultUI)
	area := Rect{X: 0, Y: 0, W: 120, H: 30}
	c.Box(area, "chart", "")
	c.Text(5, 5, "data", Text, false)
	before := append([]Cell(nil), c.Cells...)
	ball := DiscoBall(c, area, 1.3, 40)
	if ball.Empty() || c.At(ball.X+ball.W/2, 0).Ch != '┬' {
		t.Fatalf("ball and cord: %+v", ball)
	}
	DiscoLight(c, area, ball, 1.3, 40)
	changed := 0
	for i, b := range before {
		x, y := i%c.W, i/c.W
		if ball.Contains(x, y) {
			continue
		}
		a := c.Cells[i]
		if b.Ch != ' ' && a.Ch != b.Ch {
			t.Errorf("light drew over %q at %d,%d", b.Ch, x, y)
		}
		if a != b {
			changed++
		}
	}
	if changed == 0 {
		t.Error("no light thrown")
	}
	for _, w := range []int{22, 60, 80, 200} { // 6 to 14 cells, scaling with the pane
		c := NewCanvas(w, 40, DefaultUI)
		b := DiscoBall(c, Rect{W: w, H: 40}, 0, 0)
		want := min(14, max(6, (w-2)*3/20))
		want -= want % 2
		if b.W != want {
			t.Errorf("pane %d wide: ball %d cells, want %d", w, b.W, want)
		}
	}
	if DiscoBall(NewCanvas(10, 5, DefaultUI), Rect{W: 10, H: 5}, 0, 0) != (Rect{}) {
		t.Error("too small for a ball")
	}
}
