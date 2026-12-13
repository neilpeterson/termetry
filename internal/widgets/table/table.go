// Package table is the table widget: the rows of one query, with column
// kinds picked from field settings (or type and name), row scrolling and
// client-side sorting.
package table

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/widgets"
)

const (
	gap    = 3  // between columns
	meterW = 12 // duration meter width
)

// Options are the table widget's own settings: none; columns format
// through the shared field settings.
type Options struct{}

// Type declares the table widget.
var Type = widgets.Type{
	Name:      "table",
	Options:   func() any { return &Options{} },
	Schema:    json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
	Accepts:   Accepts,
	New:       func(spec config.Pane) (widgets.Widget, error) { return New(spec), nil },
	MinHeight: 16,
	MinWidth:  48,
	Data:      true,
}

// Accepts takes exactly one frame.
func Accepts(fs []frame.Frame) error {
	if len(fs) != 1 {
		return fmt.Errorf("%d queries; a table shows one", len(fs))
	}
	return nil
}

// Pane is a table.
type Pane struct {
	spec    config.Pane
	results widgets.Results
	conv    map[string]converted // frames read as a table, per window

	window   data.Window // last drawn
	sortCol  int         // 1-based; 0 = query order
	sortDesc bool
	scroll   int
	page     int
	maxRows  int // max scroll
	heads    []render.Rect
	body     render.Rect

	// Sideways scroll (#183): left is the first column shown, maxLeft the
	// furthest it goes (the last column fully shown), and hidL / hidR the
	// columns hidden on each side, all from the last draw. reveal is a
	// column to scroll into view at the next draw (sorted to, expanded).
	left, maxLeft int
	hidL, hidR    int
	reveal        string
	area          render.Rect // the table inside the box: where the sideways wheel works

	// Column widths for the session (#123), by column name: set by dragging
	// a header's edge, or one column expanded by a double-click. They're
	// for the columns in cols, and reset when the columns change.
	cols     string
	userW    map[string]int
	resized  string // the column dragged last: columns right of it give up room
	expanded string
	sortName string        // a carried sort (CarryFrom), by column name: applied at the next draw
	edges    []render.Rect // the gap after each header: drag it to resize
	hoverE   int           // the edge under the pointer, or -1
	names    []string      // the shown columns' names, this frame
	shownW   []int         // their widths, this frame
	fullW    []int         // their longest values' widths, this frame
	lastEdge struct {      // the last press on an edge, to tell a double-click
		at  time.Time
		col string
	}
	drag struct {
		on    bool
		col   string
		x0, w int
	}
	lastHead struct { // the last header click, to tell a double-click
		at       time.Time
		col      int
		sortCol  int
		sortDesc bool
	}
}

// minCol is the narrowest a resized or squeezed column gets (#123).
const minCol = 4

// now is the clock for telling a double-click (tests replace it).
var now = time.Now

// New builds a table widget.
func New(spec config.Pane) *Pane {
	return &Pane{spec: spec, results: widgets.Results{}, conv: map[string]converted{}, hoverE: -1}
}

// Column is a table column: its name, type and resolved field settings.
type Column struct {
	Name     string
	Type     frame.FieldType
	Settings config.FieldConfig
}

// Table is a frame read as rows.
type Table struct {
	Cols   []Column
	Rows   [][]any
	Capped int // the row cap the query hit; 0 = all rows
}

type converted struct {
	from *frame.Frame
	t    Table
}

// toTable reads the first frame's fields as columns.
func toTable(fs []frame.Frame, fields *config.Fields) Table {
	var t Table
	if len(fs) == 0 {
		return t
	}
	f := fs[0]
	t.Capped = f.Meta.Capped
	for _, fl := range f.Fields {
		t.Cols = append(t.Cols, Column{fl.Name, fl.Type, widgets.Settings(fields, fl)})
	}
	t.Rows = make([][]any, f.Len())
	for r := range t.Rows {
		row := make([]any, len(f.Fields))
		for i, fl := range f.Fields {
			if r < len(fl.Values) {
				row[i] = fl.Values[r]
			}
		}
		t.Rows[r] = row
	}
	return t
}

// SetData stores a window's frames; the row offset is kept (clamped on draw).
func (p *Pane) SetData(w data.Window, fs []frame.Frame, err error) { p.results.Set(w.Key, fs, err) }

// Hints while selected.
func (p *Pane) Hints() []widgets.Hint {
	h := []widgets.Hint{{Key: "o", Desc: "sort"}}
	if p.maxRows > 0 {
		h = append(h, widgets.Hint{Key: "↑↓", Desc: "rows"})
	}
	if p.hidL > 0 || p.hidR > 0 {
		h = append(h, widgets.Hint{Key: "shift+←→", Desc: "columns"})
	}
	return h
}

