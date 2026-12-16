package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/check"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/history"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// The query editor (#181): `e` on the selected pane edits its YAML, as the
// file has it, beside a live preview. ctrl+r previews without writing;
// ctrl+s writes just that pane back into the file (one history version);
// esc closes, asking first when there are unsaved changes.
//
// With no pane selected, `e` (#250) opens the same editor on the whole file, as a dashboard's
// settings show its JSON model: the text as written, checked with ctrl+r and
// saved whole with ctrl+s. There is no preview: a save applies the dashboard.

type editorState struct {
	open    bool
	whole   bool   // e with no selection: the whole file (#250), not one pane
	crlf    bool   // whole: the file's lines end in CRLF, and a save keeps it
	panes   int    // whole: the panes in the last text that loaded
	idx     int    // the pane being edited
	title   string // its title when opened
	base    string // its text in the file when opened (or last saved)
	te      *textEdit
	dirty   bool
	confirm bool // esc with unsaved changes: discard? y / n
	// onPreview: keys go to the preview's widget (a table's sort, scroll),
	// not the text; ctrl+p or esc switches back.
	onPreview bool
	prevR     render.Rect // where the preview and the text were drawn, for the mouse
	textR     render.Rect

	preview *pane
	win     data.Window
	gen     int       // the current run; older results are dropped
	started time.Time // the run's start; zero when none is running
	status  check.Pane
	ran     bool  // status holds a finished run
	err     error // the file text's error (YAML, validation, parameters, save)
	// cancel stops the running preview's queries: a new run or closing the
	// editor ends the old one instead of letting it run to its timeout (#266)
	cancel context.CancelFunc
}

// closeEditor cancels a running preview and closes the editor.
func (m *Model) closeEditor() {
	if m.ed.cancel != nil {
		m.ed.cancel()
	}
	m.ed = editorState{}
}

// editorRunMsg is a preview run's results, by query.
type editorRunMsg struct {
	gen  int
	outs []editorOut
}

type editorOut struct {
	frames []frame.Frame
	err    error
	took   time.Duration
}

type editorTickMsg struct{ gen int }

// previewID is the preview's image id: apart from the panes' (their index).
const previewID = 1 << 20

// openEditor opens the editor on the selected pane, or on the whole file
// when no pane is selected (#250).
func (m *Model) openEditor() tea.Cmd {
	p := m.selectedPane()
	switch {
	case p == nil:
		return m.openFile()
	case m.o.Path == "":
		m.setNote("no dashboard file to edit")
		return nil
	}
	raw, err := m.readDash()
	if err != nil {
		m.setNote("can't read the file: " + err.Error())
		return nil
	}
	text, err := config.PaneText(raw, m.sel.pos)
	if err != nil {
		m.setNote("can't edit this pane: " + err.Error())
		return nil
	}
	m.ed = editorState{open: true, idx: m.sel.pos, title: p.spec.Title, base: text, te: newTextEdit(text)}
	return m.runEditor()
}

// openFile opens the editor on the whole dashboard file (#250).
func (m *Model) openFile() tea.Cmd {
	if m.o.Path == "" {
		m.setNote("no dashboard file to edit")
		return nil
	}
	raw, err := m.readDash()
	if err != nil {
		m.setNote("can't read the file: " + err.Error())
		return nil
	}
	te := newTextEdit(string(raw))
	m.ed = editorState{open: true, whole: true, crlf: bytes.Contains(raw, []byte("\r\n")),
		title: filepath.Base(m.o.Path), base: te.Value(), te: te}
	return m.runEditor()
}

func (m *Model) readDash() ([]byte, error) {
	if m.o.History != nil {
		return m.o.History.ReadFile(m.o.Path)
	}
	return os.ReadFile(m.o.Path)
}

func (m *Model) writeDash(raw []byte) error {
	if m.o.History != nil {
		return m.o.History.WriteFile(m.o.Path, raw)
	}
	return os.WriteFile(m.o.Path, raw, 0o644)
}

