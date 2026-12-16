package app

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// Dashboard parameters (#39). The file keeps ${name} and the defaults; the
// selection (m.pick) lasts for the session and is never written. m.res is
// the dashboard with the current values substituted: it is what the panes
// run, so resolved values are part of every cache key (the query fields
// and the connection's settings key), the stat previous window's included.

// paramState is the p fly-out.
type paramState struct {
	open    bool
	idx     int  // the parameter under the cursor
	picking bool // its choices are open
	filter  string
	cur     int    // the choice under the cursor (in the filtered list)
	err     string // why the last value typed was refused
	rect    render.Rect
	page    int // choices shown at once, for pgup and pgdown
}

// choiceList is a discovered parameter's listed choices.
type choiceList struct {
	key     string // what was listed: the resolved query
	items   []connect.Choice
	err     error
	loading bool
	// relisted is a listing that replaced one for other earlier values: a
	// carried value it no longer has resets (#241).
	relisted bool
	// waiting: not listed yet, because an earlier parameter it uses is
	// still a <placeholder> (err says which); not a failure, so no !.
	waiting bool
}

// choicesMsg delivers a parameter's listed choices.
type choicesMsg struct {
	name, key string
	items     []connect.Choice
	err       error
	cached    bool // the last listing, shown while a fresh one runs
}

// choicesWindow is w for a list's cache entry: a list isn't fetched again
// when the range changes, so one entry serves every range (#241).
func choicesWindow(w data.Window) data.Window {
	w.Key = "choices"
	return w
}

// choicesTimeout bounds one listing.
const choicesTimeout = 45 * time.Second

// resolve substitutes the current selection into d, dropping selections
// that no longer fit it (a parameter removed, a choice gone). A file that
// can't resolve (it validated, so this shouldn't happen) runs as written.
func (m *Model) resolve(d *config.Dashboard) {
	keep := map[string]string{}
	for _, p := range d.Parameters {
		v, ok := m.pick[p.Name]
		if !ok {
			continue
		}
		try := maps.Clone(keep)
		try[p.Name] = v
		if _, err := d.ResolveParams(try); err == nil {
			keep = try
		}
	}
	m.pick = keep
	rs, err := d.ResolveParams(m.pick)
	if err != nil {
		m.params, m.res = nil, d
		return
	}
	r, err := d.Resolve(m.pick)
	if err != nil {
		m.params, m.res = rs, d
		return
	}
	m.params, m.res = rs, r
}

// Params are the parameters with their current values.
func (m *Model) Params() []config.Resolved { return m.params }

// setParam selects v for parameter name and rebuilds the panes that use
// it, keeping the zoom and showing cached data first.
func (m *Model) setParam(name, v string) tea.Cmd {
	if m.pick == nil {
		m.pick = map[string]string{}
	}
	m.pick[name] = v
	m.resolve(m.dash)
	if m.pick[name] != v {
		why := "doesn't fit"
		try := maps.Clone(m.pick)
		try[name] = v
		if _, err := m.dash.Resolve(try); err != nil { // say why, e.g. a space where it isn't quoted
			why = err.Error()
		}
		m.setNote(fmt.Sprintf("%s: %s", name, why))
	}
	m.ps = m.build(m.res, m.ps)
	m.updated = time.Time{}
	return tea.Batch(m.load(), m.listChoices())
}

