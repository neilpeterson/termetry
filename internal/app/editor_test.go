package app

import (
	"github.com/neilpeterson/termetry/internal/widgets/table"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/history"
	"github.com/neilpeterson/termetry/internal/render/pixels"
)

const edRes = "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.Web/sites/app"

const edFile = `# ops dashboard
version: 4
name: ed
range: 1h
connections:
  azure:
    type: azure
panes:
  # the main chart
  - title: requests
    type: line
    query:
      connection: azure
      kind: metrics
      resource: ` + edRes + `
      metric: Requests

  # keep this comment
  - title: log
    type: table
    query: {connection: azure, kind: logs, resource: ` + edRes + `, kql: AppRequests}
`

func edModel(t *testing.T) (*Model, string, *history.Store) {
	t.Helper()
	return edModelWith(t, nil)
}

func edModelWith(t *testing.T, comp *pixels.Compositor) (*Model, string, *history.Store) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "ed.yaml")
	os.WriteFile(path, []byte(edFile), 0o644)
	d, err := config.Load(path, catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	st := &history.Store{Dir: filepath.Join(dir, "state"), Catalog: catalog.Catalog{}}
	st.SaveBytes(path, []byte(edFile), history.ByStart, "opened")
	m := New(Options{Path: path, Dashboard: d, Connections: conns(conn(5)), History: st, Pixels: comp})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 48})
	run(m, m.load())
	return m, path, st
}

func ctrl(m *Model, t tea.KeyType) {
	_, cmd := m.Update(tea.KeyMsg{Type: t})
	run(m, cmd)
}

// edType types s into the editor (newlines as enter).
func edType(m *Model, s string) {
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			ctrl(m, tea.KeyEnter)
		}
		if line != "" {
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(line)})
		}
	}
}

// TestEditorOpen (#181): e on a selected pane shows its YAML as written,
// comments and all, with a preview run; the header hint names the scope.
func TestEditorOpen(t *testing.T) {
	m, _, _ := edModel(t)
	key(m, ".") // the header's key hints
	if !strings.Contains(plain(m), "e edit file") {
		t.Error("with no selection the hint reads e edit file")
	}
	key(m, "]")
	if !strings.Contains(plain(m), "e edit pane") {
		t.Error("with a selection the hint reads e edit pane")
	}
	key(m, ".")
	key(m, "e")
	if !m.ed.open || m.ed.idx != 0 {
		t.Fatal("e opens the editor on the selected pane")
	}
	out := plain(m)
	for _, s := range []string{"edit · requests", "title: requests", "metric: Requests", "ctrl+r run · ctrl+s save · ctrl+p results · esc close", "ok · 1 query"} {
		if !strings.Contains(out, s) {
			t.Errorf("editor screen lacks %q\n%s", s, out)
		}
	}
	key(m, "esc")
	if m.ed.open {
		t.Error("esc closes an unchanged editor")
	}
}

// TestEditorPreview: ctrl+r runs the text without writing the file; a bad
// key shows the validator's error and keeps the file.
func TestEditorPreview(t *testing.T) {
	m, path, _ := edModel(t)
	key(m, "]")
	key(m, "e")
	m.ed.te.row, m.ed.te.col = 1, len("type: line")
	for range len("line") {
		ctrl(m, tea.KeyBackspace)
	}
	edType(m, "bar")
	ctrl(m, tea.KeyCtrlR)
	if m.ed.err != nil || m.ed.preview.spec.Type != "bar" || !strings.Contains(plain(m), "edit · requests ●") {
		t.Fatalf("preview as a bar: %v %+v", m.ed.err, m.ed.status)
	}
	if b, _ := os.ReadFile(path); string(b) != edFile {
		t.Error("ctrl+r wrote the file")
	}
	ctrl(m, tea.KeyEnd)
	edType(m, "\ncolour: red")
	ctrl(m, tea.KeyCtrlR)
	if m.ed.err == nil || !strings.Contains(plain(m), "colour") {
		t.Errorf("an unknown key shows the error: %v", m.ed.err)
	}
	// esc with unsaved changes asks; n keeps editing, y discards
	key(m, "esc")
	if !m.ed.open || !m.ed.confirm || !strings.Contains(plain(m), "discard them? y / n") {
		t.Fatal("esc with changes asks first")
	}
	key(m, "n")
	if !m.ed.open || m.ed.confirm {
		t.Error("n keeps editing")
	}
	key(m, "esc")
	key(m, "y")
	if m.ed.open {
		t.Error("y discards")
	}
	if b, _ := os.ReadFile(path); string(b) != edFile {
		t.Error("discarding wrote the file")
	}
}

