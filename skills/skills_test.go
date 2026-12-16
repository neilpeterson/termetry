package skills_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/skills"
)

// TestFrontMatter: the skill follows the Agent Skills format: front matter
// with a name matching its folder (lowercase, hyphens) and a description
// within 1024 characters that says when to use it.
func TestFrontMatter(t *testing.T) {
	b, err := skills.FS.ReadFile("termetry/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	m := regexp.MustCompile(`(?s)^---\nname: ([a-z0-9-]+)\ndescription: ([^\n]+)\n---\n`).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("front matter:\n%s", s[:min(300, len(s))])
	}
	if m[1] != skills.Name || len(m[2]) > 1024 || !strings.Contains(m[2], "Use when") {
		t.Errorf("name %q, description %d chars: %q", m[1], len(m[2]), m[2])
	}
	if n := strings.Count(s, "\n"); n > 500 {
		t.Errorf("SKILL.md is %d lines; keep it under 500 and move detail to references/", n)
	}
}

// TestLinks: every relative link in the skill points at a file in it.
func TestLinks(t *testing.T) {
	link := regexp.MustCompile(`\]\(([^)#:]+)(#[^)]*)?\)`)
	fs.WalkDir(skills.FS, "termetry", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := skills.FS.ReadFile(p)
		for _, m := range link.FindAllStringSubmatch(string(b), -1) {
			target := filepath.ToSlash(filepath.Join(filepath.Dir(p), m[1]))
			if _, err := fs.Stat(skills.FS, target); err != nil {
				t.Errorf("%s links to %s, which isn't in the skill", p, m[1])
			}
		}
		return nil
	})
}

// TestExamples: every dashboard example in the skill validates, and none
// holds a real subscription ID (as for the user guides).
func TestExamples(t *testing.T) {
	block := regexp.MustCompile("(?s)```yaml\n(.*?)```")
	realID := regexp.MustCompile(`(?i)/subscriptions/[0-9a-f]{8}-`)
	n := 0
	fs.WalkDir(skills.FS, "termetry", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := skills.FS.ReadFile(p)
		src := strings.ReplaceAll(string(b), "\r\n", "\n")
		if realID.MatchString(src) {
			t.Errorf("%s: a real subscription ID; use <placeholders>", p)
		}
		for _, m := range block.FindAllStringSubmatch(src, -1) {
			if !strings.Contains(m[1], "panes:") {
				continue
			}
			n++
			if _, err := config.Parse([]byte(m[1]), catalog.Catalog{}); err != nil {
				t.Errorf("%s: example %q doesn't validate: %v", p, strings.SplitN(m[1], "\n", 2)[0], err)
			}
		}
		return nil
	})
	if n < 5 {
		t.Errorf("found %d examples", n)
	}
}

// TestEmbedded: the embedded skill is the folder in the repo, file for
// file.
func TestEmbedded(t *testing.T) {
	filepath.WalkDir("termetry", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		disk, _ := os.ReadFile(p)
		emb, err := skills.FS.ReadFile(filepath.ToSlash(p))
		if err != nil || string(disk) != string(emb) {
			t.Errorf("%s isn't embedded as is: %v", p, err)
		}
		return nil
	})
}
