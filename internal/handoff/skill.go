package handoff

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/neilpeterson/termetry/skills"
)

// State is an installed skill's state against this termetry.
type State int

const (
	Missing  State = iota
	Current        // its stamp is this termetry's version
	Outdated       // an older stamp, or none
	Newer          // written by a later termetry
	Foreign        // a termetry folder that isn't the skill
)

func (s State) String() string {
	return [...]string{"not installed", "current", "outdated", "newer than this termetry", "not the termetry skill"}[s]
}

var stampRE = regexp.MustCompile(`(?m)^\s*termetry-version:\s*"?([^"\n]*)"?\s*$`)

// Check reports the skill's state in a skills folder, and its stamp.
func Check(dir, version string) (State, string) {
	b, err := os.ReadFile(filepath.Join(expand(dir), skills.Name, "SKILL.md"))
	if err != nil {
		if _, err := os.Stat(filepath.Join(expand(dir), skills.Name)); err == nil {
			return Foreign, ""
		}
		return Missing, ""
	}
	if !IsSkill(b) {
		return Foreign, ""
	}
	m := stampRE.FindSubmatch(b)
	if m == nil {
		return Outdated, ""
	}
	stamp := strings.TrimPrefix(string(m[1]), "v")
	switch c, ok := compare(stamp, strings.TrimPrefix(version, "v")); {
	case stamp == strings.TrimPrefix(version, "v"):
		return Current, stamp
	case ok && c > 0:
		return Newer, stamp
	default: // older, or a dev build either side: rewrite it
		return Outdated, stamp
	}
}

// SkillDir is the skills folder the agent's skill is checked in: a project
// install (in the dashboard's folder) wins if there is one; otherwise the
// user's folder, so project folders stay clean.
func SkillDir(a Agent, project string) string {
	if p := filepath.Join(project, a.ProjectSkills); exists(filepath.Join(p, skills.Name)) {
		return p
	}
	return expand(a.UserSkills)
}

// SkillMissing reports whether the agent has no termetry skill, and the
// folder it would go in (shown when asking first).
func SkillMissing(a Agent, project, version string) (string, bool) {
	dir := SkillDir(a, project)
	st, _ := Check(dir, version)
	return tilde(dir), st == Missing
}

// EnsureSkill makes sure the agent can read a current skill: an outdated
// one is updated; a missing one is installed only with install (the user
// said yes). It returns a note for the header ("" when nothing changed) and
// whether the agent has the skill.
func EnsureSkill(a Agent, project, version string, install bool) (string, bool, error) {
	note, err := ensureSkill(a, project, version, install)
	if err != nil {
		return "", false, err
	}
	st, _ := Check(SkillDir(a, project), version)
	return note, st != Missing, nil
}

func ensureSkill(a Agent, project, version string, install bool) (string, error) {
	dir := SkillDir(a, project)
	st, stamp := Check(dir, version)
	if st == Missing && !install {
		return "", nil
	}
	switch st {
	case Current:
		return "", nil
	case Newer:
		return "the skill in " + tilde(dir) + " is from termetry " + stamp, nil
	case Foreign:
		return "", fmt.Errorf("%s isn't the termetry skill: move it, or run termetry skills install -dir to put the skill elsewhere", tilde(filepath.Join(dir, skills.Name)))
	}
	if _, _, err := Install(dir, version); err != nil {
		return "", err
	}
	if st == Missing {
		return "installed the termetry skill in " + tilde(dir), nil
	}
	return "updated the termetry skill in " + tilde(dir), nil
}

// Install writes the skill to <dir>/termetry, replacing an earlier install
// whole, and stamps the version into its SKILL.md. It refuses a termetry
// folder there that isn't the skill.
func Install(dir, version string) (string, bool, error) {
	dir = expand(dir)
	dst := filepath.Join(dir, skills.Name)
	updated := false
	if _, err := os.Stat(dst); err == nil {
		b, _ := os.ReadFile(filepath.Join(dst, "SKILL.md"))
		if !IsSkill(b) {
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
			b = StampVersion(b, version)
		}
		return os.WriteFile(out, b, 0o644)
	})
	return dst, updated, err
}

// IsSkill reports whether b is a SKILL.md named termetry.
func IsSkill(b []byte) bool {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	return bytes.Contains(b, []byte("\nname: "+skills.Name+"\n"))
}

// StampVersion adds metadata with termetry's version to the front matter,
// so the installed copy says which termetry wrote it.
func StampVersion(b []byte, v string) []byte {
	const end = "\n---\n"
	if !bytes.HasPrefix(b, []byte("---\n")) {
		return b
	}
	i := bytes.Index(b[3:], []byte(end))
	if i < 0 {
		return b
	}
	i += 3
	meta := fmt.Sprintf("\nmetadata:\n  termetry-version: %q", v)
	return append(append(append([]byte{}, b[:i]...), meta...), b[i:]...)
}

// compare compares two x.y.z versions; ok is false if either isn't one.
func compare(a, b string) (int, bool) {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return 0, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1, true
			}
			return -1, true
		}
	}
	return 0, true
}

func parse(v string) ([3]int, bool) {
	var p [3]int
	f := strings.SplitN(strings.SplitN(v, "-", 2)[0], ".", 3)
	if len(f) != 3 {
		return p, false
	}
	for i, s := range f {
		n, err := strconv.Atoi(s)
		if err != nil {
			return p, false
		}
		p[i] = n
	}
	return p, true
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// home is os.UserHomeDir, swapped in tests.
var home = os.UserHomeDir

func expand(dir string) string {
	if strings.HasPrefix(dir, "~/") {
		if h, err := home(); err == nil {
			return filepath.Join(h, dir[2:])
		}
	}
	return dir
}

func tilde(p string) string {
	if h, err := home(); err == nil && strings.HasPrefix(p, h+string(filepath.Separator)) {
		return "~" + p[len(h):]
	}
	return p
}
