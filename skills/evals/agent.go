package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// An agent runs a prompt headless in a folder and reports what it did.
// Claude Code is the only one today; another agent (Codex, Copilot CLI)
// is another implementation, not a change to the cases.
type agent interface {
	// SkillsDir is where, relative to the workspace, the agent reads
	// project skills.
	SkillsDir() string
	Run(ctx context.Context, ws, prompt, model string, env []string, transcript string) (Trace, error)
}

// Trace is what a run did, read from its transcript.
type Trace struct {
	Triggered  bool     `json:"triggered"`  // the skill loaded
	References []string `json:"references"` // references/ files read
	RanCheck   bool     `json:"ran_check"`  // ran termetry check or validate
	Turns      int      `json:"turns"`
	CostUSD    float64  `json:"cost_usd"`
	Error      string   `json:"error,omitempty"` // the agent's own failure
}

// The agent works without network to data sources, so a query can't
// reach real resources; said up front so both arms read check alike.
const testEnvNote = "This is a test environment with no network access to data sources: when `termetry check` reports a connection or sign-in error for a pane whose query has real values, that's expected and not a problem with the file. Don't ask questions: you can't get answers. Where you'd ask the user for a value, leave a <placeholder>."

type claude struct{}

func (claude) SkillsDir() string { return ".claude/skills" }

func (claude) Run(ctx context.Context, ws, prompt, model string, env []string, transcript string) (Trace, error) {
	out, err := os.Create(transcript)
	if err != nil {
		return Trace{}, err
	}
	defer out.Close()
	cmd := exec.CommandContext(ctx, "claude", "-p", prompt,
		"--model", model,
		"--output-format", "stream-json", "--verbose",
		"--no-session-persistence",
		"--permission-mode", "dontAsk",
		"--allowedTools", "Read Write Edit Glob Grep Skill Bash(termetry:*)",
		"--strict-mcp-config",
		"--max-turns", "30",
		"--max-budget-usd", "1",
		"--append-system-prompt", testEnvNote,
	)
	cmd.Dir = ws
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = out
	runErr := cmd.Run()
	out.Close()
	t, err := readClaude(transcript)
	if err != nil {
		return t, err
	}
	if runErr != nil && t.Error == "" {
		t.Error = runErr.Error()
	}
	return t, nil
}

// readClaude reads a stream-json transcript.
func readClaude(path string) (Trace, error) {
	f, err := os.Open(path)
	if err != nil {
		return Trace{}, err
	}
	defer f.Close()
	var t Trace
	refs := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m struct {
			Type    string  `json:"type"`
			Subtype string  `json:"subtype"`
			Turns   int     `json:"num_turns"`
			Cost    float64 `json:"total_cost_usd"`
			IsError bool    `json:"is_error"`
			Message struct {
				Content []struct {
					Type  string `json:"type"`
					Name  string `json:"name"`
					Input struct {
						Skill    string `json:"skill"`
						FilePath string `json:"file_path"`
						Command  string `json:"command"`
					} `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch m.Type {
		case "assistant":
			for _, c := range m.Message.Content {
				if c.Type != "tool_use" {
					continue
				}
				in := c.Input
				switch c.Name {
				case "Skill":
					if in.Skill == "termetry" || strings.HasSuffix(in.Skill, ":termetry") {
						t.Triggered = true
					}
				case "Read":
					p := filepath.ToSlash(in.FilePath)
					if strings.Contains(p, "/termetry/SKILL.md") {
						t.Triggered = true
					}
					if i := strings.Index(p, "/termetry/references/"); i >= 0 {
						refs[p[i+len("/termetry/references/"):]] = true
					}
				case "Bash":
					if strings.Contains(in.Command, "termetry check") || strings.Contains(in.Command, "termetry validate") {
						t.RanCheck = true
					}
				}
			}
		case "result":
			t.Turns, t.CostUSD = m.Turns, m.Cost
			if m.IsError {
				t.Error = m.Subtype
			}
		}
	}
	for r := range refs {
		t.References = append(t.References, r)
	}
	return t, sc.Err()
}
