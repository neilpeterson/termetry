package main

import (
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
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
)

const exportUsage = `usage: termetry export [-pane <title>] [-o <file.png|file.svg>] [-range <range>] [-param name=value] [-width <cols>] [-height <rows>] [-demo] <name or path>

Draws a dashboard, or one pane, as a picture: fetches every pane as the
dashboard would, then writes a PNG or SVG (by -o's extension) and prints its
path. With -demo the data is the demo's, and the name can be a sample's.
`

// exportCommand runs `termetry export` (#286): the picture `x` makes in the
// app, for scripts and CI.
func exportCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("termetry export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pane := fs.String("pane", "", "the title of the pane to draw (default: the whole dashboard)")
	out := fs.String("o", "", "the file to write, .png or .svg (default: <name>[-<pane>].png in this folder)")
	rng := fs.String("range", "", "time range: "+strings.Join(config.Ranges, ", ")+" (default: the file's)")
	var params paramFlag
	fs.Var(&params, "param", "a parameter's value, name=value (repeatable; default: its default)")
	width := fs.Int("width", 120, "the screen's width in columns")
	height := fs.Int("height", 40, "the screen's height in rows: panes are laid out for it, and the whole dashboard is drawn")
	demoData := fs.Bool("demo", false, "use the demo's data instead of the dashboard's connections")
	fs.Usage = func() {
		fmt.Fprint(stderr, exportUsage)
		fs.PrintDefaults()
	}
	names, err := parseAnywhere(fs, args)
	if err != nil {
		return 2
	}
	if len(names) != 1 {
		fs.Usage()
		return 2
	}
	if *rng != "" && indexOf(config.Ranges, *rng) < 0 {
		fmt.Fprintf(stderr, "-range %q: use one of %s\n", *rng, strings.Join(config.Ranges, ", "))
		return 2
	}
	if *width < app.MinW || *height < app.MinH {
		fmt.Fprintf(stderr, "-width and -height: at least %d by %d\n", app.MinW, app.MinH)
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
		fmt.Fprintf(stderr, "-o %s: name a .png or .svg file\n", path)
		return 2
	}

	var o app.Options
	if *demoData {
		raw, name := []byte(nil), names[0]
		if s, ok := examples.Find(name); ok {
			raw = s.YAML
		} else {
			if _, raw, _, err = load(name); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			name = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
		}
		dm, err := newDemo(name, raw)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		o = dm.options(flags{rng: *rng})
		o.Dashboards, o.Open = nil, nil
	} else {
		if _, err := config.LoadSettings(); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		p, _, d, err := load(names[0])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		o = app.Options{Path: p, Dashboard: d, Connectors: catalog.Connectors(), Connections: checkConns(catalog.Connectors()), Loader: data.NewLoader(""), Range: *rng}
	}
	if o.Params, err = startParams(o.Dashboard, params); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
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
			fmt.Fprintf(stderr, "-pane %q: no pane has that title; the panes are %s\n", *pane, strings.Join(titles, ", "))
			return 2
		}
	}

	m := app.New(o)
	m.Update(tea.WindowSizeMsg{Width: *width, Height: *height})
	m.LoadAll()
	s, crop, err := m.Picture(idx)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var b []byte
	if ext == ".svg" {
		b = s.SVG(crop)
	} else if b, err = s.PNG(crop); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := writeReplacing(path, b); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, path)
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