// TestEditorSave: ctrl+s writes only that pane, keeps every comment, is one
// version u undoes, and refuses when the pane changed on disk.
func TestEditorSave(t *testing.T) {
	m, path, st := edModel(t)
	key(m, "]")
	key(m, "]")
	key(m, "e")
	if m.ed.idx != 1 {
		t.Fatalf("editing pane %d", m.ed.idx+1)
	}
	m.ed.te.row, m.ed.te.col = 0, len("title: log")
	edType(m, "s")
	ctrl(m, tea.KeyCtrlS)
	b, _ := os.ReadFile(path)
	if want := strings.Replace(edFile, "  - title: log\n", "  - title: logs\n", 1); string(b) != want {
		t.Fatalf("saved file:\n%s", b)
	}
	if m.ed.dirty || m.dash.Panes[1].Title != "logs" || !strings.Contains(plain(m), "saved logs") {
		t.Errorf("after save: dirty %v, title %q", m.ed.dirty, m.dash.Panes[1].Title)
	}
	vs, _, _ := st.List(path)
	if len(vs) != 2 || vs[0].Who != history.ByEditor || vs[0].Summary != "edited logs" {
		t.Errorf("history: %+v", vs)
	}
	// someone else changes this pane in the file: the save is refused
	os.WriteFile(path, []byte(strings.Replace(string(b), "kql: AppRequests", "kql: AppTraces", 1)), 0o644)
	edType(m, "!")
	ctrl(m, tea.KeyCtrlS)
	if b2, _ := os.ReadFile(path); !strings.Contains(string(b2), "AppTraces") || m.ed.err == nil || !strings.Contains(m.ed.err.Error(), "changed in the file") {
		t.Errorf("a conflicting change on disk: %v\n%s", m.ed.err, b2)
	}
	// u undoes the saved version
	key(m, "esc")
	key(m, "y")
	os.WriteFile(path, b, 0o644)
	key(m, "u")
	if got, _ := os.ReadFile(path); string(got) != edFile {
		t.Errorf("u restores the file before the edit:\n%s", got)
	}
}

// TestFileEditor (#250): e with no pane selected opens the whole file as written, without a
// selection; ctrl+r checks it, ctrl+s saves it whole as one history version,
// a bad text or a change on disk is refused, and u undoes the save.
func TestFileEditor(t *testing.T) {
	m, path, st := edModel(t)
	key(m, "e")
	if !m.ed.open || !m.ed.whole {
		t.Fatal("e opens the file editor, with no pane selected")
	}
	out := plain(m)
	for _, s := range []string{"file · ed.yaml", "# ops dashboard", "# keep this comment", "ok · loads · 2 panes", "ctrl+r check · ctrl+s save · esc close"} {
		if !strings.Contains(out, s) {
			t.Errorf("file editor lacks %q\n%s", s, out)
		}
	}
	// a change that doesn't load is shown, and not saved
	m.ed.te.row, m.ed.te.col = 3, len("range: 1h")
	edType(m, "\ncolour: red")
	ctrl(m, tea.KeyCtrlS)
	if b, _ := os.ReadFile(path); string(b) != edFile || m.ed.err == nil || !strings.Contains(plain(m), "colour") {
		t.Fatalf("a bad file: %v", m.ed.err)
	}
	for range len("colour: red") + 1 { // take the line back out
		ctrl(m, tea.KeyBackspace)
	}
	m.ed.te.row, m.ed.te.col = 2, len("name: ed")
	edType(m, "2")
	ctrl(m, tea.KeyCtrlS)
	b, _ := os.ReadFile(path)
	if want := strings.Replace(edFile, "name: ed\n", "name: ed2\n", 1); string(b) != want {
		t.Fatalf("saved file:\n%s", b)
	}
	if m.ed.dirty || m.dash.Name != "ed2" || !strings.Contains(plain(m), "saved the file") {
		t.Errorf("after save: dirty %v, name %q", m.ed.dirty, m.dash.Name)
	}
	if vs, _, _ := st.List(path); len(vs) != 2 || vs[0].Who != history.ByEditor || vs[0].Summary != "edited the file" {
		t.Errorf("history: %+v", vs)
	}
	// someone else changes the file: the save is refused
	os.WriteFile(path, []byte(strings.Replace(string(b), "range: 1h", "range: 4h", 1)), 0o644)
	edType(m, "!")
	ctrl(m, tea.KeyCtrlS)
	if b2, _ := os.ReadFile(path); !strings.Contains(string(b2), "range: 4h") || m.ed.err == nil || !strings.Contains(m.ed.err.Error(), "the file changed") {
		t.Errorf("a change on disk: %v", m.ed.err)
	}
	key(m, "esc")
	key(m, "y")
	if m.ed.open {
		t.Fatal("esc, y closes")
	}
	os.WriteFile(path, b, 0o644)
	key(m, "u")
	if got, _ := os.ReadFile(path); string(got) != edFile {
		t.Errorf("u restores the file before the edit:\n%s", got)
	}
}

