package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// TestSettingsCommand (#339): settings shows the file and what it sets,
// with notes for keys termetry doesn't know; with no file it says how to
// make one.
func TestSettingsCommand(t *testing.T) {
	isolate(t)
	cmd := func(want int, args ...string) (string, string) {
		t.Helper()
		var out, errb bytes.Buffer
		if code := run(append([]string{"settings"}, args...), &out, &errb); code != want {
			t.Fatalf("settings %v: exit %d, want %d: %s", args, code, want, errb.String())
		}
		return out.String(), errb.String()
	}
	if out, _ := cmd(0); !strings.Contains(out, "Not created yet: termetry settings edit makes one.") {
		t.Errorf("no file: %q", out)
	}
	os.MkdirAll(config.ConfigDir(), 0o755)
	os.WriteFile(config.SettingsPath(), []byte("connections:\n  prom:\n    type: prometheus\n    url: https://prom.example\ncoding_agent:\n  name: copilot\n  command:\n    - agency\n    - copilot\n  split: below\nfuture: 1\n"), 0o644)
	out, _ := cmd(0)
	for _, want := range []string{"connections   prom prometheus", "dashboards    none", "coding agent  copilot started with agency copilot, opens below", "future: isn't a setting this termetry knows"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	os.WriteFile(config.SettingsPath(), []byte("coding_agent:\n  nmae: x\n"), 0o644)
	if _, errs := cmd(1); !strings.Contains(errs, "nmae") {
		t.Errorf("bad file: %q", errs)
	}
	cmd(2, "nope")
}

// TestSettingsEdit (#339): edit writes the commented starter when there's
// no file, opens the editor, checks the file after, and asks to edit again
// when it doesn't load.
func TestSettingsEdit(t *testing.T) {
	isolate(t)
	var opened int
	fresh := true // the first run starts with no file
	edits := []string{"coding_agent:\n  nmae: x\n", "coding_agent:\n  name: claude\n"}
	oldEd, oldAns := openEditor, stdinAnswer
	t.Cleanup(func() { openEditor, stdinAnswer = oldEd, oldAns })
	openEditor = func(path string) error {
		if opened == 0 && fresh {
			b, _ := os.ReadFile(path)
			if string(b) != settingsStarter {
				t.Errorf("starter not written: %q", b)
			}
		}
		os.WriteFile(path, []byte(edits[opened]), 0o644)
		opened++
		return nil
	}
	stdinAnswer = func() (string, bool) { return "", true } // enter: yes
	var out, errb bytes.Buffer
	if code := run([]string{"settings", "edit"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if opened != 2 || !strings.Contains(out.String(), "created") || !strings.Contains(out.String(), "loads") || !strings.Contains(errb.String(), "Edit it again? [Y/n]") {
		t.Errorf("opened %d\nout %q\nerr %q", opened, out.String(), errb.String())
	}
	// a no stops with the error
	opened, fresh = 0, false
	edits = []string{"coding_agent:\n  nmae: x\n"}
	stdinAnswer = func() (string, bool) { return "n", true }
	if code := run([]string{"settings", "edit"}, &out, &errb); code != 1 || opened != 1 {
		t.Errorf("no: exit %d, opened %d", code, opened)
	}
}

// TestSettingsStarterLoads: the starter file, all comments, loads clean.
func TestSettingsStarterLoads(t *testing.T) {
	isolate(t)
	os.MkdirAll(config.ConfigDir(), 0o755)
	os.WriteFile(config.SettingsPath(), []byte(settingsStarter), 0o644)
	if s, err := config.LoadSettings(catalog.Catalog{}); err != nil || len(s.Notes) != 0 {
		t.Fatalf("%v %q", err, s.Notes)
	}
}

// TestSettingsDelete (#339): delete asks first (no keeps the file), -y
// doesn't, a missing file is fine, and without a terminal it won't guess.
func TestSettingsDelete(t *testing.T) {
	isolate(t)
	oldAns := stdinAnswer
	t.Cleanup(func() { stdinAnswer = oldAns })
	write := func() {
		os.MkdirAll(config.ConfigDir(), 0o755)
		os.WriteFile(config.SettingsPath(), []byte("dashboards: []\n"), 0o644)
	}
	del := func(want int, args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if code := run(append([]string{"settings", "delete"}, args...), &out, &errb); code != want {
			t.Fatalf("delete %v: exit %d, want %d: %s", args, code, want, errb.String())
		}
		return out.String() + errb.String()
	}
	exists := func() bool { _, err := os.Stat(config.SettingsPath()); return err == nil }
	write()
	stdinAnswer = func() (string, bool) { return "", true } // enter: no
	if out := del(0); !strings.Contains(out, "[y/N]") || !strings.Contains(out, "not deleted") || !exists() {
		t.Errorf("enter: %q, exists %v", out, exists())
	}
	stdinAnswer = func() (string, bool) { return "", false } // no terminal
	if out := del(1); !strings.Contains(out, "-y deletes it without asking") || !exists() {
		t.Errorf("no terminal: %q", out)
	}
	stdinAnswer = func() (string, bool) { return "y", true }
	if out := del(0); !strings.Contains(out, "deleted") || exists() {
		t.Errorf("y: %q, exists %v", out, exists())
	}
	if out := del(0); !strings.Contains(out, "nothing to delete") {
		t.Errorf("missing: %q", out)
	}
	write()
	stdinAnswer = func() (string, bool) { t.Error("-y asked"); return "", false }
	if del(0, "-y"); exists() {
		t.Error("-y didn't delete")
	}
	var out, errb bytes.Buffer
	if code := run([]string{"settings", "delete", "-x"}, &out, &errb); code != 2 {
		t.Errorf("bad flag: exit %d", code)
	}
}