// editedDash is the file with the editor's text in place of the pane,
// parsed and validated the way a save would be.
func (m *Model) editedDash() ([]byte, *config.Dashboard, error) {
	var out []byte
	if m.ed.whole {
		out = []byte(m.ed.te.Value())
		if m.ed.crlf {
			out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
		}
	} else {
		raw, err := m.readDash()
		if err != nil {
			return nil, nil, err
		}
		if out, err = config.SplicePane(raw, m.ed.idx, m.ed.te.Value()); err != nil {
			return nil, nil, err
		}
	}
	d, err := config.Parse(out, catalog.Catalog{})
	if err != nil {
		return nil, nil, err
	}
	return out, d, nil
}

// runEditor previews the text: the pane as it would be, fetched for the
// current window through the dashboard's connections. Nothing is written.
func (m *Model) runEditor() tea.Cmd {
	ed := &m.ed
	ed.gen++
	ed.ran, ed.started = false, time.Time{}
	_, d, err := m.editedDash()
	if err == nil {
		d, err = d.Resolve(m.pick)
	}
	if err != nil {
		ed.err = err
		return nil
	}
	if ed.whole { // the file loads: nothing to fetch, the dashboard behind is its preview
		ed.err, ed.ran, ed.panes = nil, true, len(d.Panes)
		return nil
	}
	if ed.idx >= len(d.Panes) {
		ed.err = fmt.Errorf("the pane is gone from the file")
		return nil
	}
	ed.err = nil
	p := m.newPane(d, d.Panes[ed.idx])
	if old := ed.preview; old != nil { // keep a table's sort and column widths across runs
		if c, ok := p.Widget.(widgets.Carrier); ok {
			c.CarryFrom(old.Widget)
		}
	}
	ed.preview, ed.win = p, m.Window()
	ed.status = check.Pane{Index: ed.idx + 1, Title: p.spec.Title, Type: p.spec.Type, Status: check.OK}
	if len(p.srcs) == 0 { // text, or a placeholder left: nothing to fetch
		ed.ran = true
		if p.placeholder != "" {
			ed.status.Status = check.Warn
			ed.status.Problems = []string{"not run: fill in " + p.placeholder}
			if r, ok := config.Unpicked(m.params, p.placeholder); ok { // a choice, not the file (#241)
				ed.status.Problems = []string{"not run: choose " + r.Title() + " first (esc, then p)"}
			}
		}
		return nil
	}
	gen, w, srcs := ed.gen, ed.win, p.srcs
	ed.started = m.o.Now()
	if ed.cancel != nil {
		ed.cancel()
	}
	parent, cancel := context.WithCancel(context.Background())
	ed.cancel = cancel
	run := func() tea.Msg {
		outs := make([]editorOut, len(srcs))
		var wg sync.WaitGroup
		for j, src := range srcs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(parent, check.Timeout)
				defer cancel()
				start := time.Now()
				fs, err := src.Conn.Query(ctx, src.Q, w)
				outs[j] = editorOut{fs, err, time.Since(start)}
			}()
		}
		wg.Wait()
		return editorRunMsg{gen, outs}
	}
	return tea.Batch(run, m.editorTick(gen))
}

func (m *Model) editorTick(gen int) tea.Cmd {
	return tick(250*time.Millisecond, func(time.Time) tea.Msg { return editorTickMsg{gen} })
}