// listChoices lists the choices of every query parameter whose query
// changed (an earlier parameter it uses was changed) or never ran (#241):
// its query runs on its connection like a pane's, for the window on
// screen, and connect.Choices reads the frames.
func (m *Model) listChoices() tea.Cmd {
	if m.choices == nil {
		m.choices = map[string]choiceList{}
	}
	var cmds []tea.Cmd
	for i, p := range m.params {
		if !p.Discovered() || p.Query == nil {
			continue
		}
		q := connect.FromConfig(*p.Query)
		key := q.Connection + "\x00" + string(q.Fields)
		if c, ok := m.choices[p.Name]; ok && c.key == key {
			continue
		}
		if wait, ok := config.WaitingOn(m.params[:i], p.Refs); ok {
			// an earlier <placeholder> still to fill in: nothing to list yet
			m.choices[p.Name] = choiceList{key: key, err: fmt.Errorf("choose %s first", wait.Title()), waiting: true}
			continue
		}
		conn := m.connection(m.res, q.Connection)
		key += "\x00" + connect.ID(conn) // a change to its connection's settings lists again
		if c, ok := m.choices[p.Name]; ok && c.key == key {
			continue
		}
		old, had := m.choices[p.Name]
		relisted := had && old.key != key && !old.waiting
		name, w, vc, lc := p.Name, m.Window(), p.ValueColumn, p.LabelColumn
		src, cw, loader := connect.Source{Conn: conn, Q: q}, choicesWindow(w), m.o.Loader
		m.choices[p.Name] = choiceList{key: key, loading: true, relisted: relisted}
		if fs, ok := loader.Cached(src, cw); ok { // stale-while-revalidate (#241)
			if items, err := connect.Choices(fs, vc, lc); err == nil && len(items) > 0 {
				// shown at once, and kept if the fresh listing fails
				m.choices[p.Name] = choiceList{key: key, loading: true, relisted: relisted, items: usable(items)}
				cmds = append(cmds, func() tea.Msg { return choicesMsg{name: name, key: key, items: items, cached: true} })
			}
		}
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), choicesTimeout)
			defer cancel()
			frames, err := conn.Query(ctx, q, w)
			var items []connect.Choice
			if err == nil {
				items, err = connect.Choices(frames, vc, lc)
			}
			if err == nil {
				loader.Store(src, cw, frames)
			}
			return choicesMsg{name: name, key: key, items: items, err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *Model) onChoices(msg choicesMsg) tea.Cmd {
	c, ok := m.choices[msg.name]
	if !ok || c.key != msg.key || msg.cached && !c.loading {
		return nil // a newer listing replaced it, or the fresh one came first
	}
	items := usable(msg.items)
	err := msg.err
	if err == nil && len(items) == 0 && len(msg.items) > 0 {
		err = config.ErrNoValidValue // a failure, as termetry check says
	}
	if err != nil && len(c.items) > 0 && len(msg.items) == 0 {
		items = c.items // a refresh that failed keeps the cached list, marked !
	}
	m.choices[msg.name] = choiceList{key: msg.key, items: items, err: err, loading: msg.cached, relisted: c.relisted}
	if _, picked := m.pick[msg.name]; !picked && len(items) > 0 {
		for _, r := range m.params {
			if r.Name == msg.name && r.FirstListed { // no default: the first listed (#241)
				return m.setParam(msg.name, items[0].Value)
			}
		}
	}
	if !c.relisted {
		return nil // not a re-list: a value typed in p stays
	}
	return m.resetCarried(msg.name, items)
}

// usable are the items that pass the value rule: never offer one it
// refuses.
func usable(items []connect.Choice) []connect.Choice {
	var out []connect.Choice
	for _, it := range items {
		if config.CheckValue(it.Value) == nil {
			out = append(out, it)
		}
	}
	return out
}

// resetCarried moves a carried value that its new listing no longer has
// to the first listed choice (#241): one picked in p before an earlier
// parameter changed. The file's default and a -param value are kept, even
// when not listed.
func (m *Model) resetCarried(name string, items []connect.Choice) tea.Cmd {
	v, picked := m.pick[name]
	if !picked || len(items) == 0 || v == m.o.Params[name] {
		return nil
	}
	for _, it := range items {
		if it.Value == v {
			return nil
		}
	}
	return m.setParam(name, items[0].Value)
}

// failed reports whether parameter name's listing failed (its chip and
// row show !).
func (m *Model) failed(name string) bool {
	c, ok := m.choices[name]
	return ok && c.err != nil && !c.waiting
}

// options are the choices offered for parameter r: its own for a choice
// parameter, the listed ones for a discovered one (with the default and
// the current value when the list misses them), none for text.
func (m *Model) options(r config.Resolved) []connect.Choice {
	var out []connect.Choice
	switch {
	case r.Type == config.ParamChoice:
		for _, c := range r.Choices {
			out = append(out, connect.Choice{Value: c})
		}
		return out
	case r.Discovered():
		out = append(out, m.choices[r.Name].items...)
	}
	has := func(v string) bool {
		for _, c := range out {
			if c.Value == v {
				return true
			}
		}
		return false
	}
	for _, v := range []string{r.Default, r.Value} {
		if v != "" && !has(v) && config.CheckValue(v) == nil && r.Type != config.ParamText {
			out = append(out, connect.Choice{Value: v})
		}
	}
	return out
}

