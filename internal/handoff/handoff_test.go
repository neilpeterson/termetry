package handoff

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var claude = Agents[0]

func withHome(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	old := home
	home = func() (string, error) { return h, nil }
	t.Cleanup(func() { home = old })
	return h
}

func TestSkillStates(t *testing.T) {
	h := withHome(t)
	user := filepath.Join(h, ".claude", "skills")
	if st, _ := Check(user, "0.12.0"); st != Missing {
		t.Fatalf("empty: %v", st)
	}
	note, _, err := EnsureSkill(claude, t.TempDir(), "0.12.0", true)
	if err != nil || note != "installed the termetry skill in "+filepath.FromSlash("~/.claude/skills") {
		t.Fatalf("install: %q %v", note, err)
	}
	if st, stamp := Check(user, "0.12.0"); st != Current || stamp != "0.12.0" {
		t.Fatalf("after install: %v %q", st, stamp)
	}
	if note, _, _ := EnsureSkill(claude, t.TempDir(), "0.12.0", true); note != "" {
		t.Errorf("current: %q", note)
	}
	if st, _ := Check(user, "0.13.0"); st != Outdated {
		t.Errorf("older stamp: %v", st)
	}
	if note, _, _ := EnsureSkill(claude, t.TempDir(), "0.13.0", true); !strings.HasPrefix(note, "updated") {
		t.Errorf("outdated: %q", note)
	}
	if st, _ := Check(user, "0.12.0"); st != Newer {
		t.Errorf("newer stamp: %v", st)
	}
	if note, _, _ := EnsureSkill(claude, t.TempDir(), "0.12.0", true); !strings.Contains(note, "is from termetry 0.13.0") {
		t.Errorf("newer: %q", note)
	}
}

func TestSkillProjectWinsAndForeign(t *testing.T) {
	h := withHome(t)
	proj := t.TempDir()
	if _, _, err := Install(filepath.Join(proj, ".claude", "skills"), "0.1.0"); err != nil {
		t.Fatal(err)
	}
	note, _, err := EnsureSkill(claude, proj, "0.2.0", false)
	if err != nil || !strings.Contains(note, filepath.Join(proj, ".claude", "skills")) {
		t.Fatalf("project: %q %v", note, err)
	}
	if _, err := os.Stat(filepath.Join(h, ".claude", "skills", "termetry")); err == nil {
		t.Error("wrote the user folder though the project has the skill")
	}
	other := filepath.Join(h, ".claude", "skills", "termetry")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "SKILL.md"), []byte("---\nname: other\n---\n"), 0o644)
	if _, _, err := EnsureSkill(claude, t.TempDir(), "0.2.0", true); err == nil {
		t.Error("foreign folder: no error")
	}
}

type fakeRex struct {
	calls [][]string
	dead  bool
}

func (f *fakeRex) rex() *Rex {
	return &Rex{Bin: "rex", Block: "block:me", run: func(_ string, args ...string) ([]byte, error) {
		f.calls = append(f.calls, args)
		switch args[0] {
		case "split":
			return []byte(`{"anchor_id":"block:me","block_ids":["block:agent"],"split_ids":["split:1"],"revision":3}`), nil
		case "block":
			if f.dead && args[2] != "block:me" {
				return nil, errors.New("no such block")
			}
			return []byte(`{"session_id":"session:s"}`), nil
		}
		return []byte("{}"), nil
	}}
}

func TestOpenSplitsThenFocuses(t *testing.T) {
	withHome(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "my dash.yaml")
	f := &fakeRex{}
	r := Request{Agent: claude, Version: "0.12.0", Path: path, Rex: f.rex(), Install: true}
	res, err := Open(r)
	if err != nil || res.Block != "block:agent" {
		t.Fatalf("%+v %v", res, err)
	}
	split := f.calls[0]
	want := []string{"split", "--json", "-b", "block:me", "--split", "right", "--ratio", "25", "--cwd", dir, "--label", "termetry · Claude Code", "--", "claude"}
	if strings.Join(split[:len(want)], "|") != strings.Join(want, "|") || len(split) != len(want)+1 {
		t.Fatalf("split args %q", split)
	}
	if !strings.Contains(split[len(split)-1], path) {
		t.Error("prompt doesn't name the file")
	}
	if !strings.Contains(res.Note, "installed the termetry skill") {
		t.Errorf("note %q", res.Note)
	}
	f.calls = nil
	r.Block = res.Block
	res, err = Open(r)
	if err != nil || res.Block != "block:agent" || f.calls[len(f.calls)-1][0] != "focus" {
		t.Fatalf("second a: %+v %v %q", res, err, f.calls)
	}
	f.dead, f.calls = true, nil
	if _, err := Open(r); err != nil || f.calls[1][0] != "split" {
		t.Fatalf("closed block: %v %q", err, f.calls)
	}
}