// SortCol is the 1-based sort column (0 = query order) and direction.
func (p *Pane) SortCol() (int, bool) { return p.sortCol, p.sortDesc }

// CarryFrom takes the sort, the session's column widths and the sideways
// scroll from the table this one replaces (the query editor's preview after
// ctrl+r, #181, #183): the sort follows its column by name; the widths and
// the scroll stay while the columns do.
func (p *Pane) CarryFrom(old widgets.Widget) {
	o, ok := old.(*Pane)
	if !ok {
		return
	}
	if names := strings.Split(o.cols, "\x00"); o.sortCol > 0 && o.sortCol <= len(names) && o.cols != "" {
		p.sortName, p.sortDesc = names[o.sortCol-1], o.sortDesc
	}
	p.cols, p.userW, p.resized, p.expanded = o.cols, maps.Clone(o.userW), o.resized, o.expanded
	p.left = o.left
}

// Left is the first column shown (0 = the first column), and the number of
// columns hidden on the left and right at the last draw (#183).
func (p *Pane) Left() (left, hidL, hidR int) { return p.left, p.hidL, p.hidR }

// Scroll is the first row shown.
func (p *Pane) Scroll() int { return p.scroll }

func (p *Pane) current() (Table, widgets.Entry, bool) {
	k := p.window.Key
	e, ok := p.results[k]
	if !ok || e.Frames == nil {
		return Table{}, e, false
	}
	var from *frame.Frame
	if len(e.Frames) > 0 {
		from = &e.Frames[0]
	}
	if c, ok := p.conv[k]; ok && c.from == from {
		return c.t, e, true
	}
	t := toTable(e.Frames, p.spec.Fields)
	p.conv[k] = converted{from, t}
	return t, e, true
}

// Key handles sorting and row scrolling while selected.
func (p *Pane) Key(k string) bool {
	switch k {
	case "o":
		p.cycleSort()
	case "O":
		if p.sortCol > 0 {
			p.sortDesc = !p.sortDesc
			p.scroll = 0
		}
	case "up", "k":
		p.scrollBy(-1)
	case "down", "j":
		p.scrollBy(1)
	case "pgup":
		p.scrollBy(-p.page)
	case "pgdown", " ":
		p.scrollBy(p.page)
	case "g", "home":
		p.scroll = 0
	case "G", "end":
		p.scroll = p.maxRows
	case "shift+left":
		p.scrollCols(-1)
	case "shift+right":
		p.scrollCols(1)
	default:
		return false
	}
	return true
}

// Mouse: wheel scrolls rows (passing to the page at the ends); a sideways
// wheel, or shift+wheel, scrolls columns when some are hidden (#183); a
// header click sorts and a double-click expands the column; dragging the
// gap after a header resizes its column (#123).
func (p *Pane) Mouse(m tea.MouseMsg) bool {
	if m.Action == tea.MouseActionMotion && !p.drag.on {
		p.hoverE = -1
		for i, e := range p.edges {
			if e.Contains(m.X, m.Y) {
				p.hoverE = i
			}
		}
	}
	switch {
	case p.drag.on && m.Action == tea.MouseActionMotion:
		if p.userW == nil {
			p.userW = map[string]int{}
		}
		p.userW[p.drag.col] = max(minCol, p.drag.w+m.X-p.drag.x0)
		p.resized, p.expanded = p.drag.col, ""
		return true
	case p.drag.on && m.Action == tea.MouseActionRelease:
		p.drag.on = false
		return true
	case m.Action == tea.MouseActionPress && p.area.Contains(m.X, m.Y) && sideways(m) != 0:
		if p.hidL == 0 && p.hidR == 0 && m.Shift { // nothing to scroll sideways: shift+wheel scrolls as the wheel does
			m.Shift = false
			return p.Mouse(m)
		}
		p.scrollCols(sideways(m))
		return true
	case m.Button == tea.MouseButtonWheelUp && p.body.Contains(m.X, m.Y):
		return p.scrollBy(-3)
	case m.Button == tea.MouseButtonWheelDown && p.body.Contains(m.X, m.Y):
		return p.scrollBy(3)
	case m.Button == tea.MouseButtonLeft && m.Action == tea.MouseActionPress:
		for i, e := range p.edges {
			if e.Contains(m.X, m.Y) {
				p.edgePress(i, m.X)
				return true
			}
		}
		for i, h := range p.heads {
			if h.Contains(m.X, m.Y) {
				p.headClick(i)
				return true
			}
		}
	}
	return false
}

