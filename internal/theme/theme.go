// Package theme holds termetry's named color themes.
package theme

import (
	"strings"

	"github.com/neilpeterson/termetry/internal/render"
)

// Theme is a pane's identity: the gradient for single-series fills, accents
// and the look of the pane (bottom → top). Meaning never comes from the
// theme (#111): status colors are fixed in every theme (render.StatusOK,
// StatusInfo, StatusWarn, StatusError, Other) and value splits take the
// shared categorical palette (widgets.Palette).
type Theme struct {
	Name string
	G    render.Gradient
	// Bg is the screen's background under this theme (the dashboard's
	// theme sets it for the whole screen; a pane's own theme changes only
	// its gradient).
	Bg render.RGB
}

func th(name, bg, a, b, c string) Theme {
	return Theme{Name: name, Bg: render.Hex(bg), G: render.Gradient{render.Hex(a), render.Hex(b), render.Hex(c)}}
}

// Named are the shipped themes, in the order t cycles them, each on its own
// dark background. Ember is the
// default. No gradient stop is near a status hue (a test checks).
var Named = []Theme{
	th("ember", "#0c1019", "#3d7eff", "#a35cff", "#f07ad8"),
	th("tide", "#081614", "#0fb5a6", "#3fd9e0", "#d6fbff"),
	th("lagoon", "#06121d", "#2563eb", "#14b8a6", "#9be7c4"),
	th("dusk", "#150f1b", "#5b6cff", "#d45fb0", "#f7c6e6"),
	th("cinder", "#11121a", "#6e7681", "#c2a283", "#f6efe6"),
}

// Default is the theme used when a dashboard doesn't name one.
var Default = Named[0]

// Index returns the position of a named theme (case-insensitive), or -1.
func Index(name string) int {
	for i, t := range Named {
		if strings.EqualFold(t.Name, name) {
			return i
		}
	}
	return -1
}

// ByName returns a named theme, or Default when the name is unknown or empty.
func ByName(name string) Theme {
	if i := Index(name); i >= 0 {
		return Named[i]
	}
	return Default
}
