package pixels

import (
	"math"
	"testing"

	"github.com/neilpeterson/termetry/internal/render"
)

// TestCoversEveryUnit: Square draws every value the formatter can write in
// any unit, so only text that isn't a number (+Inf, NaN) falls back to the
// terminal's font (#296).
func TestCoversEveryUnit(t *testing.T) {
	units := []string{render.UnitCount, render.UnitMs, render.UnitSeconds, render.UnitPercent, render.UnitRatio,
		render.UnitBytes, render.UnitBytesPerSec, render.UnitCountPerSec}
	vals := []float64{0, 0.00042, 0.5, 5, 7.25, 42, 999, 1500, 2.5e6, 3e9, 4e12, 5e15, -42, -0.3, -1500}
	for _, u := range units {
		for _, v := range vals {
			for _, d := range []int{-1, 0, 2} {
				if s := render.ValueDecimals(v, u, d); !Covers(s) {
					t.Errorf("%s %v (decimals %d) = %q: Square can't draw it", u, v, d, s)
				}
			}
		}
	}
	for _, s := range []string{"–", "1.2k", "3.4 MB/s"} {
		if !Covers(s) {
			t.Errorf("%q not covered", s)
		}
	}
	for _, s := range []string{"+Inf", "NaN", "OK"} {
		if Covers(s) {
			t.Errorf("%q covered", s)
		}
	}
}

// TestText: digits are solid inside, background outside; width and height
// scale with the size.
func TestText(t *testing.T) {
	if w1, w2 := TextWidth("120", 50), TextWidth("120", 100); math.Abs(w2-2*w1) > 1e-9 || w1 <= 0 {
		t.Errorf("widths %v %v", w1, w2)
	}
	if CapHeight(100) != 72 {
		t.Errorf("cap height %v", CapHeight(100))
	}
	if TextWidth("1 2", 100) <= TextWidth("12", 100) {
		t.Error("a space takes room")
	}
	b := NewBuffer(200, 100, render.DefaultUI.Bg)
	col := func(int, int) render.RGB { return render.Title }
	b.Text(10, 90, "8", 100, col) // an 8: a digit 72 tall from y 18 to 90
	cap := CapHeight(100)
	if c := b.At(10+5, 90-int(cap)+5); c != render.Title {
		t.Errorf("the top-left stroke %v", c)
	}
	if c := b.At(10+int(TextWidth("8", 100)/2)-5, 90-int(cap*0.75)); c != render.DefaultUI.Bg {
		t.Errorf("the 8's upper hole %v", c)
	}
	if c := b.At(150, 50); c != render.DefaultUI.Bg {
		t.Errorf("outside %v", c)
	}
	// a rune Square doesn't draw is skipped, not drawn as a box
	b = NewBuffer(200, 100, render.DefaultUI.Bg)
	b.Text(10, 90, "?", 100, col)
	for y := range 100 {
		for x := range 200 {
			if b.At(x, y) != render.DefaultUI.Bg {
				t.Fatalf("drew something for ? at %d,%d", x, y)
			}
		}
	}
}

// TestSparkline: a rising line runs from the box's bottom left to its top
// right, with the area under it and nothing above.
func TestSparkline(t *testing.T) {
	b := NewBuffer(100, 40, render.DefaultUI.Bg)
	b.Sparkline(0, 0, 100, 40, []float64{0, math.NaN(), 1}, 1, func(int, int) render.RGB { return render.Title })
	if c := b.At(98, 1); c == render.DefaultUI.Bg {
		t.Error("no line at the top right")
	}
	if c := b.At(2, 38); c == render.DefaultUI.Bg {
		t.Error("no line at the bottom left")
	}
	if c := b.At(10, 2); c != render.DefaultUI.Bg {
		t.Errorf("above the line %v", c)
	}
	if c := b.At(90, 30); c == render.DefaultUI.Bg || c == render.Title {
		t.Errorf("the area under the line %v", c)
	}
	b = NewBuffer(10, 10, render.DefaultUI.Bg)
	b.Sparkline(0, 0, 10, 10, []float64{math.NaN(), math.NaN()}, 1, func(int, int) render.RGB { return render.Title })
	if b.At(5, 5) != render.DefaultUI.Bg {
		t.Error("all missing draws nothing")
	}
}
