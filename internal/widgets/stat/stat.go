// Package stat is the stat widget: one big value per series, reduced over
// the window, with a sparkline and the change from the previous window.
// Several values (a split, several queries or number fields) draw a row of
// tiles, largest first.
package stat

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// Reductions are the values of the reduce option, auto first.
var Reductions = []string{"auto", "last", "total", "avg", "min", "max"}

// Deltas are the values of the delta option, previous first.
var Deltas = []string{"previous", "none"}

// ColorModes are the values of the color option, value first (#205).
var ColorModes = []string{"value", "background"}

// Reduce is how a series becomes one value.
type Reduce string

// UnmarshalJSON accepts only the reductions.
func (r *Reduce) UnmarshalJSON(b []byte) error {
	return oneOf(b, (*string)(r), "reduce", Reductions)
}

// ColorMode is what a tile's color paints: the value's digits, or the
// whole tile.
type ColorMode string

// UnmarshalJSON accepts only the color modes.
func (m *ColorMode) UnmarshalJSON(b []byte) error {
	return oneOf(b, (*string)(m), "color", ColorModes)
}

// Delta is what the value is compared with.
type Delta string

// UnmarshalJSON accepts only the deltas.
func (d *Delta) UnmarshalJSON(b []byte) error {
	return oneOf(b, (*string)(d), "delta", Deltas)
}

func oneOf(b []byte, dst *string, key string, vs []string) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("%s must be one of %s", key, strings.Join(vs, ", "))
	}
	for _, v := range vs {
		if s == v {
			*dst = s
			return nil
		}
	}
	return fmt.Errorf("%s %q: must be one of %s", key, s, strings.Join(vs, ", "))
}

// Options are the stat widget's own settings.
type Options struct {
	// Reduce turns a series into one value: auto (the default) totals sum
	// and count aggregations over the window and takes the last bucket
	// otherwise.
	Reduce Reduce `json:"reduce,omitempty"`
	// Sparkline draws one row of the series under the value (default true;
	// time series only).
	Sparkline *bool `json:"sparkline,omitempty"`
	// Delta compares with the previous window (previous, the default) or
	// not (none).
	Delta Delta `json:"delta,omitempty"`
	// Field pins one value: a number field's name, or a split's value.
	Field string `json:"field,omitempty"`
	// Color is value (the default: the digits take the color) or
	// background (#205: each tile is filled with it).
	Color ColorMode `json:"color,omitempty"`
}

func enumSchema(vs []string, desc string) map[string]any {
	return map[string]any{"enum": vs, "description": desc}
}

var schema = func() json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false,
		"properties": map[string]any{
			"reduce":    enumSchema(Reductions, "How a series becomes one value: auto (the default) totals sum and count aggregations and takes the last bucket otherwise."),
			"sparkline": map[string]any{"type": "boolean", "description": "One row of the series under the value (default true; time series only)."},
			"delta":     enumSchema(Deltas, "previous (the default) shows the change from the previous window of the same length; none hides it."),
			"field":     map[string]any{"type": "string", "description": "Show only this number field (or split value); default every one, as a row of tiles."},
			"color":     enumSchema(ColorModes, "value (the default) colors the digits; background fills each tile: warn or error at a threshold level, else the field's color, else a spread of the theme's gradient across the dashboard's filled tiles."),
		},
	})
	return b
}()

// Type declares the stat widget.
var Type = widgets.Type{
	Name:      "stat",
	Options:   func() any { return &Options{} },
	Schema:    schema,
	Prepare:   prepare.Series,
	Accepts:   Accepts,
	New:       func(spec config.Pane) (widgets.Widget, error) { return New(spec) },
	MinHeight: 7,
	MinWidth:  16,
	Data:      true,
	Compare:   true,
}

// Accepts takes time series and one-row frames with a number field.
func Accepts(fs []frame.Frame) error {
	for _, f := range fs {
		n := f.Len()
		if n == 0 {
			continue
		}
		if _, ok := f.Field(frame.Time); !ok && n > 1 {
			return fmt.Errorf("%d rows; summarize to one row", n)
		}
		if _, ok := f.Field(frame.Number); !ok {
			return errors.New("it has no number field")
		}
	}
	return nil
}

