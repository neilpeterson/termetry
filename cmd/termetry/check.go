package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/check"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/render"
)

// checkConns opens the connections `termetry check` reads through; tests
// replace it.
var checkConns = func([]connect.Connector) map[string]connect.Connection { return nil }

// checkNow is the clock the window ends at; tests replace it.
var checkNow = time.Now

// checkHelp is termetry check -h.
func checkHelp(w io.Writer, fs *flag.FlagSet) {
	s := styleFor(w)
	writeHelp(w, s.bold("termetry check")+" "+"· run a dashboard's queries and report on each pane", helpPage{
		intro:    "Runs every pane's queries the way the dashboard would and reports what each pane would show. Exit 1 on errors (a bad file, a query error, data a pane can't show); warnings (no data, a row cap, slow, not run) exit 0 unless -strict.",
		usage:    []helpRow{{"termetry check", "[flags] <dashboard>", ""}},
		sections: []helpSection{{"flags", flagRows(fs, map[string]string{"range": "<range>", "param": "<name=value>"}, "range", "param", "json", "strict")}},
		examples: []string{"termetry check web-app", "termetry check web-app -range 1d -json"},
	})
}

// checkCommand runs `termetry check` (#167).
func checkCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("termetry check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rng := fs.String("range", "", "the time range: "+rangeList()+"; default the file's")
	var params paramFlag
	fs.Var(&params, "param", "a parameter's value, else its default; repeatable")
	asJSON := fs.Bool("json", false, "write the report as JSON")
	strict := fs.Bool("strict", false, "exit 1 on warnings too")
	quiet(fs)
	names, err := parseAnywhere(fs, args)
	if err != nil {
		return flagError(err, stdout, stderr, "termetry check", func(w io.Writer) { checkHelp(w, fs) })
	}
	if len(names) != 1 {
		usageError(stderr, "termetry check [flags] <dashboard>", "termetry check")
		return 2
	}
	if *rng != "" && indexOf(config.Ranges, *rng) < 0 {
		failf(stderr, "-range %q: use one of %s", *rng, strings.Join(config.Ranges, ", "))
		return 2
	}
	if _, err := config.LoadSettings(catalog.Catalog{}); err != nil {
		fail(stderr, err)
		return 1
	}
	path, _, d, err := load(names[0])
	if err != nil {
		fail(stderr, err)
		return 1
	}
	sel, err := startParams(d, params)
	if err != nil {
		fail(stderr, err)
		return 2
	}
	r := *rng
	if r == "" {
		r = d.Range
	}
	w := data.PresetWindow(data.Presets[data.PresetIndex(r)].Label, checkNow())
	cs := catalog.Connectors()
	// a query parameter with no default takes its first listed value (#241)
	check.FirstListed(context.Background(), d, sel, check.Options{Window: w, Connectors: cs, Connections: checkConns(cs)})
	res, err := d.Resolve(sel)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	rs, err := d.ResolveParams(sel)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	rep := check.Run(context.Background(), res, check.Options{
		File: filepath.Base(path), Window: w, Connectors: cs, Connections: checkConns(cs), Params: rs, Raw: d,
	})
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(rep)
	} else {
		printReport(stdout, rep)
	}
	if rep.Status == check.Error || *strict && rep.Status == check.Warn {
		return 1
	}
	return 0
}

// parseAnywhere parses fs's flags before and after the names (agents
// often write `termetry check mydash -json`), returning the names.
func parseAnywhere(fs *flag.FlagSet, args []string) ([]string, error) {
	var names []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return names, nil
		}
		names = append(names, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// printReport writes the report for people: a line per pane, its problems
// indented under it, then the totals. Control characters in titles and
// server messages are replaced, as on screen (#259).
func printReport(w io.Writer, r check.Report) {
	st := styleFor(w)
	safe := render.Safe
	fmt.Fprintf(w, "%s %s\n", st.bold(safe(r.File)), st.dim(fmt.Sprintf("· %s (%s to %s, %s grain) · %s", r.Range,
		r.Start.Local().Format("Jan 2 15:04"), r.End.Local().Format("Jan 2 15:04"), short(r.Grain), plural(len(r.Panes), "pane", "panes"))))
	for i, c := range r.Connections {
		lead := "connections: "
		if i > 0 {
			lead = strings.Repeat(" ", len(lead))
		}
		fmt.Fprintf(w, "%s%s %s\n", st.dim(lead), safe(c.Name), st.dim("("+reach(c)+")"))
	}
	for _, p := range r.Params {
		what := plural(p.Choices, "choice", "choices")
		if p.Took > 0 {
			what += " · " + seconds(p.Took)
		}
		if p.Status == check.Error {
			what = safe(p.Problem)
		}
		status := string(p.Status)
		name := clip("${"+safe(p.Name)+"}", 28)
		fmt.Fprintf(w, "%s    %s %s %s\n", st.status(status, fmt.Sprintf("%-5s", status)),
			st.bold(name)+strings.Repeat(" ", max(0, 28-width(name))), fmt.Sprintf("%-8s", "param"), st.dim(what))
		if p.Status == check.Warn {
			fmt.Fprintf(w, "         %s\n", st.status(status, safe(p.Problem)))
		}
	}
	for _, p := range r.Panes {
		title := safe(p.Title)
		if title == "" {
			title = "(untitled)"
		}
		what := "no queries"
		if len(p.Queries) > 0 {
			what = fmt.Sprintf("%s · %s · %s", plural(len(p.Queries), "query", "queries"), plural(p.Series, "series", "series"), plural(p.Rows, "row", "rows"))
			if p.Took > 0 {
				what += " · " + seconds(p.Took)
			}
		}
		status := string(p.Status)
		title = clip(title, 28)
		fmt.Fprintf(w, "%s %2d %s %s %s\n", st.status(status, fmt.Sprintf("%-5s", status)), p.Index,
			st.bold(title)+strings.Repeat(" ", max(0, 28-width(title))), fmt.Sprintf("%-8s", p.Type), st.dim(what))
		for _, q := range p.Queries {
			if len(p.Queries) < 2 && q.Error == "" {
				continue // the pane's line says it all
			}
			line := safe(q.Connection)
			if q.Caption != "" {
				line += ": " + safe(q.Caption)
			}
			if q.Error == "" {
				line += fmt.Sprintf(" · %s · %s", plural(q.Rows, "row", "rows"), seconds(q.Took))
			}
			fmt.Fprintf(w, "         %s\n", st.dim(line))
		}
		for _, pr := range p.Problems {
			fmt.Fprintf(w, "         %s\n", st.status(status, safe(pr)))
		}
	}
	fmt.Fprintf(w, "%s%s%s%s%s\n", st.status("ok", plural(r.OK, "ok", "ok")), st.dim(", "),
		st.status("warn", plural(r.Warnings, "warning", "warnings")), st.dim(", "), st.status("error", plural(r.Errors, "error", "errors")))
}

// reach is where a connection's requests go and how it signs in (#365):
// "azure: management.azure.com, api.loganalytics.io · az login".
func reach(c check.Connection) string {
	s := render.Safe(c.Type)
	if s == "" {
		s = "unknown type"
	}
	switch {
	case c.Hosts == nil:
		return s + ": hosts not known"
	case len(c.Hosts) == 0:
		return s + ": no network"
	}
	s += ": " + render.Safe(strings.Join(c.Hosts, ", "))
	if c.SignIn == "" {
		return s + " · no sign-in"
	}
	return s + " · " + render.Safe(c.SignIn)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func seconds(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// short drops a duration's zero units: 5m0s → 5m.
func short(s string) string {
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