// filtered are r's options matching the typed filter (case-insensitive,
// by value or label).
func (m *Model) filtered(r config.Resolved) []connect.Choice {
	f := strings.ToLower(m.pp.filter)
	var out []connect.Choice
	for _, c := range m.options(r) {
		if f == "" || strings.Contains(strings.ToLower(c.Value), f) || strings.Contains(strings.ToLower(c.Label), f) {
			out = append(out, c)
		}
	}
	return out
}

// openParams opens the p fly-out.
func (m *Model) openParams() tea.Cmd {
	if len(m.params) == 0 {
		m.setNote("this dashboard has no parameters")
		return nil
	}
	m.pp = paramState{open: true, idx: min(m.pp.idx, len(m.params)-1)}
	return m.listChoices()
}

// pickParam opens parameter i's choices in the p fly-out, the cursor on
// its value.
func (m *Model) pickParam(i int) {
	pp := &m.pp
	r := m.params[i]
	pp.open, pp.idx = true, i
	pp.picking, pp.filter, pp.err, pp.cur = true, "", "", 0
	for j, c := range m.filtered(r) {
		if c.Value == r.Value {
			pp.cur = j
		}
	}
	if r.Type == config.ParamText {
		pp.filter = r.Value
	}
}

// clickParam opens the choices of the parameter at column x of the
// parameter row (#241), or p at the first hidden one for "+n"; false
// when there's none.
func (m *Model) clickParam(x int) (tea.Cmd, bool) {
	for _, s := range m.paramSpans {
		if x >= s.from && x < s.to && s.idx < len(m.params) {
			cmd := m.listChoices()
			if s.more {
				m.pp.open, m.pp.idx, m.pp.picking = true, s.idx, false
			} else {
				m.pickParam(s.idx)
			}
			return cmd, true
		}
	}
	return nil, false
}

// paramKey handles keys while the p fly-out is open.
func (m *Model) paramKey(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	pp := &m.pp
	if len(m.params) == 0 {
		pp.open = false
		return nil
	}
	pp.idx = max(0, min(pp.idx, len(m.params)-1))
	r := m.params[pp.idx]
	if !pp.picking {
		switch k {
		case "esc", "p", "q":
			pp.open = false
		case "up", "k":
			pp.idx = max(0, pp.idx-1)
		case "down", "j":
			pp.idx = min(len(m.params)-1, pp.idx+1)
		case "enter", "right", "l":
			m.pickParam(pp.idx)
		}
		return nil
	}
	opts := m.filtered(r)
	switch k {
	case "esc":
		pp.picking, pp.err = false, ""
	case "up":
		pp.cur = max(0, pp.cur-1)
	case "down":
		pp.cur = min(max(0, len(opts)-1), pp.cur+1)
	case "pgup":
		pp.cur = max(0, pp.cur-max(1, pp.page))
	case "pgdown":
		pp.cur = min(max(0, len(opts)-1), pp.cur+max(1, pp.page))
	case "home":
		pp.cur = 0
	case "end":
		pp.cur = max(0, len(opts)-1)
	case "backspace":
		if rs := []rune(pp.filter); len(rs) > 0 {
			pp.filter = string(rs[:len(rs)-1])
			pp.cur, pp.err = 0, ""
		}
	case "enter":
		v := ""
		switch {
		case r.Type != config.ParamText && pp.cur < len(opts):
			v = opts[pp.cur].Value
		case r.Type == config.ParamChoice:
			pp.err = "no choice matches"
			return nil
		default: // text, or a typed subscription or group the list doesn't have
			v = pp.filter
		}
		if err := r.Check(v); err != nil {
			pp.err = strings.TrimPrefix(err.Error(), "parameter "+r.Name+": ")
			return nil
		}
		pp.picking, pp.err = false, ""
		if v == r.Value {
			return nil
		}
		return m.setParam(r.Name, v)
	default:
		if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
			pp.filter += string(msg.Runes)
			pp.cur, pp.err = 0, ""
		}
	}
	return nil
}

// ---------- the parameter row ----------

// paramValue is a value's color in the parameter row: a little brighter
// than its name, but not the bright bold of pane titles (#241).
var paramValue = render.Lerp(render.Dim, render.Title, 0.45)

// paramSpan is a parameter's columns in the parameter row.
type paramSpan struct {
	from, to, idx int
	more          bool // the "+n" for parameters that didn't fit
}