// sideways is the column step of a sideways wheel event: a horizontal wheel
// (a trackpad's two-finger sideways swipe), or shift+wheel; 0 for others.
func sideways(m tea.MouseMsg) int {
	switch {
	case m.Button == tea.MouseButtonWheelLeft, m.Shift && m.Button == tea.MouseButtonWheelUp:
		return -1
	case m.Button == tea.MouseButtonWheelRight, m.Shift && m.Button == tea.MouseButtonWheelDown:
		return 1
	}
	return 0
}

// scrollCols moves the first shown column by d, within what the last draw
// allowed.
func (p *Pane) scrollCols(d int) {
	p.left = max(0, min(p.maxLeft, p.left+d))
	p.reveal = ""
}

// edgePress starts a resize drag on the edge after column i; a second
// press within 400ms is a double-click instead, fitting the column to its
// longest value (#123).
func (p *Pane) edgePress(i, x int) {
	t, name := now(), p.names[i]
	if l := &p.lastEdge; l.col == name && !l.at.IsZero() && t.Sub(l.at) < 400*time.Millisecond {
		l.at = time.Time{}
		if p.userW == nil {
			p.userW = map[string]int{}
		}
		p.userW[name] = max(minCol, p.fullW[i])
		p.resized, p.expanded, p.drag.on, p.reveal = name, "", false, name
		return
	}
	p.lastEdge.at, p.lastEdge.col = t, name
	p.drag.on, p.drag.col, p.drag.x0, p.drag.w = true, name, x, p.shownW[i]
}

// headClick sorts by column i; a second click on it within 400ms is a
// double-click instead: the first click's sort is undone and the column
// expands to its longest value, or back (#123).
func (p *Pane) headClick(i int) {
	t, col := now(), p.left+i // i is the shown column; col the table's
	l := &p.lastHead
	cut := p.shownW[i] < p.fullW[i] || p.expanded == p.names[i]
	if l.col == col && !l.at.IsZero() && t.Sub(l.at) < 400*time.Millisecond && cut {
		p.sortCol, p.sortDesc = l.sortCol, l.sortDesc
		l.at = time.Time{}
		if name := p.names[i]; p.expanded == name {
			p.expanded = ""
		} else {
			p.expanded, p.reveal = name, name
		}
		return
	}
	l.at, l.col, l.sortCol, l.sortDesc = t, col, p.sortCol, p.sortDesc
	p.sortBy(col)
}

// Hit reports whether (x, y) is on a column header or the edge after one
// (widgets.HitTester: these sort, expand and resize, never a pane drag or a
// double-click to full screen).
func (p *Pane) Hit(x, y int) bool {
	for _, h := range append(p.heads[:len(p.heads):len(p.heads)], p.edges...) {
		if h.Contains(x, y) {
			return true
		}
	}
	return false
}

// sessionWidths applies the session's column widths to the layout's
// (#123): the expanded column gets its longest value (full) up to the whole
// width w, the others squeezed to minCol; otherwise resized columns take
// their width, and the columns right of the one resized last give up room
// first, down to minCol. The widths and the sideways scroll reset when the
// columns change.
func (p *Pane) sessionWidths(cols []Column, widths, full []int, w int) {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.Name
	}
	if key := strings.Join(names, "\x00"); key != p.cols {
		p.cols, p.userW, p.resized, p.expanded, p.left = key, nil, "", "", 0
	}
	if e := slices.Index(names, p.expanded); e >= 0 {
		others := 0
		for i := range widths {
			if i != e {
				widths[i] = min(widths[i], minCol)
				others += widths[i] + gap
			}
		}
		widths[e] = max(minCol, min(full[e], w-others))
		return
	}
	for i, n := range names {
		if v, ok := p.userW[n]; ok {
			widths[i] = max(minCol, v)
		}
	}
	over := -gap - w
	for _, v := range widths {
		over += v + gap
	}
	for i := slices.Index(names, p.resized) + 1; over > 0 && i > 0 && i < len(widths); i++ {
		give := min(over, max(0, widths[i]-minCol))
		widths[i] -= give
		over -= give
	}
}

func (p *Pane) scrollBy(d int) bool {
	n := max(0, min(p.maxRows, p.scroll+d))
	moved := n != p.scroll
	p.scroll = n
	return moved
}

func (p *Pane) sortBy(col int) {
	t, _, ok := p.current()
	if !ok || col < 0 || col >= len(t.Cols) {
		return
	}
	if col == p.sortCol-1 {
		p.sortDesc = !p.sortDesc
	} else {
		p.sortCol, p.sortDesc = col+1, KindOf(t.Cols[col]) != Text
	}
	p.scroll = 0
}

