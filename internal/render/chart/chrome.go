package chart

import (
	"fmt"
	"math"
	"time"

	"github.com/neilpeterson/termetry/internal/render"
)

// Time places a series in time: N points, Grain apart, from Start.
type Time struct {
	Start time.Time
	Grain time.Duration
	N     int
}

// Span is the time from the first to the last point.
func (t Time) Span() time.Duration {
	if t.N < 2 {
		return t.Grain
	}
	return time.Duration(t.N-1) * t.Grain
}

// At returns the time at f (0..1) across the series.
func (t Time) At(f float64) time.Time {
	return t.Start.Add(time.Duration(f * float64(t.Span())))
}

// Axis draws the hairline grid and the y-axis labels (right-aligned to
// lblX), in unit with decimals (below 0: automatic, render.AxisLabels).
func Axis(c *render.Canvas, gr render.Rect, lblX int, sc Scale, unit string, decimals int) {
	step := (sc.Top - sc.Lo) / 4
	ticks := make([]float64, 5)
	for k := range ticks {
		ticks[k] = sc.Lo + float64(k)*step
	}
	labels := render.AxisLabels(ticks, unit, decimals)
	for k := 0; k <= 4; k++ {
		y := gr.Y + gr.H - 1 - int(math.Round(float64(k)/4*float64(gr.H-1)))
		c.RightText(lblX, y, labels[k], render.Dim, false)
		ch := '─'
		if k == 0 {
			ch = '━'
		}
		for x := gr.X; x < gr.X+gr.W; x++ {
			c.Set(x, y, ch, c.UI.Grid, false)
		}
	}
}

// TimeAxis draws clock-aligned time labels on row y under gr, and the
// timezone at the right edge (xEnd) when it fits.
func TimeAxis(c *render.Canvas, gr render.Rect, y, xEnd int, t Time) {
	span := t.Span()
	if span <= 0 {
		return
	}
	_, off := time.Now().Zone()
	tz := fmt.Sprintf("UTC%+03d:%02d", off/3600, abs(off%3600)/60)
	steps := []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute,
		15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 6 * time.Hour,
		12 * time.Hour, 24 * time.Hour, 48 * time.Hour, 7 * 24 * time.Hour}
	maxTicks := max(2, gr.W/10)
	step := steps[len(steps)-1]
	for _, st := range steps {
		if int(span/st) <= maxTicks {
			step = st
			break
		}
	}
	layout := "3:04 PM"
	switch {
	case step >= 7*24*time.Hour:
		layout = "Jan 2"
	case step >= 24*time.Hour:
		layout = "Mon 2"
	case step >= time.Hour:
		layout = "3 PM"
	}
	start := t.Start.Local()
	base := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.Local)
	tick := base.Add(time.Duration(math.Ceil(float64(start.Sub(base))/float64(step))) * step)
	last := gr.X - 2
	for ; !tick.After(t.Start.Add(span)); tick = tick.Add(step) {
		x := gr.X + int(float64(tick.Sub(t.Start))/float64(span)*float64(gr.W-1))
		l := tick.Format(layout)
		lx := x - len(l)/2
		if lx <= last+1 || lx < gr.X || lx+len(l) > gr.X+gr.W {
			continue
		}
		c.Text(lx, y, l, render.Dim, false)
		last = lx + len(l)
	}
	if tzx := xEnd - len(tz); tzx > last+2 {
		c.Text(tzx, y, tz, render.Dim, false)
	}
}

// Tag prints a value at x, level with dot row dotY; used keeps tags apart.
func Tag(c *render.Canvas, x int, gr render.Rect, dotY int, label string, col render.RGB, used map[int]bool) {
	y := gr.Y + gr.H - 1 - dotY/4
	for used[y] && y > gr.Y {
		y--
	}
	used[y] = true
	c.Set(x, y, '◂', col, false)
	c.Text(x+1, y, label, col, true)
}

func crossable(ch rune) bool { return ch == ' ' || ch == '─' || ch == '━' || ch == '▀' }

// Overlay draws the hover crosshair at frac (0..1), point markers and a
// tooltip with the time, each line's value (written by format) and the
// grain. It returns the tooltip's rectangle.
func Overlay(c *render.Canvas, gr render.Rect, frac float64, t Time, lines []Line, tops [][]int, format func(Line, float64) string) render.Rect {
	if t.N == 0 || gr.W <= 0 {
		return render.Rect{}
	}
	cx := gr.X + min(gr.W-1, int(frac*float64(gr.W)))
	for y := gr.Y; y < gr.Y+gr.H; y++ {
		if p := c.At(cx, y); p != nil && crossable(p.Ch) {
			p.Ch, p.FG = '│', c.UI.Cross
		}
	}
	idx := min(t.N-1, int(math.Round(frac*float64(t.N-1))))
	dotX := min(gr.W*2-1, int(frac*float64(gr.W*2)))
	for li, l := range lines {
		if li >= len(tops) || len(tops[li]) == 0 {
			continue
		}
		dotY := tops[li][dotX]
		c.Set(cx, gr.Y+gr.H-1-dotY/4, '●', l.G.At(float64(dotY)/float64(gr.H*4)), true)
	}

	when := t.Start.Add(time.Duration(idx) * t.Grain).Local().Format("Mon Jan 2  3:04 PM")
	var rows [][2]string
	for _, l := range lines {
		v := ""
		if idx < len(l.Vals) {
			v = format(l, l.Vals[idx])
		}
		rows = append(rows, [2]string{l.Label, v})
	}
	sw := make([]render.RGB, len(lines))
	for i, l := range lines {
		sw[i] = l.G.At(0.15)
	}
	return Tip(c, gr, cx, gr.Y+1, when, rows, sw, t.Grain)
}

