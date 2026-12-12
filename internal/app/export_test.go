package app

import (
	"bytes"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

var expNow = time.Date(2026, 12, 12, 14, 7, 30, 0, time.UTC)

// expModel is the sample dashboard on a short screen, so it scrolls, with
// exports going to a temp folder and the clipboard to copied.
func expModel(t *testing.T) (*Model, string, *[][]byte) {
	t.Helper()
	dir := t.TempDir()
	var copied [][]byte
	m := New(Options{Dashboard: sample(t), Connections: conns(conn(40)), Downloads: dir, Now: func() time.Time { return expNow },
		Copy: func(b []byte) error { copied = append(copied, b); return nil }})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	run(m, m.load())
	return m, dir, &copied
}

// TestExportMenu (#286): x exports the selected pane, or with none the
// dashboard, from a small menu; esc closes it.
func TestExportMenu(t *testing.T) {
	m, _, _ := expModel(t)
	key(m, "x")
	if out := plain(m); !m.exp.open || m.exp.pane != -1 || !strings.Contains(out, "export · sample") || !strings.Contains(out, "copy PNG") || !strings.Contains(out, "save SVG") {
		t.Fatalf("x with no selection: %+v\n%s", m.exp, out)
	}
	key(m, "esc")
	if m.exp.open {
		t.Fatal("esc closes the menu")
	}
	key(m, "]")
	key(m, "x")
	if m.exp.pane != 0 || m.exp.what != "front door" {
		t.Errorf("x on a pane: %+v", m.exp)
	}
}

// TestExportSave: p and s save a new PNG or SVG in the Downloads folder,
// named for the dashboard (and pane) and the time, never over a file.
func TestExportSave(t *testing.T) {
	m, dir, _ := expModel(t)
	key(m, "x")
	key(m, "p")
	want := filepath.Join(dir, "sample-20261212-140730.png")
	b, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("%v; note %q", err, m.note)
	}
	if _, err := png.Decode(bytes.NewReader(b)); err != nil {
		t.Error(err)
	}
	if m.note != "saved "+want {
		t.Errorf("note %q", m.note)
	}
	key(m, "x")
	key(m, "p")
	if _, err := os.Stat(filepath.Join(dir, "sample-20261212-140730-2.png")); err != nil {
		t.Errorf("a second export at the same second: %v", err)
	}
	key(m, "]")
	key(m, "]")
	key(m, "]")
	key(m, "x")
	key(m, "s")
	svg, err := os.ReadFile(filepath.Join(dir, "sample-apim-requests-20261212-140730.svg"))
	if err != nil || !bytes.HasPrefix(svg, []byte("<svg")) || !strings.Contains(string(svg), "apim requests") {
		t.Errorf("the pane's SVG: %v", err)
	}
}

// TestExportCopy: c puts a PNG on the clipboard; a failure says to save.
func TestExportCopy(t *testing.T) {
	m, _, copied := expModel(t)
	key(m, "x")
	key(m, "c")
	if len(*copied) != 1 || !bytes.HasPrefix((*copied)[0], []byte("\x89PNG")) || m.note != "copied sample as PNG" {
		t.Fatalf("copy: %d, note %q", len(*copied), m.note)
	}
	m.o.Copy = func([]byte) error { return errors.New("no clipboard tool found") }
	key(m, "x")
	key(m, "enter") // copy is first
	if !strings.Contains(m.note, "can't copy: no clipboard tool found (p saves it instead)") {
		t.Errorf("note %q", m.note)
	}
}

// TestPicture: the dashboard's picture has every pane though the screen
// scrolls, and its header; a pane's starts at its border. The screen is
// as it was.
func TestPicture(t *testing.T) {
	m, _, _ := expModel(t)
	plain(m)
	if m.maxScroll == 0 {
		t.Fatal("the sample should scroll at 120x24")
	}
	key(m, "]")
	before := struct {
		sel       selection
		scroll, h int
		hover     float64
	}{m.sel, m.scroll, m.h, m.hover}
	s, crop, err := m.Picture(-1)
	if err != nil {
		t.Fatal(err)
	}
	out := s.Plain()
	if crop || s.H <= 24 || !strings.Contains(out, "sample") || !strings.Contains(out, "front door") || !strings.Contains(out, "apim requests") || len(s.Imgs) == 0 {
		t.Errorf("the dashboard: crop %v, %d rows, %d images\n%s", crop, s.H, len(s.Imgs), out)
	}
	s, crop, err = m.Picture(2)
	if err != nil || !crop || !strings.Contains(s.Plain(), "apim requests") || strings.Contains(s.Plain(), "front door") {
		t.Errorf("a pane: %v %v", err, crop)
	}
	if m.sel != before.sel || m.scroll != before.scroll || m.h != before.h || m.hover != before.hover || m.shotAll || m.o.Pixels.Enabled {
		t.Error("the screen's state changed")
	}
}