func (p *Pane) cycleSort() {
	t, _, ok := p.current()
	if !ok || len(t.Cols) == 0 {
		return
	}
	if p.sortCol >= len(t.Cols) {
		p.sortCol, p.sortDesc, p.scroll = 0, false, 0
		return
	}
	p.sortBy(p.sortCol)
	p.reveal = t.Cols[p.sortCol-1].Name // a column scrolled out of view comes into it (#183)
}

// ---------- column kinds ----------

// ColKind is how a column renders.
type ColKind int

const (
	Text ColKind = iota
	Time
	Number
	Status
	Duration
)

// KindOf picks a column's kind from its display setting, or for display
// auto from its type and name; mapping http-status shows it as status.
func KindOf(c Column) ColKind {
	switch c.Settings.Display {
	case "text":
		return Text
	case "number":
		return Number
	case "time":
		return Time
	case "status":
		return Status
	case "meter":
		return Duration
	}
	switch {
	case c.Settings.Mapping == "http-status":
		return Status
	case c.Type == frame.Time:
		return Time
	case widgets.StatusName(c.Name):
		return Status
	case widgets.DurationName(c.Name):
		return Duration
	case c.Type == frame.Number:
		return Number
	}
	return Text
}

// Label is the column's header: its field's displayName when set ("" =
// blank; ${value} has no split value in a table and is empty, #212), else
// the column name as Header shows it.
func (c Column) Label() string {
	if n := c.Settings.DisplayName; n != nil {
		return strings.ReplaceAll(*n, "${value}", "")
	}
	return Header(c.Name)
}

