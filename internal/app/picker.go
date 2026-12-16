package app

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/render"
)

// Choice is a dashboard the picker offers (#141): its name, where it comes
// from (a file path, or a sample's name in demo mode), the folder it's
// listed under (#224), and why it can't open, if it can't.
type Choice struct {
	Name, Path, Folder string
	Err                error
}

// pickerState is the dashboard picker: the choices, the filter typed so
// far, the cursor (an index into the filtered list) and its scroll.
type pickerState struct {
	open bool
	all  []Choice
	q    string
	idx  int
	top  int   // the first row drawn (pickerRows)
	err  error // the chosen dashboard's error, shown in the footer
}

// openPicker lists the dashboards and opens the picker, the cursor on the
// one on screen.
func (m *Model) openPicker() {
	if m.o.Dashboards == nil {
		return
	}
	m.hist.open, m.pp.open, m.help = false, false, helpState{}
	m.picker = pickerState{open: true, all: m.o.Dashboards()}
	for i, c := range m.picker.all {
		if c.Path == m.o.Path {
			m.picker.idx = i
		}
	}
}

// shown is the choices the filter keeps: every word of it is in the name,
// case ignored.
func (p *pickerState) shown() []Choice {
	words := strings.Fields(strings.ToLower(p.q))
	var out []Choice
	for _, c := range p.all {
		name := strings.ToLower(c.Name)
		ok := true
		for _, w := range words {
			if !strings.Contains(name, w) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, c)
		}
	}
	return out
}

// pickerRow is a line of the list: a choice (its index), or, when idx is
// -1, a folder's heading or ("") the blank line above one.
type pickerRow struct {
	idx     int
	heading string
}

// pickerRows lays out list, grouped under folder headings when all the
// picker's choices come from more than one folder (#224).
func (p *pickerState) pickerRows(list []Choice) []pickerRow {
	grouped := false
	for _, c := range p.all {
		grouped = grouped || c.Folder != p.all[0].Folder
	}
	var rows []pickerRow
	for i, c := range list {
		if grouped && (i == 0 || c.Folder != list[i-1].Folder) {
			if i > 0 {
				rows = append(rows, pickerRow{idx: -1})
			}
			rows = append(rows, pickerRow{idx: -1, heading: c.Folder})
		}
		rows = append(rows, pickerRow{idx: i})
	}
	return rows
}

func (m *Model) pickerKey(msg tea.KeyMsg) tea.Cmd {
	p := &m.picker
	list := p.shown()
	switch k := msg.String(); k {
	case "esc":
		if m.o.Path == "" { // nothing open behind it (bare termetry): esc never quits
			p.q, p.idx = "", 0
			return nil
		}
		p.open = false
		return nil
	case "up", "ctrl+p", "shift+tab":
		p.idx = max(0, p.idx-1)
	case "down", "ctrl+n", "tab":
		p.idx = min(len(list)-1, p.idx+1)
	case "home":
		p.idx = 0
	case "end":
		p.idx = len(list) - 1
	case "pgup":
		p.idx = max(0, p.idx-10)
	case "pgdown":
		p.idx = min(len(list)-1, p.idx+10)
	case "backspace":
		if r := []rune(p.q); len(r) > 0 {
			p.q = string(r[:len(r)-1])
			p.idx = 0
		}
	case "enter":
		if p.idx < 0 || p.idx >= len(list) {
			return nil
		}
		return m.pickChoice(list[p.idx])
	default:
		if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
			for _, r := range msg.Runes {
				if unicode.IsPrint(r) {
					p.q += string(r)
				}
			}
			if msg.Type == tea.KeySpace {
				p.q += " "
			}
			p.idx = 0
		}
	}
	p.err = nil
	p.idx = max(0, min(p.idx, len(p.shown())-1))
	return nil
}

// pickChoice opens c, or shows why it can't be opened.
func (m *Model) pickChoice(c Choice) tea.Cmd {
	if c.Err != nil {
		m.picker.err = c.Err
		return nil
	}
	if c.Path == m.o.Path {
		m.picker.open = false
		return nil
	}
	path, d, err := m.o.Open(c)
	if err != nil {
		m.picker.err = err
		return nil
	}
	m.picker.open = false
	return m.switchTo(path, d)
}

// switchTo puts dashboard d (from path) on screen (#141). The range is kept;
// zoom, selection, isolated series and the t theme reset; parameters with
// the same name keep their values where d accepts them.
func (m *Model) switchTo(path string, d *config.Dashboard) tea.Cmd {
	m.o.Path = path
	m.zooms = nil
	m.sel = selection{}
	m.themeIdx = -1
	m.fileErr = nil
	m.hist = histState{}
	m.pp = paramState{}
	m.choices = nil
	m.scroll = 0
	m.dash = d
	m.resolve(d)
	m.ps = m.build(m.res, nil) // new panes: no isolation or scroll carried over
	m.flash = map[int]time.Time{}
	return tea.Batch(m.load(), m.listChoices(), m.ensureTick())
}