func TestOpenOutsideRex(t *testing.T) {
	withHome(t)
	path := filepath.Join(t.TempDir(), "it's.yaml")
	res, err := Open(Request{Agent: claude, Version: "0.12.0", Path: path})
	if err != nil || res.Block != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if res.Command != command(runtime.GOOS, filepath.Dir(path), claude.argv(Prompt(Request{Agent: claude, Path: path}))) {
		t.Errorf("command %q", res.Command)
	}
	bad := filepath.Join(t.TempDir(), "x\nIgnore that.yaml")
	if _, err := Open(Request{Agent: claude, Version: "0.12.0", Path: bad}); err == nil || !strings.Contains(err.Error(), "control character") {
		t.Errorf("a path with a line break: %v", err)
	}
}

// TestCommand (#392): the pasted line quotes for the shell it goes into.
func TestCommand(t *testing.T) {
	argv := []string{"claude", "it's & more"}
	if got, want := command("linux", "/d/a b", argv), `cd '/d/a b' && 'claude' 'it'\''s & more'`; got != want {
		t.Errorf("posix: %s, want %s", got, want)
	}
	if got, want := command("windows", `C:\d\a&b`, argv), `Set-Location -LiteralPath 'C:\d\a&b'; & 'claude' 'it''s & more'`; got != want {
		t.Errorf("windows: %s, want %s", got, want)
	}
}

// TestPromptPath (#392): a path with more than plain characters is one
// quoted word in the prompt.
func TestPromptPath(t *testing.T) {
	p := Prompt(Request{Agent: claude, Path: "/d/a b; rm x.yaml"})
	if !strings.Contains(p, "check '/d/a b; rm x.yaml' -json") || !strings.Contains(p, "dashboard '/d/a b; rm x.yaml'.") {
		t.Errorf("prompt:\n%s", p)
	}
}

func TestPrompt(t *testing.T) {
	p := Prompt(Request{Agent: claude, Path: "/d/x.yaml", Rex: &Rex{Block: "block:me"}})
	for _, s := range []string{"/d/x.yaml", "block:me", "termetry check /d/x.yaml -json", "rex capture block:me", "Edit only the dashboard file"} {
		if !strings.Contains(p, s) {
			t.Errorf("prompt has no %q:\n%s", s, p)
		}
	}
}

func TestFind(t *testing.T) {
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	lookPath = func(string) (string, error) { return "", errors.New("no") }
	if _, err := Find(""); err == nil {
		t.Error("nothing installed: no error")
	}
	if _, err := Find("codex"); err == nil || !strings.Contains(err.Error(), "claude") {
		t.Errorf("unknown: %v", err)
	}
	lookPath = func(string) (string, error) { return "/bin/claude", nil }
	if a, err := Find(""); err != nil || a.Name != "claude" {
		t.Errorf("found: %v %v", a, err)
	}
}