// Pane is a stat pane.
type Pane struct {
	spec    config.Pane
	opt     Options
	results widgets.Results
	prev    map[string]widgets.Entry // window key -> the previous window's frames
}

// New builds a stat widget from the pane's options.
func New(spec config.Pane) (*Pane, error) {
	p := &Pane{spec: spec, results: widgets.Results{}, prev: map[string]widgets.Entry{}}
	if len(spec.Options) > 0 {
		b, err := json.Marshal(spec.Options)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &p.opt); err != nil {
			return nil, fmt.Errorf("options: %w", err)
		}
	}
	return p, nil
}

func (p *Pane) Key(string) bool         { return false }
func (p *Pane) Mouse(tea.MouseMsg) bool { return false }
func (p *Pane) Hints() []widgets.Hint   { return nil }

// SetData stores a window's frames.
func (p *Pane) SetData(w data.Window, fs []frame.Frame, err error) { p.results.Set(w.Key, fs, err) }

// SetPrevious stores the previous window's frames for window key k.
func (p *Pane) SetPrevious(k string, fs []frame.Frame, err error) {
	p.prev[k] = widgets.Entry{Frames: fs, Err: err}
}

func (p *Pane) sparkline() bool { return p.opt.Sparkline == nil || *p.opt.Sparkline }

func (p *Pane) filled() bool { return p.opt.Color == "background" }

// SpreadTiles is how many tiles the pane fills from the theme's spread at
// width w: 0 unless color is background; a tile with a named color takes
// no slot.
func (p *Pane) SpreadTiles(ctx widgets.DrawContext, w int) int {
	if !p.filled() {
		return 0
	}
	vals, _, _ := p.current(ctx)
	return spreadCount(vals[:shownTiles(len(vals), w-2)])
}

// spreadCount is how many of vals take a slot on the spread.
func spreadCount(vals []Value) int {
	n := 0
	for _, v := range vals {
		if v.Config.Color == "" {
			n++
		}
	}
	return n
}

// shownTiles is how many of n tiles fit in inW columns.
func shownTiles(n, inW int) int {
	return min(n, max(1, inW/MinTile))
}

// ---------- values ----------

// Value is one tile's data: a series (or a one-row value) and its
// reduction.
type Value struct {
	Key    string // matches the same series in the previous window
	Label  string
	Split  string // the split value ("" = not split), for ${value}
	Config config.FieldConfig
	Agg    string    // the source's aggregation ("" = unknown)
	Vals   []float64 // over time, oldest first (NaN = missing); one value for a one-row frame
	Series bool      // a time series (a sparkline can be drawn)
	V      float64   // the reduced value
	OK     bool      // V is set (some value wasn't missing)
}

// Reduced is a series' one value under reduce r: auto totals sum and count
// aggregations and takes the last bucket otherwise; missing values are
// skipped. ok is false when every value is missing.
func Reduced(r Reduce, agg string, vals []float64) (float64, bool) {
	var xs []float64
	for _, v := range vals {
		if !math.IsNaN(v) {
			xs = append(xs, v)
		}
	}
	if len(xs) == 0 {
		return 0, false
	}
	if r == "" || r == "auto" {
		r = "last"
		if widgets.Totals(agg) {
			r = "total"
		}
	}
	out := xs[len(xs)-1]
	switch r {
	case "total", "avg":
		s := 0.0
		for _, x := range xs {
			s += x
		}
		out = s
		if r == "avg" {
			out = s / float64(len(xs))
		}
	case "min", "max":
		out = xs[0]
		for _, x := range xs[1:] {
			if r == "min" {
				out = math.Min(out, x)
			} else {
				out = math.Max(out, x)
			}
		}
	}
	return out, true
}

