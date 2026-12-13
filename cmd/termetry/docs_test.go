package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
)

// TestCommandsDocumented: every command and flag in termetry -h and termetry new
// -h is in docs/guide/commands.md.
func TestCommandsDocumented(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "guide", "commands.md"))
	if err != nil {
		t.Fatal(err)
	}
	guide := string(b)
	var out, errb bytes.Buffer
	run([]string{"-h"}, &out, &errb)
	run([]string{"check", "-h"}, &out, &errb)             // -json, -strict
	run([]string{"skills", "install", "-h"}, &out, &errb) // -dir
	help := out.String() + errb.String()
	for _, sec := range commandHelp {
		for _, r := range sec.rows {
			if !strings.Contains(help, "\n  "+r.name+" ") || !strings.Contains(guide, "`termetry "+r.name) {
				t.Errorf("termetry %s: not in -h, or docs/guide/commands.md doesn't list it", r.name)
			}
		}
	}
	flags := regexp.MustCompile(`(?m)^  (-\w+)`).FindAllStringSubmatch(help, -1)
	if len(flags) < 5 || !strings.Contains(help, "  -json") {
		t.Fatalf("flags not found in -h:\n%s", help)
	}
	for _, m := range flags {
		if !strings.Contains(guide, "`"+m[1]+"`") {
			t.Errorf("docs/guide/commands.md doesn't list the %s flag", m[1])
		}
	}
}

// TestWidgetTypeDocs: every widget type in the catalog has a page in
// docs/guide/panes (<name>.md, headed # `<name>` panes) with a
// whole-dashboard example (type: <name>).
func TestWidgetTypeDocs(t *testing.T) {
	for _, k := range catalog.Types() {
		b, err := os.ReadFile(filepath.Join("..", "..", "docs", "guide", "panes", k.Name+".md"))
		if err != nil {
			t.Errorf("no guide page for %s: %v", k.Name, err)
			continue
		}
		doc := strings.ReplaceAll(string(b), "\r\n", "\n")
		if !strings.HasPrefix(doc, "# `"+k.Name+"` panes\n") {
			t.Errorf("docs/guide/panes/%s.md isn't headed # `%s` panes", k.Name, k.Name)
		}
		if !strings.Contains(doc, "```yaml\n") || !strings.Contains(doc, "type: "+k.Name+"\n") {
			t.Errorf("docs/guide/panes/%s.md has no whole-dashboard example (type: %s)", k.Name, k.Name)
		}
	}
}
