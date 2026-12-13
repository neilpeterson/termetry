// Package line is the line chart widget: time series, optionally split by
// a label, from one or more queries, drawn as pixels where the terminal
// shows images, else as text.
package line

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

const (
	yw     = 6 // y-axis label width
	gutter = 8 // right-side room for last-value tags
)

// Options are the line widget's own settings (none yet).
type Options struct{}

// Type declares the line widget.
var Type = widgets.Type{
	Name:      "line",
	Options:   func() any { return &Options{} },
	Schema:    json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
	Prepare:   prepare.Series,
	Accepts:   Accepts,
	New:       func(spec config.Pane) (widgets.Widget, error) { return New(spec), nil },
	MinHeight: 16,
	MinWidth:  48,
	Data:      true,
}

// Accepts takes prepared frames (prepare.Series): every frame must be a
// wide series. Rows that aren't one (a table) say why, as frame.ShapeOf
// reads them: no grain (a literal bin), make-series output, no time or no
// number column.
func Accepts(fs []frame.Frame) error {
	for _, f := range fs {
		if f.Meta.Type == frame.Series {
			continue
		}
		if _, err := frame.ShapeOf(f); err != nil {
			return err
		}
		return errors.New("it isn't a time series")
	}
	return nil
}

// Pane is a line chart.
type Pane struct {
	// colors keeps each category's palette color for the session (#111).
	colors  widgets.Colors
	spec    config.Pane
	results widgets.Results
	conv    map[string]converted   // frames read as series, per window
	windows map[string]data.Window // each window's span, for the pivot's grid
	arrived map[string]time.Time   // first data per window, for the draw-in

	graph render.Rect
	tm    chart.Time

	// hidden are series (line keys) left out by isolation (#94): legend
	// clicks and f. Session only; a key with no series is ignored.
	hidden map[string]bool
	// keys are the legend's series in legend order, and spans where each
	// entry drew (pane coordinates), from the last Draw.
	keys  []string
	spans []render.Rect
}

// converted remembers the series read from a window's frames.
type converted struct {
	from   *frame.Frame
	shorts string
	s      Series
}

// New builds a line widget.
func New(spec config.Pane) *Pane {
	return &Pane{
		spec:    spec,
		results: widgets.Results{},
		conv:    map[string]converted{},
		windows: map[string]data.Window{},
		arrived: map[string]time.Time{},
		hidden:  map[string]bool{},
	}
}

// Key: f cycles isolation: all, then each series alone in legend order,
// then all again.
func (p *Pane) Key(k string) bool {
	if k != "f" || len(p.keys) < 2 {
		return false
	}
	vis := p.visible()
	switch {
	case len(vis) == len(p.keys):
		p.only(p.keys[0])
	case len(vis) == 1:
		i := slices.Index(p.keys, vis[0])
		if i < 0 || i+1 >= len(p.keys) {
			p.ShowAll()
		} else {
			p.only(p.keys[i+1])
		}
	default:
		p.only(p.keys[0])
	}
	return true
}

// Mouse: a click on a legend entry isolates that series (again: show all);
// shift-, ctrl- or alt-click adds or removes it.
func (p *Pane) Mouse(m tea.MouseMsg) bool {
	if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft {
		return false
	}
	i := p.legendAt(m.X, m.Y)
	if i < 0 {
		return false
	}
	k := p.keys[i]
	if m.Shift || m.Ctrl || m.Alt {
		p.toggle(k)
	} else if vis := p.visible(); len(vis) == 1 && vis[0] == k {
		p.ShowAll()
	} else {
		p.only(k)
	}
	return true
}

// Hit reports whether (x, y) is on a legend entry (widgets.HitTester: a
// legend click isn't a drag or a double-click).
func (p *Pane) Hit(x, y int) bool { return p.legendAt(x, y) >= 0 }

func (p *Pane) legendAt(x, y int) int {
	for i, r := range p.spans {
		if i < len(p.keys) && r.Contains(x, y) {
			return i
		}
	}
	return -1
}

