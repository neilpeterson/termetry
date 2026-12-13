package gauge

import (
	"math"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/widgets"
	"github.com/neilpeterson/termetry/internal/widgets/stat"
)

// center is a gauge's value as the image draws it in the arc's hole (#297).
type center struct {
	Num, Unit string
	Grad      render.Gradient // the number's color, bottom to top
	Flat      render.RGB      // a level's color, when Level
	Level     bool
	UnitCol   render.RGB
}

// The value's size in the hole, as fractions of the inner radius: the
// number and unit fill at most valueW of the hole's width, and a digit is
// at most valueCap of the radius tall. The unit is smaller, on the same
// baseline, as the stat's (#296).
const (
	valueW    = 1.6
	valueCap  = 0.62
	unitRatio = 0.6
	unitGap   = 0.12
)

func centerOf(g Gauge, ctx widgets.DrawContext) center {
	num, unit := stat.Split(widgets.Format(g.Config, g.V))
	v := center{Num: num, Unit: unit, Grad: ctx.Theme.G, UnitCol: render.Dim}
	lvl := widgets.LevelOf(g.Config, g.V)
	if !g.OK {
		v.Num, v.Unit, lvl = "–", "", widgets.NoLevel
	}
	if !pixels.Covers(v.Num + v.Unit) { // drawn as text instead (+Inf, a mapping's text)
		v.Num, v.Unit = "", ""
	}
	if col, ok := widgets.LevelColor(lvl); ok {
		v.Flat, v.Level = col, true
	}
	return v
}

// draw writes the value centered in a's hole; kx and ky are pixels per
// arc unit.
func (v center) draw(buf *pixels.Buffer, a arc, kx, ky float64) {
	if v.Num == "" {
		return
	}
	ri := a.ri * kx
	width := func(sz float64) float64 {
		w := pixels.TextWidth(v.Num, sz)
		if v.Unit != "" {
			w += unitGap*sz + pixels.TextWidth(v.Unit, sz*unitRatio)
		}
		return w
	}
	size := ri * valueCap / pixels.CapHeight(1)
	if w := width(size); w > ri*valueW {
		size *= ri * valueW / w
	}
	capH := pixels.CapHeight(size)
	if capH < 6 {
		return
	}
	cx, cy := a.cx*kx, a.cy*ky
	base := cy + capH/2
	x := cx - width(size)/2
	buf.Text(x, base, v.Num, size, func(_, y int) render.RGB {
		if v.Level {
			return v.Flat
		}
		return v.Grad.At(0.2 + 0.8*(base-float64(y))/math.Max(1, capH))
	})
	if v.Unit != "" {
		ux := x + pixels.TextWidth(v.Num, size) + unitGap*size
		buf.Text(ux, base, v.Unit, size*unitRatio, func(int, int) render.RGB { return v.UnitCol })
	}
}
