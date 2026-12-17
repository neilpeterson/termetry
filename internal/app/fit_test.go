package app

import (
	"fmt"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// The selection and every scroll are in bounds as soon as Update returns,
// before any frame is drawn: View only draws (#360). None of these tests
// call View.

func noFrame(t *testing.T, m *Model) {
	t.Helper()
	if m.canvas != nil {
		t.Fatal("View ran: these checks must hold without it")
	}
}

// TestFitOnResize: a taller screen shrinks how far the dashboard scrolls,
// and the scroll moves back with it.
func TestFitOnResize(t *testing.T) {
	m := newModel(t, 120, MinH, 10)
	vh := m.h - m.paneTop()
	_, total := m.layout(m.w, vh)
	if m.maxScroll != total-vh || m.maxScroll == 0 {
		t.Fatalf("maxScroll %d after the first resize, want %d", m.maxScroll, total-vh)
	}
	key(m, "G")
	if m.scroll != m.maxScroll {
		t.Fatalf("G scrolled to %d of %d", m.scroll, m.maxScroll)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: MinH + 4})
	vh = m.h - m.paneTop()
	_, total = m.layout(m.w, vh)
	if want := max(0, total-vh); m.maxScroll != want {
		t.Errorf("maxScroll %d after a taller screen, want %d", m.maxScroll, want)
	}
	if m.scroll != m.maxScroll {
		t.Errorf("scroll %d past the end %d after a resize", m.scroll, m.maxScroll)
	}
	noFrame(t, m)
}

// TestFitOnFewerPanes: when a pane goes (the file saved without it, an
// undo), the selection and scroll come back in bounds at once.
func TestFitOnFewerPanes(t *testing.T) {
	m := newModel(t, 120, MinH, 10)
	key(m, "[") // select the first pane
	key(m, "[") // and wrap to the last
	key(m, "G")
	if m.sel.pos != len(m.ps)-1 || m.scroll == 0 {
		t.Fatalf("set up: pane %d of %d, scroll %d", m.sel.pos, len(m.ps), m.scroll)
	}
	d := *m.dash
	d.Panes = d.Panes[:1]
	_, cmd := m.Update(ApplyMsg{Dashboard: &d})
	run(m, cmd)
	if m.sel.pos != 0 {
		t.Errorf("selection on pane %d of %d", m.sel.pos, len(m.ps))
	}
	if _, total := m.layout(m.w, m.h-m.paneTop()); m.maxScroll != max(0, total-(m.h-m.paneTop())) || m.scroll > m.maxScroll {
		t.Errorf("scroll %d of %d with one pane", m.scroll, m.maxScroll)
	}
	noFrame(t, m)
}

// TestFitHelp: the ? panel's scroll follows the screen's height.
func TestFitHelp(t *testing.T) {
	m := newModel(t, MinW, MinH, 10)
	key(m, "?")
	if m.help.max != len(helpRows)-helpShown(m.h-m.paneTop()-1) {
		t.Fatalf("help max %d before any frame", m.help.max)
	}
	key(m, "G")
	m.Update(tea.WindowSizeMsg{Width: MinW, Height: MinH + 10})
	if m.help.max != max(0, len(helpRows)-helpShown(m.h-m.paneTop()-1)) || m.help.scroll != m.help.max {
		t.Errorf("help scroll %d of %d after a resize", m.help.scroll, m.help.max)
	}
	noFrame(t, m)
}

// TestFitPicker: the picker's list scrolls with its cursor.
func TestFitPicker(t *testing.T) {
	_, o := pickerDashboards(t)
	var cs []Choice
	for i := range 40 {
		cs = append(cs, Choice{Name: fmt.Sprintf("dash %02d", i), Path: fmt.Sprintf("/d/%02d.yaml", i)})
	}
	o.Dashboards = func() []Choice { return cs }
	m := New(o)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: MinH})
	key(m, "l")
	for range 30 {
		key(m, "down")
	}
	rows := pickerListRows(m.picker.rect(m.paneArea()))
	if p := m.picker; p.idx != 30 || p.idx < p.top || p.idx >= p.top+rows {
		t.Errorf("cursor on %d, rows %d to %d shown", p.idx, p.top, p.top+rows-1)
	}
	noFrame(t, m)
}

// TestFitEditor: the editor's text scrolls with its cursor.
func TestFitEditor(t *testing.T) {
	m, _, _ := edModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: MinH})
	key(m, "e")
	if !m.ed.open {
		t.Fatal("the editor didn't open")
	}
	for range 20 {
		ctrl(m, tea.KeyEnter)
	}
	te := m.ed.te
	if rows := m.editorAreas(m.paneArea()).text.H; te.rows != rows || te.top == 0 || te.row < te.top || te.row >= te.top+rows {
		t.Errorf("cursor on line %d, lines %d to %d shown (%d rows, want %d)", te.row, te.top, te.top+te.rows-1, te.rows, rows)
	}
	noFrame(t, m)
}