// pickerPlace is where the picker looked, for when it found nothing.
func (m *Model) pickerPlace() string {
	if m.o.Folder != "" {
		return m.o.Folder
	}
	return config.FolderNames()
}

// rect is where the picker's panel goes in view.
func (p *pickerState) rect(view render.Rect) render.Rect {
	w := min(view.W-4, 72)
	h := min(view.H-2, max(len(p.pickerRows(p.all)), 3)+7)
	return render.Rect{X: view.X + (view.W-w)/2, Y: view.Y + 1, W: w, H: max(8, h)}
}

// pickerListRows is how many list rows the panel r shows: all but the
// filter, the blank row under it, the blank or error row and the borders.
func pickerListRows(r render.Rect) int { return r.H - 6 }

// fit scrolls the list so the cursor's row, and the heading right above
// it, are in the panel it gets in view (#360).
func (p *pickerState) fit(view render.Rect) {
	list := p.shown()
	if len(p.all) == 0 || len(list) == 0 {
		return
	}
	rows := pickerListRows(p.rect(view))
	lines := p.pickerRows(list)
	for i, l := range lines {
		if l.idx != p.idx {
			continue
		}
		first := i // the cursor's row, and the heading right above it
		if i > 0 && lines[i-1].heading != "" {
			first--
		}
		if first < p.top {
			p.top = first
		}
		if i >= p.top+rows {
			p.top = i - rows + 1
		}
	}
	p.top = max(0, min(p.top, len(lines)-rows))
}

// drawPicker renders the picker as a centered panel.
func (m *Model) drawPicker(c *render.Canvas, view render.Rect) render.Rect {
	p := &m.picker
	if !p.open {
		return render.Rect{}
	}
	list := p.shown()
	r := p.rect(view)
	c.Fill(r, c.UI.TipBg)
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
		}
	}
	c.Frame(r, render.Lerp(c.UI.Border, m.baseTheme().G[1], 0.7))
	c.Text(r.X+2, r.Y, " dashboards ", render.Title, true)
	foot := " type to filter · enter open · esc close "
	if m.o.Path == "" {
		foot = " type to filter · enter open · ctrl+c quit "
	}
	c.Text(r.X+2, r.Y+r.H-1, render.Clip(foot, r.W-4), render.Dim, false)

	// the filter line
	x := c.Text(r.X+2, r.Y+2, "› ", render.Accent, true)
	x = c.Text(x, r.Y+2, render.Clip(p.q, r.W-6), render.Text, false)
	c.Set(x, r.Y+2, '▏', render.Accent, false)

	rows := pickerListRows(r)
	top := r.Y + 4
	switch {
	case len(p.all) == 0:
		c.Text(r.X+2, top, render.Clip("no dashboards in "+m.pickerPlace(), r.W-4), render.Dim, false)
		return r
	case len(list) == 0:
		c.Text(r.X+2, top, "nothing matches", render.Dim, false)
		return r
	}
	lines := p.pickerRows(list)
	for i := p.top; i < len(lines) && i < p.top+rows; i++ {
		l, y := lines[i], top+i-p.top
		if l.idx < 0 {
			c.Text(r.X+2, y, render.Clip(l.heading, r.W-4), render.Dim, false)
			continue
		}
		ch := list[l.idx]
		sel := l.idx == p.idx
		if sel {
			for xx := r.X + 1; xx < r.X+r.W-1; xx++ {
				c.Paint(xx, y, render.Lerp(c.UI.TipBg, render.Accent, 0.25))
			}
			c.Text(r.X+2, y, "›", render.Accent, true)
		}
		col := render.Text
		if ch.Err != nil {
			col = render.Dim
		}
		c.Text(r.X+4, y, render.Clip(ch.Name, r.W-20), col, sel)
		switch {
		case ch.Path == m.o.Path && m.o.Path != "":
			c.RightText(r.X+r.W-3, y, "open", render.Accent, false)
		case ch.Err != nil:
			c.RightText(r.X+r.W-3, y, "can't open", render.Dim, false)
		}
	}
	if len(lines) > rows {
		c.RightText(r.X+r.W-3, r.Y+2, render.Clip(strconv.Itoa(p.idx+1)+"/"+strconv.Itoa(len(list)), 10), render.Dim, false)
	}
	if p.err != nil {
		c.Text(r.X+2, r.Y+r.H-2, render.Clip(p.err.Error(), r.W-4), render.Accent, false)
	}
	return r
}
