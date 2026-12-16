// Package render draws termetry's UI into a cell canvas that serializes to
// truecolor ANSI. It knows nothing about Azure or Bubble Tea.
package render

import (
	"math"
	"strconv"
	"strings"
)

// RGB is a truecolor value.
type RGB struct{ R, G, B uint8 }

// Hex parses "#rrggbb".
func Hex(s string) RGB {
	v, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	return RGB{uint8(v >> 16), uint8(v >> 8), uint8(v)}
}

// String formats the color as "#rrggbb".
func (c RGB) String() string {
	const d = "0123456789abcdef"
	b := []byte{'#', d[c.R>>4], d[c.R&15], d[c.G>>4], d[c.G&15], d[c.B>>4], d[c.B&15]}
	return string(b)
}

// Lerp blends a toward b by t (0..1).
func Lerp(a, b RGB, t float64) RGB {
	t = math.Max(0, math.Min(1, t))
	// The explicit float64 conversion stops the compiler fusing the multiply
	// and add (arm64 does, amd64 doesn't), so colors are the same on every
	// platform.
	f := func(x, y uint8) uint8 { return uint8(float64(x) + float64((float64(y)-float64(x))*t)) }
	return RGB{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B)}
}

// Luminance is c's WCAG relative luminance (0 black, 1 white).
func Luminance(c RGB) float64 {
	ch := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
}

// Contrast is the WCAG contrast ratio of a and b (1 to 21).
func Contrast(a, b RGB) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Ink is the text color for a fill of bg (#205): near-white or the dark
// background, whichever reads better on it.
func Ink(bg RGB) RGB {
	light, dark := Hex("#ffffff"), Hex("#0c1019")
	if Contrast(dark, bg) > Contrast(light, bg) {
		return dark
	}
	return light
}

// Gradient is a 3-stop color ramp: bottom, middle, top.
type Gradient [3]RGB

// At returns the color at t (0 = bottom, 1 = top).
func (g Gradient) At(t float64) RGB {
	t = math.Max(0, math.Min(1, t))
	if t < 0.5 {
		return Lerp(g[0], g[1], t*2)
	}
	return Lerp(g[1], g[2], (t-0.5)*2)
}

// Flat is a single-color gradient.
func Flat(c RGB) Gradient { return Gradient{c, c, c} }

// The fixed text and accent colors: the same on every background.
var (
	Title  = Hex("#f2f5ff")
	Text   = Hex("#c9d1e6")
	Dim    = Hex("#6c7894")
	Accent = Hex("#ff2a4d")
	Other  = Hex("#7a86a3") // none, and the "other" category
)

// UI is the screen's background (#111: each theme has its own) and the
// colors drawn near it: the tooltip panel, borders, the grid and the
// crosshair. It is a value, computed once per frame from the dashboard's
// theme and carried on the canvas (Canvas.UI) to everything that draws,
// background rasterizers included, so two dashboards on different
// backgrounds can render at once in one process (#359).
type UI struct{ Bg, TipBg, Border, Grid, Cross RGB }

// DefaultUI is the palette as first designed, on the default background.
var DefaultUI = UI{
	Bg:     Hex("#0c1019"),
	TipBg:  Hex("#161d2e"),
	Border: Hex("#243049"),
	Grid:   Hex("#182033"),
	Cross:  Hex("#3a4a70"),
}

// NewUI is the palette on background bg: the panel, border, grid and
// crosshair keep their offsets from the background in DefaultUI, so they
// read the same on every background.
func NewUI(bg RGB) UI {
	base := DefaultUI
	shift := func(c RGB) RGB {
		ch := func(v, from, to uint8) uint8 { // v - from + to, clamped to 0-255
			if to >= from {
				if d := to - from; v <= 255-d {
					return v + d
				}
				return 255
			}
			if d := from - to; v >= d {
				return v - d
			}
			return 0
		}
		return RGB{ch(c.R, base.Bg.R, bg.R), ch(c.G, base.Bg.G, bg.G), ch(c.B, base.Bg.B, bg.B)}
	}
	return UI{Bg: bg, TipBg: shift(base.TipBg), Border: shift(base.Border), Grid: shift(base.Grid), Cross: shift(base.Cross)}
}

// Status colors (#111): the same hue in every theme, so a color means the
// same thing on every pane. HTTP 2xx is ok, 3xx info, 4xx warn, 5xx error;
// thresholds use warn and error. No theme gradient or categorical color
// comes near warn or error (a test checks).
var (
	StatusOK    = Hex("#34d399")
	StatusInfo  = Hex("#22c3ee")
	StatusWarn  = Hex("#ffb020")
	StatusError = Hex("#ff3b4f")
)

// hsl converts hue (degrees), saturation and lightness (0..1) to RGB.
func hsl(h, s, l float64) RGB {
	h = math.Mod(h+360, 360)
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	f := func(v float64) uint8 { return uint8(math.Round((v + m) * 255)) }
	return RGB{f(r), f(g), f(b)}
}
