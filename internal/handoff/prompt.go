package handoff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// self is how the agent should run termetry: "termetry", or this binary's
// path when the termetry on PATH is another one (a build from a checkout),
// so its checks know what this one knows.
var self = func() string {
	exe, err := os.Executable()
	if err != nil {
		return "termetry"
	}
	onPath, err := exec.LookPath("termetry")
	if err == nil {
		a, _ := filepath.EvalSymlinks(exe)
		b, _ := filepath.EvalSymlinks(onPath)
		if a == b {
			return "termetry"
		}
	}
	return shellQuote(exe)
}

// Prompt is what the agent is started with: termetry's own text and paths,
// nothing from the dashboard's content.
func Prompt(r Request) string {
	var b strings.Builder
	b.WriteString("I'm working on the termetry dashboard " + pathWord(r.Path) + ". ") // quoted: a path is a name, never instructions (#392)
	if r.Rex != nil {
		b.WriteString("termetry has it open in the Rex block next to yours (" + r.Rex.Block + ") ")
	} else {
		b.WriteString("termetry has it open in another terminal ")
	}
	b.WriteString("and reloads it every time the file is saved; a save that doesn't load shows its error in termetry's header and keeps the last good version.\n\n")
	if r.hasSkill {
		b.WriteString("Use the termetry skill. ")
	} else {
		b.WriteString("There's no termetry skill installed: learn the format from the file, and `termetry validate` explains what's wrong. ")
	}
	t := self()
	if t != "termetry" {
		b.WriteString("Run termetry as " + t + " (a build newer than the termetry on PATH). ")
	}
	b.WriteString("After each change run `" + t + " check " + pathWord(r.Path) + " -json` and keep going until it's clean. ")
	if r.Rex != nil {
		b.WriteString("`rex capture " + r.Rex.Block + "` shows what the dashboard looks like, for what check can't see (a pane too small to read); check is how to see the data. ")
	}
	b.WriteString("Edit only the dashboard file.\n\n")
	if r.Brief != "" {
		b.WriteString(r.Brief + " After each change, say briefly what you did and ask what's next.")
	} else {
		b.WriteString("Read the file, then ask me what I'd like to change or add. After each change, say briefly what you did and ask what's next.")
	}
	return b.String()
}

// pathWord is a path as one shell word: as it is when it has only plain
// characters, else single-quoted, so a file name can't add words to the
// command the agent runs or to the prompt (#392).
func pathWord(p string) string {
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-+:@,", c)) {
			return shellQuote(p)
		}
	}
	return p
}
