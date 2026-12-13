package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/neilpeterson/termetry/skills"
)

// defaultSkillsDir is where `termetry skills install` writes by default: the
// cross-agent project folder (Codex, Cursor, OpenCode and others read it).
const defaultSkillsDir = ".agents/skills"

// skillsHelp is termetry skills -h.
func skillsHelp(w io.Writer, fs *flag.FlagSet) {
	s := styleFor(w)
	writeHelp(w, s.bold("termetry skills")+" "+"· the AI agent skill", helpPage{
		usage: []helpRow{
			{"termetry skills", "", "show the skill and where agents read skills"},
			{"termetry skills install", "[-dir <dir>]", "write it to <dir>/termetry"},
		},
		sections: []helpSection{{"flags", flagRows(fs, map[string]string{"dir": "<dir>"}, "dir")}},
		examples: []string{"termetry skills install", "termetry skills install -dir .claude/skills"},
	})
}

// skillsCommand runs `termetry skills [install]` (#168).
func skillsCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		showSkills(stdout)
		return 0
	}
	fset := flag.NewFlagSet("termetry skills install", flag.ContinueOnError)
	dir := fset.String("dir", defaultSkillsDir, "the skills folder to write it into; default "+defaultSkillsDir)
	quiet(fset)
	if args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
		skillsHelp(stdout, fset)
		return 0
	}
	if args[0] != "install" {
		usageError(stderr, "termetry skills [install [-dir <dir>]]", "termetry skills")
		return 2
	}
	rest, err := parseAnywhere(fset, args[1:])
	if err != nil {
		return flagError(err, stdout, stderr, "termetry skills", func(w io.Writer) { skillsHelp(w, fset) })
	}
	if len(rest) > 0 {
		usageError(stderr, "termetry skills [install [-dir <dir>]]", "termetry skills")
		return 2
	}
	path, updated, err := installSkill(*dir)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	verb := "installed"
	if updated {
		verb = "updated"
	}
	st := styleFor(stdout)
	fmt.Fprintf(stdout, "%s%s the termetry skill %s in %s\n", st.mark("ok"), verb, st.dim("(termetry "+buildInfo().Version+")"), st.bold(path))
	if *dir == defaultSkillsDir {
		fmt.Fprintln(stdout, st.dim("Claude Code reads .claude/skills and Copilot .github/skills: use -dir for those (or ~/.claude/skills for every project)."))
	}
	return 0
}

// showSkills lists the skill's files and how to install it.
func showSkills(out io.Writer) {
	st := styleFor(out)
	fmt.Fprintf(out, "%s %s\n%s\n\n", st.bold("the termetry agent skill"), st.dim("(termetry "+buildInfo().Version+")"),
		st.dim("Teaches an AI agent the dashboard file format, KQL and pane craft, and to run\ntermetry check after each edit."))
	fmt.Fprintln(out, st.head("files"))
	fs.WalkDir(skills.FS, skills.Name, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			fmt.Fprintf(out, "  %s\n", p)
		}
		return nil
	})
	fmt.Fprintf(out, "\n%s\n", st.head("install it where your agent reads skills"))
	for _, r := range [][2]string{
		{"termetry skills install", "./.agents/skills: Codex, Cursor, OpenCode and others"},
		{"termetry skills install -dir .claude/skills", "Claude Code, this project"},
		{"termetry skills install -dir ~/.claude/skills", "Claude Code, every project"},
		{"termetry skills install -dir .github/skills", "GitHub Copilot"},
	} {
		fmt.Fprintf(out, "  %s%s%s\n", r[0], strings.Repeat(" ", 48-width(r[0])), st.dim(r[1]))
	}
	fmt.Fprintln(out, "\n"+st.dim("Run it again after upgrading termetry to update the skill."))
}

// installSkill writes the skill to dir/termetry, replacing an earlier
// install of it. A folder there that isn't the termetry skill is left alone.
// It stamps the installed version into SKILL.md's metadata.
func installSkill(dir string) (string, bool, error) {
	if strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false, err
		}
		dir = filepath.Join(home, dir[2:])
	}
	dst := filepath.Join(dir, skills.Name)
	updated := false
	if _, err := os.Stat(dst); err == nil {
		if !isTermetrySkill(filepath.Join(dst, "SKILL.md")) {
			return "", false, fmt.Errorf("%s exists and isn't the termetry skill: remove it or pick another -dir", dst)
		}
		if err := os.RemoveAll(dst); err != nil {
			return "", false, err
		}
		updated = true
	}
	err := fs.WalkDir(skills.FS, skills.Name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		b, err := skills.FS.ReadFile(p)
		if err != nil {
			return err
		}
		b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) // a Windows checkout embeds CRLF
		if p == skills.Name+"/SKILL.md" {
			b = stampVersion(b, buildInfo().Version)
		}
		return os.WriteFile(out, b, 0o644)
	})
	return dst, updated, err
}

// isTermetrySkill reports whether path is a SKILL.md named termetry.
func isTermetrySkill(path string) bool {
	b, err := os.ReadFile(path)
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	return err == nil && bytes.Contains(b, []byte("\nname: "+skills.Name+"\n"))
}

// stampVersion adds metadata with termetry's version to the front matter,
// so the installed copy says which termetry wrote it.
func stampVersion(b []byte, v string) []byte {
	const end = "\n---\n"
	i := bytes.Index(b[3:], []byte(end))
	if !bytes.HasPrefix(b, []byte("---\n")) || i < 0 {
		return b
	}
	i += 3
	meta := fmt.Sprintf("\nmetadata:\n  termetry-version: %q", v)
	return append(append(append([]byte{}, b[:i]...), meta...), b[i:]...)
}