// Isolated reports whether any series is hidden.
func (p *Pane) Isolated() bool {
	for _, k := range p.keys {
		if p.hidden[k] {
			return true
		}
	}
	return false
}

// Back shows every series again (esc); false when none was hidden.
func (p *Pane) Back() bool {
	if !p.Isolated() {
		return false
	}
	p.ShowAll()
	return true
}

// ShowAll clears isolation.
func (p *Pane) ShowAll() { p.hidden = map[string]bool{} }

func (p *Pane) only(k string) {
	p.hidden = map[string]bool{}
	for _, o := range p.keys {
		if o != k {
			p.hidden[o] = true
		}
	}
}

// toggle adds or removes one series; hiding the last visible shows all.
func (p *Pane) toggle(k string) {
	p.hidden[k] = !p.hidden[k]
	if len(p.visible()) == 0 {
		p.ShowAll()
	}
}

func (p *Pane) visible() []string {
	var out []string
	for _, k := range p.keys {
		if !p.hidden[k] {
			out = append(out, k)
		}
	}
	return out
}

// Hints: f while there's more than one series; esc while isolated.
func (p *Pane) Hints() []widgets.Hint {
	if len(p.keys) < 2 {
		return nil
	}
	if p.Isolated() {
		return []widgets.Hint{{Key: "f", Desc: "next series"}, {Key: "esc", Desc: "all series"}}
	}
	return []widgets.Hint{{Key: "f", Desc: "one series"}}
}
func (p *Pane) Graph() render.Rect { return p.graph }
func (p *Pane) TimeAt(f float64) (time.Time, bool) {
	if p.tm.N == 0 {
		return time.Time{}, false
	}
	return p.tm.At(f), true
}

// SetData stores a window's frames.
func (p *Pane) SetData(w data.Window, fs []frame.Frame, err error) {
	if _, ok := p.arrived[w.Key]; !ok && fs != nil {
		p.arrived[w.Key] = time.Now()
	}
	p.windows[w.Key] = w
	p.results.Set(w.Key, fs, err)
}

// read returns window k's frames as a series (converted once per fetch).
// Frames come one per query, in query order; shorts are the queries' short
// names (for collisions).
func (p *Pane) read(k string, fs []frame.Frame, shorts []string) Series {
	var from *frame.Frame
	if len(fs) > 0 {
		from = &fs[0]
	}
	key := strings.Join(shorts, "\x00")
	if c, ok := p.conv[k]; ok && c.from == from && c.shorts == key {
		return c.s
	}
	var labels []string
	if qs := p.spec.AllQueries(); len(qs) == len(fs) {
		for _, q := range qs {
			labels = append(labels, q.Label())
		}
	} else {
		shorts = nil // frames don't line up with queries
	}
	ss := make([]Series, len(fs))
	for i, f := range fs { // prepared: wide series (prepare.Series)
		ss[i] = toSeries(f, p.spec.Fields)
	}
	var s Series
	if len(ss) == 1 {
		s = ss[0]
		if len(labels) == 1 {
			s = relabel(s, labels[0])
		}
	} else {
		s = combine(ss, labels, shorts)
	}
	p.conv[k] = converted{from, key, s}
	return s
}

// Arrived returns when the window's first data landed (for the app's
// animation ticks).
func (p *Pane) Arrived(w data.Window) time.Time { return p.arrived[w.Key] }

// order and colors of split series, back to front.
var order = []string{"2xx", "3xx", "1xx", "other", "4xx", "5xx"}

