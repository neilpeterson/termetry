package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestAgentAsksBeforeInstall: a, with no skill installed, asks in a popup
// and takes no other key until it's answered; the answer isn't asked again.
// The commands aren't run, so nothing is installed or started.
func TestAgentAsksBeforeInstall(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows' home
	t.Setenv("REX_BLOCK", "")
	t.Setenv("PATH", bin)
	exe := "claude"
	if runtime.GOOS == "windows" {
		exe += ".exe" // found by its extension there
	}
	os.WriteFile(filepath.Join(bin, exe), []byte("#!/bin/sh\n"), 0o755)
	m := newModel(t, 160, 50, 4)
	m.o.Path = filepath.Join(t.TempDir(), "d.yaml")
	press := func(k string) tea.Cmd {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		return cmd
	}
	if cmd := press("a"); cmd != nil || m.ask == nil {
		t.Fatalf("a: no question (cmd %v)", cmd != nil)
	}
	if out := plain(m); !strings.Contains(out, "install the termetry skill?") || !strings.Contains(out, filepath.FromSlash("~/.claude/skills")) {
		t.Errorf("header:\n%s", out)
	}
	if cmd := press("t"); cmd != nil || m.ask == nil {
		t.Error("another key got past the question")
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil || m.ask != nil {
		t.Fatal("esc: didn't cancel, or started the agent")
	}
	if cmd := press("a"); cmd != nil || m.ask == nil {
		t.Fatal("a after cancel: didn't ask again")
	}
	if cmd := press("n"); cmd == nil || m.ask != nil {
		t.Fatal("n: the agent didn't start")
	}
	if cmd := press("a"); cmd == nil || m.ask != nil {
		t.Error("asked twice in a session")
	}
}
