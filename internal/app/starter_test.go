package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// TestSampleBadge (#336): the header says sample data while a pane reads a
// demo connection, and not once none does.
func TestSampleBadge(t *testing.T) {
	m := newModel(t, 160, 50, 1)
	d, err := config.Parse([]byte("name: s\nconnections:\n  sample:\n    type: demo\npanes:\n  - title: r\n    type: line\n    query:\n      connection: sample\n      kind: logs\n      kql: T | summarize count() by bin(TimeGenerated, _grain)\n"), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	m.dash = d
	if m.badge() != sampleBadge {
		t.Errorf("no sample data badge: %q", m.badge())
	}
	d.Connections["sample"] = config.Connection{Type: "azure"}
	if m.badge() != "" {
		t.Errorf("badge on a real connection: %q", m.badge())
	}
}

// TestStartAgentOutsideRex (#336): a new dashboard outside Rex says how to
// start the agent; nothing opens.
func TestStartAgentOutsideRex(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("REX_BLOCK", "")
	t.Setenv("PATH", bin)
	exe := "claude"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	os.WriteFile(filepath.Join(bin, exe), []byte("#!/bin/sh\n"), 0o755)
	m := newModel(t, 160, 50, 1)
	m.o.Path = filepath.Join(t.TempDir(), "d.yaml")
	m.o.StartAgent = true
	m.Init()
	if m.note != "press a to build it with Claude Code" || m.ask != nil {
		t.Errorf("note %q, ask %v", m.note, m.ask != nil)
	}
}

// TestQuitClosesAgent (#336): q closes the agent block termetry opened in
// Rex, and only that one, then quits.
func TestQuitClosesAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake rex is a shell script")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755)
	t.Setenv("PATH", bin)
	t.Setenv("REX_BLOCK", "block:me")
	m := newModel(t, 160, 50, 1)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q didn't quit")
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Errorf("closed with no agent open: %q", b)
	}
	m.agentBlock = "block:agent"
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}); cmd == nil {
		t.Fatal("q didn't quit")
	}
	if b, _ := os.ReadFile(log); strings.TrimSpace(string(b)) != "block close block:agent" {
		t.Errorf("rex got %q", b)
	}
}