// Header turns a KQL column name into a label: url_s → url.
func Header(name string) string {
	for _, suf := range []string{"_s", "_d", "_b", "_g", "_t"} {
		if strings.HasSuffix(name, suf) {
			return strings.TrimSuffix(name, suf)
		}
	}
	return name
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		// the whole text, and finite: "404abc", "NaN" and "Inf" are text (#266)
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

// formats reports whether a column's field settings change how its
// numbers look: a unit or decimals. Without them a table formats numbers
// as it always has (whole numbers bare, others to one decimal).
func formats(c config.FieldConfig) bool { return c.Unit != "" || c.Decimals != nil }

// scaled reports whether a column's field settings fix or color its meter.
func scaled(c config.FieldConfig) bool {
	return c.Min != nil || c.Max != nil || c.Thresholds != nil || formats(c)
}

// CellFor formats a value for its column: number and meter cells by the
// column's unit and decimals when set (a string that parses as a number is
// formatted too, one that doesn't shows as is); everything else as Cell.
func CellFor(v any, c Column, k ColKind, long bool) string {
	if v == nil || (k != Number && k != Duration) || !formats(c.Settings) {
		return Cell(v, k, long)
	}
	f, ok := widgets.Number(v)
	if !ok {
		return fmt.Sprint(v)
	}
	return widgets.Format(c.Settings, f)
}

// Cell formats a value for its kind, with no field settings.
func Cell(v any, k ColKind, long bool) string {
	if v == nil {
		return ""
	}
	switch k {
	case Time:
		t, ok := v.(time.Time)
		if !ok {
			return fmt.Sprint(v)
		}
		if long {
			return t.Local().Format("Jan 2 3:04:05 PM")
		}
		return t.Local().Format("3:04:05 PM")
	case Number, Status, Duration:
		f, ok := num(v)
		if !ok {
			return fmt.Sprint(v)
		}
		if f == math.Trunc(f) {
			return fmt.Sprintf("%.0f", f)
		}
		return fmt.Sprintf("%.1f", f)
	}
	s := fmt.Sprint(v)
	if i := strings.Index(s, "://"); i >= 0 { // urls: the path is what differs
		if j := strings.IndexByte(s[i+3:], '/'); j >= 0 {
			s = s[i+3+j:]
		}
	}
	return s
}

// Caption is the bottom border text, room wide: then "‹ N" / "N ›" when
// columns are hidden on the left / right (#183), kept when the text before
// them is clipped.
func (p *Pane) caption(ctx widgets.DrawContext, t Table, ok bool, room int) string {
	s := ctx.Caption()
	if !ok {
		return s
	}
	rows := fmt.Sprintf("%d rows", len(t.Rows))
	if t.Capped > 0 {
		rows += fmt.Sprintf(" (newest %d)", t.Capped)
	}
	order := "query order"
	if p.sortCol > 0 && p.sortCol <= len(t.Cols) {
		col := t.Cols[p.sortCol-1]
		h := col.Label()
		if strings.TrimSpace(h) == "" { // a blank header still names its column here
			h = Header(col.Name)
		}
		order = "sorted by " + h
	}
	var hl, hr string
	if p.hidL > 0 {
		hl = fmt.Sprintf("‹ %d", p.hidL)
	}
	if p.hidR > 0 {
		hr = fmt.Sprintf("%d ›", p.hidR)
	}
	s = widgets.Title(s, rows, order)
	if hid := widgets.Title(hl, hr); hid != "" {
		s = widgets.Title(render.Clip(s, room-render.Width(hid)-3), hid)
	}
	return s
}

// Draw renders the header, zebra rows, status colors and duration meters.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	p.window = ctx.Window
	p.heads, p.body = p.heads[:0], render.Rect{}
	t, e, ok := p.current()
	if ctx.Rejected != nil {
		t, ok = Table{}, false
	}
	if ok && p.sortName != "" { // the carried sort follows its column by name
		p.sortCol = 0
		for i, col := range t.Cols {
			if col.Name == p.sortName {
				p.sortCol = i + 1
			}
		}
		p.sortName = ""
	}
	p.page, p.maxRows, p.hidL, p.hidR = 0, 0, 0, 0
	long := ctx.Window.End.Sub(ctx.Window.Start) > 20*time.Hour
	var lay layout
	if ok && len(t.Rows) > 0 && ctx.Placeholder == "" {
		lay = p.layout(t, render.Inner(r), long) // first: the caption counts hidden columns
	}
	in := c.Box(r, widgets.Title(p.spec.Title, ctx.Name()), p.caption(ctx, t, ok, r.W-6))
	widgets.Border(c, r, ctx)
	th := ctx.Theme
	if widgets.Waiting(c, in, ctx, ok, e.Err) {
		return
	}
	if len(t.Rows) == 0 {
		empty := "no rows for this range"
		if len(ctx.Desc) > 0 && ctx.Desc[0].Empty != "" {
			empty = ctx.Desc[0].Empty
		}
		widgets.Center(c, in, empty, render.Dim)
		return
	}
	kinds, widths, full, maxes, inner := lay.kinds, lay.widths, lay.full, lay.maxes, lay.inner

	// header row
	x := inner.X
	p.edges, p.names, p.shownW, p.fullW = p.edges[:0], p.names[:0], p.shownW[:0], p.fullW[:0]
	for i := lay.left; i < lay.end; i++ {
		col := t.Cols[i]
		h, hc := col.Label(), render.Dim
		if i == p.sortCol-1 {
			hc = th.G[1]
			if p.sortDesc {
				h += " ▼"
			} else {
				h += " ▲"
			}
		}
		if kinds[i] == Text || kinds[i] == Time {
			c.Text(x, inner.Y, render.Clip(h, widths[i]), hc, true)
		} else {
			c.RightText(x+widths[i], inner.Y, render.Clip(h, widths[i]), hc, true)
		}
		p.heads = append(p.heads, render.Rect{X: x, Y: inner.Y, W: widths[i], H: 1})
		p.edges = append(p.edges, render.Rect{X: x + widths[i], Y: inner.Y, W: gap, H: 1})
		p.names, p.shownW, p.fullW = append(p.names, col.Name), append(p.shownW, widths[i]), append(p.fullW, full[i])
		x += widths[i] + gap
	}
	for xx := in.X; xx < in.X+in.W; xx++ {
		c.Set(xx, inner.Y+1, '─', render.Grid, false)
	}
	// a hairline in the gap after each header: the handle to drag (#123),
	// brighter under the pointer or while dragging
	for i, e := range p.edges {
		col := render.Lerp(render.Grid, render.Dim, 0.5)
		if i == p.hoverE || p.drag.on && p.names[i] == p.drag.col {
			col = th.G[1]
		}
		c.Set(e.X+1, e.Y, '│', col, false)
		c.Set(e.X+1, inner.Y+1, '┴', render.Grid, false)
	}

	y0 := inner.Y + 2
	if e.Err != nil && inner.H > 4 {
		c.Text(inner.X, y0, render.Clip(widgets.StaleText(e.Err), inner.W), render.Accent, false)
		y0++
	}
	page := max(1, in.Y+in.H-y0)
	p.page, p.maxRows = page, max(0, len(t.Rows)-page)
	p.scroll = max(0, min(p.scroll, p.maxRows))
	p.body = render.Rect{X: in.X, Y: y0, W: in.W, H: page}
	p.area = render.Rect{X: in.X, Y: inner.Y, W: in.W, H: y0 + page - inner.Y}
	first := p.scroll
	rows := p.sorted(t.Rows, kinds)
	zebra := render.Lerp(render.Bg, render.Grid, 0.55)
	var imaged map[int]bool // meter columns drawn in the pixels image
	if ctx.Pixels != nil && ctx.Pixels.Enabled {
		imaged = p.image(c, ctx, t, lay, rows[first:min(len(rows), first+page)], first, y0)
	}
	for ri := first; ri < len(rows) && ri-first < page; ri++ {
		row, y := rows[ri], y0+ri-first
		if ri%2 == 1 {
			for xx := in.X; xx < in.X+in.W; xx++ {
				c.Paint(xx, y, zebra)
			}
		}
		x := inner.X
		for i := lay.left; i < lay.end; i++ {
			if i >= len(row) {
				break
			}
			col := t.Cols[i]
			s, w := CellFor(row[i], col, kinds[i], long), widths[i]
			switch kinds[i] {
			case Time:
				c.Text(x, y, render.Clip(s, w), render.Dim, false)
			case Text:
				c.Text(x, y, render.Clip(s, w), render.Text, false)
			case Status:
				f, _ := num(row[i])
				c.RightText(x+w, y, render.Clip(s, w), widgets.HTTPStatus(f), true)
			case Duration:
				mw := max(meterW, w-1-lay.valW[i]) // the meter, widened to fill its column
				if f, ok := num(row[i]); imaged[i] && ok {
					fg := render.Title
					if lc, ok := widgets.LevelColor(widgets.LevelOf(col.Settings, row[i])); ok {
						fg = lc
					}
					c.RightText(x+w-mw-1, y, s, fg, false)
				} else if ok && w < 1+meterW+render.Width(s) { // squeezed: the value alone
					fg := render.Title
					if lc, ok := widgets.LevelColor(widgets.LevelOf(col.Settings, row[i])); ok {
						fg = lc
					}
					c.RightText(x+w, y, render.Clip(s, w), fg, false)
				} else if ok { // blank when the log has no duration
					mw = min(mw, w-1-render.Width(s))
					vw := w - 1 - mw
					fg, g := render.Title, th.G
					if lc, ok := widgets.LevelColor(widgets.LevelOf(col.Settings, row[i])); ok {
						fg, g = lc, render.Gradient{lc, lc, lc} // flat warn or critical
					}
					c.RightText(x+vw, y, s, fg, false)
					c.Meter(x+vw+1, y, mw, meterFrac(col.Settings, f, maxes[i]), g)
				}
			default:
				fg := render.Title
				if lc, ok := widgets.LevelColor(widgets.LevelOf(col.Settings, row[i])); ok {
					fg = lc
				}
				c.RightText(x+w, y, render.Clip(s, w), fg, false)
			}
			x += w + gap
		}
	}
	if p.maxRows > 0 {
		pos := fmt.Sprintf(" %d–%d of %d ", first+1, min(len(t.Rows), first+page), len(t.Rows))
		c.Text(in.X+in.W-render.Width(pos)-1, in.Y+in.H, pos, render.Dim, false)
		thumb := max(1, page*page/len(t.Rows))
		ty := y0 + (page-thumb)*first/p.maxRows
		for y := ty; y < ty+thumb; y++ {
			c.Set(in.X+in.W, y, '┃', th.G[0], false)
		}
	}
}

