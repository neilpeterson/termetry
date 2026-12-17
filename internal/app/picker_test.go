package app

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
)

// pickerDashboards is a picker over three dashboards, one of them broken.
func pickerDashboards(t *testing.T) (map[string]*config.Dashboard, Options) {
	pane := func(title string) string {
		return "  - {title: " + title + ", type: line, query: {kind: metrics, resource: " + res + ", metric: M}}\n"
	}
	ds := map[string]*config.Dashboard{
		"/d/payments.yaml": parse(t, "name: payments\nrange: 1d\nparameters:\n  - {name: env, type: choice, choices: [prod, staging], default: prod}\n  - {name: only, type: text, default: x}\npanes:\n"+pane("pay requests")),
		"/d/search.yaml":   parse(t, "name: search\nparameters:\n  - {name: env, type: choice, choices: [prod, staging], default: prod}\npanes:\n"+pane("search latency")+pane("search errors")),
	}
	o := Options{
		Path:        "/d/payments.yaml",
		Dashboard:   ds["/d/payments.yaml"],
		Connections: conns(conn(5)),
		Dashboards: func() []Choice {
			return []Choice{
				{Name: "broken", Path: "/d/broken.yaml", Err: errors.New("broken.yaml: pane 1: type is required")},
				{Name: "payments", Path: "/d/payments.yaml"},
				{Name: "search", Path: "/d/search.yaml"},
			}
		},
		Open: func(c Choice) (string, *config.Dashboard, error) { return c.Path, ds[c.Path], nil },
	}
	return ds, o
}

// TestPicker (#141): l opens the dashboard picker; typing filters, enter
// switches. The range is kept; zoom, selection and the t theme reset; a
// same-name parameter keeps its value; a broken file shows its error.
func TestPicker(t *testing.T) {
	_, o := pickerDashboards(t)
	m := open(t, o)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	run(m, m.load())
	key(m, "2") // 1h, not the file's 1d
	m.setParam("env", "staging")
	key(m, "]")
	key(m, "t")
	win := m.Window()
	m.zooms = append(m.zooms, data.ZoomWindow(win.Start.Add(win.End.Sub(win.Start)/2), win.End))

	key(m, "l")
	out := plain(m)
	for _, want := range []string{"dashboards", "broken", "payments", "search", "open", "can't open", "type to filter"} {
		if !strings.Contains(out, want) {
			t.Errorf("picker missing %q:\n%s", want, out)
		}
	}
	// the broken file: listed, and choosing it shows why
	key(m, "up")
	key(m, "enter")
	if !m.picker.open || !strings.Contains(plain(m), "type is required") {
		t.Errorf("a broken dashboard shows its error:\n%s", plain(m))
	}
	// typing filters; j and k are letters here, not moves
	for _, r := range "sea" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if got := m.picker.shown(); len(got) != 1 || got[0].Name != "search" {
		t.Fatalf("filter sea: %v", got)
	}
	if out := plain(m); strings.Contains(out, "payments") && strings.Contains(out, "› payments") {
		t.Errorf("filtered list still shows payments:\n%s", out)
	}
	run(m, func() tea.Cmd { _, c := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); return c }())
	if m.picker.open || m.o.Path != "/d/search.yaml" || m.dash.Name != "search" || len(m.ps) != 2 {
		t.Fatalf("enter didn't switch: path %s name %s panes %d", m.o.Path, m.dash.Name, len(m.ps))
	}
	if m.Window().Key != "1h" {
		t.Errorf("the range is kept: %s", m.Window().Key)
	}
	if len(m.zooms) != 0 || m.sel.on || m.themeIdx != -1 {
		t.Errorf("zoom, selection and theme reset: zooms %d sel %v theme %d", len(m.zooms), m.sel.on, m.themeIdx)
	}
	if m.pick["env"] != "staging" {
		t.Errorf("a same-name parameter keeps its value: %v", m.pick)
	}
	if out := plain(m); !strings.Contains(out, "termetry  ›  search") || !strings.Contains(out, "search latency") {
		t.Errorf("new dashboard not on screen:\n%s", out)
	}
	// esc closes without switching
	key(m, "l")
	key(m, "esc")
	if m.picker.open || m.o.Path != "/d/search.yaml" {
		t.Error("esc closes the picker and stays")
	}
	// a click on the name in the header opens it
	m.Update(tea.MouseMsg{X: m.nameSpan[0] + 1, Y: 0, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if !m.picker.open {
		t.Errorf("header name click: span %v", m.nameSpan)
	}
}

// TestPickerAtStart: bare termetry opens the picker over nothing; esc
// clears the filter but never quits (ctrl+c does).
func TestPickerAtStart(t *testing.T) {
	_, o := pickerDashboards(t)
	o.Path, o.Dashboard, o.Pick = "", &config.Dashboard{}, true
	m := open(t, o)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if out := plain(m); !m.picker.open || !strings.Contains(out, "ctrl+c quit") {
		t.Fatalf("picker at start:\n%s", out)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("zz")})
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil || !m.picker.open || m.picker.q != "" {
		t.Error("esc with nothing open clears the filter and stays")
	}
	// at the minimum size, it fits
	m.Update(tea.WindowSizeMsg{Width: MinW, Height: MinH})
	if out := plain(m); !strings.Contains(out, "search") {
		t.Errorf("picker at %dx%d:\n%s", MinW, MinH, out)
	}
}

// TestPickerFolders (#224): dashboards from several folders are grouped
// under dim headings the cursor skips; from one folder there are none.
func TestPickerFolders(t *testing.T) {
	_, o := pickerDashboards(t)
	choices := []Choice{
		{Name: "payments", Path: "/d/payments.yaml", Folder: "this folder"},
		{Name: "search", Path: "/d/search.yaml", Folder: "~/team"},
		{Name: "payments", Path: "/t/payments.yaml", Folder: "~/team"},
	}
	o.Dashboards = func() []Choice { return choices }
	m := open(t, o)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	key(m, "l")
	out := plain(m)
	a, b, c := strings.Index(out, "this folder"), strings.Index(out, "~/team"), strings.LastIndex(out, "search")
	if a < 0 || b < a || c < b {
		t.Errorf("headings above their dashboards:\n%s", out)
	}
	key(m, "down") // over the blank line and the heading, to search
	if got := m.picker.shown()[m.picker.idx].Name; got != "search" || !strings.Contains(plain(m), "› search") {
		t.Errorf("cursor on %s:\n%s", got, plain(m))
	}
	// at every size, the row under the cursor is on screen
	for h := MinH; h < 40; h++ {
		m.Update(tea.WindowSizeMsg{Width: MinW, Height: h})
		for i, c := range choices {
			m.picker.idx = i
			m.picker.fit(m.paneArea()) // as Update does after a key
			if out := plain(m); !strings.Contains(out, "› "+c.Name) {
				t.Fatalf("height %d: %s isn't shown:\n%s", h, c.Name, out)
			}
		}
	}
	choices = choices[1:]
	key(m, "esc")
	key(m, "l")
	if out := plain(m); strings.Contains(out, "~/team") {
		t.Errorf("one folder has no heading:\n%s", out)
	}
}

// TestPickerEmptyFolder: the picker says which folder has nothing.
func TestPickerEmptyFolder(t *testing.T) {
	_, o := pickerDashboards(t)
	o.Path, o.Dashboard, o.Pick, o.Folder = "", &config.Dashboard{}, true, "/team"
	o.Dashboards = func() []Choice { return []Choice{} }
	m := open(t, o)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if out := plain(m); !strings.Contains(out, "no dashboards in /team") {
		t.Error(out)
	}
}
