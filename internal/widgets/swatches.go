package widgets

import (
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/render/pixels"
)

// LegendSwatches is where a line legend's swatches drew (spans from
// chart.LegendSpans), as pixels swatches: a short stroke per series, one
// cell wide beside an error series' "!" (#111). Swatches are faded on ui.
func LegendSwatches(ui render.UI, entries []chart.LegendEntry, spans []render.Rect) []pixels.Swatch {
	var out []pixels.Swatch
	for i, e := range entries {
		if i >= len(spans) || spans[i].W == 0 {
			continue
		}
		m := pixels.Swatch{X: spans[i].X, Y: spans[i].Y, Shape: pixels.Stroke, Color: e.Swatch(ui)}
		if e.Error {
			m.W = 1
		}
		out = append(out, m)
	}
	return out
}