// Values reads frames as tiles, largest first (see Read).
func (p *Pane) Values(fs []frame.Frame, from, to time.Time) []Value {
	out := Read(fs, p.spec.Fields, p.opt.Reduce, p.opt.Field, from, to)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.OK != b.OK {
			return a.OK
		}
		return a.OK && a.V > b.V
	})
	return out
}

// Read reads frames as values in the data's order, each reduced under r:
// every number field is one (a split's fields by their label values; a
// logs time series with text columns, one per combination of their
// values). field, when set, pins one. from/to, when set, cut a time series
// (a zoom preview from the parent window's data). The gauge reads the
// same way.
func Read(fs []frame.Frame, fields *config.Fields, r Reduce, field string, from, to time.Time) []Value {
	var out []Value
	for fi, f := range fs {
		out = append(out, read(fi, f, fields, from, to)...)
	}
	// labels that collide across queries get a number
	seen := map[string]int{}
	for i := range out {
		seen[out[i].Label]++
		if n := seen[out[i].Label]; n > 1 {
			out[i].Label += fmt.Sprintf(" #%d", n)
		}
	}
	if field != "" {
		var pinned []Value
		for _, v := range out {
			if v.Key == field || v.Label == field || strings.HasPrefix(v.Key, field+"\x00") {
				pinned = append(pinned, v)
			}
		}
		out = pinned
	}
	for i := range out {
		out[i].V, out[i].OK = Reduced(r, out[i].Agg, out[i].Vals)
	}
	return out
}

// read is one frame's values.
func read(fi int, f frame.Frame, fields *config.Fields, from, to time.Time) []Value {
	tf, series := f.Field(frame.Time)
	var nums, strs []frame.Field
	names := map[string]bool{}
	for _, fl := range f.Fields {
		switch fl.Type {
		case frame.Number:
			nums = append(nums, fl)
			names[fl.Name] = true
		case frame.String:
			strs = append(strs, fl)
		}
	}
	if !series {
		var out []Value
		for _, fl := range nums {
			v := math.NaN()
			if x, ok := widgets.Number(first(fl.Values)); ok {
				v = x
			}
			label, split := fl.Name, ""
			if l, ok := labelOf(fl); ok {
				label, split = l, l
				if len(names) > 1 {
					label = fl.Name + " · " + l
				}
			}
			out = append(out, Value{Key: key(fi, fl.Name, label), Label: label, Split: split, Config: widgets.Settings(fields, fl), Agg: fl.Config.Aggregation, Vals: []float64{v}})
		}
		return out
	}

	// a time series: the rows' times in order; text columns split the rows
	// (a long logs frame), labels split the fields (metrics)
	n := f.Len()
	idx := make([]int, 0, n)
	for i := 0; i < n; i++ {
		t, ok := tf.Time(i)
		if !ok || (!from.IsZero() && (t.Before(from) || t.After(to))) {
			continue
		}
		idx = append(idx, i)
	}
	sort.SliceStable(idx, func(a, b int) bool {
		ta, _ := tf.Time(idx[a])
		tb, _ := tf.Time(idx[b])
		return ta.Before(tb)
	})
	type acc struct {
		v     Value
		times []time.Time
	}
	var order []string
	groups := map[string]*acc{}
	for _, i := range idx {
		t, _ := tf.Time(i)
		var parts []string
		for _, sf := range strs {
			var s string
			if i < len(sf.Values) { // frames are checked, but a short field never panics (#266)
				s, _ = sf.Values[i].(string)
			}
			if strings.TrimSpace(s) == "" {
				s = "None"
			}
			parts = append(parts, s)
		}
		split := strings.Join(parts, ", ")
		for _, fl := range nums {
			label, labeled := labelOf(fl)
			if len(strs) > 0 {
				label, labeled = split, true
			}
			sv := ""
			if !labeled {
				label = fl.Name
			} else {
				sv = label
				if len(names) > 1 {
					label = fl.Name + " · " + label
				}
			}
			k := key(fi, fl.Name, label)
			g := groups[k]
			if g == nil {
				g = &acc{v: Value{Key: k, Label: label, Split: sv, Config: widgets.Settings(fields, fl), Agg: fl.Config.Aggregation, Series: true}}
				groups[k] = g
				order = append(order, k)
			}
			var x float64
			ok := false
			if i < len(fl.Values) {
				x, ok = widgets.Number(fl.Values[i])
			}
			if !ok {
				x = math.NaN()
			}
			// rows at the same time (and split) are summed
			if m := len(g.times); m > 0 && g.times[m-1].Equal(t) {
				switch last := g.v.Vals[m-1]; {
				case math.IsNaN(last):
					g.v.Vals[m-1] = x
				case !math.IsNaN(x):
					g.v.Vals[m-1] = last + x
				}
				continue
			}
			g.times = append(g.times, t)
			g.v.Vals = append(g.v.Vals, x)
		}
	}
	out := make([]Value, 0, len(order))
	for _, k := range order {
		out = append(out, groups[k].v)
	}
	return out
}

