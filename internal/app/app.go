// Package app is the Bubble Tea model: layout, header, keys, selection, full
// screen, scrolling, zoom, help, the theme cycle and the disco ball. It owns the panes
// and wires data fetches, the pixels compositor and history.
package app

import (
	"github.com/neilpeterson/termetry/internal/handoff"
	"math"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/clipboard"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/history"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// Options configure a Model.
type Options struct {
	Path      string // the dashboard file (history and reload)
	Dashboard *config.Dashboard
	// Connectors open the dashboard's connections (catalog.Connectors()).
	Connectors []connect.Connector
	// Connections, by name, stand in for the file's (tests, and a
	// connection opened up front).
	Connections map[string]connect.Connection
	Loader      *data.Loader
	Range       string // -range flag ("" = the file's)
	Pixels      *pixels.Compositor
	// History keeps the dashboard file's versions; nil = no undo.
	History *history.Store
	Now     func() time.Time
	// Demo, when set, is demo mode: this connection stands in for every
	// connection, <placeholders> don't block fetching, data refreshes every
	// demoRefresh and the header shows a demo badge.
	Demo connect.Connection
	// Intro shows the demo's welcome card on start (introText); closing it
	// starts the demo connection's incident, when it has one.
	Intro bool
	// Params are starting parameter values (-param), already checked.
	Params map[string]string
	// Dashboards lists what the dashboard picker offers, and Open loads
	// a chosen one: the path it's known by (for history and the file
	// watch, which Open moves to it) and the dashboard (#141). With nil
	// Dashboards there's no picker. Pick opens the picker at start (bare
	// termetry, with an empty Dashboard and Path).
	Dashboards func() []Choice
	Open       func(Choice) (string, *config.Dashboard, error)
	Pick       bool
	// Folder is the one folder Dashboards lists ("" = all termetry
	// searches), for saying it has none (#224).
	Folder string
	// Downloads is where exports are saved ("" = DownloadsDir()), and Copy
	// puts a PNG on the clipboard (nil = clipboard.CopyPNG) (#286).
	Downloads string
	Copy      func([]byte) error
	// Version is termetry's, for the agent skill's stamp (#337).
	Version string
	// Agent is settings.yaml's coding_agent: which agent a opens (#337).
	Agent config.CodingAgent
	// StartAgent opens the coding agent as the dashboard opens, as the a
	// key does, asked with AgentBrief (termetry new, #336).
	StartAgent bool
	AgentBrief string
}

// demoRefresh is how often demo mode refreshes, so it looks alive.
const demoRefresh = 5 * time.Second

// Model is the app state.
type Model struct {
	o          Options
	intro      bool            // the demo's welcome card is up
	agentBlock string          // the Rex block the a key opened the agent in (#337)
	ask        *agentAsk       // the skill install question, while it's up
	skillAsked map[string]bool // agents already asked about this session
	cards      cardState
	w, h       int
	dash       *config.Dashboard // as in the file: ${name} and defaults
	// res is dash with the parameters' current values substituted: what
	// the panes run (see params.go).
	res     *config.Dashboard
	pick    map[string]string // parameter selections (session only)
	params  []config.Resolved
	choices map[string]choiceList
	pp      paramState
	ps      []*pane
	// conns are the connections opened for the file, by name and settings.
	conns map[string]connect.Connection

	rangeIdx int
	zooms    []data.Window
	loading  map[string]time.Time // source and window key -> when its fetch started
	// loadTicking: a 1s tick is scheduled to redraw "loading… Ns".
	loadTicking bool
	updated     time.Time // last fresh data
	cachedAt    time.Time // when shown cached data was fetched (0 = fresh)
	fileErr     error     // invalid file on reload: kept on screen in the header

	scroll, maxScroll int
	sel               selection
	drag              dragState
	hover             float64
	noInspect         bool
	showHints         bool // header shows its key hints; off by default, . toggles (#151)
	help              helpState

	themeIdx  int // -1 = as configured; else theme.Named[themeIdx] everywhere
	discoGen  int
	discoBeat int
	discoAt   time.Time // when the ball appeared: its spin clock
	ball      bool      // the hidden disco ball and its light (b)

	note   string // a short message in the header (undo, a reload)
	noteAt time.Time
	hist   histState
	picker pickerState
	// nameSpan is the header columns the dashboard's name covers (a click
	// there opens the picker).
	nameSpan [2]int
	// paramSpans are the columns of the parameter row each parameter covers
	// (#241), with its index (a click there opens its choices); the "+n"
	// for those that don't fit has more set and opens p at the first.
	paramSpans []paramSpan
	// rangeTabs are the header columns that take a click to change the
	// range (#315): each tab, or in the narrow header ◂ and ▸.
	rangeTabs []rangeTab
	flash     map[int]time.Time // pane -> when it changed
	ticking   bool

	// from the last frame, for mouse hit-testing
	top    int
	dw     int
	frame  frameInfo
	canvas *render.Canvas
	ed     editorState // the query editor (#181)
	exp    exportState // the export menu (#286)
	// shotAll: View draws every pane, for a picture (#286)
	shotAll bool
}

type selection struct {
	on        bool
	pos       int
	full      bool
	lastClick time.Time
	lastPos   int
}

type dragState struct {
	on   bool
	pane int
	a, b float64
}

type helpState struct {
	open bool
	t    float64
	rect render.Rect
	// scroll is the first content row shown; max is the furthest it can go
	// (set by fit from the panel's height).
	scroll, max int
}

// scrollHelp moves the ? panel's content by d rows.
func (m *Model) scrollHelp(d int) {
	m.help.scroll = max(0, min(m.help.max, m.help.scroll+d))
}

// frameInfo is where things landed in the last frame.
type frameInfo struct {
	tall   []render.Rect // pane rects in scroll space (dashboard view)
	screen []render.Rect // pane rects on screen
	dy     int           // pane canvas row + dy = screen row
	view   render.Rect   // the pane area on screen
	occ    []render.Rect // text panels drawn over charts; pixel images are cut out under them
}

// New builds the model.
func New(o Options) *Model {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Loader == nil {
		o.Loader = data.NewLoader("")
	}
	if o.Pixels == nil {
		o.Pixels = pixels.New(false, 0, 0)
	}
	if o.Downloads == "" {
		o.Downloads = DownloadsDir()
	}
	if o.Copy == nil {
		o.Copy = clipboard.CopyPNG
	}
	if o.Demo != nil {
		o.Loader.Every = demoRefresh // demo data changes every refresh
	}
	m := &Model{o: o, intro: o.Intro, loading: map[string]time.Time{}, hover: -1, themeIdx: -1, flash: map[int]time.Time{}, conns: map[string]connect.Connection{}}
	m.dash = o.Dashboard
	m.pick = map[string]string{}
	for k, v := range o.Params {
		m.pick[k] = v
	}
	m.resolve(m.dash)
	r := o.Range
	if r == "" {
		r = m.dash.Range
	}
	m.rangeIdx = data.PresetIndex(r)
	m.ps = m.build(m.res, nil)
	if o.Pick {
		m.openPicker()
	}
	return m
}

// build makes panes for d, reusing old panes whose spec and connections
// are unchanged (they keep their data and state).
func (m *Model) build(d *config.Dashboard, old []*pane) []*pane {
	m.o.Loader.SetMemoryOnly(m.memoryOnly(d))
	out := make([]*pane, len(d.Panes))
	used := map[int]bool{}
	for i, spec := range d.Panes {
		for j, op := range old {
			if !used[j] && op.same(m, d, spec) {
				out[i], used[j] = op, true
				break
			}
		}
		if out[i] == nil {
			out[i] = m.newPane(d, spec)
		}
	}
	return out
}

// Dashboard is the dashboard on screen.
func (m *Model) Dashboard() *config.Dashboard { return m.dash }

// ---------- messages ----------

type refreshMsg struct{}
type loadTickMsg struct{}
type animMsg struct{}
type discoMsg struct{ gen int }

// ReloadMsg delivers a reloaded (or invalid) dashboard file.
type ReloadMsg struct {
	Dashboard *config.Dashboard
	Err       error
}

// ApplyMsg replaces the dashboard (undo, history restore);
// the file has already been saved. Note is shown briefly in the header.
type ApplyMsg struct {
	Dashboard *config.Dashboard
	Note      string
}

// RefreshEvery is how often the app asks the loader what's due (each
// range refreshes at its own interval, data.Presets): every 60s, or
// demoRefresh in demo mode.
func (m *Model) RefreshEvery() time.Duration {
	if m.o.Demo != nil {
		return demoRefresh
	}
	return data.RefreshEvery
}

// every schedules the next auto-refresh.
// tick is tea.Tick: every timer the app starts (refresh, the loading
// count, animation, the ball's beat, the editor's preview) goes through it,
// so tests can tell a timer from a fetch by what it is (#242).
var tick = tea.Tick

func (m *Model) every() tea.Cmd {
	return tick(m.RefreshEvery(), func(time.Time) tea.Msg { return refreshMsg{} })
}

// Init starts the refresh timer and the first load.
func (m *Model) Init() tea.Cmd {
	var agent tea.Cmd
	if m.o.StartAgent {
		if handoff.DetectRex() == nil {
			if a, err := handoff.Choose(m.o.Agent.Name, m.o.Agent.Command); err == nil {
				m.setNote("press a to build it with " + a.Display)
			} else {
				m.setNote(err.Error())
			}
		} else {
			agent = m.openAgent()
		}
	}
	return tea.Batch(agent, m.every(), m.load(), m.listChoices(), func() tea.Msg {
		m.o.Loader.Prune() // in the background, after the first load read what it shows
		return nil
	})
}

// ---------- windows and loading ----------

// Window is what's on screen: the top zoom or the preset range.
func (m *Model) Window() data.Window {
	if n := len(m.zooms); n > 0 {
		return m.zooms[n-1]
	}
	return m.preset()
}

// preset is the preset range's window: in demo mode, 15m streams (a point
// every data.StreamGrain).
func (m *Model) preset() data.Window {
	label := data.Presets[m.rangeIdx].Label
	if m.o.Demo != nil && label == "15m" {
		return data.StreamWindow(m.o.Now())
	}
	return data.PresetWindow(label, m.o.Now())
}

func (m *Model) parent() *data.Window {
	switch n := len(m.zooms); {
	case n == 0:
		return nil
	case n == 1:
		w := m.preset()
		return &w
	default:
		w := m.zooms[n-2]
		return &w
	}
}

func lkey(src data.Source, w data.Window) string { return src.ID() + "\x00" + w.Key }

// load fetches every pane's sources for the window on screen now and in
// full (first load, range, zoom, r, a changed dashboard), showing cached
// data at once where the pane has none yet.
func (m *Model) load() tea.Cmd { return m.round(true) }

// refresh is a timer round: the loader fetches only what's due, and
// incrementally where it can (#112).
func (m *Model) refresh() tea.Cmd { return m.round(false) }

// round hands the loader every source of the window on screen (and the
// previous window, for panes that compare) in one round.
func (m *Model) round(force bool) tea.Cmd {
	w := m.Window()
	prev := data.Previous(w)
	var reqs []data.Request
	seen := map[string]bool{}
	add := func(src data.Source, w data.Window) {
		k := lkey(src, w)
		if fs, ok := m.o.Loader.Cached(src, w); ok {
			m.deliver(data.Msg{Source: src.ID(), Window: w, Frames: fs, Cached: true}, true)
		}
		if seen[k] || !m.loading[k].IsZero() {
			return // already asked for in this round, or still running
		}
		seen[k] = true
		reqs = append(reqs, data.Request{Src: src, Window: w, Force: force})
	}
	for _, p := range m.ps {
		for _, src := range p.sources() {
			add(src, w)
			if p.compare { // only widgets that compare read the previous window
				add(src, prev)
			}
		}
	}
	now := m.o.Now()
	var cmds []tea.Cmd
	for _, j := range m.o.Loader.Round(reqs) {
		m.loading[lkey(j.Src, j.Window)] = now
		cmds = append(cmds, j.Cmd)
	}
	cmds = append(cmds, m.ensureLoadTick())
	return tea.Batch(cmds...)
}

// ensureLoadTick redraws every second while the window on screen is
// loading, so a waiting pane counts up ("loading… 35s").
func (m *Model) ensureLoadTick() tea.Cmd {
	if m.loadTicking || !m.anyLoading() {
		return nil
	}
	m.loadTicking = true
	return tick(time.Second, func(time.Time) tea.Msg { return loadTickMsg{} })
}

// loadingFor is how long p's oldest running fetch for window k has run
// (0 when none is).
func (m *Model) loadingFor(p *pane, k string) time.Duration {
	var d time.Duration
	for _, src := range p.srcs {
		if t := m.loading[src.ID()+"\x00"+k]; !t.IsZero() {
			d = max(d, m.o.Now().Sub(t))
		}
	}
	return d
}

// deliver hands a result to every pane reading that source. onlyEmpty keeps
// cached data from replacing data a pane already has.
func (m *Model) deliver(msg data.Msg, onlyEmpty bool) {
	_, prev := data.Compared(msg.Window)
	for _, p := range m.ps {
		if prev && !p.compare {
			continue
		}
		for i, src := range p.srcs {
			if src.ID() != msg.Source {
				continue
			}
			if onlyEmpty && p.has(msg.Window.Key, i) {
				continue
			}
			p.set(msg.Window, i, msg.Frames, msg.Err)
		}
	}
	if msg.Cached && msg.Window.Key == m.Window().Key && m.updated.IsZero() {
		m.cachedAt = frame.Fetched(msg.Frames)
	}
}

func (m *Model) onData(msg data.Msg) tea.Cmd {
	if !msg.Cached {
		delete(m.loading, msg.Source+"\x00"+msg.Window.Key)
	}
	if msg.Full && msg.Err == nil && !msg.Cached {
		for _, p := range m.ps {
			p.took(msg.Window.Key, msg.Source, msg.Took)
		}
	}
	m.deliver(msg, false)
	if msg.Err == nil && msg.Window.Key == m.Window().Key {
		m.updated, m.cachedAt = m.o.Now(), time.Time{}
	}
	return m.ensureTick()
}

func (m *Model) selectRange(i int) tea.Cmd {
	m.rangeIdx, m.zooms = (i+len(data.Presets))%len(data.Presets), nil
	m.updated = time.Time{}
	return m.load()
}

// zoomTo zooms every pane to [a, b] of chart pane pi's time axis.
func (m *Model) zoomTo(pi int, a, b float64) tea.Cmd {
	c, ok := m.ps[pi].Widget.(widgets.Chart)
	if !ok || b-a < 0.015 {
		return nil // a click, not a drag
	}
	start, ok1 := c.TimeAt(a)
	end, ok2 := c.TimeAt(b)
	if !ok1 || !ok2 {
		return nil
	}
	if end.Sub(start) < 3*time.Minute {
		end = start.Add(3 * time.Minute)
	}
	m.zooms = append(m.zooms, data.ZoomWindow(start, end))
	m.updated = time.Time{}
	return m.load()
}

// ---------- themes and styles ----------

// themeFor resolves pane i's theme: `c`, then the pane's, the
// dashboard's, then the default.
func (m *Model) themeFor(i int) theme.Theme {
	if m.themeIdx >= 0 {
		return theme.Named[m.themeIdx]
	}
	if i < len(m.dash.Panes) && m.dash.Panes[i].Theme != "" {
		return theme.ByName(m.dash.Panes[i].Theme)
	}
	return theme.ByName(m.dash.Theme)
}

// baseTheme is the dashboard-wide theme (selection, header accents).
func (m *Model) baseTheme() theme.Theme {
	if m.themeIdx >= 0 {
		return theme.Named[m.themeIdx]
	}
	return theme.ByName(m.dash.Theme)
}

func (m *Model) cycleTheme() {
	m.ball = false
	m.discoGen++ // stop the ball's beat
	if m.themeIdx < 0 {
		m.themeIdx = theme.Index(m.dash.Theme)
	}
	m.themeIdx = (m.themeIdx + 1) % len(theme.Named)
}

// ---------- disco ----------

func discoTick(gen int) tea.Cmd {
	return tick(625*time.Millisecond, func(time.Time) tea.Msg { return discoMsg{gen} })
}

// toggleBall handles b, the hidden disco ball and its light (#47). Disco
// mode (d, random themes) was removed in #111; the ball keeps its own beat,
// which shifts its light's hue.
func (m *Model) toggleBall() tea.Cmd {
	m.ball = !m.ball
	m.discoGen++
	if !m.ball {
		return nil // the beat stops
	}
	m.discoAt = m.o.Now()
	m.discoBeat++
	return tea.Batch(discoTick(m.discoGen), m.ensureTick())
}

// ballPane is the pane the disco ball hangs in: always the first line pane
// in the file (every other pane type is skipped), so it never moves with
// the selection; -1 when the ball is off or there is no line pane.
func (m *Model) ballPane() int {
	if !m.ball {
		return -1
	}
	for i, p := range m.ps {
		if p.spec.Type == "line" {
			return i
		}
	}
	return -1
}

func (m *Model) onDisco(msg discoMsg) tea.Cmd {
	if !m.ball || msg.gen != m.discoGen {
		return nil
	}
	m.discoBeat++
	return discoTick(m.discoGen)
}

// ---------- animation ----------

const flashFor = 1500 * time.Millisecond

func (m *Model) animating() bool {
	now := m.o.Now()
	if m.ball {
		return true // the disco ball spins
	}
	if (m.help.open && m.help.t < 1) || (!m.help.open && m.help.t > 0) {
		return true
	}
	for _, t := range m.flash {
		if now.Sub(t) < flashFor {
			return true
		}
	}
	w := m.Window()
	for _, p := range m.ps {
		if a, ok := p.Widget.(widgets.Animator); ok {
			if t := a.Arrived(w); !t.IsZero() && now.Sub(t) < chart.AnimDur {
				return true
			}
		}
	}
	return false
}

func (m *Model) ensureTick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking = true
	return tick(33*time.Millisecond, func(time.Time) tea.Msg { return animMsg{} })
}

