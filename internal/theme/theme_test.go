package theme_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// The color contract (#111), checked for every theme and the shared palette:
//   - text and every series color reach a minimum contrast on every
//     theme's background;
//   - categorical colors are apart in OKLab, also (for the first
//     MaxCategories, the ones a split uses) under simulated deuteranopia
//     and protanopia;
//   - no categorical color or gradient stop is near warn or error, with
//     normal vision or either deficiency.
const (
	minCategorical = 0.08 // OKLab distance between palette colors
	minCategoryCVD = 0.04 // the same, simulated
	minFromStatus  = 0.12 // from warn and error
	minStatusCVD   = 0.06 // the same, simulated
	minSeries      = 3.0  // WCAG contrast of a series color on the background
	minText        = 4.5  // of text
)

func lin(c uint8) float64 {
	v := float64(c) / 255
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

type vec [3]float64

func linear(c render.RGB) vec { return vec{lin(c.R), lin(c.G), lin(c.B)} }

// Machado, Oliveira & Fernandes (2009), severity 1, on linear RGB.
var (
	protan = [3]vec{{0.152286, 1.052583, -0.204868}, {0.114503, 0.786281, 0.099216}, {-0.003882, -0.048116, 1.051998}}
	deutan = [3]vec{{0.367322, 0.860646, -0.227968}, {0.280085, 0.672501, 0.047413}, {-0.011820, 0.042940, 0.968881}}
)

func simulate(m [3]vec, v vec) vec {
	var out vec
	for i := range 3 {
		out[i] = math.Max(0, math.Min(1, m[i][0]*v[0]+m[i][1]*v[1]+m[i][2]*v[2]))
	}
	return out
}

func oklab(v vec) vec {
	l := math.Cbrt(0.4122214708*v[0] + 0.5363325363*v[1] + 0.0514459929*v[2])
	m := math.Cbrt(0.2119034982*v[0] + 0.6806995451*v[1] + 0.1073969566*v[2])
	s := math.Cbrt(0.0883024619*v[0] + 0.2817188376*v[1] + 0.6299787005*v[2])
	return vec{
		0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}
}

func dist(a, b vec) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}

// sees is how a color looks: normal, deuteranopia, protanopia.
var sees = []struct {
	name string
	f    func(vec) vec
}{
	{"normal", func(v vec) vec { return v }},
	{"deuteranopia", func(v vec) vec { return simulate(deutan, v) }},
	{"protanopia", func(v vec) vec { return simulate(protan, v) }},
}

func far(a, b render.RGB, see func(vec) vec) float64 {
	return dist(oklab(see(linear(a))), oklab(see(linear(b))))
}

func contrast(a, b render.RGB) float64 {
	y := func(c render.RGB) float64 {
		v := linear(c)
		return 0.2126*v[0] + 0.7152*v[1] + 0.0722*v[2]
	}
	hi, lo := math.Max(y(a), y(b)), math.Min(y(a), y(b))
	return (hi + 0.05) / (lo + 0.05)
}

var status = map[string]render.RGB{"warn": render.StatusWarn, "error": render.StatusError}

func TestContract(t *testing.T) {
	for _, th := range theme.Named {
		for name, c := range map[string]render.RGB{"Title": render.Title, "Text": render.Text} {
			if r := contrast(c, th.Bg); r < minText {
				t.Errorf("%s on %s's background: contrast %.2f, want %.1f", name, th.Name, r, minText)
			}
		}
	}
	series := map[string]render.RGB{
		"ok": render.StatusOK, "info": render.StatusInfo, "warn": render.StatusWarn, "error": render.StatusError,
	}
	for i, c := range widgets.Palette {
		series[fmt.Sprintf("palette %d %v", i, c)] = c
	}
	for _, th := range theme.Named {
		for i, c := range th.G {
			series[fmt.Sprintf("%s stop %d %v", th.Name, i, c)] = c
		}
	}
	for _, th := range theme.Named {
		for name, c := range series {
			if r := contrast(c, th.Bg); r < minSeries {
				t.Errorf("%s on %s's background: contrast %.2f, want %.1f", name, th.Name, r, minSeries)
			}
		}
	}

	// categorical colors are apart
	for i, a := range widgets.Palette {
		for j := i + 1; j < len(widgets.Palette); j++ {
			b := widgets.Palette[j]
			for _, s := range sees {
				min := minCategorical
				if s.name != "normal" {
					if j >= widgets.MaxCategories {
						continue
					}
					min = minCategoryCVD
				}
				if d := far(a, b, s.f); d < min {
					t.Errorf("palette %d %v and %d %v (%s): distance %.3f, want %.2f", i, a, j, b, s.name, d, min)
				}
			}
		}
	}

	// nothing is mistaken for warn or error
	check := map[string]render.RGB{}
	for i, c := range widgets.Palette {
		check[fmt.Sprintf("palette %d %v", i, c)] = c
	}
	for _, th := range theme.Named {
		for i, c := range th.G {
			check[fmt.Sprintf("%s stop %d %v", th.Name, i, c)] = c
		}
	}
	for name, c := range check {
		for sn, sc := range status {
			for _, s := range sees {
				min := minFromStatus
				if s.name != "normal" {
					min = minStatusCVD
				}
				if d := far(c, sc, s.f); d < min {
					t.Errorf("%s near %s (%s): distance %.3f, want %.2f", name, sn, s.name, d, min)
				}
			}
		}
	}
}

// TestThemes: five themes, ember first, each on its own dark background;
// the dropped names map to kept ones.
func TestThemes(t *testing.T) {
	bgs := map[render.RGB]bool{}
	for _, th := range theme.Named {
		if contrast(th.Bg, render.RGB{}) > 1.25 || bgs[th.Bg] {
			t.Errorf("%s: background %v should be dark and its own", th.Name, th.Bg)
		}
		bgs[th.Bg] = true
	}
	if theme.Default.Bg != render.Hex("#0c1019") {
		t.Error("ember keeps the original background")
	}
	if len(theme.Named) != 5 || theme.Default.Name != "ember" {
		t.Errorf("themes: %v", theme.Named)
	}
}