func first(vs []any) any {
	if len(vs) == 0 {
		return nil
	}
	return vs[0]
}

func key(fi int, name, label string) string {
	return fmt.Sprintf("%s\x00%d\x00%s", name, fi, label)
}

// labelOf is a split field's label values in key order, joined ("None"
// for an empty one).
func labelOf(fl frame.Field) (string, bool) {
	if len(fl.Labels) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(fl.Labels))
	for k := range fl.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	vs := make([]string, len(keys))
	for i, k := range keys {
		vs[i] = fl.Labels[k]
		if strings.TrimSpace(vs[i]) == "" {
			vs[i] = "None"
		}
	}
	return strings.Join(vs, ", "), true
}

// ---------- drawing ----------

// MinTile is the narrowest tile, in columns.
const MinTile = 18

// fullRows is how many rows inside the pane the big digits need; fewer is
// compact mode (one bold line).
const fullRows = 7

// current picks the window's frames: its own, else the parent's cut to the
// window (an instant zoom preview).
func (p *Pane) current(ctx widgets.DrawContext) ([]Value, widgets.Entry, bool) {
	e, ok := p.results[ctx.Window.Key]
	if ok && e.Frames != nil {
		return p.Values(e.Frames, time.Time{}, time.Time{}), e, true
	}
	if ctx.Parent != nil {
		if pe, ok := p.results[ctx.Parent.Key]; ok && pe.Frames != nil {
			return p.Values(pe.Frames, ctx.Window.Start, ctx.Window.End), widgets.Entry{}, true
		}
	}
	return nil, e, false
}

// previous is the previous window's reduced values by key; ok is false
// when there's nothing to compare with yet, or its fetch failed.
func (p *Pane) previous(k string) (map[string]Value, bool) {
	e, ok := p.prev[k]
	if !ok || e.Frames == nil {
		return nil, false
	}
	out := map[string]Value{}
	for _, v := range p.Values(e.Frames, time.Time{}, time.Time{}) {
		out[v.Key] = v
	}
	return out, true
}