// layout is a table's columns as drawn: their kinds and widths (full: the
// longest value's), meter scales, the room inside the box and the columns
// shown, [left, end).
type layout struct {
	kinds        []ColKind
	widths, full []int
	valW         []int // a meter column's longest value; its meter takes the rest
	maxes        []float64
	inner        render.Rect
	left, end    int
}

// layout sizes the columns for the box inside in, then picks the ones shown
// from the sideways scroll (#183): from the first shown column, those that
// fit (a text column is cut to the room left at the right edge, and counts
// as shown), so nothing draws past the border. It sets the scroll's limits
// and the hidden counts, and brings a column to reveal into view.
func (p *Pane) layout(t Table, in render.Rect, long bool) layout {
	n := len(t.Cols)
	l := layout{kinds: make([]ColKind, n), widths: make([]int, n), maxes: make([]float64, n), valW: make([]int, n)}
	kinds, widths, maxes := l.kinds, l.widths, l.maxes // maxes: per meter column, the largest value loaded
	for i, col := range t.Cols {
		kinds[i] = KindOf(col)
		widths[i] = render.Width(col.Label()) + 2 // room for the sort arrow
	}
	for _, row := range t.Rows {
		for i := range t.Cols {
			if i >= len(row) {
				continue
			}
			widths[i] = max(widths[i], render.Width(CellFor(row[i], t.Cols[i], kinds[i], long)))
			if kinds[i] == Duration {
				if f, ok := num(row[i]); ok {
					maxes[i] = max(maxes[i], f)
				}
			}
		}
	}
	// two blank columns inside each side; a blank row under the title when there's room
	inner := render.Rect{X: in.X + 2, Y: in.Y, W: in.W - 4, H: in.H}
	if in.H >= 8 {
		inner.Y, inner.H = in.Y+1, in.H-1
	}
	l.inner = inner
	fixed, nText := 0, 0
	for i, k := range kinds {
		if k == Text {
			nText++
			continue
		}
		if k == Duration {
			l.valW[i] = widths[i]
			widths[i] += 1 + meterW
		}
		fixed += widths[i] + gap
	}
	l.full = slices.Clone(widths) // each column's longest value
	if nText > 0 {
		// text columns share the room: the shortest take their longest
		// value, and what they leave goes to the longer ones
		room := inner.W - fixed + gap - nText*gap
		var texts []int
		for i, k := range kinds {
			if k == Text {
				texts = append(texts, i)
			}
		}
		slices.SortStableFunc(texts, func(a, b int) int { return widths[a] - widths[b] })
		for j, i := range texts {
			each := max(8, room/(len(texts)-j))
			widths[i] = min(widths[i], each)
			room -= widths[i]
		}
	}

	p.sessionWidths(t.Cols, widths, l.full, inner.W)
	if p.userW == nil && p.expanded == "" {
		// room left over widens the meters, so a wide table's bars read
		// at a useful length
		used, meters := -gap, 0
		for i, k := range kinds {
			used += widths[i] + gap
			if k == Duration {
				meters++
			}
		}
		for i, k := range kinds {
			if k == Duration && used < inner.W-gap { // the last column's edge stays inside
				add := (inner.W - gap - used) / meters
				widths[i] += add
				used += add
				meters--
			}
		}
	}

	// the furthest scroll: the first column from which the last one is fully shown
	p.maxLeft = max(0, n-1)
	for i, used := n-1, -gap; i >= 0; i-- {
		if used += widths[i] + gap; used > inner.W {
			break
		}
		p.maxLeft = i
	}
	fit := func(left int) (end, cut int) { // cut: the width of a text column cut at the right edge, or 0
		for x, i := 0, left; i < n; i++ {
			room := inner.W - x
			if widths[i] > room {
				if kinds[i] == Text && room >= 4 {
					return i + 1, room
				}
				return i, 0
			}
			x += widths[i] + gap
		}
		return n, 0
	}
	p.left = max(0, min(p.left, p.maxLeft))
	if r := slices.IndexFunc(t.Cols, func(c Column) bool { return c.Name == p.reveal }); r >= 0 {
		if r < p.left {
			p.left = r
		}
		for p.left < min(r, p.maxLeft) {
			if end, _ := fit(p.left); r < end {
				break
			}
			p.left++
		}
	}
	p.reveal = ""
	end, cut := fit(p.left)
	if cut > 0 {
		widths[end-1] = cut
	}
	l.left, l.end = p.left, end
	p.hidL, p.hidR = p.left, n-end
	return l
}

