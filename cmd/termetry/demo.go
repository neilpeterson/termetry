package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/app"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect/demo"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/history"
)

// demoMode is a dashboard opened on built-in data (`termetry demo`): the
// demo connection stands in for every connection, and the dashboard and
// its history live only in memory. Nothing touches Azure or disk: no
// sign-in, no audit entries, no disk cache, no history files.
type demoMode struct {
	path string // a name for the in-memory file; nothing is written there
	dash *config.Dashboard
	hist *history.Store
	conn *demo.Connection
}

// newDemo opens the embedded sample raw, called name, in demo mode.
func newDemo(name string, raw []byte) (*demoMode, error) {
	d, err := config.Parse(raw, catalog.Catalog{})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	dm := &demoMode{path: name + ".yaml", dash: d, hist: history.Memory(catalog.Catalog{})}
	if err := dm.hist.WriteFile(dm.path, raw); err != nil {
		return nil, err
	}
	if _, _, err := dm.hist.SaveBytes(dm.path, raw, history.ByStart, "opened"); err != nil {
		return nil, err
	}
	dm.conn = catalog.Demo()
	return dm, nil
}

// options are the app's options in demo mode: the demo connection, a
// memory-only cache and the in-memory history.
func (dm *demoMode) options(f flags) app.Options {
	return app.Options{
		Path:      dm.path,
		Dashboard: dm.dash,
		Demo:      dm.conn,
		Loader:    data.NewLoader(""),
		Range:     f.rng,
		History:   dm.hist,
		// the picker lists the samples (#141)
		Dashboards: func() []app.Choice {
			var out []app.Choice
			for _, s := range examples.Samples {
				out = append(out, app.Choice{Name: s.Name, Path: s.Name + ".yaml"})
			}
			return out
		},
		Open: dm.open,
	}
}

// open puts a sample the picker chose in the in-memory file it's known by.
func (dm *demoMode) open(c app.Choice) (string, *config.Dashboard, error) {
	s, ok := examples.Find(strings.TrimSuffix(c.Path, ".yaml"))
	if !ok {
		return "", nil, fmt.Errorf("no sample named %q", c.Name)
	}
	d, err := config.Parse(s.YAML, catalog.Catalog{})
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", c.Name, err)
	}
	if err := dm.hist.WriteFile(c.Path, s.YAML); err != nil {
		return "", nil, err
	}
	dm.hist.SaveBytes(c.Path, s.YAML, history.ByStart, "opened")
	return c.Path, d, nil
}

// findSample finds the sample called name; an unknown name lists the
// samples on stderr.
func findSample(name string, stderr io.Writer) (examples.Named, bool) {
	s, ok := examples.Find(name)
	if !ok {
		failf(stderr, "no sample named %q; samples: %s", name, strings.Join(examples.Names(), ", "))
	}
	return s, ok
}

// openDemo runs `termetry demo [sample]`.
func openDemo(name string, f flags, stderr io.Writer) int {
	s, ok := findSample(name, stderr)
	if !ok {
		return 1
	}
	dm, err := newDemo(name, s.YAML)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	params, err := startParams(dm.dash, f.params)
	if err != nil {
		fail(stderr, err)
		return 2
	}
	comp := compositor(f)
	o := dm.options(f)
	o.Pixels, o.Params = comp, params
	o.Intro = s.Name == examples.DefaultDemo // the welcome card; closing it starts the incident
	return runProgram(program(app.New(o), comp), comp, stderr)
}
