package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/app"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/history"
)

var update = flag.Bool("update", false, "rewrite testdata/golden/demo.txt")

// demoNow is the demo's fixed time in tests; nothing ticks.
var demoNow = time.Date(2026, 3, 10, 14, 7, 30, 0, time.UTC)

// demoSize fits every demo pane on screen at once.
const demoW, demoH = 164, 180

// isolate points every termetry folder (state, cache, config) and the
// working folder at an empty temp folder, and returns it.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(k, dir)
	}
	wd, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(wd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// files lists every file under dir.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// demoModel opens the embedded demo dashboard in demo mode at the fixed
// time, size, style and range, with every pane's data loaded.
func demoModel(t *testing.T) (*demoMode, *app.Model) {
	t.Helper()
	return sampleModel(t, "cluster", examples.Cluster)
}

// sampleModel opens sample raw, called name, like demoModel.
func sampleModel(t *testing.T, name string, raw []byte) (*demoMode, *app.Model) {
	t.Helper()
	catalog.Use()
	dm, err := newDemo(name, raw)
	if err != nil {
		t.Fatal(err)
	}
	dm.conn.Now = func() time.Time { return demoNow }
	o := dm.options(flags{rng: "4h"})
	o.Now = func() time.Time { return demoNow }
	m := app.New(o)
	m.Update(tea.WindowSizeMsg{Width: demoW, Height: demoH})
	press(m, "r") // load every pane (Init would also start the refresh timer)
	return dm, m
}

// press sends a key and runs what it starts, feeding data back in (timers
// are never run).
func press(m *app.Model, k string) {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	runCmd(m, cmd)
}

func runCmd(m *app.Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			runCmd(m, c)
		}
	case data.Msg, app.ApplyMsg:
		_, next := m.Update(msg)
		runCmd(m, next)
	}
}

// ansiRE matches the escape sequences a frame is drawn with.
var ansiRE = regexp.MustCompile(`\x1b\[[0-9;:?]*[A-Za-z]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b_[^\x1b]*\x1b\\`)

// screen is the frame on screen as plain text.
func screen(m *app.Model) string {
	lines := strings.Split(ansiRE.ReplaceAllString(m.View(), ""), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \r")
	}
	return strings.Join(lines, "\n")
}

// TestDemoGolden renders the demo dashboard at a fixed time, size, style
// and range and compares the screen with testdata/golden/demo.txt
// (go test ./cmd/termetry -update rewrites it).
func TestDemoGolden(t *testing.T) {
	local := time.Local
	time.Local = time.UTC
	defer func() { time.Local = local }()
	path, err := filepath.Abs(filepath.Join("..", "..", "testdata", "golden", "demo.txt"))
	if err != nil {
		t.Fatal(err)
	}
	isolate(t)
	_, m := demoModel(t)
	got := screen(m)
	if *update {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./cmd/termetry -update)", err)
	}
	// A Windows checkout may have CRLF line endings.
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got != want {
		gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := range max(len(gl), len(wl)) {
			var g, w string
			if i < len(gl) {
				g = gl[i]
			}
			if i < len(wl) {
				w = wl[i]
			}
			if g != w {
				t.Fatalf("screen differs from %s at line %d:\n got: %s\nwant: %s\n(run go test ./cmd/termetry -update if the change is intended)", path, i+1, g, w)
			}
		}
	}
}

// TestDemoScreen: no demo pane shows an error, a placeholder, a loading or
// empty state, or data its widget can't show.
func TestDemoScreen(t *testing.T) {
	catalog.Use()
	isolate(t)
	dm, m := demoModel(t)
	out := screen(m)
	checkSampleScreen(t, "demo", dm, out)
	if header := strings.SplitN(out, "\n", 2)[0]; !strings.Contains(header, "›  cluster   demo ") {
		t.Errorf("the header has no demo badge: %q", header)
	}
	if strings.Contains(out, "demo data") {
		t.Error("captions don't say demo data: the header's badge does")
	}
}