// Tip draws a hover tooltip beside column cx, its top at row top: the
// time, a label and value per row, and the grain. swatches, when given,
// color a square before each row's label. It returns its rectangle.
func Tip(c *render.Canvas, gr render.Rect, cx, top int, when string, rows [][2]string, swatches []render.RGB, grain time.Duration) render.Rect {
	pad, lx := 6, 2
	if swatches != nil {
		pad, lx = 8, 4
	}
	w := render.Width(when) + 4
	for _, r := range rows {
		w = max(w, render.Width(r[0])+render.Width(r[1])+pad)
	}
	h := len(rows) + 4
	tx := cx + 3
	if tx+w > gr.X+gr.W {
		tx = cx - 3 - w
	}
	box := render.Rect{X: tx, Y: top, W: w, H: h}
	c.Fill(box, c.UI.TipBg)
	c.Frame(box, c.UI.Border)
	c.Text(tx+2, box.Y+1, when, render.Title, true)
	for i, r := range rows {
		y := box.Y + 2 + i
		if swatches != nil {
			c.Set(tx+2, y, '■', swatches[i], false)
		}
		c.Text(tx+lx, y, r[0], render.Dim, false)
		c.RightText(tx+w-2, y, r[1], render.Title, true)
	}
	c.RightText(tx+w-2, box.Y+h-2, "per "+render.Grain(grain), render.Dim, false)
	return box
}

// Selection shades the dragged range [a, b] (0..1) and labels its span on
// the row above the graph.
func Selection(c *render.Canvas, gr render.Rect, a, b float64, t Time, accent render.RGB) {
	if a > b {
		a, b = b, a
	}
	x0 := gr.X + int(a*float64(gr.W))
	x1 := gr.X + min(gr.W-1, int(b*float64(gr.W)))
	hl := render.Lerp(c.UI.Bg, accent, 0.22)
	for x := x0; x <= x1; x++ {
		for y := gr.Y; y < gr.Y+gr.H; y++ {
			c.Paint(x, y, hl)
		}
	}
	for _, x := range []int{x0, x1} {
		for y := gr.Y; y < gr.Y+gr.H; y++ {
			if p := c.At(x, y); p != nil && crossable(p.Ch) {
				p.Ch, p.FG = '│', accent
			}
		}
	}
	if t.N < 2 {
		return
	}
	lbl := " " + render.Window(t.At(a), t.At(b)) + " "
	n := render.Width(lbl)
	lx := max(gr.X, min(gr.X+gr.W-n, (x0+x1)/2-n/2))
	for i := 0; i < n; i++ {
		c.Paint(lx+i, gr.Y-1, render.Lerp(c.UI.Bg, accent, 0.55))
	}
	c.Text(lx, gr.Y-1, lbl, render.Title, true)
}

// AnimDur is how long the draw-in animation takes.
const AnimDur = 650 * time.Millisecond

// Grow scales values up from the axis base for the draw-in animation,
// elapsed after the data arrived (ease-out cubic).
func Grow(vals []float64, base float64, elapsed time.Duration) []float64 {
	f := float64(elapsed) / float64(AnimDur)
	if f >= 1 || f < 0 {
		return vals
	}
	e := 1 - math.Pow(1-f, 3)
	out := make([]float64, len(vals))
	for i, v := range vals {
		out[i] = base + (v-base)*e
	}
	return out
}

// Legend writes swatch, label and total entries along row y from x, up to
// xEnd; it returns the x after the last entry drawn.
func Legend(c *render.Canvas, x, y, xEnd int, entries []LegendEntry) int {
	x, _ = LegendSpans(c, x, y, xEnd, entries)
	return x
}

// LegendSpans is Legend, also returning where each entry drew (in entry
// order; an entry that didn't fit has an empty rect), for clicks.
func LegendSpans(c *render.Canvas, x, y, xEnd int, entries []LegendEntry) (int, []render.Rect) {
	spans := make([]render.Rect, len(entries))
	for i, e := range entries {
		if x+render.Width(e.Label)+render.Width(e.Value)+4 > xEnd {
			break
		}
		x0 := x
		sw, lab, tone := e.Swatch(c.UI), render.Dim, render.Title
		if e.Toned {
			tone = e.Tone
		}
		if e.Dim { // a hidden series: faded, so it can be clicked back
			lab = render.Lerp(c.UI.Bg, render.Dim, 0.55)
			tone = lab
		}
		c.Set(x, y, '━', sw, true)
		if e.Error { // not by color alone (#111)
			c.Set(x+1, y, '!', sw, true)
		} else {
			c.Set(x+1, y, '━', sw, true)
		}
		x = c.Text(x+3, y, e.Label+" ", lab, false)
		x = c.Text(x, y, e.Value, tone, !e.Dim)
		spans[i] = render.Rect{X: x0, Y: y, W: x - x0, H: 1}
		x += 3
	}
	return x, spans
}

// LegendEntry is one legend item.
type LegendEntry struct {
	Label, Value string
	Color        render.RGB
	// Tone colors the value (a threshold level) when Toned; else it's bright.
	Tone  render.RGB
	Toned bool
	// Dim draws a hidden series' entry faded.
	Dim bool
	// Error draws the swatch as ━! (an error series, #111).
	Error bool
}

// Swatch is the entry's swatch color on ui: faded when it's hidden.
func (e LegendEntry) Swatch(ui render.UI) render.RGB {
	if e.Dim {
		return render.Lerp(ui.Bg, e.Color, 0.35)
	}
	return e.Color
}

// Sum adds up v.
func Sum(v []float64) float64 {
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t
}