// onEditorRun hands a run's results to the preview pane, the way the
// dashboard does, and judges them as `termetry check` would.
func (m *Model) onEditorRun(msg editorRunMsg) {
	ed := &m.ed
	if !ed.open || msg.gen != ed.gen || ed.preview == nil {
		return
	}
	ed.started, ed.ran = time.Time{}, true
	p := ed.preview
	results := make([][]frame.Frame, len(msg.outs))
	qs := make([]check.Query, len(msg.outs))
	for j, o := range msg.outs {
		p.set(ed.win, j, o.frames, o.err)
		results[j] = o.frames
		q := check.Query{Connection: p.srcs[j].Q.Connection}
		if j < len(p.desc) {
			q.Caption = p.desc[j].Caption
		}
		qs[j] = check.Describe(q, o.frames, o.err, o.took)
	}
	st := ed.status
	st.Queries = qs
	if k, ok := catalog.Type(p.spec.Type); ok {
		st = check.Judge(st, k, p.spec.Fields, results, ed.win)
	}
	ed.status = st
}

// editorKey handles keys while the editor is open.
func (m *Model) editorKey(msg tea.KeyMsg) tea.Cmd {
	ed := &m.ed
	k := msg.String()
	if ed.confirm {
		switch k {
		case "y":
			m.closeEditor()
		case "n", "esc":
			ed.confirm = false
		}
		return nil
	}
	switch k {
	case "ctrl+p":
		ed.onPreview = !ed.onPreview && ed.preview != nil
		return nil
	case "esc":
		if ed.onPreview {
			ed.onPreview = false
			return nil
		}
		if ed.dirty {
			ed.confirm = true
			return nil
		}
		m.closeEditor()
		return nil
	case "ctrl+r":
		return m.runEditor()
	case "ctrl+s":
		return m.saveEditor()
	}
	if ed.onPreview {
		if ed.preview != nil {
			ed.preview.Key(k)
		}
		return nil
	}
	if ed.te.Key(msg) {
		ed.dirty = ed.te.Value() != ed.base
	}
	return nil
}

// saveEditor writes the pane back into the file: only its lines change. It
// refuses when that pane changed in the file since the editor opened, and
// when the result doesn't load.
func (m *Model) saveEditor() tea.Cmd {
	ed := &m.ed
	raw, err := m.readDash()
	if err != nil {
		ed.err = err
		return nil
	}
	if ed.whole {
		return m.saveFile(raw)
	}
	if cur, err := config.PaneText(raw, ed.idx); err != nil || cur != ed.base {
		ed.err = fmt.Errorf("this pane changed in the file while you were editing: esc, then e to start from the file")
		return nil
	}
	out, d, err := m.editedDash()
	if err != nil {
		ed.err = err
		return nil
	}
	if err := m.writeDash(out); err != nil {
		ed.err = err
		return nil
	}
	title := ed.title
	if ed.idx < len(d.Panes) {
		title = d.Panes[ed.idx].Title
	}
	note := "saved " + title + " (u undoes)"
	if m.o.History != nil {
		if _, _, err := m.o.History.SaveBytes(m.o.Path, out, history.ByEditor, "edited "+title); err != nil {
			note = "saved " + title + ", but its history failed: " + err.Error() // (#266)
		}
	}
	ed.base, ed.dirty, ed.title, ed.err = ed.te.Value(), false, title, nil
	m.setNote(note)
	return tea.Batch(m.apply(d), m.runEditor())
}

// saveFile writes the whole text (#250), refusing when the file changed since
// the editor opened (or last saved) and when the text doesn't load.
func (m *Model) saveFile(raw []byte) tea.Cmd {
	ed := &m.ed
	if newTextEdit(string(raw)).Value() != ed.base {
		ed.err = fmt.Errorf("the file changed while you were editing: esc, then e to start from the file")
		return nil
	}
	out, d, err := m.editedDash()
	if err != nil {
		ed.err = err
		return nil
	}
	if err := m.writeDash(out); err != nil {
		ed.err = err
		return nil
	}
	note := "saved the file (u undoes)"
	if m.o.History != nil {
		if _, _, err := m.o.History.SaveBytes(m.o.Path, out, history.ByEditor, "edited the file"); err != nil {
			note = "saved the file, but its history failed: " + err.Error()
		}
	}
	ed.base, ed.dirty = ed.te.Value(), false
	m.setNote(note)
	return tea.Batch(m.apply(d), m.runEditor())
}