// checkSampleScreen fails if a pane of sample name shows an error, a
// placeholder, a loading or empty state, or data its widget can't show, or
// isn't on screen.
func checkSampleScreen(t *testing.T, name string, dm *demoMode, out string) {
	t.Helper()
	for _, bad := range []string{"error:", "refresh failed", "not found", "can't show this data", "fill in", "loading", "no data", "no rows", "<", "isn't available", "az login"} {
		if strings.Contains(out, bad) {
			t.Errorf("a %s pane shows %q:\n%s", name, bad, out)
		}
	}
	for _, p := range dm.dash.Panes {
		if !strings.Contains(out, p.Title) {
			t.Errorf("%s: pane %q isn't on screen at %dx%d", name, p.Title, demoW, demoH)
		}
	}
}

// TestSamplesInDemo: every sample opens in demo mode and every pane of it
// shows data.
func TestSamplesInDemo(t *testing.T) {
	isolate(t)
	for _, s := range examples.Samples {
		t.Run(s.Name, func(t *testing.T) {
			dm, m := sampleModel(t, s.Name, s.YAML)
			checkSampleScreen(t, s.Name, dm, screen(m))
		})
	}
}

// TestDemoWritesNothing: opening the demo, loading every pane, an edit
// and its undo touch no file: no history, no cache, no audit log,
// no dashboard file. Everything lives in memory.
func TestDemoWritesNothing(t *testing.T) {
	dir := isolate(t)
	dm, m := demoModel(t)
	if m.RefreshEvery() != 5*time.Second {
		t.Errorf("demo refreshes every %v, want 5s", m.RefreshEvery())
	}
	// an edit (as the history panel or a reload would apply one)
	d := dm.dash.Clone()
	d.Theme = "dusk"
	raw, err := config.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := dm.hist.WriteFile(dm.path, raw); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dm.hist.SaveBytes(dm.path, raw, history.ByFile, "theme"); err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(app.ApplyMsg{Dashboard: d})
	runCmd(m, cmd)
	if m.Dashboard().Theme != "dusk" {
		t.Errorf("edit not applied: theme %q", m.Dashboard().Theme)
	}
	if raw, _ := dm.hist.ReadFile(dm.path); !bytes.Contains(raw, []byte("theme: dusk")) {
		t.Errorf("the in-memory copy wasn't edited:\n%s", raw)
	}
	press(m, "u")
	if m.Dashboard().Theme != "" {
		t.Errorf("undo: theme %q", m.Dashboard().Theme)
	}
	press(m, "U")
	if m.Dashboard().Theme != "dusk" {
		t.Errorf("redo: theme %q", m.Dashboard().Theme)
	}
	// the query editor (#181) saves to the in-memory copy
	press(m, "]")
	press(m, "e")
	title := m.Dashboard().Panes[0].Title
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	press(m, "!")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	runCmd(m, cmd)
	if got := m.Dashboard().Panes[0].Title; got != title+"!" {
		t.Errorf("the editor's save: title %q", got)
	}
	if raw, _ := dm.hist.ReadFile(dm.path); !bytes.Contains(raw, []byte("title: "+title+"!")) {
		t.Errorf("the in-memory copy wasn't edited:\n%s", raw)
	}
	press(m, "r")
	screen(m)
	if fs := files(t, dir); len(fs) > 0 {
		t.Errorf("demo wrote files: %v", fs)
	}
	// a second demo starts from the embedded file again: nothing was kept
	dm2, _ := demoModel(t)
	if dm2.dash.Theme != "" {
		t.Errorf("a new demo starts with theme %q", dm2.dash.Theme)
	}
	if _, err := os.Stat(dm.path); err == nil {
		t.Error("the demo dashboard was written to the working folder")
	}
}

// TestDemoCommand: unknown samples list what exists; extra arguments and
// bad flags are usage errors.
func TestDemoCommand(t *testing.T) {
	isolate(t)
	var out, errb bytes.Buffer
	if code := run([]string{"demo", "nope"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), `no sample named "nope"; samples: cluster`) {
		t.Errorf("unknown sample: %d %s", code, errb.String())
	}
	if code := run([]string{"demo", "a", "b"}, &out, &errb); code != 2 {
		t.Errorf("extra arguments: %d", code)
	}
	if code := run([]string{"-range", "2h", "demo"}, &out, &errb); code != 2 {
		t.Errorf("bad range: %d", code)
	}
	for _, s := range examples.Samples {
		d, err := config.Parse(s.YAML)
		if err != nil {
			t.Errorf("sample %s: %v", s.Name, err)
			continue
		}
		if len(config.Placeholders(d)) == 0 {
			t.Errorf("sample %s should use <placeholder> IDs", s.Name)
		}
	}
}
