package main

import (
	"fmt"
	"html"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"gopkg.in/yaml.v3"
)

// guides are the guide pages' paths under docs/guide, with their text.
func guides(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "docs", "guide")
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(p) != ".md" {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = strings.ReplaceAll(string(b), "\r\n", "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestNav: the sidebar starts with the landing page, then lists every guide
// page once, and nothing else.
func TestNav(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("data", "nav.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var nav []struct {
		Pages []struct{ Path, Title string }
	}
	if err := yaml.Unmarshal(b, &nav); err != nil {
		t.Fatal(err)
	}
	listed := map[string]int{}
	for _, s := range nav {
		for _, p := range s.Pages {
			listed[p.Path]++
		}
	}
	if len(nav) == 0 || len(nav[0].Pages) == 0 || nav[0].Pages[0].Path != "/" {
		t.Error("site/data/nav.yaml doesn't start with the landing page, /")
	}
	delete(listed, "/")
	for f := range guides(t) {
		if f == "README.md" { // the index on GitHub; the site forwards it
			continue
		}
		p := path.Join("/docs", strings.TrimSuffix(strings.TrimSuffix(f, "README.md"), ".md"))
		if listed[p] != 1 {
			t.Errorf("site/data/nav.yaml lists %s %d times; want once (docs/guide/%s)", p, listed[p], f)
		}
		delete(listed, p)
	}
	for p := range listed {
		t.Errorf("site/data/nav.yaml lists %s, which isn't a guide", p)
	}
}

var (
	codeBlock = regexp.MustCompile("(?s)```.*?```")
	codeSpan  = regexp.MustCompile("`[^`\n]*`")
	mdLink    = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	heading   = regexp.MustCompile(`(?m)^#{1,6} (.+)$`)
	notAnchor = regexp.MustCompile(`[^\p{L}\p{N}_\- ]+`)
)

// anchors are the ids GitHub and the site give a page's headings.
func anchors(src string) map[string]bool {
	out := map[string]bool{}
	for _, m := range heading.FindAllStringSubmatch(codeBlock.ReplaceAllString(src, ""), -1) {
		s := notAnchor.ReplaceAllString(strings.ToLower(m[1]), "")
		out[strings.ReplaceAll(s, " ", "-")] = true
	}
	return out
}

// TestGuideLinks: every relative link in the guides and the README points at
// a file that exists and a heading it has, so it works on GitHub; the site
// turns the same links into its own.
func TestGuideLinks(t *testing.T) {
	pages := map[string]string{}
	for f, src := range guides(t) {
		pages["docs/guide/"+f] = src
	}
	b, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	pages["README.md"] = string(b)
	for f, src := range pages {
		src = codeSpan.ReplaceAllString(codeBlock.ReplaceAllString(src, ""), "")
		for _, m := range mdLink.FindAllStringSubmatch(src, -1) {
			if strings.Contains(m[1], "://") {
				continue
			}
			file, anchor, _ := strings.Cut(m[1], "#")
			target := f
			if file != "" {
				target = path.Join(path.Dir(f), file)
			}
			b, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(target)))
			if err != nil {
				t.Errorf("%s links to %s, which doesn't exist", f, m[1])
				continue
			}
			if anchor != "" && !anchors(strings.ReplaceAll(string(b), "\r\n", "\n"))[anchor] {
				t.Errorf("%s links to %s, but there's no such heading", f, m[1])
			}
		}
	}
}

// TestPicture: the landing page's picture is the whole demo dashboard, under
// its own name, beside the agent.
func TestPicture(t *testing.T) {
	catalog.Use()
	svg, err := window(examples.Cluster)
	if err != nil {
		t.Fatal(err)
	}
	d, err := config.Parse(examples.Cluster)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"<svg ", "data:image/png;base64,", ">" + d.Name + "<", ">demo<", "Claude Code"}
	for _, p := range d.Panes {
		want = append(want, ">"+html.EscapeString(p.Title)+"<")
	}
	for _, w := range want {
		if !strings.Contains(string(svg), w) {
			t.Errorf("the landing page's picture has no %s", w)
		}
	}

	// no empty rows under the last pane
	s, err := drawWhole(d, dashCols)
	if err != nil {
		t.Fatal(err)
	}
	if _, end := s.Rows(false); end != s.H {
		t.Errorf("the picture has %d empty rows under the dashboard", s.H-end)
	}
}

// TestPictureAgent: every line the agent adds is a line of the demo, and its
// termetry check counts the demo's panes.
func TestPictureAgent(t *testing.T) {
	lines := map[string]bool{}
	for _, l := range strings.Split(strings.ReplaceAll(string(examples.Cluster), "\r\n", "\n"), "\n") {
		lines[l] = true
	}
	for _, e := range edits {
		for _, l := range e.lines {
			if !lines[l] {
				t.Errorf("the agent adds %q, which isn't a line of examples/cluster.yaml", l)
			}
		}
	}
	d, err := config.Parse(examples.Cluster)
	if err != nil {
		t.Fatal(err)
	}
	got := agentPane(len(d.Panes), 60).Plain()
	if want := fmt.Sprintf("%d ok, 0 warnings, 0 errors", len(d.Panes)); !strings.Contains(got, want) {
		t.Errorf("the agent's termetry check doesn't say %q:\n%s", want, got)
	}
}

// TestGuideExamples: the examples' names differ, as their pictures' names
// must, and the names the pictures special-case are real.
func TestGuideExamples(t *testing.T) {
	exs, err := guideExamples("..")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ex := range exs {
		seen[ex.slug] = true
	}
	for s := range noPicture {
		if !seen[s] {
			t.Errorf("noPicture has %q, which no guide example is named", s)
		}
	}
	for s := range wide {
		if !seen[s] {
			t.Errorf("wide has %q, which no guide example is named", s)
		}
	}
}

// flowStyle is a YAML line whose value is written inline: key: {…}, - […].
var flowStyle = regexp.MustCompile(`^\s*(- )?([\w${}.-]+: )?[\[{].*[\]}]\s*(#.*)?$`)

// TestBlockStyle: the YAML people copy (the README's, the guides', the agent
// skill's and the samples') is in block style, as docs/spec.md says.
func TestBlockStyle(t *testing.T) {
	check := func(file, src string) {
		for _, l := range strings.Split(src, "\n") {
			if flowStyle.MatchString(strings.TrimSuffix(l, "\r")) && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				t.Errorf("%s: write this in block style, a key or item per line:\n%s", file, l)
			}
		}
	}
	for _, dir := range []string{"../docs/guide", "../skills/termetry", "../examples", "../README.md"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			ext := filepath.Ext(p)
			if err != nil || ext != ".md" && ext != ".yaml" {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if ext == ".yaml" {
				check(p, string(b))
				return nil
			}
			for _, m := range yamlBlock.FindAllStringSubmatch(strings.ReplaceAll(string(b), "\r\n", "\n"), -1) {
				check(p, m[1])
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
