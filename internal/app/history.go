package app

import (
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/history"
	"github.com/neilpeterson/termetry/internal/render"
)

// histState is the H list: versions newest first, the cursor and the
// version currently in the file.
type histState struct {
	open bool
	vs   []history.Version
	cur  int
	idx  int
	err  error
}

func (m *Model) undo() tea.Cmd {
	if m.o.History == nil {
		return nil
	}
	return m.step("undo", "undid", history.ErrNothing, m.o.History.Undo)
}

func (m *Model) redo() tea.Cmd {
	if m.o.History == nil {
		return nil
	}
	return m.step("redo", "redid", history.ErrNothingRedo, m.o.History.Redo)
}

// step moves through the history with move (Undo or Redo) and says what
// it did: "undid: …", or "nothing to undo" at the end.
func (m *Model) step(verb, done string, end error, move func(string) (*config.Dashboard, history.Version, error)) tea.Cmd {
	d, v, err := move(m.o.Path)
	if err != nil {
		if errors.Is(err, end) {
			m.setNote("nothing to " + verb)
		} else {
			m.setNote(verb + " failed: " + err.Error())
		}
		return nil
	}
	m.setNote(done + ": " + v.Summary)
	return m.apply(d)
}

func (m *Model) openHistory() tea.Cmd {
	if m.o.History == nil {
		return nil
	}
	vs, cur, err := m.o.History.List(m.o.Path)
	m.hist = histState{open: true, vs: vs, cur: cur, err: err}
	for i, v := range vs {
		if v.ID == cur {
			m.hist.idx = i
		}
	}
	return nil
}

func (m *Model) histKey(k string) tea.Cmd {
	h := &m.hist
	switch k {
	case "esc", "h", "q":
		h.open = false
	case "up", "k":
		h.idx = max(0, h.idx-1)
	case "down", "j":
		h.idx = min(len(h.vs)-1, h.idx+1)
	case "g", "home":
		h.idx = 0
	case "G", "end":
		h.idx = max(0, len(h.vs)-1)
	case "enter":
		if h.idx < 0 || h.idx >= len(h.vs) {
			return nil
		}
		v := h.vs[h.idx]
		h.open = false
		if v.ID == h.cur {
			return nil
		}
		d, err := m.o.History.Restore(m.o.Path, v)
		if err != nil {
			m.setNote("restore failed: " + err.Error())
			return nil
		}
		m.setNote(fmt.Sprintf("restored #%d", v.ID))
		return m.apply(d)
	}
	return nil
}

func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return t.Local().Format("Jan 2 3:04 PM")
}

// drawHistory renders the H list as a centered panel.
func (m *Model) drawHistory(c *render.Canvas, view render.Rect) render.Rect {
	if !m.hist.open {
		return render.Rect{}
	}
	w := min(view.W-4, 84)
	h := min(view.H-2, len(m.hist.vs)+5)
	r := render.Rect{X: view.X + (view.W-w)/2, Y: view.Y + 1, W: w, H: max(6, h)}
	c.Fill(r, c.UI.TipBg)
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
		}
	}
	c.Frame(r, render.Lerp(c.UI.Border, m.baseTheme().G[1], 0.7))
	c.Text(r.X+2, r.Y, " history ", render.Title, true)
	c.Text(r.X+2, r.Y+r.H-1, " ↑↓ pick · enter go back to it · esc close ", render.Dim, false)
	if m.hist.err != nil {
		c.Text(r.X+2, r.Y+2, render.Clip(m.hist.err.Error(), r.W-4), render.Accent, false)
		return r
	}
	if len(m.hist.vs) == 0 {
		c.Text(r.X+2, r.Y+2, "no saved versions yet", render.Dim, false)
		return r
	}
	rows := r.H - 4
	first := max(0, min(m.hist.idx-rows/2, len(m.hist.vs)-rows))
	now := m.o.Now()
	for i := first; i < len(m.hist.vs) && i-first < rows; i++ {
		v, y := m.hist.vs[i], r.Y+2+i-first
		if i == m.hist.idx {
			for x := r.X + 1; x < r.X+r.W-1; x++ {
				c.Paint(x, y, render.Lerp(c.UI.TipBg, m.baseTheme().G[1], 0.3))
			}
		}
		mark := "  "
		if v.ID == m.hist.cur {
			mark = "● "
		}
		x := c.Text(r.X+2, y, mark, m.baseTheme().G[1], true)
		x = c.Text(x, y, fmt.Sprintf("#%-3d", v.ID), render.Dim, false)
		x = c.Text(x+1, y, fmt.Sprintf("%-14s", ago(v.When, now)), render.Text, false)
		x = c.Text(x+1, y, fmt.Sprintf("%-7s", v.Who), render.Dim, false)
		c.Text(x+1, y, render.Clip(v.Summary, r.X+r.W-x-3), render.Title, false)
	}
	return r
}
