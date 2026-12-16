package text

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

var update = flag.Bool("update", false, "rewrite testdata/golden")

var sgr = regexp.MustCompile("\x1b\\[[0-9;]*m")

func pane(content string) config.Pane {
	return config.Pane{Title: "notes", Type: "text", Options: map[string]any{"content": content}}
}

func ember() theme.Theme {
	t := theme.ByName("ember")
	return t
}

// draw renders content in a w×h pane.
func draw(t *testing.T, content string, w, h int, ctx widgets.DrawContext) (*Pane, *render.Canvas) {
	t.Helper()
	p, err := New(pane(content))
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Theme.Name == "" {
		ctx.Theme = ember()
	}
	c := render.NewCanvas(w, h, render.DefaultUI)
	p.Draw(c, render.Rect{W: w, H: h}, ctx)
	return p, c
}

// golden compares the render, colors and link escapes included, with
// testdata/golden/<name>.ansi (go test ./internal/widgets/text -update
// rewrites it).
func golden(t *testing.T, name, out string) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "golden", name+".ansi")
	if *update {
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if out != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s: the render changed (go test ./internal/widgets/text -update rewrites it)\n%s", name, sgr.ReplaceAllString(out, ""))
	}
}

// TestGolden: one golden render per Markdown element.
func TestGolden(t *testing.T) {
	cases := []struct{ name, md string }{
		{"headings", "# Edge · production\n## When 5xx climbs\n### Notes"},
		{"paragraph", "A paragraph that is long enough to word-wrap across a few lines of a narrow pane,\njoined from two source lines."},
		{"inline", "**bold** and *italic* and `code span` in a line."},
		{"lists", "- one\n- two\n  - nested\n* three\n\n1. first\n2. second\n   - nested under it"},
		{"quote", "> Page the API team after 15 minutes\n> of 5xx above 1%."},
		{"rule", "above\n\n---\n\nbelow"},
		{"links", "See [edge runbook](https://wiki.example/runbooks/edge) and [plain](http://wiki.example/x) or [js](javascript:alert(1))."},
		{"literal", "<b>html</b> ![img](https://x.example/i.png)\n| a | b |\n#### four"},
	}
	for _, c := range cases {
		_, cv := draw(t, c.md, 48, 12, widgets.DrawContext{})
		golden(t, "text-"+c.name, cv.String())
	}
}

// TestLinks: only https links are hyperlinks, followed by the host unless
// the text is the URL or the host; every other scheme stays as written.
func TestLinks(t *testing.T) {
	_, c := draw(t, "[runbook](https://wiki.example/rb?a=1) [x](http://a.example) [y](file:///etc/passwd) [z](mailto:a@b.example) [w](https://user:pw@evil.example/)", 120, 5, widgets.DrawContext{})
	out := c.String()
	plain := c.Plain()
	for _, want := range []string{"runbook (wiki.example)", "[x](http://a.example)", "[y](file:///etc/passwd)", "[z](mailto:a@b.example)", "w (evil.example)"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in\n%s", want, plain)
		}
	}
	if !strings.Contains(out, "\x1b]8;;https://wiki.example/rb?a=1\x1b\\") || !strings.Contains(out, "runbook\x1b]8;;\x1b\\") {
		t.Errorf("no OSC 8 link around the text:\n%q", out)
	}
	if strings.Count(out, "\x1b]8;;https://") != 2 || strings.Contains(out, "\x1b]8;;http:") || strings.Contains(out, "\x1b]8;;file") || strings.Contains(out, "\x1b]8;;mailto") {
		t.Errorf("only the https links are hyperlinks:\n%q", out)
	}
	if strings.Contains(out, "user:pw") {
		t.Error("credentials in a link's URL are dropped")
	}
	for _, bad := range []string{"https://a.example/\x1b]8;;evil", "https://a.example/\x07", "https://a.example/ x", "https:///path", "https:x", "https://exämple.com/"} {
		if u, ok := safeURL(bad); ok {
			t.Errorf("%q accepted as %v", bad, u)
		}
	}
}