// meterFrac is how full a meter is: from min (default 0) to max (default
// the largest value loaded). A column with no field settings scales as it
// always has, to at least 1.
func meterFrac(c config.FieldConfig, v, largest float64) float64 {
	if !scaled(c) {
		return v / math.Max(largest, 1)
	}
	return widgets.Scale(c, v, 0, largest)
}

// sorted returns the rows in the chosen order (a copy). Missing values sort
// last either way.
func (p *Pane) sorted(rows [][]any, kinds []ColKind) [][]any {
	col := p.sortCol - 1
	if col < 0 || col >= len(kinds) {
		return rows
	}
	out := append([][]any(nil), rows...)
	val := func(r []any) any {
		if col < len(r) {
			return r[col]
		}
		return nil
	}
	less := func(a, b any) bool {
		if ta, ok := a.(time.Time); ok {
			if tb, ok := b.(time.Time); ok {
				return ta.Before(tb)
			}
		}
		if kinds[col] == Text || kinds[col] == Time {
			return fmt.Sprint(a) < fmt.Sprint(b)
		}
		fa, _ := num(a)
		fb, _ := num(b)
		return fa < fb
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := val(out[i]), val(out[j])
		if a == nil || b == nil {
			return a != nil && b == nil
		}
		if p.sortDesc {
			return less(b, a)
		}
		return less(a, b)
	})
	return out
}