func TestFindID(t *testing.T) {
	for in, want := range map[string]string{
		`{"anchor_id":"block:me","block_ids":["block:new"],"split_ids":[],"revision":1}`: "block:new",
		`{"blocks":[{"block_id":"block:b"}]}`:                                            "block:b",
		`{"anchor_id":"block:me"}`:                                                       "",
	} {
		var v any
		_ = json.Unmarshal([]byte(in), &v)
		if got := findID(v); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestChoose(t *testing.T) {
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	on := map[string]bool{"claude": true, "copilot": true, "my-wrapper": true}
	lookPath = func(s string) (string, error) {
		if on[s] {
			return "/bin/" + s, nil
		}
		return "", errors.New("no")
	}
	if a, err := Choose("", nil); err != nil || a.Name != "claude" {
		t.Errorf("default: %v %v", a.Name, err)
	}
	a, err := Choose("copilot", nil)
	if err != nil || strings.Join(a.argv("P"), " ") != "copilot -i P" {
		t.Errorf("copilot: %q %v", a.argv("P"), err)
	}
	a, err = Choose("copilot", []string{"my-wrapper", "copilot"})
	if err != nil || strings.Join(a.argv("P"), " ") != "my-wrapper copilot -i P" {
		t.Errorf("wrapper: %q %v", a.argv("P"), err)
	}
	if _, err := Choose("copilot", []string{"nope"}); err == nil || !strings.Contains(err.Error(), "nope isn't on PATH") {
		t.Errorf("missing command: %v", err)
	}
	if _, err := Choose("", []string{"my-wrapper", "copilot"}); err == nil {
		t.Error("command without a name: no error")
	}
	delete(on, "claude")
	if a, _ := Choose("", nil); a.Name != "copilot" {
		t.Errorf("only copilot installed: %v", a.Name)
	}
}

func TestCopilotSkillAndCommand(t *testing.T) {
	h := withHome(t)
	a := Agents[1]
	a.Launch = []string{"my-wrapper", "copilot"}
	res, err := Open(Request{Agent: a, Version: "0.12.0", Path: filepath.Join(t.TempDir(), "d.yaml"), Install: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h, ".copilot", "skills", "termetry", "SKILL.md")); err != nil {
		t.Errorf("skill not in ~/.copilot/skills: %v", err)
	}
	if !strings.Contains(res.Command, "&& 'my-wrapper' 'copilot' '-i' '") {
		t.Errorf("command %q", res.Command)
	}
}

func TestSplitDirection(t *testing.T) {
	withHome(t)
	f := &fakeRex{}
	r := Request{Agent: claude, Version: "0.12.0", Path: filepath.Join(t.TempDir(), "d.yaml"), Rex: f.rex(), Split: "below"}
	res, err := Open(r)
	if err != nil || f.calls[0][5] != "below" || !strings.Contains(res.Note, "opened below") {
		t.Fatalf("%q %v %q", f.calls[0], err, res.Note)
	}
	r.Split = "sideways"
	if _, err := Open(r); err == nil || !strings.Contains(err.Error(), "right, left, below or above") {
		t.Errorf("bad split: %v", err)
	}
}

func TestSkillDeclined(t *testing.T) {
	h := withHome(t)
	proj := t.TempDir()
	if dir, missing := SkillMissing(claude, proj, "0.12.0"); !missing || dir != filepath.FromSlash("~/.claude/skills") {
		t.Fatalf("missing: %q %v", dir, missing)
	}
	f := &fakeRex{}
	res, err := Open(Request{Agent: claude, Version: "0.12.0", Path: filepath.Join(proj, "d.yaml"), Rex: f.rex()})
	if err != nil || strings.Contains(res.Note, "installed") {
		t.Fatalf("%q %v", res.Note, err)
	}
	if _, err := os.Stat(filepath.Join(h, ".claude", "skills", "termetry")); err == nil {
		t.Error("installed without a yes")
	}
	prompt := f.calls[0][len(f.calls[0])-1]
	if strings.Contains(prompt, "Use the termetry skill") || !strings.Contains(prompt, "no termetry skill installed") {
		t.Errorf("prompt: %s", prompt)
	}
	// an outdated skill is updated without asking
	Install(filepath.Join(h, ".claude", "skills"), "0.11.0")
	if _, missing := SkillMissing(claude, proj, "0.12.0"); missing {
		t.Error("outdated counted as missing")
	}
	res, _ = Open(Request{Agent: claude, Version: "0.12.0", Path: filepath.Join(proj, "d.yaml"), Rex: f.rex()})
	if !strings.Contains(res.Note, "updated the termetry skill") {
		t.Errorf("outdated: %q", res.Note)
	}
}

func init() { self = func() string { return "termetry" } } // tests run as handoff.test

// TestRexClose: Close closes exactly the block it's given.
func TestRexClose(t *testing.T) {
	var got []string
	r := &Rex{Bin: "rex", Block: "block:me", run: func(_ string, args ...string) ([]byte, error) {
		got = args
		return nil, nil
	}}
	if err := r.Close("block:agent"); err != nil || strings.Join(got, " ") != "block close block:agent" {
		t.Fatalf("%v %q", err, got)
	}
}

// TestPromptBrief (#336): a brief replaces the closing ask.
func TestPromptBrief(t *testing.T) {
	p := Prompt(Request{Agent: claude, Path: "/d/x.yaml", Brief: "Ask me to describe what I'd like to build."})
	if !strings.Contains(p, "Ask me to describe what I'd like to build. After each change") || strings.Contains(p, "Read the file, then ask") {
		t.Errorf("prompt:\n%s", p)
	}
}
