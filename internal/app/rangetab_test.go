package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/data"
)

func click(m *Model, x, y int) {
	m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
}

// TestRangeTabClick: a click on a header range tab acts as its number key
// (#315); between tabs, or under the picker, a click does nothing.
func TestRangeTabClick(t *testing.T) {
	m := newModel(t, 160, 50, 10)
	m.View()
	if len(m.rangeTabs) != len(data.Presets) {
		t.Fatalf("tabs recorded: %d", len(m.rangeTabs))
	}
	for i, r := range data.Presets {
		tab := m.rangeTabs[i]
		if tab.to-tab.from != len(r.Label)+2 {
			t.Errorf("%s: span %v, want its label and one column each side", r.Label, tab)
		}
		for _, x := range []int{tab.from, tab.to - 1} {
			m.zooms = []data.Window{m.Window()} // zoomed in
			click(m, x, 0)
			m.View()
			if m.Window().Key != r.Label || len(m.zooms) != 0 {
				t.Errorf("click at %d: range %s zooms %d, want %s and no zoom", x, m.Window().Key, len(m.zooms), r.Label)
			}
		}
	}

	// the gap between two tabs does nothing
	key(m, "2")
	m.View()
	click(m, m.rangeTabs[0].to, 0)
	if m.Window().Key != "1h" {
		t.Errorf("a click between tabs changed the range to %s", m.Window().Key)
	}
	// a click below the header goes to the panes, not the tabs
	click(m, m.rangeTabs[0].from, 1)
	if m.Window().Key != "1h" {
		t.Errorf("a click under a tab changed the range to %s", m.Window().Key)
	}

	// the picker is modal
	m.picker.open = true
	click(m, m.rangeTabs[0].from+1, 0)
	if m.Window().Key != "1h" {
		t.Errorf("a click under the picker changed the range to %s", m.Window().Key)
	}
	m.picker.open = false
}

// TestRangeTabClickNarrow: in the narrow header (◂ 4h ▸), ◂ and ▸ step the
// range as ← and → do, wrapping; the label does nothing.
func TestRangeTabClickNarrow(t *testing.T) {
	m := newModel(t, 90, 30, 10)
	m.dash.Name = "a dashboard with a long enough name to squeeze the tabs"
	m.View()
	if len(m.rangeTabs) != 2 {
		t.Fatalf("narrow header: %d click targets, want ◂ and ▸", len(m.rangeTabs))
	}
	key(m, "1")
	m.View()
	head := []rune(strings.Split(plain(m), "\n")[0])
	if a, b := head[m.rangeTabs[0].from], head[m.rangeTabs[1].to-1]; a != '◂' || b != '▸' {
		t.Fatalf("targets don't sit on the arrows: %q %q in %q", a, b, string(head))
	}
	click(m, m.rangeTabs[1].from, 0)
	m.View()
	if m.Window().Key != "1h" {
		t.Errorf("▸ = next range: %s", m.Window().Key)
	}
	click(m, m.rangeTabs[0].from, 0)
	m.View()
	click(m, m.rangeTabs[0].from, 0)
	m.View()
	if m.Window().Key != "30d" {
		t.Errorf("◂ wraps: %s", m.Window().Key)
	}
	// the label between them does nothing
	click(m, m.rangeTabs[0].to+1, 0)
	if m.Window().Key != "30d" {
		t.Errorf("a click on the label changed the range to %s", m.Window().Key)
	}
}