func (m *Model) onAnim() tea.Cmd {
	m.ticking = false
	now := m.o.Now()
	for i, t := range m.flash {
		if now.Sub(t) >= flashFor {
			delete(m.flash, i) // its flash has faded
		}
	}
	if m.help.open {
		m.help.t = math.Min(1, m.help.t+0.2)
	} else {
		m.help.t = math.Max(0, m.help.t-0.25)
	}
	return m.ensureTick()
}

// ---------- applying dashboards ----------

// apply puts a new dashboard on screen, keeping unchanged panes and
// flashing the changed ones.
func (m *Model) apply(d *config.Dashboard) tea.Cmd {
	old := m.ps
	rangeChanged := d.Range != m.dash.Range && d.Range != ""
	m.dash = d
	m.resolve(d)
	m.ps = m.build(m.res, old)
	now := m.o.Now()
	for i, p := range m.ps {
		reused := false
		for _, op := range old {
			if op == p {
				reused = true
			}
		}
		if !reused {
			m.flash[i] = now
		}
	}
	if m.sel.pos >= len(m.ps) {
		m.sel.pos = max(0, len(m.ps)-1)
	}
	if len(m.ps) == 0 {
		m.sel = selection{}
	}
	if rangeChanged {
		return tea.Batch(m.selectRange(data.PresetIndex(d.Range)), m.listChoices(), m.ensureTick()) // choices too (#266)
	}
	return tea.Batch(m.load(), m.listChoices(), m.ensureTick())
}
