package app

import (
	"fmt"
	"math"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// Spacing around panes: a blank column at each screen edge (the right one
// holds the scrollbar), a gap between side-by-side panes and a blank row
// between pane rows.
const edgeMargin, colGap, rowGap = 1, 2, 1

// MinW and MinH are the smallest usable terminal.
const MinW, MinH = 60, 18

// layout places the panes for a dashboard dw columns wide with vh rows
// below the header (see layoutPanes).
func (m *Model) layout(dw, vh int) ([]render.Rect, int) {
	return layoutPanes(m.dash.Panes, catalog.Type, dw, vh)
}

// paramRowY is the screen row the parameter row is on (#241): under the
// header and a blank row.
const paramRowY = 2

// paneTop is the screen row the pane area starts on: the header row, then
// a blank row; with parameters, their row and another blank row (#241).
func (m *Model) paneTop() int {
	if len(m.params) > 0 {
		return paramRowY + 2
	}
	return 2
}

// paneArea is the pane area on screen at the current size.
func (m *Model) paneArea() render.Rect {
	t := m.paneTop()
	return render.Rect{X: 0, Y: t, W: m.w, H: m.h - t}
}

// View draws the frame. It changes no state the keys act on: Update keeps
// the selection and every scroll in bounds (fit, #360). The one exception
// is what View records about the frame it drew, for the next mouse event
// and the compositor: hit-test geometry (frame, top, dw, rangeTabs,
// nameSpan, the panels' rects, the editor's areas), the canvas, whether
// the help went up as an image (cards), memoized card layouts, and the
// images it queues.
func (m *Model) View() string {
	if m.w == 0 {
		return ""
	}
	w, h := m.w, m.h
	ui := render.NewUI(m.baseTheme().Bg) // the dashboard's theme sets the screen's (#111)
	c := render.NewCanvas(w, h, ui)
	m.canvas = c
	m.o.Pixels.BeginFrame()
	if w < MinW || h < MinH {
		c.Text(1, 1, fmt.Sprintf("terminal too small: %dx%d, need %dx%d", w, h, MinW, MinH), render.Accent, true)
		m.frame = frameInfo{}
		m.o.Pixels.Place(c, 0, render.Rect{}, nil)
		return c.String()
	}
	top := m.paneTop()
	m.top = top
	vh := h - top
	dw := w
	m.dw = dw

	rects, total := m.layout(dw, vh)
	if !m.sel.full {
		m.frame.tall = rects
	}
	scroll := 0
	switch {
	case m.sel.full:
		total = vh
	case m.shotAll: // a picture of every pane (#286): laid out for the screen, drawn whole
		h, vh = top+total, total
		c = render.NewCanvas(w, h, ui)
		m.canvas = c
	default:
		scroll = m.scroll // in bounds: fit keeps it there
	}
	dy := top - scroll
	view := render.Rect{X: 0, Y: top, W: dw, H: vh}
	toScreen := func(r render.Rect) render.Rect {
		y0, y1 := max(top, r.Y+dy), min(h, r.Y+r.H+dy)
		return render.Rect{X: r.X, Y: y0, W: r.W, H: max(0, y1-y0)}
	}

	tall := render.NewCanvas(dw, total, ui)
	var occluders []render.Rect
	now := m.o.Now()
	w0 := m.Window()
	var drag *[2]float64
	if m.drag.on {
		drag = &[2]float64{m.drag.a, m.drag.b}
	}
	m.frame.screen = make([]render.Rect, len(m.ps))
	ball := m.ballPane()
	// filled stat tiles on the same theme share one spread of its gradient,
	// in file order (#205), counted at each pane's normal width, so full
	// screen and scrolling don't repaint them
	spread := make([]widgets.Spread, len(m.ps))
	tiles := map[string]int{}
	for i, p := range m.ps {
		if sp, ok := p.Widget.(widgets.Spreader); ok {
			th := m.themeFor(i)
			spread[i].At = tiles[th.Name]
			tiles[th.Name] += sp.SpreadTiles(m.paneContext(p, widgets.DrawContext{Window: w0, Parent: m.parent(), Theme: th}), rects[i].W)
		}
	}
	for i := range spread {
		spread[i].Of = tiles[m.themeFor(i).Name]
	}
	var ballR render.Rect // the disco ball on screen
	for i, p := range m.ps {
		if m.ed.open {
			break // the query editor covers the panes: only its preview draws (and places an image)
		}
		r := rects[i]
		if m.sel.full {
			if i != m.sel.pos {
				continue
			}
			r = render.Rect{X: 0, Y: 0, W: dw, H: vh}
		}
		sr := toScreen(r)
		m.frame.screen[i] = sr
		flash := 0.0
		if t, ok := m.flash[i]; ok {
			if e := now.Sub(t); e < flashFor {
				flash = 1 - float64(e)/float64(flashFor)
			}
		}
		p.Draw(tall, r, m.paneContext(p, widgets.DrawContext{
			Window:   w0,
			Parent:   m.parent(),
			Theme:    m.themeFor(i),
			Pixels:   m.o.Pixels,
			OnScreen: sr.H > 0,
			Occlude: func(o render.Rect) {
				occluders = append(occluders, render.Rect{X: o.X, Y: o.Y + dy, W: o.W, H: o.H})
			},
			Selected: m.sel.on && m.sel.pos == i,
			Full:     m.sel.full,
			Hover:    m.hover,
			Inspect:  !m.noInspect,
			Drag:     drag,
			ID:       i,
			Now:      now,
			Flash:    flash,
			Loading:  m.loadingFor(p, w0.Key),
			Spread:   spread[i],
		}))
		if i == ball {
			if b := render.DiscoBall(tall, r, now.Sub(m.discoAt).Seconds(), float64(m.discoBeat*67)); !b.Empty() {
				ballR = render.Rect{X: b.X, Y: b.Y + dy, W: b.W, H: b.H}
				occluders = append(occluders, ballR)
			}
		}
	}
	c.Blit(tall, 0, top, scroll, vh)
	// The ball's light covers every pane, under the panels drawn next. With
	// no ball to throw it (no line pane, or one too small for a ball) it
	// comes from the top of the dashboard, right of center. While another
	// pane is full screen, the ball and its light are hidden.
	if m.ball && !(m.sel.full && ball >= 0 && m.sel.pos != ball) {
		from := ballR
		if from.Empty() {
			from = render.Rect{X: view.X + view.W*2/3, Y: view.Y}
		}
		render.DiscoLight(c, view, from, now.Sub(m.discoAt).Seconds(), float64(m.discoBeat*67))
	}
	m.frame.dy, m.frame.view = dy, view

	if m.maxScroll > 0 && !m.sel.full && !m.shotAll { // scrollbar on the pane area's right edge
		th := max(1, vh*vh/total)
		ty := top + (vh-th)*m.scroll/m.maxScroll
		for y := top; y < h; y++ {
			ch, col := '│', c.UI.Border
			if y >= ty && y < ty+th {
				ch, col = '┃', m.baseTheme().G[0]
			}
			c.Set(dw-1, y, ch, col, false)
		}
	}
	m.header(c, dw)
	m.paramRow(c, paramRowY, 2, w-2)
	if hr := m.drawHelp(c, top); !hr.Empty() {
		occluders = append(occluders, hr)
	}
	if pr := m.drawParams(c, top); !pr.Empty() {
		occluders = append(occluders, pr)
	}
	if hr := m.drawHistory(c, view); !hr.Empty() {
		occluders = append(occluders, hr)
	}
	if xr := m.drawExport(c, view); !xr.Empty() {
		occluders = append(occluders, xr)
	}
	m.drawEditor(c, view) // its preview's image, if any, is the only one this frame
	if pr := m.drawPicker(c, view); !pr.Empty() {
		occluders = append(occluders, pr)
	}
	if ir := m.drawIntro(c, view); !ir.Empty() {
		occluders = append(occluders, ir)
	}
	if ar := m.drawAsk(c, view); !ar.Empty() {
		occluders = append(occluders, ar)
	}
	m.frame.occ = occluders
	if m.ed.open {
		dy = 0 // the preview draws on the screen canvas, not the scrolled one
	}
	m.o.Pixels.Place(c, dy, view, occluders)
	return c.String()
}

// ---------- header ----------

func (m *Model) header(c *render.Canvas, dw int) {
	w := m.w
	status := m.status()
	zoom := ""
	if len(m.zooms) > 0 {
		zoom = " ⌕ " + render.Window(m.Window().Start, m.Window().End) + " "
	}
	// The right side (range tabs, the zoom, the status) gives way before
	// the left (termetry › name) is clipped (#171): first the status, then
	// the tabs shrink to the selected range, then the zoom.
	compact := false
	right := func() int {
		n := tabsWidth(compact) + 1 + render.Width(status)
		if zoom != "" {
			n += render.Width(zoom) + 2
		}
		return n
	}
	leftW := m.headerLeftWidth()
	fits := func() bool { return 2+leftW+2 <= w-1-right() }
	if len(m.params) > 0 && m.fileErr == nil {
		// the p hint is the only sign of the parameters' key (#241): the
		// status gives way before it does (the tabs don't)
		hint := 5 + render.Width("? commands") + 3 + render.Width("p parameters")
		if 2+leftW+hint+2 > w-1-right() {
			status = ""
		}
	}
	if !fits() {
		status = ""
	}
	if !fits() {
		compact = true
	}
	if !fits() {
		zoom = ""
	}
	x := m.headerLeft(c, w-1-right()-2)

	// range tabs on the right
	tabsW := tabsWidth(compact)
	tx := w - 1 - tabsW
	m.rangeTabs = m.rangeTabs[:0]
	if compact {
		r := data.Presets[m.rangeIdx]
		tx = w - 1 - (len(r.Label) + 6) // right-aligned to the label shown
		m.rangeTabs = append(m.rangeTabs,
			rangeTab{tx, tx + 2, m.rangeIdx - 1},                                   // "◂ " acts as ←
			rangeTab{tx + len(r.Label) + 4, tx + len(r.Label) + 6, m.rangeIdx + 1}) // " ▸" acts as →
		tx = c.Text(tx, 0, "◂ ", render.Dim, false)
		if len(m.zooms) == 0 {
			for k := 0; k < len(r.Label)+2; k++ {
				c.Paint(tx+k, 0, render.Lerp(c.UI.Bg, render.Accent, 0.85))
			}
			c.Text(tx+1, 0, r.Label, render.Title, true)
		} else {
			c.Text(tx+1, 0, r.Label, render.Dim, false)
		}
		c.Text(tx+len(r.Label)+2, 0, " ▸", render.Dim, false)
	} else {
		for i, r := range data.Presets {
			m.rangeTabs = append(m.rangeTabs, rangeTab{tx, tx + len(r.Label) + 2, i}) // label and its padding
			if i == m.rangeIdx && len(m.zooms) == 0 {
				for k := 0; k < len(r.Label)+2; k++ {
					c.Paint(tx+k, 0, render.Lerp(c.UI.Bg, render.Accent, 0.85))
				}
				c.Text(tx+1, 0, r.Label, render.Title, true)
			} else {
				c.Text(tx+1, 0, r.Label, render.Dim, false)
			}
			tx += len(r.Label) + 3
		}
	}

	limit := w - 1 - tabsW - 2 - render.Width(status)
	if zoom != "" {
		zx := limit - render.Width(zoom)
		for i := range []rune(zoom) {
			c.Paint(zx+i, 0, render.Lerp(c.UI.Bg, m.baseTheme().G[0], 0.55))
		}
		c.Text(zx, 0, zoom, render.Title, true)
		limit = zx - 2
	}
	c.RightText(w-1-tabsW-1, 0, status, render.Dim, false)

	// a dim bar between what the dashboard is and the keys, drawn only
	// when a key follows it
	bar := func() { c.Set(x+2, 0, '│', render.Lerp(c.UI.Border, render.Dim, 0.6), false) }
	kx := x + 5
	if m.fileErr != nil {
		bar()
		kx = c.Text(kx, 0, "?", render.Accent, true)
		kx = c.Text(kx+1, 0, "commands", render.Dim, false) + 3
		c.Text(kx, 0, render.Clip("file error, showing the last good version: "+m.fileErr.Error(), max(0, limit-kx)), render.Accent, true)
		return
	}
	for _, k := range m.hints() {
		if kx+render.Width(k.Key)+render.Width(k.Desc)+1 > limit {
			break
		}
		if kx == x+5 {
			bar()
		}
		kx = c.Text(kx, 0, k.Key, render.Accent, true)
		kx = c.Text(kx+1, 0, k.Desc, render.Dim, false) + 3
	}
}

// status is the header's status: a note, loading, or when the data on
// screen was fetched ("" for none), with its trailing gap.
func (m *Model) status() string {
	switch {
	case m.note != "" && m.o.Now().Sub(m.noteAt) < 4*time.Second:
		return m.note + "   "
	case m.anyLoading():
		return "● loading   "
	case !m.cachedAt.IsZero():
		return "cached " + m.cachedAt.Local().Format("3:04 PM") + "   "
	case !m.updated.IsZero():
		return "updated " + m.updated.Local().Format("3:04:05 PM") + "   "
	}
	return ""
}

// rangeTab is header columns [from, to) that select range idx when
// clicked, as its number key (or ← → for the narrow header's ◂ ▸) does.
type rangeTab struct{ from, to, idx int }

// tabsWidth is the range tabs' width: every preset, or (compact) only the
// selected one between ◂ ▸, the ← → keys that change it.
func tabsWidth(compact bool) int {
	if compact {
		n := 0
		for _, r := range data.Presets {
			n = max(n, len(r.Label))
		}
		return n + 6 // "◂ " + padded label + " ▸"
	}
	n := 0
	for _, r := range data.Presets {
		n += len(r.Label) + 3
	}
	return n
}

// headerLeft parts: "termetry  ›  <name>", the demo badge, and in full
// screen "  ›  <pane>".
const headerSep, demoBadge, sampleBadge = "  ›  ", " demo ", " sample data "

// badge is the header's badge: demo in demo mode, sample data when a pane
// still reads a demo connection (a new dashboard, #336), else none.
func (m *Model) badge() string {
	if m.o.Demo != nil {
		return demoBadge
	}
	if m.dash == nil {
		return ""
	}
	for _, p := range m.dash.Panes {
		for _, q := range p.AllQueries() {
			if c, ok := m.dash.Connection(q.ConnectionName()); ok && c.Type == "demo" {
				return sampleBadge
			}
		}
	}
	return ""
}

func (m *Model) headerLeftWidth() int {
	n := render.Width(config.Name) + render.Width(headerSep) + render.Width(m.dash.Name)
	if b := m.badge(); b != "" {
		n += 2 + render.Width(b)
	}
	if p := m.selectedPane(); m.sel.full && p != nil {
		n += render.Width(headerSep) + render.Width(p.name())
	}
	return n
}

// headerLeft draws the left of the header so it ends by column limit:
// the full-screen pane's name is clipped first, then the dashboard's
// (#171). It returns the column after it.
func (m *Model) headerLeft(c *render.Canvas, limit int) int {
	name := m.dash.Name
	pane := ""
	if p := m.selectedPane(); m.sel.full && p != nil {
		pane = p.name()
	}
	over := 2 + m.headerLeftWidth() - limit
	if over > 0 && pane != "" {
		cut := min(over, render.Width(pane))
		if render.Width(pane)-cut < 4 { // too short to read: drop it
			over -= render.Width(headerSep) + render.Width(pane)
			pane = ""
		} else {
			pane = render.Clip(pane, render.Width(pane)-cut)
			over -= cut
		}
	}
	if over > 0 {
		name = render.Clip(name, max(1, render.Width(name)-over))
	}
	x := c.Text(2, 0, config.Name, render.Title, true)
	x = c.Text(x, 0, headerSep, render.Dim, false)
	m.nameSpan = [2]int{x, x + render.Width(name)}
	x = c.Text(x, 0, name, render.Text, false)
	if b := m.badge(); b != "" { // demo mode, or panes still on sample data
		x += 2
		for i := range render.Width(b) {
			c.Paint(x+i, 0, render.Lerp(c.UI.Bg, m.baseTheme().G[1], 0.55))
		}
		x = c.Text(x, 0, b, render.Title, true)
	}
	if pane != "" {
		x = c.Text(x, 0, headerSep, render.Dim, false)
		x = c.Text(x, 0, pane, render.Title, true)
	}
	return x
}

func (m *Model) anyLoading() bool {
	wk := "\x00" + m.Window().Key
	for k, t := range m.loading {
		if !t.IsZero() && len(k) >= len(wk) && k[len(k)-len(wk):] == wk {
			return true
		}
	}
	return false
}

// hints are the keys that apply right now; ? lists the rest.
func (m *Model) hints() []widgets.Hint {
	hs := []widgets.Hint{{Key: "?", Desc: "commands"}}
	if m.hist.open {
		return append(hs, widgets.Hint{Key: "enter", Desc: "go back to it"}, widgets.Hint{Key: "esc", Desc: "close"})
	}
	if m.pp.open {
		return append(hs, m.paramHints()...)
	}
	if len(m.params) > 0 { // only a dashboard with parameters (#241)
		hs = append(hs, widgets.Hint{Key: "p", Desc: "parameters"})
	}
	if !m.showHints {
		return hs
	}
	switch {
	case m.sel.full:
		hs = append(hs, widgets.Hint{Key: "esc", Desc: "back to dashboard"}, widgets.Hint{Key: "]", Desc: "next pane"})
	case len(m.zooms) > 0:
		hs = append(hs, widgets.Hint{Key: "esc", Desc: "zoom out"})
	}
	if m.note != "" && m.o.History != nil {
		hs = append(hs, widgets.Hint{Key: "u", Desc: "undo"})
	}
	p := m.selectedPane()
	if p != nil && !m.sel.full {
		hs = append(hs, widgets.Hint{Key: "enter", Desc: "full screen"})
	}
	if m.o.Path != "" { // e edits the selected pane, else the whole file (#250)
		desc := "edit file"
		if p != nil {
			desc = "edit pane"
		}
		hs = append(hs, widgets.Hint{Key: "e", Desc: desc})
	}
	if p != nil {
		hs = append(hs, p.Hints()...)
	}
	scrollsItself := false
	if p != nil {
		for _, h := range p.Hints() {
			scrollsItself = scrollsItself || h.Key == "↑↓"
		}
	}
	if m.maxScroll > 0 && !m.sel.full && !scrollsItself {
		hs = append(hs, widgets.Hint{Key: "↑↓", Desc: "scroll"})
	}
	if len(m.params) > 0 {
		hs = append(hs, widgets.Hint{Key: "p", Desc: "parameters"})
	}
	t := m.baseTheme()
	hs = append(hs, widgets.Hint{Key: "t", Desc: fmt.Sprintf("theme: %s %d/%d", t.Name, theme.Index(t.Name)+1, len(theme.Named))})
	if m.noInspect {
		hs = append(hs, widgets.Hint{Key: "i", Desc: "inspect off"})
	}
	return hs
}

// ---------- help fly-out ----------

var helpSections = []struct {
	title string
	keys  [][2]string
}{
	{"time", [][2]string{{"1-6", "15m 1h 4h 1d 7d 30d"}, {"← →", "previous / next range"}, {"drag", "zoom in"}, {"esc", "zoom out"}, {"r", "refresh"}}},
	{"panes", [][2]string{{"[ ]", "previous / next pane"}, {"enter", "full screen"}, {"e", "edit pane, or file"}, {"x", "export pane, or all"}, {"a", "open your coding agent"}, {"esc", "back"}, {"↑ ↓ j k", "scroll"}, {"pgup pgdn", "page"}, {"g G", "top / bottom"}}},
	{"line", [][2]string{{"click", "legend: one series"}, {"f", "next series"}}},
	{"table", [][2]string{{"o O", "sort / reverse"}, {"click", "sort by column"}, {"shift+← →", "scroll columns"}}},
	{"history", [][2]string{{"u U", "undo / redo"}, {"h", "versions"}}},
	{"view", [][2]string{{"t", "theme"}, {"i", "inspect on / off"}, {".", "key hints"}}},
	{"app", [][2]string{{"l", "dashboards"}, {"p", "parameters"}, {"?", "this panel"}, {"q", "quit"}}},
}

// helpRow is a row of the ? panel's content: a group title, a key, or
// blank.
type helpRow struct {
	title string
	key   [2]string
}

// helpRows is the panel's content: each group's title, a blank row, its
// keys, then a blank row before the next group. It scrolls when it doesn't
// fit; the blank rows under the title and above the footer hold the ↑ / ↓
// markers.
var helpRows = func() []helpRow {
	var rows []helpRow
	for i, s := range helpSections {
		if i > 0 {
			rows = append(rows, helpRow{})
		}
		rows = append(rows, helpRow{title: s.title}, helpRow{})
		for _, k := range s.keys {
			rows = append(rows, helpRow{key: k})
		}
	}
	return rows
}()

// helpW is the fly-out's frame width (#146).
const helpW = 52

// helpShown is how many content rows fit in a fly-out card h rows tall:
// all but the inset, the borders, the blank rows that hold the markers and
// the footer.
func helpShown(h int) int { return max(0, h-2*panelPadY-5) }

// drawHelp renders the fly-out at its slide position.
func (m *Model) drawHelp(c *render.Canvas, top int) render.Rect {
	m.cards.help = false
	if m.help.t <= 0 {
		m.help.rect = render.Rect{}
		return m.help.rect
	}
	if m.help.open {
		if r, ok := m.drawHelpCard(c, render.Rect{X: 0, Y: top, W: m.w, H: m.h - top}); ok {
			m.cards.help, m.cards.shown = true, true
			m.help.rect = r
			return r
		}
		m.cards.shown = false
	}
	// a card that slides in from the right and stops a cell short of the
	// screen's right and bottom edges, so a terminal's window padding never
	// widens it there; its frame is 52 columns wide
	slot := helpW + 2*panelPadX + 1
	e := 1 - math.Pow(1-m.help.t, 3)
	x0 := m.w - int(math.Round(e*float64(slot)))
	card := render.Rect{X: x0, Y: top, W: slot - 1, H: m.h - top - 1}
	m.help.rect = card
	r := m.panelCard(c, card)
	g := m.baseTheme().G
	tx := c.Text(r.X+2, r.Y, " ", render.Title, false)
	tx = c.Text(tx, r.Y, "?", render.Accent, true)
	c.Text(tx, r.Y, " commands ", render.Title, true)
	rows := helpRows
	y0, y1 := r.Y+2, r.Y+r.H-3 // content rows [y0, y1); the footer is at r.H-2
	n := helpShown(card.H)
	keysIn := func(rs []helpRow) int {
		c := 0
		for _, rw := range rs {
			if rw.key[0] != "" {
				c++
			}
		}
		return c
	}
	for i := 0; i < n && m.help.scroll+i < len(rows); i++ {
		rw, y := rows[m.help.scroll+i], y0+i
		switch {
		case rw.title != "":
			c.Text(r.X+3, y, rw.title, g[1], true)
		case rw.key[0] != "":
			c.Text(r.X+5, y, rw.key[0], render.Accent, true)
			c.Text(r.X+21, y, render.Clip(rw.key[1], r.W-23), render.Title, false)
		}
	}
	if up := keysIn(rows[:m.help.scroll]); m.help.scroll > 0 && up > 0 {
		c.RightText(r.X+r.W-3, r.Y+1, fmt.Sprintf("↑ %d more", up), render.Dim, false)
	}
	if end := min(len(rows), m.help.scroll+n); end < len(rows) {
		c.RightText(r.X+r.W-3, y1, fmt.Sprintf("↓ %d more", keysIn(rows[end:])), g[1], false)
	}
	footer := "? or esc to close"
	if m.help.max > 0 {
		footer = "↑↓ scroll · " + footer
	}
	c.Text(r.X+3, r.Y+r.H-2, footer, render.Dim, false)
	return card
}