func (p *Pane) lines(s Series, t theme.Theme) []chart.Line {
	if !s.Split {
		v := s.Dims["total"]
		if v == nil {
			return nil
		}
		return []chart.Line{{Key: "total", Label: s.Labels["total"], Vals: v, G: t.G, Fill: true}}
	}
	if s.Combined {
		return combinedLines(s, t, &p.colors)
	}
	if s.ByValue {
		return valueLines(s, t, &p.colors)
	}
	col := statusColors()
	var out []chart.Line
	for _, k := range order {
		if v, ok := s.Dims[k]; ok {
			l := s.name(k)
			out = append(out, chart.Line{Key: k, Label: l, Vals: v, G: col[k], Fill: k == "2xx", Error: k == "5xx"})
		}
	}
	// The first line fills: if there is no 2xx, the back-most line does.
	if len(out) > 0 && out[0].Key != "2xx" {
		out[0].Fill = true
	}
	return out
}

// MaxValues is how many values of a non-status split get their own line;
// the rest are summed into one "other" line.
const MaxValues = widgets.MaxCategories

// OtherKey is the line for the values past MaxValues.
const OtherKey = "\x00other"

// valueLines draws a split by a dimension's own values, colored by the
// shared categorical palette: the largest (by total) at the back and
// filled, and any values past MaxValues summed into a muted "other" line.
func valueLines(s Series, t theme.Theme, cs *widgets.Colors) []chart.Line {
	type kv struct {
		k   string
		v   []float64
		sum float64
	}
	var all []kv
	for k, v := range s.Dims {
		all = append(all, kv{k, v, chart.Sum(v)})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].sum != all[j].sum {
			return all[i].sum > all[j].sum
		}
		return all[i].k < all[j].k
	})
	var rest []float64
	if len(all) > MaxValues {
		for _, e := range all[MaxValues:] {
			if rest == nil {
				rest = make([]float64, len(e.v))
			}
			for i, x := range e.v {
				if i < len(rest) {
					rest[i] += x
				}
			}
		}
		all = all[:MaxValues]
	}
	var out []chart.Line
	for i, e := range all {
		g := cs.For(e.k)
		label := e.k
		if l, ok := s.Labels[e.k]; ok {
			label = l
		} else if label == "none" {
			label = "None"
		}
		out = append(out, chart.Line{Key: e.k, Label: label, Vals: e.v, G: g, Fill: i == 0})
	}
	if rest != nil {
		out = append(out, chart.Line{Key: OtherKey, Label: "other", Vals: rest, G: render.Flat(widgets.Other(t))})
	}
	return out
}

// statusColors are the status classes' colors, the same in every theme
// (#111).
func statusColors() map[string]render.Gradient {
	return map[string]render.Gradient{
		"2xx": widgets.ClassColor("2xx"), "3xx": widgets.ClassColor("3xx"), "1xx": render.Flat(render.Other),
		"other": render.Flat(render.Other), "4xx": widgets.ClassColor("4xx"), "5xx": widgets.ClassColor("5xx"),
	}
}

// combinedLines draws several queries' series: a status split (when it is
// the only split) in its status colors at the back, then every other series
// largest first in the categorical palette (the back-most filled), then the
// queries' muted "other" lines.
func combinedLines(s Series, t theme.Theme, cs *widgets.Colors) []chart.Line {
	col := statusColors()
	var out, others []chart.Line
	for _, st := range order {
		for _, k := range sortedKeys(s.Dims) {
			if s.Status[k] == st {
				out = append(out, chart.Line{Key: k, Label: s.Labels[k], Vals: s.Dims[k], G: col[st], Fill: st == "2xx", Error: st == "5xx"})
			}
		}
	}
	var vals []string
	for _, k := range sortedKeys(s.Dims) {
		switch {
		case s.Status[k] != "":
		case s.Others[k]:
			others = append(others, chart.Line{Key: k, Label: s.Labels[k], Vals: s.Dims[k], G: render.Flat(widgets.Other(t))})
		default:
			vals = append(vals, k)
		}
	}
	sortBySum(vals, s.Dims)

	for _, k := range vals {
		out = append(out, chart.Line{Key: k, Label: s.Labels[k], Vals: s.Dims[k], G: cs.For(k)})
	}
	if len(out) > 0 && !out[0].Fill {
		out[0].Fill = true
	}
	return append(out, others...)
}