// TestFileEditorCRLF: a CRLF file is saved with CRLF.
func TestFileEditorCRLF(t *testing.T) {
	m, path, _ := edModel(t)
	crlf := strings.ReplaceAll(edFile, "\n", "\r\n")
	os.WriteFile(path, []byte(crlf), 0o644)
	key(m, "e")
	m.ed.te.row, m.ed.te.col = 2, len("name: ed")
	edType(m, "2")
	ctrl(m, tea.KeyCtrlS)
	if b, _ := os.ReadFile(path); string(b) != strings.Replace(crlf, "name: ed\r\n", "name: ed2\r\n", 1) {
		t.Errorf("CRLF save: %v\n%q", m.ed.err, b)
	}
}

// TestTextEdit: YAML-friendly editing: enter keeps the indent (one more
// after a key that opens a block), a paste splits lines, backspace joins.
func TestTextEdit(t *testing.T) {
	te := newTextEdit("query:\n  kind: logs\n")
	te.row, te.col = 0, len("query:")
	te.Key(tea.KeyMsg{Type: tea.KeyEnter})
	te.Key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("kql: |")})
	te.Key(tea.KeyMsg{Type: tea.KeyEnter})
	te.Key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("AppRequests\r\n| take 5"), Paste: true})
	if got := te.Value(); got != "query:\n  kql: |\n    AppRequests\n| take 5\n  kind: logs\n" {
		t.Errorf("%q", got)
	}
	te.row, te.col = 3, 0
	te.Key(tea.KeyMsg{Type: tea.KeyBackspace})
	if got := te.Value(); got != "query:\n  kql: |\n    AppRequests| take 5\n  kind: logs\n" || te.row != 2 || te.col != len("    AppRequests") {
		t.Errorf("backspace joins: %q at %d,%d", got, te.row, te.col)
	}
	te.Key(tea.KeyMsg{Type: tea.KeyShiftTab})
	if te.lines[2][0] != ' ' || string(te.lines[2][:3]) != "  A" {
		t.Errorf("shift+tab dedents: %q", string(te.lines[2]))
	}
	if keyEnd([]rune("    metric: Requests")) != len("    metric") || keyEnd([]rune("  - title: x")) != len("  - title") || keyEnd([]rune("| where a: 1")) != 0 || commentAt([]rune(`kql: "a # b" # c`)) != 13 {
		t.Error("highlighting")
	}
}

// TestEditorPixels: where the terminal shows images, the preview draws as
// one (placed at its own screen row), and the hidden panes' images aren't.
func TestEditorPixels(t *testing.T) {
	comp := pixels.New(true, 8, 16) // Send nil: images render inline
	m, _, _ := edModelWith(t, comp)
	key(m, "]")
	key(m, "e")
	m.View() // the first frame queues the image; the next places it
	out := m.View()
	if !strings.Contains(out, "a=p,i=1052776,") {
		t.Errorf("the preview's image isn't placed")
	}
	for _, id := range []string{"a=p,i=4200,", "a=p,i=4201,"} {
		if strings.Contains(out, id) {
			t.Errorf("a hidden pane's image is placed: %s", id)
		}
	}
	// the image sits inside the preview box (rows 3 to 20 here: below the
	// header, above the edit box), not shifted by the dashboard's scroll
	at := regexp.MustCompile(`\x1b\[(\d+);\d+H\x1b_Ga=p,i=1052776,`).FindStringSubmatch(out)
	if at == nil {
		t.Fatal("no placement for the preview")
	}
	if row, _ := strconv.Atoi(at[1]); row < 3 || row > 3+18 {
		t.Errorf("placement row %d", row)
	}
	key(m, "esc")
	m.View()
	if out = m.View(); !strings.Contains(out, "a=p,i=4200,") {
		t.Error("closing the editor brings the pane's image back")
	}
}

// TestEditorBlockText: in a `kql: |` block, # is query text (not dimmed as
// a YAML comment) and // starts a KQL comment.
func TestEditorBlockText(t *testing.T) {
	ls := [][]rune{}
	for _, l := range strings.Split("title: x # note\nquery:\n  kql: |\n    T\n    # | take 5\n    // | take 5\n\n    | where a: 1\n  kind: logs", "\n") {
		ls = append(ls, []rune(l))
	}
	want := []bool{false, false, false, true, true, true, true, true, false}
	got := blockLines(ls)
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d %q: block %v", i+1, string(ls[i]), got[i])
		}
	}
	if slashComment([]rune(`    | where u == "http://a" // b`)) != 28 {
		t.Error("// in quotes isn't a comment")
	}
}