// Draw renders the tiles.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	vals, e, have := p.current(ctx)
	shown := shownTiles(len(vals), r.W-2)
	caption := ctx.Caption()
	if more := len(vals) - shown; more > 0 {
		caption = widgets.Title(caption, fmt.Sprintf("+%d more", more))
	}
	in := c.Box(r, widgets.Title(p.spec.Title, ctx.Name()), caption)
	widgets.Border(c, r, ctx)
	if in.W < 4 || in.H < 1 {
		return
	}
	if widgets.Waiting(c, in, ctx, have, e.Err) {
		return
	}
	some := false
	for _, v := range vals {
		some = some || v.OK
	}
	if shown == 0 || !some {
		widgets.Center(c, in, "no data for this range", render.Dim)
		return
	}
	vals = vals[:shown]

	// the delta, once the previous window is in (not over a zoom preview
	// of the parent's data, which has no previous window of its own)
	var prev map[string]Value
	compare := false
	if p.opt.Delta != "none" && p.results[ctx.Window.Key].Frames != nil {
		prev, compare = p.previous(ctx.Window.Key)
	}
	span := spanLabel(ctx.Window)

	// tiles, side by side
	tiles := make([]render.Rect, shown)
	for i := range tiles {
		x0, x1 := in.X+in.W*i/shown, in.X+in.W*(i+1)/shown
		tiles[i] = render.Rect{X: x0, Y: in.Y, W: x1 - x0, H: in.H}
	}
	full := in.H >= fullRows
	for i, v := range vals {
		if !fits(v, tiles[i].W-2) {
			full = false
		}
	}
	single := len(vals) == 1
	top := in.Y
	if e.Err != nil { // a failed refresh keeps the last value, marked
		top++
	}
	type tile struct {
		t     render.Rect
		label string
		d     delta
		fill  *render.RGB
	}
	ts := make([]tile, len(vals))
	slot, slots := 0, spreadCount(vals)
	for i, v := range vals {
		t := tiles[i]
		t.H -= top - t.Y
		t.Y = top
		ts[i] = tile{t: t, label: TileLabel(v, single)}
		if compare {
			ts[i].d = deltaOf(v, prev, span, ctx.Theme)
		}
		if p.filled() {
			col := p.fillColor(v, ctx.Spread.Slot(slot, slots), ctx)
			ts[i].fill = &col
			if v.Config.Color == "" {
				slot++
			}
		}
	}
	stale := func() {
		if e.Err != nil {
			c.Text(in.X+2, in.Y, render.Clip(widgets.StaleText(e.Err), in.W-4), render.Accent, false)
		}
	}

	// pixels: the fills, values and sparklines are one image; the labels
	// and deltas stay text on top
	if ctx.Pixels != nil && ctx.Pixels.Enabled {
		area := render.Rect{X: in.X, Y: top, W: in.W, H: in.Y + in.H - top}
		pts := make([]pixTile, len(vals))
		arts := make([]art, len(vals))
		ok := area.H > 0
		for i, v := range vals {
			var fit bool
			pts[i], fit = p.tileArt(ts[i].t, area, v, ts[i].label, ts[i].d, ts[i].fill, ctx)
			arts[i] = pts[i].art
			ok = ok && fit
		}
		if ok && drawArt(c, ctx, area, arts) {
			stale()
			for i, tl := range ts {
				p.tileText(c, tl.t, tl.label, tl.d, tl.fill, pts[i])
			}
			return
		}
	}
	stale()
	for i, v := range vals {
		p.drawTile(c, ts[i].t, v, ts[i].label, ts[i].d, full, ts[i].fill, ctx)
	}
}

// tileText draws a pixels tile's text, centered: the label, the delta, and
// the value when Square can't draw it.
func (p *Pane) tileText(c *render.Canvas, t render.Rect, label string, d delta, fill *render.RGB, pt pixTile) {
	labelCol, vsCol := render.Dim, render.Dim
	if fill != nil {
		ink, soft := inks(*fill)
		labelCol, vsCol = ink, soft
		d.col = soft
		if d.bold {
			d.col = ink
		}
	}
	inner := render.Rect{X: t.X + 1, W: t.W - 2}
	center := func(w int) int { return inner.X + max(0, (inner.W-w)/2) }
	if pt.labelY >= 0 {
		l := render.Clip(label, inner.W)
		c.Text(center(render.Width(l)), pt.labelY, l, labelCol, false)
	}
	if pt.text != "" {
		v := render.Clip(pt.text, inner.W)
		c.Text(center(render.Width(v)), pt.textY, v, pt.textCol, true)
	}
	if pt.deltaY >= 0 {
		drawDelta(c, inner, pt.deltaY, d, vsCol)
	}
}

