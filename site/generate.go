package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/app"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect/demo"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/history"
	"github.com/neilpeterson/termetry/internal/picture"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
)

// shotNow is the pictures' fixed time, so a build always draws the same ones.
var shotNow = time.Date(2026, 3, 10, 14, 7, 30, 0, time.UTC)

// exampleCols is the width of a guide's picture: it fills the text column.
const exampleCols = 100

// noPicture are the guide examples drawn without a picture: the demo's
// made-up values don't suit them (it answers a ratio column with counts), or
// the picture would show nothing the example is about.
var noPicture = map[string]bool{
	"app-hosts": true, "slo": true, "latency-slo": true,
	"old-format": true,
}

// wide are the guide examples that need a wider screen to show their point.
var wide = map[string]int{"layout": 150}

// generate writes everything Hugo reads that comes from termetry's code:
// the pictures (site/static/pictures) and the themes (site/assets/themes.css,
// site/data/themes.json). All of it is gitignored.
func generate(root string) error {
	time.Local = time.UTC
	dir := filepath.Join(root, "site", "static", "pictures")
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	exs, err := guideExamples(root)
	if err != nil {
		return err
	}
	for _, ex := range exs {
		if !ex.drawable {
			continue
		}
		cols := exampleCols
		if w := wide[ex.slug]; w > 0 {
			cols = w
		}
		svg, err := shot(ex.yaml, cols, exampleRows(ex.dash), true)
		if err != nil {
			return fmt.Errorf("%s: %q: %w", ex.file, ex.dash.Name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, ex.slug+".svg"), svg, 0o644); err != nil {
			return err
		}
	}
	svg, err := window(examples.Cluster)
	if err != nil {
		return fmt.Errorf("the landing page's picture: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "landing.svg"), svg, 0o644); err != nil {
		return err
	}
	return writeThemes(root)
}

// example is a whole dashboard in a guide.
type example struct {
	file, slug string
	yaml       []byte
	dash       *config.Dashboard
	drawable   bool // the demo connection answers its queries well
}

var (
	yamlBlock = regexp.MustCompile("(?s)```yaml\n(.*?)```")
	notSlug   = regexp.MustCompile(`[^a-z0-9]+`)
)

// slug is a dashboard name as a picture's file name. The YAML code block
// template (layouts/_markup/render-codeblock.html) makes the same one.
func slug(name string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// guideExamples finds every dashboard in the guides. Their names must
// differ, since a picture is known by its dashboard's name.
func guideExamples(root string) ([]example, error) {
	var out []example
	seen := map[string]string{}
	guide := filepath.Join(root, "docs", "guide")
	err := filepath.WalkDir(guide, func(p string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(p) != ".md" {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		src := strings.ReplaceAll(string(b), "\r\n", "\n")
		for _, m := range yamlBlock.FindAllStringSubmatch(src, -1) {
			// not a dashboard (a settings file), or one in a list item
			if !strings.HasPrefix(m[1], "name: ") || !strings.Contains(m[1], "\npanes:") {
				continue
			}
			dash, err := config.Parse([]byte(m[1]), catalog.Catalog{})
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			ex := example{file: p, slug: slug(dash.Name), yaml: []byte(m[1]), dash: dash, drawable: !noPicture[slug(dash.Name)] && !strings.Contains(m[1], "type: sqlserver")}
			if was, ok := seen[ex.slug]; ok {
				return fmt.Errorf("%s: the example %q has the same name as one in %s; give each its own", p, dash.Name, was)
			}
			seen[ex.slug] = p
			out = append(out, ex)
		}
		return nil
	})
	return out, err
}

// exampleRows is a screen height that shows every pane of d without much
// to spare; blank rows at the bottom are trimmed from the picture.
func exampleRows(d *config.Dashboard) int {
	total, row, used := 2, 0, 0.0
	for _, p := range d.Panes {
		h := map[string]int{"line": 18, "table": 18, "text": 16}[p.Type]
		if h == 0 {
			h = 12
		}
		h = max(h, p.Height)
		w := map[string]float64{"1/4": .25, "1/3": 1. / 3, "": .5, "1/2": .5, "2/3": 2. / 3, "3/4": .75, "full": 1}[p.Width]
		if used > 0 && used+w > 1.001 {
			total, row, used = total+row, 0, 0
		}
		row, used = max(row, h), used+w
	}
	return max(18, total+row) // the smallest screen termetry draws
}

// shot draws a dashboard on demo data, as a terminal with Kitty graphics
// shows it, and returns it as an SVG. crop leaves out the header.
func shot(raw []byte, cols, rows int, crop bool) ([]byte, error) {
	d, err := config.Parse(raw, catalog.Catalog{})
	if err != nil {
		return nil, err
	}
	s, err := draw(d, cols, rows)
	if err != nil {
		return nil, err
	}
	return s.SVG(crop), nil
}

// draw opens a dashboard on demo data and returns its screen.
func draw(d *config.Dashboard, cols, rows int) (*picture.Screen, error) {
	return open(d, "4h", cols, rows)(cols, rows)
}

// open loads a dashboard on demo data over rng at cols by rows and returns
// what draws its screen at a size, which can differ: loading is the slow part.
func open(d *config.Dashboard, rng string, cols, rows int) func(cols, rows int) (*picture.Screen, error) {
	now := func() time.Time { return shotNow }
	conn := demo.New()
	conn.Now = now
	px := pixels.New(true, picture.CellW*2, picture.CellH*2) // no Send: charts draw inline
	px.Resend = true                                         // every frame, since it may be drawn again
	m := app.New(app.Options{
		Path: "picture.yaml", Dashboard: d, Demo: conn, Loader: data.NewLoader(""),
		Range: rng, History: history.Memory(catalog.Catalog{}), Now: now, Pixels: px,
	})
	m.Update(tea.WindowSizeMsg{Width: cols, Height: rows})
	m.LoadAll()
	return func(cols, rows int) (*picture.Screen, error) {
		m.Update(tea.WindowSizeMsg{Width: cols, Height: rows})
		m.View() // queues the images
		s, err := picture.Parse(m.View(), cols, rows)
		if err != nil {
			return nil, err
		}
		if txt := s.Plain(); strings.Contains(txt, "can't show this data") || strings.Contains(txt, "loading ") || strings.Contains(txt, "too small") {
			return nil, fmt.Errorf("a pane didn't draw:\n%s", txt)
		}
		return s, nil
	}
}

// writeThemes writes the themes and fixed colors as CSS, so the site's
// colors are the product's.
func writeThemes(root string) error {
	var b strings.Builder
	b.WriteString("/* generated by go run ./site */\n")
	fmt.Fprintf(&b, ":root{--title:%v;--text:%v;--dim:%v;--ok:%v;--info:%v;--warn:%v;--error:%v}\n",
		render.Title, render.Text, render.Dim, render.StatusOK, render.StatusInfo, render.StatusWarn, render.StatusError)
	var names []string
	for _, t := range theme.Named {
		names = append(names, t.Name)
		render.SetBackground(t.Bg)
		fmt.Fprintf(&b, "[data-theme=%s]{--bg:%v;--tip:%v;--border:%v;--grid:%v;--cross:%v;--g1:%v;--g2:%v;--g3:%v}\n",
			t.Name, render.Bg, render.TipBg, render.Border, render.Grid, render.Cross, t.G[0], t.G[1], t.G[2])
	}
	render.SetBackground(theme.Default.Bg)
	j, err := json.Marshal(names)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "site", "data", "themes.json"), j, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, "site", "assets", "themes.css"), []byte(b.String()), 0o644)
}