// shownValue is what the parameter row shows for a parameter: its value's
// label when its list gave one, else the value.
func (m *Model) shownValue(r config.Resolved) string {
	for _, it := range m.choices[r.Name].items {
		if it.Value == r.Value && it.Label != "" {
			return it.Label
		}
	}
	return r.Value
}

// paramRow draws every parameter on row y as dim name and bright value
// (#241), from left to right. Those that don't fit are left off
// the end and counted ("+2"), which carries the ! of a hidden one whose
// list failed.
func (m *Model) paramRow(c *render.Canvas, y, left, right int) {
	m.paramSpans = nil
	if len(m.params) == 0 || right-left < 3 {
		return
	}
	const gap = 3
	type item struct {
		name, val string
		bad       bool
	}
	its := make([]item, len(m.params))
	for i, p := range m.params {
		its[i] = item{p.Name, m.shownValue(p), m.failed(p.Name)}
	}
	width := func(it item) int {
		n := render.Width(it.name) + 2 + render.Width(it.val) // "name: value"
		if it.bad {
			n++
		}
		return n
	}
	more := func(n int) (string, bool) { // the tag for its[n:]
		bad := false
		for _, it := range its[n:] {
			bad = bad || it.bad
		}
		return fmt.Sprintf("+%d", len(its)-n), bad
	}
	// Long values are shortened with … (to no fewer than minVal columns)
	// before any parameter is left off.
	const minVal = 12
	full := make([]string, len(its))
	for i, it := range its {
		full[i] = it.val
	}
	total := func() int {
		x := left
		for i, it := range its {
			if i > 0 {
				x += gap
			}
			x += width(it)
		}
		return x
	}
	for total() > right {
		longest := -1
		for i, it := range its {
			if w := render.Width(it.val); w > minVal && (longest < 0 || w > render.Width(its[longest].val)) {
				longest = i
			}
		}
		if longest < 0 {
			break
		}
		its[longest].val = render.Clip(full[longest], render.Width(its[longest].val)-1)
	}
	n := len(its)
	for ; n > 0; n-- {
		x := left
		for i, it := range its[:n] {
			if i > 0 {
				x += gap
			}
			x += width(it)
		}
		if n < len(its) {
			tag, bad := more(n)
			x += gap + render.Width(tag)
			if bad {
				x++
			}
		}
		if x <= right {
			break
		}
	}
	x := left
	for i, it := range its[:n] {
		if i > 0 {
			x += gap
		}
		from := x
		x = c.Text(x, y, it.name+":", render.Dim, false)
		x = c.Text(x+1, y, it.val, paramValue, false)
		if it.bad {
			x = c.Text(x, y, "!", render.Accent, true)
		}
		m.paramSpans = append(m.paramSpans, paramSpan{from: from, to: x, idx: i})
	}
	if n < len(its) {
		if n > 0 {
			x += gap
		}
		tag, bad := more(n)
		from := x
		x = c.Text(x, y, tag, render.Dim, false)
		if bad {
			x = c.Text(x, y, "!", render.Accent, true)
		}
		m.paramSpans = append(m.paramSpans, paramSpan{from: from, to: x, idx: n, more: true})
	}
}

// ---------- the p fly-out ----------

// paramsW is the fly-out's width.
const paramsW = 49