// TestLinkHost: a link whose text isn't its URL or host is followed by
// the host, in the dim tone; one whose text says where it goes isn't
// (#365).
func TestLinkHost(t *testing.T) {
	for _, c := range []struct {
		md, want string
		host     bool
	}{
		{"[runbook](https://wiki.example.com/rb)", "runbook (wiki.example.com)", true},
		{"[https://good.example](https://evil.example/)", "https://good.example (evil.example)", true},
		{"[wiki.example.com](https://wiki.example.com.evil.example/)", "wiki.example.com (wiki.example.com.evil.example)", true},
		{"[https://wiki.example.com/rb](https://wiki.example.com/rb)", "https://wiki.example.com/rb", false},
		{"[wiki.example.com](https://wiki.example.com/)", "wiki.example.com", false},
		{"[Wiki.Example.com/](https://wiki.example.com)", "Wiki.Example.com/", false},
	} {
		rs := inline(c.md, body)
		var plain string
		hosts := 0
		for _, r := range rs {
			plain += r.text
			if r.role == host { // drawn in the dim label tone
				hosts++
			}
		}
		if plain != c.want || (hosts == 1) != c.host {
			t.Errorf("%s: got %q (%d hosts), want %q (host %v)", c.md, plain, hosts, c.want, c.host)
		}
	}
}

// TestFit: one line fits in 3 rows; more lines get a blank row above and
// below; the width changes the wrap.
func TestFit(t *testing.T) {
	if h := Fit(pane("# Section"), 60); h != 3 {
		t.Errorf("header: %d", h)
	}
	if h := Fit(pane("one\n\ntwo"), 60); h != 7 {
		t.Errorf("three lines: %d", h)
	}
	long := strings.Repeat("word ", 40)
	if wide, narrow := Fit(pane(long), 400), Fit(pane(long), 40); wide != 3 || narrow <= wide {
		t.Errorf("wide %d, narrow %d", wide, narrow)
	}
	if Type.Fit == nil || Type.Data || Type.MinHeight != 3 || Type.MinWidth != 20 {
		t.Errorf("declaration: %+v", Type)
	}
}

// TestScroll: overflowing content says how much is below and scrolls by
// key and wheel while selected.
func TestScroll(t *testing.T) {
	var md []string
	for i := range 20 {
		md = append(md, "- item "+string(rune('a'+i)))
	}
	p, c := draw(t, strings.Join(md, "\n"), 40, 10, widgets.DrawContext{Selected: true})
	if !strings.Contains(c.Plain(), "↓ 14 more") || len(p.Hints()) != 1 {
		t.Fatalf("no overflow note:\n%s", c.Plain())
	}
	p.Key("j")
	p.Key("G")
	c = render.NewCanvas(40, 10, render.DefaultUI)
	p.Draw(c, render.Rect{W: 40, H: 10}, widgets.DrawContext{Theme: ember()})
	if p.Scroll() != 14 || strings.Contains(c.Plain(), "more ─") || !strings.Contains(c.Plain(), "item t") || !strings.Contains(c.Plain(), "↑ 14 more") {
		t.Errorf("scroll %d:\n%s", p.Scroll(), c.Plain())
	}
	p.Key("g")
	if p.Scroll() != 0 {
		t.Error("g goes to the top")
	}
	if !p.Mouse(tea.MouseMsg{X: 5, Y: 4, Button: tea.MouseButtonWheelDown}) || p.Scroll() != 3 {
		t.Errorf("wheel: %d", p.Scroll())
	}
	if p.Key("o") {
		t.Error("other keys pass")
	}
	short, _ := draw(t, "# hi", 40, 3, widgets.DrawContext{})
	if short.Hints() != nil || short.Key("j") && short.Scroll() != 0 {
		t.Error("nothing to scroll")
	}
}

// TestRecolor: headings and links follow the theme (C, disco).
func TestRecolor(t *testing.T) {
	md := "# Title\n\n[x](https://a.example)"
	lagoon := theme.ByName("lagoon")
	_, a := draw(t, md, 40, 8, widgets.DrawContext{Theme: ember()})
	_, b := draw(t, md, 40, 8, widgets.DrawContext{Theme: lagoon})
	at := func(c *render.Canvas, ch rune) render.RGB {
		for _, cl := range c.Cells {
			if cl.Ch == ch {
				return cl.FG
			}
		}
		return render.RGB{}
	}
	if at(a, 'T') != ember().G[2] || at(b, 'T') != lagoon.G[2] || at(a, 'x') != ember().G[1] || at(b, 'x') != lagoon.G[1] {
		t.Error("heading and link colors come from the theme")
	}
}

// TestOptions: content is required; frames are refused.
func TestOptions(t *testing.T) {
	if _, err := New(config.Pane{Type: "text"}); err == nil || !strings.Contains(err.Error(), "content is required") {
		t.Errorf("no content: %v", err)
	}
	if err := Accepts([]frame.Frame{{}}); err == nil || err.Error() != "a text pane has no query" {
		t.Errorf("frames: %v", err)
	}
	if Accepts(nil) != nil {
		t.Error("no frames is fine")
	}
}
