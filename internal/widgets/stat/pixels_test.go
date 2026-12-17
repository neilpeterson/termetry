package stat

import (
	"math"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

func pixCtx(w data.Window) widgets.DrawContext {
	return widgets.DrawContext{Window: w, Theme: theme.Default, Hover: -1, OnScreen: true, Pixels: pixels.New(true, 8, 16)}
}

// TestPixels (#296): in pixels the value and the sparkline are an image;
// the labels and the delta stay text, and no half-block digits or ▁–█ bars
// are drawn.
func TestPixels(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{Title: "req", Type: "stat"})
	fs := series(w, "sum", map[string][]float64{"East": flat(48, 10), "West": flat(48, 4)})
	p.SetData(w, fs, nil)
	p.SetPrevious(w.Key, series(data.Previous(w), "sum", map[string][]float64{"East": flat(48, 8), "West": flat(48, 4)}), nil)
	cv := render.NewCanvas(60, 11, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 60, H: 11}, pixCtx(w))
	out := cv.Plain()
	for _, s := range []string{"East", "West", "▲ 25.0%"} {
		if !strings.Contains(out, s) {
			t.Errorf("no %q:\n%s", s, out)
		}
	}
	if strings.ContainsAny(out, "▀▄"+string(bars)) {
		t.Errorf("text digits or bars in pixels:\n%s", out)
	}
	// without Kitty graphics, blocks as before
	if out := draw(t, p, w, 60, 11).Plain(); !strings.ContainsAny(out, "▀▄") {
		t.Errorf("blocks:\n%s", out)
	}
}

// TestPixelsLayout: the label on the top row, the delta on the bottom one;
// the sparkline takes 40% of the rows between, the value the rest; with
// under 4 rows between, the value takes them all.
func TestPixelsLayout(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{})
	v := p.Values(series(w, "avg", map[string][]float64{"": flat(48, 3)}), w.Start, w.End)[0]
	img := render.Rect{X: 1, Y: 2, W: 30, H: 9}
	pt, ok := p.tileArt(img, img, v, "label", delta{text: "▲ 1%"}, nil, pixCtx(w))
	a := pt.art
	if !ok || pt.labelY != 2 || pt.deltaY != 10 || a.ValY != 1 || a.ValH != 4 || a.SparkY != 5 || a.SpkH != 3 {
		t.Errorf("layout %+v %+v", pt, a)
	}
	short := render.Rect{X: 1, Y: 2, W: 30, H: 4}
	if pt, _ := p.tileArt(short, short, v, "label", delta{text: "▲ 1%"}, nil, pixCtx(w)); pt.art.SpkH != 0 || pt.art.ValH != 2 {
		t.Errorf("short %+v", pt.art)
	}
}

// TestPixelsColors: at warn the value and the sparkline are the warn
// color; on a filled tile, the fill is in the image and the value takes its
// ink, the sparkline and unit the softened ink.
func TestPixelsColors(t *testing.T) {
	w := data.PresetWindow("4h", now)
	spec := config.Pane{Fields: &config.Fields{Defaults: config.FieldConfig{Unit: "ms", Thresholds: &config.Thresholds{Warn: fptr(5)}}}}
	p := mustNew(t, spec)
	vals := flat(48, 1)
	vals[47] = 9
	v := p.Values(series(w, "avg", map[string][]float64{"": vals}), w.Start, w.End)[0]
	r := render.Rect{W: 20, H: 9}
	pt, _ := p.tileArt(r, r, v, "", delta{}, nil, pixCtx(w))
	a := pt.art
	if a.Flat == nil || *a.Flat != render.StatusWarn || a.SparkFlat == nil || *a.SparkFlat != render.StatusWarn {
		t.Errorf("warn colors %+v", a)
	}
	if a.Num != "9" || a.Unit != "ms" {
		t.Errorf("value %q unit %q", a.Num, a.Unit)
	}
	buf := pixels.NewBuffer(160, 144, render.DefaultUI.Bg)
	paintArt(buf, a, 8, 16, 1, render.DefaultUI)
	if n := count(buf, render.StatusWarn); n < 100 {
		t.Errorf("%d warn pixels", n)
	}

	fill := render.Hex("#3b82f6")
	pt, _ = p.tileArt(r, r, v, "", delta{}, &fill, pixCtx(w))
	ink := render.Ink(fill)
	if a := pt.art; *a.Flat != ink || *a.SparkFlat != render.Lerp(ink, fill, 0.15) || a.UnitCol != render.Lerp(ink, fill, 0.15) {
		t.Errorf("filled colors %+v", a)
	}
	buf = pixels.NewBuffer(160, 144, render.DefaultUI.Bg)
	paintArt(buf, pt.art, 8, 16, 1, render.DefaultUI)
	if buf.At(2, 2) != render.DefaultUI.Bg || buf.At(12, 2) == render.DefaultUI.Bg {
		t.Error("the fill leaves a column free at each side")
	}
	if count(buf, ink) < 100 {
		t.Error("no value in the ink")
	}
}

// TestPixelsTextValue: a value Square can't draw (+Inf) is terminal text.
func TestPixelsTextValue(t *testing.T) {
	w := data.PresetWindow("4h", now)
	p := mustNew(t, config.Pane{Title: "x", Type: "stat"})
	p.SetData(w, oneRow("value", math.Inf(1)), nil)
	cv := render.NewCanvas(40, 11, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 40, H: 11}, pixCtx(w))
	if !strings.Contains(cv.Plain(), "+Inf") {
		t.Errorf("no text value:\n%s", cv.Plain())
	}
}

func count(b *pixels.Buffer, col render.RGB) int {
	n := 0
	for y := range b.H {
		for x := range b.W {
			if b.At(x, y) == col {
				n++
			}
		}
	}
	return n
}