// drawEditor draws the editor over the pane area: the preview above, the
// text below. It returns the area it covers.
func (m *Model) drawEditor(c *render.Canvas, view render.Rect) render.Rect {
	ed := &m.ed
	if !ed.open {
		return render.Rect{}
	}
	c.Fill(view, c.UI.Bg)
	for y := view.Y; y < view.Y+view.H; y++ {
		for x := view.X; x < view.X+view.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
		}
	}
	th := m.baseTheme()
	if !ed.whole {
		th = m.themeFor(ed.idx)
	}
	a := m.editorAreas(view)
	pr := a.preview
	if ed.whole {
		pr = render.Rect{}
	} else if p := ed.preview; p != nil {
		var loading time.Duration
		if !ed.started.IsZero() {
			loading = max(time.Millisecond, m.o.Now().Sub(ed.started))
		}
		p.Draw(c, pr, m.paneContext(p, widgets.DrawContext{
			Window: ed.win, Theme: th, Pixels: m.o.Pixels, OnScreen: true, Hover: -1,
			ID: previewID, Now: m.o.Now(), Loading: loading, Selected: ed.onPreview,
		}))
	} else {
		c.Frame(pr, c.UI.Border)
		c.CenterText(pr, "nothing to preview yet: fix the text below", render.Dim)
	}

	ed.prevR = pr
	er := a.box
	edge := render.Lerp(c.UI.Border, th.G[1], 0.7)
	if ed.onPreview {
		edge = c.UI.Border
	}
	c.Frame(er, edge)
	title := " edit · " + ed.title + " "
	if ed.whole {
		title = " file · " + ed.title + " "
	}
	if ed.dirty {
		title += "● "
	}
	c.Text(er.X+2, er.Y, render.Clip(title, er.W-4), render.Title, true)
	foot := " ctrl+r run · ctrl+s save · ctrl+p results · esc close "
	if ed.whole {
		foot = " ctrl+r check · ctrl+s save · esc close "
	}
	if ed.onPreview {
		foot = " "
		if ed.preview != nil {
			for _, h := range ed.preview.Hints() {
				foot += h.Key + " " + h.Desc + " · "
			}
		}
		foot += "ctrl+p or esc back to the query "
	}
	if ed.confirm {
		foot = " unsaved changes: discard them? y / n "
	}
	c.Text(er.X+2, er.Y+er.H-1, render.Clip(foot, er.W-4), render.Dim, false)

	in := a.in
	for i, l := range a.status {
		if i >= in.H-1 {
			break
		}
		c.Text(in.X, in.Y+i, render.Clip(l.s, in.W), l.col, l.bold)
	}
	ed.textR = a.text
	ed.te.Draw(c, a.text, th.G[1], !ed.confirm && !ed.onPreview)
	return view
}

// editorLayout is where the editor's parts go: the preview above (none
// for the whole file), the box below, inside it the status lines and
// under them the text.
type editorLayout struct {
	preview, box, in, text render.Rect
	status                 []statusLine
}

// editorAreas lays the editor out in view. View draws it there; fit
// scrolls the text for its area (#360).
func (m *Model) editorAreas(view render.Rect) (a editorLayout) {
	prevH := 0
	if !m.ed.whole {
		prevH = max(10, view.H*2/5)
	}
	a.preview = render.Rect{X: view.X, Y: view.Y, W: view.W, H: prevH}
	a.box = render.Rect{X: view.X, Y: view.Y + prevH, W: view.W, H: view.H - prevH}
	a.in = render.Rect{X: a.box.X + 2, Y: a.box.Y + 1, W: a.box.W - 4, H: a.box.H - 2}
	a.status = m.editorStatus(a.in.W)
	n := len(a.status)
	a.text = render.Rect{X: a.in.X - 1, Y: a.in.Y + n + 1, W: a.in.W + 1, H: a.in.H - n - 1}
	return a
}

