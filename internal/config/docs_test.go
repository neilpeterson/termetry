package config_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// yamlBlock is a ```yaml code block in a markdown file.
var yamlBlock = regexp.MustCompile("(?s)```yaml\n(.*?)```")

// realID catches a subscription GUID where a <placeholder> belongs.
var realID = regexp.MustCompile(`(?i)/subscriptions/[0-9a-f]{8}-`)

// TestDocExamples: every dashboard example in the README and the user
// guides, the agent skill and the samples is valid and in the current form
// (#240: each query names its connection), and none holds a real
// subscription ID.
func TestDocExamples(t *testing.T) {
	files := []string{filepath.Join(root(t), "README.md")}
	err := filepath.WalkDir(filepath.Join(root(t), "docs", "guide"), func(p string, d os.DirEntry, err error) error {
		if err == nil && filepath.Ext(p) == ".md" {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join(root(t), "docs", "connectors.md"))
	for _, glob := range []string{"skills/termetry/*.md", "skills/termetry/references/*.md", "examples/*.yaml"} {
		fs, _ := filepath.Glob(filepath.Join(root(t), glob))
		files = append(files, fs...)
	}
	n := 0
	for _, f := range files {
		// A Windows checkout may have CRLF line endings.
		src := strings.ReplaceAll(string(mustRead(t, f)), "\r\n", "\n")
		if realID.MatchString(src) {
			t.Errorf("%s: a real subscription ID; use <placeholders>", filepath.Base(f))
		}
		blocks := []string{src}
		if filepath.Ext(f) == ".md" {
			blocks = nil
			for _, m := range yamlBlock.FindAllStringSubmatch(src, -1) {
				blocks = append(blocks, m[1])
			}
		}
		for _, b := range blocks {
			if !strings.Contains(b, "panes:") {
				continue // not a dashboard (a settings file)
			}
			n++
			if _, err := config.Parse([]byte(b), catalog.Catalog{}); err != nil {
				t.Errorf("%s: example %q doesn't validate: %v", filepath.Base(f), firstLine(b), err)
			} else if config.IsOld([]byte(b)) && !strings.HasPrefix(b, "name: old format") { // versions.md shows one on purpose
				t.Errorf("%s: example %q is in an old form: name each query's connection", filepath.Base(f), firstLine(b))
			}
		}
	}
	if n < 20 {
		t.Errorf("found %d dashboard examples; expected the README's and the guides'", n)
	}
}

func firstLine(s string) string { return strings.SplitN(s, "\n", 2)[0] }