// drawParams renders the p fly-out on the right, under the header.
func (m *Model) drawParams(c *render.Canvas, top int) render.Rect {
	if !m.pp.open || len(m.params) == 0 {
		m.pp.rect = render.Rect{}
		return m.pp.rect
	}
	// a card that stops a cell short of the screen's right and bottom
	// edges, so a terminal's window padding never widens it there
	r := render.Rect{X: m.w - paramsW, Y: top, W: paramsW - 1, H: m.h - top - 1}
	m.pp.rect = r
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
			c.Paint(x, y, c.UI.TipBg)
		}
	}
	// the frame sits two cells in from the sides and a row in from the top
	// and bottom: about the same space on every side, since a row is about
	// twice as tall as a cell is wide (#241)
	r = render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	g := m.baseTheme().G
	c.Frame(r, render.Lerp(c.UI.Border, g[1], 0.7))
	tx := c.Text(r.X+2, r.Y, " ", render.Title, false)
	tx = c.Text(tx, r.Y, "p", render.Accent, true)
	c.Text(tx, r.Y, " parameters ", render.Title, true)
	inner := r.W - 6
	y0, y1 := r.Y+2, r.Y+r.H-3
	hi := render.Lerp(c.UI.TipBg, g[1], 0.3)
	highlight := func(y int) {
		for x := r.X + 1; x < r.X+r.W-1; x++ {
			c.Paint(x, y, hi)
		}
	}
	footer := "↑↓ pick · enter choose · esc close"
	if !m.pp.picking {
		rows := max(1, (y1-y0)/2)
		first := max(0, min(m.pp.idx-rows/2, len(m.params)-rows))
		for i := first; i < len(m.params) && i-first < rows; i++ {
			p, y := m.params[i], y0+2*(i-first)
			if i == m.pp.idx {
				highlight(y)
			}
			name := p.Title()
			if m.failed(p.Name) {
				name += " !"
			}
			c.Text(r.X+3, y, render.Clip(name, inner/2), render.Dim, false)
			c.RightText(r.X+r.W-3, y, render.Clip(m.shownValue(p), inner-render.Width(render.Clip(name, inner/2))-2), render.Title, true)
		}
	} else {
		p := m.params[m.pp.idx]
		footer = "filter: type · enter apply · esc back"
		c.Text(r.X+3, y0, render.Clip(p.Title(), inner), g[1], true)
		fx := c.Text(r.X+3, y0+1, "› ", render.Accent, true)
		fx = c.Text(fx, y0+1, render.Clip(m.pp.filter, inner-3), render.Text, false)
		c.Set(fx, y0+1, '▏', render.Accent, false)
		y := y0 + 3
		switch cl := m.choices[p.Name]; {
		case m.pp.err != "":
			c.Text(r.X+3, y, render.Clip(m.pp.err, inner), render.Accent, false)
			y += 2
		case p.Discovered() && cl.loading:
			c.Text(r.X+3, y, "loading…", render.Dim, false)
			y += 2
		case p.Discovered() && cl.waiting:
			c.Text(r.X+3, y, render.Clip(cl.err.Error(), inner), render.Dim, false)
			c.Text(r.X+3, y+1, render.Clip("or type a value", inner), render.Dim, false)
			y += 3
		case p.Discovered() && cl.err != nil:
			c.Text(r.X+3, y, render.Clip("! "+cl.err.Error(), inner), render.Accent, false)
			c.Text(r.X+3, y+1, render.Clip("the default still works; type a value", inner), render.Dim, false)
			y += 3
		case p.Type == config.ParamText:
			c.Text(r.X+3, y, "type a value, enter to apply", render.Dim, false)
			y += 2
		case p.Discovered() && len(cl.items) == 0 && m.pp.filter == "":
			c.Text(r.X+3, y, render.Clip("no choices listed; type a value", inner), render.Dim, false)
			y += 2
		}
		opts := m.filtered(p)
		rows := max(1, y1-y)
		m.pp.page = rows
		first := max(0, min(m.pp.cur-rows/2, len(opts)-rows))
		for i := first; i < len(opts) && i-first < rows; i++ {
			o, yy := opts[i], y+i-first
			if i == m.pp.cur {
				highlight(yy)
			}
			mark := "  "
			if o.Value == p.Value {
				mark = "● "
			}
			x := c.Text(r.X+3, yy, mark, g[1], true)
			if o.Label != "" {
				// the label is what people read: it gets the room, and
				// the value (often an ID) shortens first, to 8 cells
				avail := inner - 2
				lw := min(render.Width(o.Label), max(avail/2, avail-2-min(8, render.Width(o.Value))))
				x = c.Text(x, yy, render.Clip(o.Label, lw), render.Title, false)
				c.RightText(r.X+r.W-3, yy, render.Clip(o.Value, r.X+r.W-3-x-2), render.Dim, false)
			} else {
				c.Text(x, yy, render.Clip(o.Value, inner-2), render.Title, false)
			}
		}
		if len(opts) == 0 && p.Type != config.ParamText && m.pp.filter != "" {
			c.Text(r.X+3, y, "no match", render.Dim, false)
		}
	}
	c.Text(r.X+3, r.Y+r.H-2, render.Clip(footer, inner), render.Dim, false)
	return m.pp.rect
}

// paramHints are the header hints while the fly-out is open.
func (m *Model) paramHints() []widgets.Hint {
	if m.pp.picking {
		return []widgets.Hint{{Key: "enter", Desc: "apply"}, {Key: "esc", Desc: "back"}}
	}
	return []widgets.Hint{{Key: "enter", Desc: "choose"}, {Key: "esc", Desc: "close"}}
}
