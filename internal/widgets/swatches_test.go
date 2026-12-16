package widgets

import (
	"testing"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/render/pixels"
)

// TestLegendSwatches: a stroke where each entry drew, faded when hidden,
// one cell wide beside an error's "!", none for an entry that didn't fit.
func TestLegendSwatches(t *testing.T) {
	entries := []chart.LegendEntry{
		{Label: "a", Color: render.Accent},
		{Label: "b", Color: render.Accent, Dim: true},
		{Label: "c", Color: render.Accent, Error: true},
		{Label: "d", Color: render.Accent},
	}
	spans := []render.Rect{{X: 3, Y: 1, W: 8, H: 1}, {X: 14, Y: 1, W: 8, H: 1}, {X: 25, Y: 1, W: 8, H: 1}, {}}
	got := LegendSwatches(render.DefaultUI, entries, spans)
	want := []pixels.Swatch{
		{X: 3, Y: 1, Shape: pixels.Stroke, Color: render.Accent},
		{X: 14, Y: 1, Shape: pixels.Stroke, Color: entries[1].Swatch(render.DefaultUI)},
		{X: 25, Y: 1, Shape: pixels.Stroke, Color: render.Accent, W: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if entries[1].Swatch(render.DefaultUI) == render.Accent {
		t.Error("a hidden series' swatch fades")
	}
}