// drawDelta draws the delta centered on row y of inner, with "vs prev"
// when it fits.
func drawDelta(c *render.Canvas, inner render.Rect, y int, d delta, vsCol render.RGB) {
	txt := d.text + "  " + d.vs
	if render.Width(txt) > inner.W {
		txt = d.text
	}
	x := inner.X + max(0, (inner.W-render.Width(txt))/2)
	x = c.Text(x, y, render.Clip(d.text, inner.W), d.col, d.bold)
	if txt != d.text {
		c.Text(x+2, y, d.vs, vsCol, false)
	}
}

// inks are the colors drawn on a filled tile (#205, #387): the ink, for
// the label and the digits, and the ink 15% toward the fill, for the unit,
// the sparkline and the delta.
func inks(fill render.RGB) (ink, soft render.RGB) {
	ink = render.Ink(fill)
	return ink, render.Lerp(ink, fill, 0.15)
}

// fillColor is a filled tile's color (#205): warn or error at that
// threshold level, else the field's named color, else its slot on the
// theme's gradient.
func (p *Pane) fillColor(v Value, slot float64, ctx widgets.DrawContext) render.RGB {
	if v.OK {
		if col, ok := widgets.LevelColor(widgets.LevelOf(v.Config, v.V)); ok {
			return col
		}
	}
	if col, ok := widgets.NamedColor(v.Config.Color); ok {
		return col
	}
	return ctx.Theme.G.At(slot)
}

// paintFill fills a tile with col, shaded a little darker at the left and
// lighter at the right, leaving a column free at each side so tiles in a
// row stand apart.
func paintFill(c *render.Canvas, t render.Rect, col render.RGB) {
	x0, x1 := t.X+1, t.X+t.W-1
	for x := x0; x < x1; x++ {
		f := float64(x-x0) / float64(max(1, x1-x0-1))
		shade := render.Lerp(render.Lerp(col, c.UI.Bg, 0.12), render.Lerp(col, render.Hex("#ffffff"), 0.12), f)
		for y := t.Y; y < t.Y+t.H; y++ {
			c.Set(x, y, ' ', render.Text, false)
			c.Paint(x, y, shade)
		}
	}
}

// drawTile draws one value: a label, the value (big digits, or one bold
// line in compact mode), the sparkline and the delta, centered. With fill,
// the tile is filled with that color and everything on it is drawn in the
// ink that reads on it.
func (p *Pane) drawTile(c *render.Canvas, t render.Rect, v Value, label string, d delta, full bool, fill *render.RGB, ctx widgets.DrawContext) {
	// colors: on a filled tile, one ink (the unit, sparkline and delta
	// softened toward the fill)
	labelCol, unitCol := render.Dim, render.Dim
	var ink, soft render.RGB
	if fill != nil {
		paintFill(c, t, *fill)
		ink, soft = inks(*fill)
		labelCol, unitCol = ink, soft
		if d.text != "" {
			d.col = soft
			if d.bold {
				d.col = ink
			}
		}
	}
	spark := p.sparkline() && v.Series && len(v.Vals) > 1
	rows := 1
	if full {
		rows = 3 // three rows of digits
		if label != "" {
			rows++ // and the label
		}
	}
	if spark {
		rows++
	}
	if d.text != "" {
		rows++
	}
	// a blank row between the big digits and what's under them, when the
	// tile has one to spare
	gap := full && (spark || d.text != "") && t.H-rows >= 1
	if gap {
		rows++
	}
	y := t.Y + max(0, (t.H-rows+1)/2)
	if t.H-rows < 1 {
		y = t.Y
	}
	inner := render.Rect{X: t.X + 1, W: t.W - 2}
	center := func(w int) int { return inner.X + max(0, (inner.W-w)/2) }
	room := t.Y + t.H

	lvl := widgets.LevelOf(v.Config, v.V)
	if !v.OK {
		lvl = widgets.NoLevel
	}
	num, unit := Split(widgets.Format(v.Config, v.V))
	if !v.OK {
		num, unit = "–", ""
	}

	if full {
		if label != "" {
			l := render.Clip(label, inner.W)
			c.Text(center(render.Width(l)), y, l, labelCol, false)
			y++
		}
		w := BigWidth(num)
		uw := 0
		if unit != "" {
			uw = 1 + render.Width(unit)
		}
		x := center(w + uw)
		if fill != nil {
			drawBigIn(c, x, y, num, func(int) render.RGB { return ink }, soft)
		} else {
			DrawBig(c, x, y, num, ctx, lvl)
		}
		if unit != "" {
			c.Text(x+w+1, y+2, unit, unitCol, false)
		}
		y += 3
		if gap {
			y++
		}
	} else {
		// compact: label, then the value bold, the unit dim
		val := num
		if unit != "" {
			val += " " + unit
		}
		l := ""
		if label != "" {
			l = render.Clip(label, inner.W-render.Width(val)-2)
		}
		w := render.Width(val)
		if l != "" {
			w += render.Width(l) + 2
		}
		x := center(w)
		if l != "" {
			x = c.Text(x, y, l, labelCol, false) + 2
		}
		col := valueColor(ctx, lvl)
		if fill != nil {
			col = ink
		}
		x = c.Text(x, y, num, col, true)
		if unit != "" {
			c.Text(x+1, y, unit, unitCol, false)
		}
		y++
	}
	if spark && y < room {
		w := min(inner.W, len(v.Vals))
		var on *render.RGB
		if fill != nil {
			on = &soft
		}
		drawSpark(c, center(w), y, w, v, on, ctx)
		y++
	}
	if d.text != "" && y < room {
		drawDelta(c, inner, y, d, unitCol)
	}
}

