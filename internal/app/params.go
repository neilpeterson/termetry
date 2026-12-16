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
}

// choiceList is a discovered parameter's listed choices.
type choiceList struct {
	key     string // what was listed (type and subscription)
	items   []connect.Choice
	err     error
	loading bool
}

// choicesMsg delivers a parameter's listed choices.
type choicesMsg struct {
	name, key string
	items     []connect.Choice
	err       error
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
		m.setNote(fmt.Sprintf("%s: %s doesn't fit", name, v))
	}
	m.ps = m.build(m.res, m.ps)
	m.updated = time.Time{}
	return tea.Batch(m.load(), m.listChoices())
}

// listChoices lists the choices of every discovered parameter whose
// listing changed (a new subscription for a resource-group) or never ran.
func (m *Model) listChoices() tea.Cmd {
	if m.choices == nil {
		m.choices = map[string]choiceList{}
	}
	var cmds []tea.Cmd
	for _, p := range m.params {
		if !p.Discovered() {
			continue
		}
		q := connect.ChoiceQuery{Type: p.Type, Within: p.Subscription}
		key := q.Type + "\x00" + q.Within
		if c, ok := m.choices[p.Name]; ok && c.key == key {
			continue
		}
		if p.Type == config.ParamResourceGroup && config.CheckValue(p.Subscription) != nil {
			// a <subscription-id> still to fill in: nothing to list yet
			m.choices[p.Name] = choiceList{key: key, err: fmt.Errorf("choose a subscription first")}
			continue
		}
		conn := m.connection(m.res, p.ConnectionName())
		ch, ok := conn.(connect.Chooser)
		if !ok {
			m.choices[p.Name] = choiceList{key: key, err: fmt.Errorf("connection %s can't list %s choices", p.ConnectionName(), p.Type)}
			continue
		}
		m.choices[p.Name] = choiceList{key: key, loading: true}
		name := p.Name
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), choicesTimeout)
			defer cancel()
			items, err := ch.Choices(ctx, q)
			return choicesMsg{name: name, key: key, items: items, err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *Model) onChoices(msg choicesMsg) {
	c, ok := m.choices[msg.name]
	if !ok || c.key != msg.key {
		return // a newer listing replaced it
	}
	var items []connect.Choice
	for _, it := range msg.items {
		if config.CheckValue(it.Value) == nil { // never offer a value the rule refuses
			items = append(items, it)
		}
	}
	m.choices[msg.name] = choiceList{key: msg.key, items: items, err: msg.err}
}

// failed reports whether parameter name's listing failed (its chip and
// row show !).
func (m *Model) failed(name string) bool {
	c, ok := m.choices[name]
	return ok && c.err != nil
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
			pp.picking, pp.filter, pp.err, pp.cur = true, "", "", 0
			for i, c := range m.filtered(r) {
				if c.Value == r.Value {
					pp.cur = i
				}
			}
			if r.Type == config.ParamText {
				pp.filter = r.Value
			}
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

// ---------- header chips ----------

// chips draws each parameter as a chip ("env prod"), right-aligned to end
// at right and starting no further left than left; parameters that don't
// fit are clipped first (the last ones go, with an ellipsis). It returns
// where the chips start (right when none are drawn).
func (m *Model) chips(c *render.Canvas, left, right int) int {
	if len(m.params) == 0 || right-left < 6 {
		return right
	}
	type chip struct{ name, val, mark string }
	var cs []chip
	for _, p := range m.params {
		ch := chip{name: p.Name, val: p.Value}
		if m.failed(p.Name) {
			ch.mark = " !"
		}
		cs = append(cs, ch)
	}
	width := func(ch chip) int {
		return render.Width(ch.name) + 1 + render.Width(ch.val) + render.Width(ch.mark) + 2
	}
	room := right - left
	n, total := 0, 0
	for _, ch := range cs {
		w := width(ch) + 1
		if total+w > room {
			break
		}
		total += w
		n++
	}
	more := ""
	if n < len(cs) {
		more = "…"
		for n > 0 && total+2 > room {
			n--
			total -= width(cs[n]) + 1
		}
		total += 2
	}
	if n == 0 && more == "" {
		return right
	}
	x := right - total
	start := x
	bg := render.Lerp(c.UI.Bg, m.baseTheme().G[1], 0.28)
	for _, ch := range cs[:n] {
		w := width(ch)
		for i := range w {
			c.Paint(x+i, 0, bg)
		}
		tx := c.Text(x+1, 0, ch.name, render.Dim, false)
		tx = c.Text(tx+1, 0, ch.val, render.Title, true)
		if ch.mark != "" {
			c.Text(tx, 0, ch.mark, render.Accent, true)
		}
		x += w + 1
	}
	if more != "" {
		c.Text(x, 0, more, render.Dim, false)
	}
	return start
}

// ---------- the p fly-out ----------

// paramsW is the fly-out's width.
const paramsW = 44

// drawParams renders the p fly-out on the right, under the header.
func (m *Model) drawParams(c *render.Canvas, top int) render.Rect {
	if !m.pp.open || len(m.params) == 0 {
		m.pp.rect = render.Rect{}
		return m.pp.rect
	}
	r := render.Rect{X: m.w - paramsW, Y: top, W: paramsW, H: m.h - top}
	m.pp.rect = r
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
			c.Paint(x, y, c.UI.TipBg)
		}
	}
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
			c.RightText(r.X+r.W-3, y, render.Clip(p.Value, inner-render.Width(render.Clip(name, inner/2))-2), render.Title, true)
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
		case p.Discovered() && cl.err != nil:
			c.Text(r.X+3, y, render.Clip("! "+cl.err.Error(), inner), render.Accent, false)
			c.Text(r.X+3, y+1, render.Clip("the default still works; type a value", inner), render.Dim, false)
			y += 3
		case p.Type == config.ParamText:
			c.Text(r.X+3, y, "type a value, enter to apply", render.Dim, false)
			y += 2
		}
		opts := m.filtered(p)
		rows := max(1, y1-y)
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
				x = c.Text(x, yy, render.Clip(o.Label, inner/2), render.Title, false)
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
	return r
}

// paramHints are the header hints while the fly-out is open.
func (m *Model) paramHints() []widgets.Hint {
	if m.pp.picking {
		return []widgets.Hint{{Key: "enter", Desc: "apply"}, {Key: "esc", Desc: "back"}}
	}
	return []widgets.Hint{{Key: "enter", Desc: "choose"}, {Key: "esc", Desc: "close"}}
}