type sorter interface{ SortCol() (int, bool) }

// TestEditorPreviewTable: the preview table sorts and scrolls as on the
// dashboard: ctrl+p gives it the keys (esc gives them back), a header click
// sorts, and its sort carries across ctrl+r.
func TestEditorPreviewTable(t *testing.T) {
	m, _, _ := edModel(t)
	key(m, "]")
	key(m, "]")
	key(m, "e")
	ctrl(m, tea.KeyCtrlP)
	if !m.ed.onPreview || !strings.Contains(plain(m), "ctrl+p or esc back to the query") {
		t.Fatal("ctrl+p focuses the preview")
	}
	key(m, "o")
	if col, _ := m.ed.preview.Widget.(sorter).SortCol(); col != 1 || m.ed.dirty {
		t.Fatalf("o sorts the preview, not typed: col %d, dirty %v", col, m.ed.dirty)
	}
	key(m, "esc")
	if m.ed.onPreview || !m.ed.open {
		t.Fatal("esc on the preview goes back to the text")
	}
	// a header click: find the url_s header on screen
	y, x := -1, -1
	for i, l := range strings.Split(plain(m), "\n") {
		if j := strings.Index(l, " url "); j >= 0 && y < 0 {
			y, x = i, len([]rune(l[:j]))
		}
	}
	if y < 0 {
		t.Fatalf("no url header:\n%s", plain(m))
	}
	m.Update(tea.MouseMsg{X: x + 1, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m.Update(tea.MouseMsg{X: x + 1, Y: y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	if col, _ := m.ed.preview.Widget.(sorter).SortCol(); col != 2 || !m.ed.onPreview {
		t.Fatalf("a header click sorts by it and focuses the preview: col %d", col)
	}
	ctrl(m, tea.KeyCtrlR)
	plain(m)
	if col, _ := m.ed.preview.Widget.(sorter).SortCol(); col != 2 {
		t.Errorf("the sort carries across ctrl+r: col %d", col)
	}
	// a sideways wheel over the preview scrolls its columns (#183) without
	// taking the keys; with the keys, shift+arrows do
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 40}) // too narrow for every column
	plain(m)
	pr := m.ed.prevR
	m.ed.onPreview = false
	m.Update(tea.MouseMsg{X: pr.X + 5, Y: pr.Y + pr.H/2, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelRight})
	plain(m)
	if m.ed.onPreview {
		t.Error("a sideways swipe doesn't give the preview the keys")
	}
	tp := m.ed.preview.Widget.(*table.Pane)
	if l, hl, hr := tp.Left(); hl+hr == 0 || l != 1 {
		t.Errorf("wheel right over the preview: left %d, hidden %d %d", l, hl, hr)
	}
	ctrl(m, tea.KeyCtrlP)
	key(m, "shift+left")
	plain(m)
	if l, _, _ := tp.Left(); l != 0 {
		t.Errorf("shift+left on the preview: left %d", l)
	}
	// clicking the text gives it the keys back and places the cursor
	r := m.ed.textR
	m.Update(tea.MouseMsg{X: r.X + 5 + 3, Y: r.Y + 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.ed.onPreview || m.ed.te.row != 1 || m.ed.te.col != 3 {
		t.Errorf("click in the text: preview %v, at %d,%d", m.ed.onPreview, m.ed.te.row, m.ed.te.col)
	}
}

// TestToggleComment: ctrl+/ (ctrl+_ to the terminal) comments the line out
// after its indent, // in a kql block and # elsewhere, and back in.
func TestToggleComment(t *testing.T) {
	te := newTextEdit("title: x\nquery:\n  kql: |\n    T\n    | project a, b\n")
	key := tea.KeyMsg{Type: tea.KeyCtrlUnderscore}
	te.row, te.col = 4, 6
	te.Key(key)
	if got := string(te.lines[4]); got != "    // | project a, b" || te.col != 9 {
		t.Errorf("in kql: %q at %d", got, te.col)
	}
	te.Key(key)
	if got := string(te.lines[4]); got != "    | project a, b" || te.col != 6 {
		t.Errorf("back: %q at %d", got, te.col)
	}
	te.row, te.col = 0, 0
	te.Key(key)
	if got := string(te.lines[0]); got != "# title: x" {
		t.Errorf("outside kql: %q", got)
	}
	te.Key(key)
	if got := string(te.lines[0]); got != "title: x" {
		t.Errorf("back: %q", got)
	}
	te.lines[4] = []rune("    //| take 5") // a comment typed without the space
	te.row = 4
	te.Key(key)
	if got := string(te.lines[4]); got != "    | take 5" {
		t.Errorf("uncomment without a space: %q", got)
	}
}