func valueColor(ctx widgets.DrawContext, l widgets.Level) render.RGB {
	if col, ok := widgets.LevelColor(l); ok {
		return col
	}
	return ctx.Theme.G.At(0.85)
}

// TileLabel is a tile's top line: the field's displayName when set ("" =
// none, ${value} = the split value, #209); else none for a pane's only
// tile, since the title names it; else the
// field or split name.
func TileLabel(v Value, single bool) string {
	if n := v.Config.DisplayName; n != nil {
		return strings.ReplaceAll(*n, "${value}", v.Split)
	}
	if single {
		return ""
	}
	return v.Label
}

// spanLabel names a window's length: the preset label, else its span
// (a zoom: 25m, 2h30m).
func spanLabel(w data.Window) string {
	if w.Live {
		return w.Key
	}
	d := w.End.Sub(w.Start).Round(time.Minute)
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

// ---------- delta ----------

// delta is the change line under a value.
type delta struct {
	text, vs string
	col      render.RGB
	bold     bool
}

// Change is the delta text and how it reads: ▲ 12.4% or ▼ 3.1% (new when
// the previous value is 0 or missing), and whether the change is bad
// (warn), good (bright) or neither (dim, with no thresholds).
func Change(cur, prev float64, prevOK bool, c config.FieldConfig) (text string, bad, good bool) {
	if !prevOK || prev == 0 {
		return "new", false, false
	}
	pct := (cur - prev) / math.Abs(prev) * 100
	arrow := "▲"
	if pct < 0 {
		arrow = "▼"
	}
	text = fmt.Sprintf("%s %.1f%%", arrow, math.Abs(pct))
	if c.Thresholds == nil || pct == 0 {
		return text, false, false
	}
	up := pct > 0
	worse := up != c.Thresholds.GoodHigh()
	return text, worse, !worse
}

func deltaOf(v Value, prev map[string]Value, span string, t theme.Theme) delta {
	if !v.OK {
		return delta{}
	}
	pv, ok := prev[v.Key]
	text, bad, good := Change(v.V, pv.V, ok && pv.OK, v.Config)
	d := delta{text: text, vs: "vs prev " + span, col: render.Dim}
	switch {
	case text == "new":
		d.col = render.Text
	case bad:
		d.col, d.bold = render.StatusWarn, true
	case good:
		d.col, d.bold = render.Title, true
	}
	return d
}

// The stat's optional capabilities.
var _ widgets.Comparer = (*Pane)(nil)
