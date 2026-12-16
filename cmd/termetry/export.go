package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/app"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/check"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/render"
)

// exportHelp is termetry export -h.
func exportHelp(w io.Writer, fs *flag.FlagSet) {
	s := styleFor(w)
	writeHelp(w, s.bold("termetry export")+" "+"· draw a dashboard, or one pane, as a picture", helpPage{
		intro: "Fetches every pane as the dashboard would, then writes a PNG or SVG (by -o's extension) and prints its path. With -demo the data is the demo's, and the name can be a sample's.",
		usage: []helpRow{{"termetry export", "[flags] <dashboard>", ""}},
		sections: []helpSection{{"flags", flagRows(fs, map[string]string{
			"pane": "<title>", "o": "<file>", "range": "<range>", "param": "<name=value>", "width": "<cols>", "height": "<rows>",
		}, "pane", "o", "range", "param", "width", "height", "demo")}},
		examples: []string{"termetry export web-app", "termetry export web-app -pane requests -o requests.svg", "termetry export -demo cluster"},
	})
}

// exportCommand runs `termetry export` (#286): the picture `x` makes in the
// app, for scripts and CI.
func exportCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("termetry export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pane := fs.String("pane", "", "the pane to draw, by title; default the whole dashboard")
	out := fs.String("o", "", "the .png or .svg to write; default <name>[-<pane>].png")
	rng := fs.String("range", "", "the time range: "+rangeList()+"; default the file's")
	var params paramFlag
	fs.Var(&params, "param", "a parameter's value, else its default; repeatable")
	width := fs.Int("width", 120, "the screen's width in columns; default 120")
	height := fs.Int("height", 40, "the screen's height in rows; default 40")
	demoData := fs.Bool("demo", false, "use the demo's data, not the dashboard's connections")
	quiet(fs)
	names, err := parseAnywhere(fs, args)
	if err != nil {
		return flagError(err, stdout, stderr, "termetry export", func(w io.Writer) { exportHelp(w, fs) })
	}
	if len(names) != 1 {
		usageError(stderr, "termetry export [flags] <dashboard>", "termetry export")
		return 2
	}
	if *rng != "" && indexOf(config.Ranges, *rng) < 0 {
		failf(stderr, "-range %q: use one of %s", *rng, strings.Join(config.Ranges, ", "))
		return 2
	}
	if *width < app.MinW || *height < app.MinH {
		failf(stderr, "-width and -height: at least %d by %d", app.MinW, app.MinH)
		return 2
	}
	if *width > render.MaxSide || *height > render.MaxSide {
		failf(stderr, "-width and -height: at most %d", render.MaxSide)
		return 2
	}
	path := *out
	if path == "" {
		base := app.Slug(strings.TrimSuffix(filepath.Base(names[0]), filepath.Ext(names[0])))
		if *pane != "" {
			base += "-" + app.Slug(*pane)
		}
		path = base + ".png"
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".png" && ext != ".svg" {
		failf(stderr, "-o %s: name a .png or .svg file", path)
		return 2
	}

	var o app.Options
	if *demoData {
		raw, name := []byte(nil), names[0]
		if s, ok := examples.Find(name); ok {
			raw = s.YAML
		} else {
			if _, raw, _, err = load(name); err != nil {
				fail(stderr, err)
				return 1
			}
			name = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
		}
		dm, err := newDemo(name, raw)
		if err != nil {
			fail(stderr, err)
			return 1
		}
		o = dm.options(flags{rng: *rng})
		o.Dashboards, o.Open = nil, nil
	} else {
		if _, err := config.LoadSettings(catalog.Catalog{}); err != nil {
			fail(stderr, err)
			return 1
		}
		p, _, d, err := load(names[0])
		if err != nil {
			fail(stderr, err)
			return 1
		}
		o = app.Options{Path: p, Dashboard: d, Connectors: catalog.Connectors(), Connections: checkConns(catalog.Connectors()), Loader: data.NewLoader(""), Range: *rng}
	}
	if o.Params, err = startParams(o.Dashboard, params); err != nil {
		fail(stderr, err)
		return 2
	}
	if o.Params == nil {
		o.Params = map[string]string{}
	}
	r := o.Range
	if r == "" {
		r = o.Dashboard.Range
	}
	// a query parameter with no default takes its first listed value (#241)
	check.FirstListed(context.Background(), o.Dashboard, o.Params, check.Options{Window: data.PresetWindow(data.Presets[data.PresetIndex(r)].Label, checkNow()), Connectors: o.Connectors, Connections: o.Connections})
	idx := -1
	if *pane != "" {
		var titles []string
		for i, p := range o.Dashboard.Panes {
			if p.Title == *pane && idx < 0 {
				idx = i
			}
			titles = append(titles, p.Title)
		}
		if idx < 0 {
			failf(stderr, "-pane %q: no pane has that title; the panes are %s", *pane, strings.Join(titles, ", "))
			return 2
		}
	}

	m := app.New(o)
	m.Update(tea.WindowSizeMsg{Width: *width, Height: *height})
	m.LoadAll()
	s, crop, err := m.Picture(idx)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	var b []byte
	if ext == ".svg" {
		b = s.SVG(crop)
	} else if b, err = s.PNG(crop); err != nil {
		fail(stderr, err)
		return 1
	}
	if err := writeReplacing(path, b); err != nil {
		fail(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, oneLine(path))
	return 0
}

// writeReplacing writes b to path through a temporary file beside it, so a
// reader never sees half a picture. It replaces a regular file (a script
// runs again) and refuses a link or anything else (#263).
func writeReplacing(path string, b []byte) error {
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a regular file: not replacing it", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".termetry-*"+filepath.Ext(path))
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
