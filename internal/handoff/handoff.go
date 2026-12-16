// Package handoff starts the user's own coding agent beside an open
// dashboard (#337, prototype). termetry has no agent of its own (#161): this
// only makes sure the agent has the termetry skill, opens it in a terminal
// split next to termetry with a prompt, and remembers where it went. The
// agent runs with its own permissions; nothing here skips its approval
// prompts or hands it a credential.
package handoff

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

// Agent is a coding agent termetry knows how to start.
type Agent struct {
	Name    string // -agent value
	Display string // in messages
	Command string // on PATH
	// PromptArgs come before the prompt on its command line (Copilot's -i
	// starts an interactive session with it).
	PromptArgs []string
	// Launch, when set, starts it instead of Command (settings.yaml's
	// coding_agent.command, such as a wrapper: [my-wrapper, copilot]).
	Launch []string
	// Skills are the folders it reads skills from, the project's (relative
	// to the dashboard's folder) and the user's (~ is the home folder).
	ProjectSkills, UserSkills string
}

// Agents is every agent termetry can start, in the order one is picked when
// none is named.
var Agents = []Agent{
	{Name: "claude", Display: "Claude Code", Command: "claude", ProjectSkills: ".claude/skills", UserSkills: "~/.claude/skills"},
	{Name: "copilot", Display: "GitHub Copilot", Command: "copilot", PromptArgs: []string{"-i"}, ProjectSkills: ".github/skills", UserSkills: "~/.copilot/skills"},
}

// Choose picks the agent settings.yaml names (name "" = the first one
// installed, Claude Code first) and, with a command, how to start it.
func Choose(name string, command []string) (Agent, error) {
	if name == "" && len(command) > 0 {
		return Agent{}, fmt.Errorf("coding_agent.command needs coding_agent.name: one of %s", names(false))
	}
	a, err := Find(name)
	if err != nil {
		return a, err
	}
	if len(command) > 0 {
		a.Launch = command
	}
	if _, err := lookPath(a.argv("")[0]); err != nil {
		return a, fmt.Errorf("can't start %s: %s isn't on PATH", a.Display, a.argv("")[0])
	}
	return a, nil
}

// argv is the command line that starts the agent with a prompt.
func (a Agent) argv(prompt string) []string {
	cmd := []string{a.Command}
	if len(a.Launch) > 0 {
		cmd = append([]string{}, a.Launch...)
	}
	return append(append(cmd, a.PromptArgs...), prompt)
}

// lookPath is exec.LookPath, swapped in tests.
var lookPath = exec.LookPath

// Find returns the named agent, or with name "" the first one installed.
func Find(name string) (Agent, error) {
	for _, a := range Agents {
		if name == "" {
			if _, err := lookPath(a.Command); err == nil {
				return a, nil
			}
			continue
		}
		if a.Name == name {
			return a, nil
		}
	}
	if name == "" {
		return Agent{}, fmt.Errorf("no coding agent found: install %s", names(true))
	}
	return Agent{}, fmt.Errorf("unknown agent %q: one of %s", name, names(false))
}

func names(display bool) string {
	var s []string
	for _, a := range Agents {
		if display {
			s = append(s, a.Display)
		} else {
			s = append(s, a.Name)
		}
	}
	return strings.Join(s, ", ")
}

// Request is one hand-off.
type Request struct {
	Brief   string // what the agent is asked to do first; empty: read the file and ask what to change
	Agent   Agent
	Version string // termetry's, for the skill's stamp
	Path    string // the dashboard file
	Rex     *Rex   // nil outside Rex
	Split   string // right (default), left, below or above
	// Install says the user agreed to install a missing skill; without it
	// the agent opens without one. An outdated skill is always updated.
	Install  bool
	hasSkill bool // for the prompt
	// Block is the block an earlier hand-off opened ("" = none): if it's
	// still there it's focused instead of opening another.
	Block string
}

// Result is what happened.
type Result struct {
	Note    string // one line for the header
	Block   string // the agent's Rex block, to remember
	Command string // outside Rex: the line to run in another terminal
}

// Open checks the skill, then focuses the agent's block if it's still open,
// or splits a new one beside termetry with the prompt.
func Open(r Request) (Result, error) {
	if r.Rex != nil && r.Block != "" && r.Rex.Alive(r.Block) {
		if err := r.Rex.Focus(r.Block); err != nil {
			return Result{}, err
		}
		return Result{Note: "back to " + r.Agent.Display + " (a)", Block: r.Block}, nil
	}
	split, err := Direction(r.Split)
	if err != nil {
		return Result{}, err
	}
	path, err := filepath.Abs(r.Path)
	if err != nil {
		return Result{}, err
	}
	if strings.ContainsFunc(path, unicode.IsControl) { // #392: it goes into the agent's prompt and a command line
		return Result{}, fmt.Errorf("the dashboard's path has a control character: rename it to open %s", r.Agent.Display)
	}
	r.Path = path
	skill, has, err := EnsureSkill(r.Agent, filepath.Dir(path), r.Version, r.Install)
	if err != nil {
		return Result{}, err
	}
	r.hasSkill = has
	argv := r.Agent.argv(Prompt(r))
	if r.Rex == nil {
		cmd := command(runtime.GOOS, filepath.Dir(path), argv)
		return Result{Note: join(skill, "not in Rex: start "+r.Agent.Display+" in another terminal"), Command: cmd}, nil
	}
	block, err := r.Rex.Split(filepath.Dir(path), "termetry · "+r.Agent.Display, split, argv)
	if err != nil {
		return Result{}, err
	}
	return Result{Note: join(skill, r.Agent.Display+" opened "+map[string]string{"right": "on the right", "left": "on the left", "below": "below", "above": "above"}[split]+"; a comes back to it"), Block: block}, nil
}

// Direction checks coding_agent.split: "" is right.
func Direction(s string) (string, error) {
	switch s {
	case "":
		return "right", nil
	case "right", "left", "below", "above":
		return s, nil
	}
	return "", fmt.Errorf("coding_agent.split is %q: right, left, below or above", s)
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// command is the line that starts argv in dir, for the shell a user pastes
// it into (#392): a POSIX shell, or on Windows PowerShell (Windows
// Terminal's default), whose single quotes take everything literally but a
// doubled '.
func command(goos, dir string, argv []string) string {
	if goos == "windows" {
		q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		parts := make([]string, len(argv))
		for i, s := range argv {
			parts[i] = q(s)
		}
		return "Set-Location -LiteralPath " + q(dir) + "; & " + strings.Join(parts, " ")
	}
	parts := make([]string, len(argv))
	for i, s := range argv {
		parts[i] = shellQuote(s)
	}
	return "cd " + shellQuote(dir) + " && " + strings.Join(parts, " ")
}