// Has reports whether the pane has data for window key k.
func (p *Pane) Has(k string) bool { e, ok := p.results[k]; return ok && e.Frames != nil }

// The table's optional capabilities.
var _ widgets.HitTester = (*Pane)(nil)

// meterCell is one meter in the pixels image: its column's place in the
// image (cells) and how full it is, in its look.
type meterCell struct {
	row, x, w int
	frac      float64
	g         render.Gradient
}

// image places the shown rows' meters as one pixels image spanning the
// meter columns, the zebra rows painted in (the image sits over the cells'
// background). It returns the columns drawn there (their values stay
// text); nil while the image isn't ready (text meters are drawn
// meanwhile). A column too narrow for a full meter stays text.
func (p *Pane) image(c *render.Canvas, ctx widgets.DrawContext, t Table, lay layout, shown [][]any, first, y0 int) map[int]bool {
	type place struct{ col, x, w int } // a meter column: its cells, from the image's left
	var at []place
	x0, x1 := -1, -1
	for i, x := lay.left, lay.inner.X; i < lay.end; i++ {
		w := lay.widths[i]
		if mw := w - 1 - lay.valW[i]; lay.kinds[i] == Duration && mw >= meterW {
			if x0 < 0 {
				x0 = x + w - mw
			}
			at = append(at, place{i, x + w - mw - x0, mw})
			x1 = x + w
		}
		x += w + gap
	}
	if len(at) == 0 || len(shown) == 0 {
		return nil
	}
	gr := render.Rect{X: x0, Y: y0, W: x1 - x0, H: len(shown)}
	var cells []meterCell
	for r, row := range shown {
		for _, m := range at {
			if m.col >= len(row) {
				continue
			}
			f, ok := num(row[m.col])
			if !ok {
				continue // blank when the row has no value
			}
			col := t.Cols[m.col]
			g := ctx.Theme.G
			if lc, ok := widgets.LevelColor(widgets.LevelOf(col.Settings, row[m.col])); ok {
				g = render.Gradient{lc, lc, lc} // flat warn or critical
			}
			cells = append(cells, meterCell{row: r, x: m.x, w: m.w, frac: meterFrac(col.Settings, f, lay.maxes[m.col]), g: g})
		}
	}
	odd := first%2 == 1 // the first shown row is a zebra row
	h := fnv.New64a()
	fmt.Fprint(h, "table", gr.W, gr.H, odd)
	for _, m := range cells {
		fmt.Fprint(h, m.row, m.x, m.w, math.Float64bits(m.frac), m.g)
	}
	if !ctx.Pixels.Image(c, ctx.ID, gr, h.Sum64(), raster(gr, cells, odd), ctx.OnScreen) {
		return nil
	}
	cols := map[int]bool{}
	for _, m := range at {
		cols[m.col] = true
	}
	return cols
}

// raster draws a table's meters over gr (cells): on each row its
// background (the zebra rows painted), and per meter a faint rounded track
// and an anti-aliased bar with rounded ends, in the theme's gradient along
// its length and a soft glow, as the bar pane draws its bars.
func raster(gr render.Rect, cells []meterCell, odd bool) pixels.Raster {
	ui := render.CurrentUI() // taken now: the closure runs in the background (#266)
	zebra := render.Lerp(ui.Bg, ui.Grid, 0.55)
	rows, cols := gr.H, gr.W
	return func(W, H int, s float64) image.Image {
		buf := pixels.NewBuffer(W, H, ui.Bg)
		cellH, cellW := float64(H)/float64(rows), float64(W)/float64(cols)
		for r := 0; r < rows; r++ {
			if (r%2 == 1) == odd { // not a zebra row
				continue
			}
			for y := int(math.Round(float64(r) * cellH)); y < int(math.Round(float64(r+1)*cellH)); y++ {
				for x := 0; x < W; x++ {
					buf.Blend(x, y, zebra, 1)
				}
			}
		}
		thick := math.Max(3, 0.5*cellH)
		for _, m := range cells {
			cy := (float64(m.row) + 0.5) * cellH
			pad := math.Max(1, thick/2)
			a0, a1 := float64(m.x)*cellW+pad, float64(m.x+m.w)*cellW-pad
			buf.Track(a0, a1, cy, ui.Grid, s)
			buf.Bar(a0, a0+math.Max(0, math.Min(1, m.frac))*(a1-a0), cy, thick, false, m.g, s)
		}
		return buf.Image()
	}
}