func sortedKeys(m map[string][]float64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// series picks the data for the window: its own, else the parent's sliced
// (instant zoom preview).
func (p *Pane) series(ctx widgets.DrawContext) (Series, widgets.Entry, bool) {
	e, ok := p.results[ctx.Window.Key]
	if ok && e.Frames != nil {
		return p.read(ctx.Window.Key, e.Frames, shorts(ctx)), e, true
	}
	if ctx.Parent != nil {
		if pe, ok := p.results[ctx.Parent.Key]; ok && pe.Frames != nil {
			return p.read(ctx.Parent.Key, pe.Frames, shorts(ctx)).Slice(ctx.Window.Start, ctx.Window.End), widgets.Entry{}, true
		}
	}
	return Series{}, e, false
}

// shorts are the queries' short names, from their descriptions.
func shorts(ctx widgets.DrawContext) []string {
	out := make([]string, len(ctx.Desc))
	for i, d := range ctx.Desc {
		out[i] = d.Name
	}
	return out
}

// Draw renders the legend, chart, tags, axes and hover overlay.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	pixels := ctx.Pixels != nil && ctx.Pixels.Enabled
	in := c.Box(r, widgets.Title(p.spec.Title, ctx.Name()), p.caption(ctx))
	widgets.Border(c, r, ctx)
	p.graph, p.tm = render.Rect{}, chart.Time{}

	// three blank columns inside each side; in a full-height pane a blank row
	// under the title, then the legend, then a blank row before the chart
	side, legendY := 3, in.Y+1
	gr := render.Rect{X: in.X + yw + 3, Y: in.Y + 3, W: in.W - yw - 5 - gutter, H: in.H - 5}
	axisY := gr.Y + gr.H + 1
	if in.H < 12 { // compact: no spacer rows
		legendY = in.Y
		gr.Y, gr.H = in.Y+1, in.H-2
		axisY = gr.Y + gr.H
	}
	if gr.W < 4 || gr.H < 2 {
		return
	}

	s, e, ok := p.series(ctx)
	if widgets.Waiting(c, in, ctx, ok, e.Err) {
		return
	}
	all := p.lines(s, ctx.Theme)
	if len(all) == 0 || s.N() == 0 {
		widgets.Center(c, in, "no data for this range", render.Dim)
		return
	}
	if e.Err != nil {
		c.Text(in.X+side, legendY+1, render.Clip(widgets.StaleText(e.Err), in.W-2*side), render.Accent, false)
	}
	p.graph = gr
	p.tm = chart.Time{Start: s.Start, Grain: s.Grain, N: s.N()}
	unit := render.NormalizeUnit(s.Unit)

	// isolation: draw, scale and inspect only the visible series; the
	// legend keeps them all, hidden ones dimmed
	lines := make([]chart.Line, 0, len(all))
	for _, l := range all {
		if !p.hidden[l.Key] {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		p.ShowAll()
		lines = all
	}
	if len(lines) < len(all) {
		fill := false
		for _, l := range lines {
			fill = fill || l.Fill
		}
		if !fill {
			lines[0].Fill = true
		}
	}

	// legend: swatch, name, total (sum) or peak
	mn, mx := math.Inf(1), math.Inf(-1)
	for _, l := range lines {
		for _, v := range l.Vals {
			mn, mx = math.Min(mn, v), math.Max(mx, v)
		}
	}
	// values are written in each series' decimals (a field setting, else
	// automatic); the axis and peak use the first drawn series'
	dec := func(key string) int {
		if c, ok := s.Conf[key]; ok {
			return widgets.Decimals(c)
		}
		return -1
	}
	val := func(key string, v float64) string { return render.ValueDecimals(v, unit, dec(key)) }
	axisDec := dec(lines[0].Key)
	peak := "peak " + render.ValueDecimals(mx, unit, axisDec)
	if unit == render.UnitCount && s.Agg == "sum" {
		peak += "/" + render.Grain(s.Grain)
	}
	rank := map[string]int{"total": 0, "2xx": 0, "4xx": 1, "5xx": 2, "3xx": 3, "other": 4, "1xx": 5}
	legend := append([]chart.Line(nil), all...)
	if s.Combined { // status lines by rank, then the rest as drawn
		sort.SliceStable(legend, func(i, j int) bool {
			ri, rj := 9, 9
			if st := s.Status[legend[i].Key]; st != "" {
				ri = rank[st]
			}
			if st := s.Status[legend[j].Key]; st != "" {
				rj = rank[st]
			}
			return ri < rj
		})
	} else if !s.ByValue { // value splits are already largest first
		sort.SliceStable(legend, func(i, j int) bool { return rank[legend[i].Key] < rank[legend[j].Key] })
	}
	var entries []chart.LegendEntry
	for _, l := range legend {
		v := val(l.Key, chart.Sum(l.Vals))
		if !widgets.Totals(s.AggOf(l.Key)) {
			v = val(l.Key, last(l.Vals))
		}
		e := chart.LegendEntry{Label: l.Label, Value: v, Color: l.G.At(0.15), Dim: p.hidden[l.Key], Error: l.Error}
		if col, ok := levelColor(s, l, ctx.Theme); ok {
			e.Tone, e.Toned = col, true
		}
		entries = append(entries, e)
	}
	p.keys = p.keys[:0]
	for _, l := range legend {
		p.keys = append(p.keys, l.Key)
	}
	_, p.spans = chart.LegendSpans(c, in.X+side, legendY, in.X+in.W-render.Width(peak)-side-2, entries)
	if pixels {
		ctx.Pixels.Swatches(c, ctx.ID, widgets.LegendSwatches(entries, p.spans), ctx.OnScreen)
	}
	c.RightText(in.X+in.W-side, legendY, peak, render.Dim, false)

	sc := scale(s.Agg, unit, mn, mx)
	chart.Axis(c, gr, gr.X-2, sc, unit, axisDec)

	var tops [][]int
	drawn := false
	if pixels { // no draw-in: each frame would be a new image
		tops, drawn = ctx.Pixels.Draw(c, ctx.ID, gr, lines, sc, ctx.OnScreen)
	}
	if !drawn {
		grown := make([]chart.Line, len(lines))
		copy(grown, lines)
		if at, ok := p.arrived[ctx.Window.Key]; ok && !pixels {
			for i := range grown {
				grown[i].Vals = chart.Grow(grown[i].Vals, sc.Lo, ctx.Now.Sub(at))
			}
		}
		tops = chart.Draw(c, gr, grown, sc)
	}
	rules := thresholdRules(s, lines, unit, axisDec, ctx.Theme)
	chart.Rules(c, gr, sc, rules, tops)
	chart.TimeAxis(c, gr, axisY, in.X+in.W-1, p.tm)

	// last-value tags: the main series, 4xx, errors (5xx, tagged with a !,
	// #111) and any series at a threshold level, to stay uncluttered; a
	// level takes its color
	used := map[int]bool{}
	for li := len(lines) - 1; li >= 0; li-- {
		l := lines[li]
		lc, leveled := levelColor(s, l, ctx.Theme)
		if li >= len(tops) || len(tops[li]) == 0 || chart.Sum(l.Vals) == 0 || (li != 0 && s.StatusOf(l.Key) != "4xx" && !l.Error && !leveled) {
			continue
		}
		top := tops[li][len(tops[li])-1]
		col := l.G.At(float64(top) / float64(gr.H*4))
		if leveled {
			col = lc
		}
		tag := val(l.Key, last(l.Vals))
		if l.Error {
			tag = "!" + tag // not by color alone (#111)
		}
		chart.Tag(c, gr.X+gr.W+1, gr, top, tag, col, used)
	}
	chart.RuleTags(c, gr.X+gr.W+1, gr, sc, rules, used) // a last-value tag wins a row
	if ctx.Drag != nil {
		chart.Selection(c, gr, ctx.Drag[0], ctx.Drag[1], p.tm, ctx.Theme.G[0])
	} else if ctx.Hover >= 0 && ctx.Inspect {
		box := chart.Overlay(c, gr, ctx.Hover, p.tm, lines, tops, func(l chart.Line, v float64) string { return val(l.Key, v) })
		if pixels && ctx.Occlude != nil && !box.Empty() {
			ctx.Occlude(box)
		}
	}
}

// levelColor is the theme's Warn or Crit color when line l's last value is
// at that level under its field's thresholds.
func levelColor(s Series, l chart.Line, t theme.Theme) (render.RGB, bool) {
	c, ok := s.Conf[l.Key]
	if !ok || len(l.Vals) == 0 {
		return render.RGB{}, false
	}
	return widgets.LevelColor(widgets.LevelOf(c, last(l.Vals)))
}

// thresholdRules are the warn and critical values of the drawn series'
// thresholds, deduplicated by value (critical wins), as dotted rules in the
// theme's Warn and Crit colors dimmed about half.
func thresholdRules(s Series, lines []chart.Line, unit string, decimals int, t theme.Theme) []chart.Rule {
	lvl := map[float64]widgets.Level{}
	var vals []float64
	add := func(v *float64, l widgets.Level) {
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			return
		}
		if old, ok := lvl[*v]; !ok {
			vals = append(vals, *v)
		} else if old >= l {
			return
		}
		lvl[*v] = l
	}
	for _, l := range lines {
		if c, ok := s.Conf[l.Key]; ok && c.Thresholds != nil {
			add(c.Thresholds.Warn, widgets.Warn)
			add(c.Thresholds.Critical, widgets.Critical)
		}
	}
	sort.Float64s(vals)
	out := make([]chart.Rule, 0, len(vals))
	for _, v := range vals {
		col, _ := widgets.LevelColor(lvl[v])
		out = append(out, chart.Rule{Value: v, Label: render.ValueDecimals(v, unit, decimals), Color: render.Lerp(render.Bg, col, 0.5)})
	}
	return out
}