type statusLine struct {
	s    string
	col  render.RGB
	bold bool
}

// editorStatus is the lines above the text: the file's error, or the
// run's outcome and its problems, as `termetry check` words them.
func (m *Model) editorStatus(w int) []statusLine {
	ed := &m.ed
	if ed.err != nil {
		var out []statusLine
		for i, l := range strings.Split(ed.err.Error(), "\n") {
			if i == 3 {
				break
			}
			out = append(out, statusLine{l, render.StatusError, i == 0})
		}
		return out
	}
	if ed.whole {
		if !ed.ran {
			return []statusLine{{"ctrl+r checks the file", render.Dim, false}}
		}
		return []statusLine{{fmt.Sprintf("ok · loads · %d %s", ed.panes, map[bool]string{true: "pane", false: "panes"}[ed.panes == 1]), render.StatusOK, true}}
	}
	if !ed.ran {
		if ed.started.IsZero() {
			return []statusLine{{"ctrl+r runs the pane as written", render.Dim, false}}
		}
		return []statusLine{{fmt.Sprintf("running… %.0fs", m.o.Now().Sub(ed.started).Seconds()), render.Dim, false}}
	}
	st := ed.status
	col := render.StatusOK
	switch st.Status {
	case check.Warn:
		col = render.StatusWarn
	case check.Error:
		col = render.StatusError
	}
	head := string(st.Status)
	if len(st.Queries) > 0 {
		head += fmt.Sprintf(" · %d %s · %d series · %d rows · %s", len(st.Queries), map[bool]string{true: "query", false: "queries"}[len(st.Queries) == 1], st.Series, st.Rows, seconds(st.Took))
	}
	out := []statusLine{{head, col, true}}
	for i, p := range st.Problems {
		if i == 2 {
			break
		}
		for j, l := range wrap(p, w) {
			if j == 3 {
				break
			}
			out = append(out, statusLine{l, col, false})
		}
	}
	return out
}

// wrap breaks s into lines of at most w runes, at spaces where it can.
func wrap(s string, w int) []string {
	if w <= 0 {
		return []string{s}
	}
	var out []string
	for rs := []rune(s); len(rs) > 0; {
		if len(rs) <= w {
			out = append(out, string(rs))
			break
		}
		cut := w
		for i := w; i > w/2; i-- {
			if rs[i] == ' ' {
				cut = i
				break
			}
		}
		out = append(out, strings.TrimRight(string(rs[:cut]), " "))
		rs = []rune(strings.TrimLeft(string(rs[cut:]), " "))
	}
	return out
}

func seconds(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// editorMouse: the preview takes the mouse as a pane on the dashboard does
// (a table's header click sorts, an edge drags to resize, the wheel scrolls
// its rows) and clicking it gives it the keys; clicking the text gives them
// back and places the cursor; the wheel over the text scrolls it.
func (m *Model) editorMouse(msg tea.MouseMsg) {
	ed := &m.ed
	if ed.confirm {
		return
	}
	press := msg.Action == tea.MouseActionPress
	wheel := press && (msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown ||
		msg.Button == tea.MouseButtonWheelLeft || msg.Button == tea.MouseButtonWheelRight)
	switch {
	case ed.prevR.Contains(msg.X, msg.Y) && ed.preview != nil:
		if press && !wheel {
			ed.onPreview = true
		}
		ed.preview.Mouse(msg)
	case !press && ed.preview != nil: // motion and release: a column drag goes on, or ends, outside
		ed.preview.Mouse(msg)
	case wheel && ed.textR.Contains(msg.X, msg.Y) && (msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown):
		d := 3
		if msg.Button == tea.MouseButtonWheelUp {
			d = -3
		}
		ed.te.moveRow(d)
	case press && msg.Button == tea.MouseButtonLeft && ed.textR.Contains(msg.X, msg.Y):
		ed.onPreview = false
		ed.te.click(msg.X, msg.Y)
	}
}