// caption is the queries' captions, ending "(truncated)" when a query hit
// its row cap.
func (p *Pane) caption(ctx widgets.DrawContext) string { return widgets.CappedCaption(ctx, p.results) }

// scale picks the y-axis: 0-based for counts, sums and bytes; fitted to the
// data for avg/min/max of time and percent metrics, and for "last" (a KQL
// column whose aggregation its name doesn't say).
func scale(agg, unit string, mn, mx float64) chart.Scale {
	fit := agg == "last" || (agg == "avg" || agg == "min" || agg == "max") &&
		(unit == render.UnitMs || unit == render.UnitSeconds || unit == render.UnitPercent)
	nice := func(mn, mx float64, f func(mn, mx float64) (a, b float64)) (float64, float64) {
		if unit == render.UnitBytes || unit == render.UnitBytesPerSec {
			return render.BinaryNice(mn, mx, f) // 1 MB steps, not 0.95 MB (#251)
		}
		return f(mn, mx)
	}
	if fit {
		lo, step := nice(mn, mx, func(mn, mx float64) (float64, float64) {
			return render.NiceRange(mn, mx, unit == render.UnitPercent)
		})
		return chart.Scale{Lo: lo, Top: lo + 4*step}
	}
	top, _ := nice(0, mx, func(_, mx float64) (float64, float64) { return render.NiceZero(mx) })
	return chart.Scale{Lo: 0, Top: top}
}

func last(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	return v[len(v)-1]
}

// Has reports whether the pane has data for window key k.
func (p *Pane) Has(k string) bool { e, ok := p.results[k]; return ok && e.Frames != nil }

// The line chart's optional capabilities.
var (
	_ widgets.Chart     = (*Pane)(nil)
	_ widgets.Backer    = (*Pane)(nil)
	_ widgets.HitTester = (*Pane)(nil)
	_ widgets.Animator  = (*Pane)(nil)
)
