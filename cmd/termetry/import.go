package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/neilpeterson/termetry/examples"
)

// importCommand runs `termetry import` (#314): it writes a starter
// dashboard for a Grafana export, opens it, and starts the coding agent
// beside it to convert the export into it, as `termetry new` does.
func importCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("termetry import", flag.ContinueOnError)
	quiet(fs)
	out := fs.String("o", "", "the dashboard to write, in this folder; default: the export's title")
	help := func(w io.Writer) {
		s := styleFor(w)
		writeHelp(w, s.bold("termetry import")+" · convert a Grafana dashboard", helpPage{
			intro:    "Writes a new dashboard in this folder for a Grafana dashboard's JSON export, opens it, and starts your coding agent beside it to convert the export: first it sets up the connections the dashboard needs with you, then it converts the panels, and the dashboard reloads as it's saved. It never overwrites a file or changes the export.",
			usage:    []helpRow{{"termetry import", "[-o <name>] <export.json>", ""}},
			sections: []helpSection{{"flags", flagRows(fs, map[string]string{"o": "<name>"}, "o")}},
			examples: []string{"termetry import node-exporter-full.json", "termetry import ops.json -o ops"},
		})
	}
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return flagError(err, stdout, stderr, "termetry import", help)
	}
	if len(pos) != 1 {
		usageError(stderr, "termetry import [-o <name>] <export.json>", "termetry import")
		return 2
	}
	src, err := filepath.Abs(pos[0])
	if err != nil {
		fail(stderr, err)
		return 1
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	title, err := grafanaTitle(raw)
	if err != nil {
		failf(stderr, "%s %v", filepath.Base(src), err)
		return 1
	}
	name := *out
	if name == "" {
		name = slug(title)
	}
	starter := examples.Named{Name: "import", File: "import.yaml", YAML: importStarter(filepath.Base(src))}
	path, code := newDashboard(name, starter, "the agent converts the export into it; open it with", stdout, stderr)
	if code != 0 {
		return code
	}
	if !isatty.IsTerminal(os.Stdout.Fd()) {
		// piped, as when an agent runs it: the brief is for whoever converts it
		abs, _ := filepath.Abs(path)
		st := styleFor(stdout)
		fmt.Fprintf(stdout, "\n%s\n%s\n", st.bold("Next, the conversion: the brief for your coding agent"), "The dashboard is "+abs+". "+importBrief(src))
		return 0
	}
	return open(path, flags{pixels: "auto", startAgent: true, agentBrief: importBrief(src)}, stderr)
}

// grafanaTitle checks raw is a Grafana dashboard export (Classic JSON, the
// same wrapped in {"dashboard": …} as the HTTP API returns it, or a v2
// dashboard resource) and returns its title.
func grafanaTitle(raw []byte) (string, error) {
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return "", errors.New("isn't JSON: a Grafana dashboard export is")
	}
	if inner, ok := d["dashboard"].(map[string]any); ok {
		d = inner
	}
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	if strings.HasPrefix(str(d, "apiVersion"), "dashboard.grafana.app/") {
		if spec, ok := d["spec"].(map[string]any); ok && str(spec, "title") != "" {
			return str(spec, "title"), nil
		}
	}
	for _, k := range []string{"panels", "rows"} {
		if _, ok := d[k]; ok && str(d, "title") != "" {
			return str(d, "title"), nil
		}
	}
	return "", errors.New("isn't a Grafana dashboard export: it has no title and panels")
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// slug is a title as a dashboard name: lowercase words joined by dashes.
func slug(s string) string {
	s = strings.Trim(nonWord.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	if s == "" {
		return "imported"
	}
	return s
}

// importStarter is the dashboard import writes: a note that the agent is
// converting the export, so the dashboard draws at once. The agent
// replaces it.
func importStarter(export string) []byte {
	export = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, export)
	return []byte(`# Being imported from a Grafana dashboard by your coding agent.
name: import
panes:
  - title: importing
    type: text
    width: full
    options:
      content: |
        ## Importing ` + export + `
        Your coding agent is converting it in the pane beside this one.
        1. First it sets up the **connections** the dashboard needs, with you.
        2. Then it converts the panels; this dashboard reloads each time it's saved.
        > Not in Rex? Press **a** to start the agent.
`)
}

// importBrief is the agent's first job: termetry's text and the export's
// path, nothing from the export's content.
func importBrief(export string) string {
	return "This dashboard is a placeholder for importing the Grafana dashboard export " + export +
		". Convert the export into this file, following the termetry skill's references/import-grafana.md, and never edit the export. " +
		"Start with the connections, as that guide says: tell me which data sources the export uses, walk me through setting up each one, and prove it works with a probe pane before you convert any panel. Wait for my answers. " +
		"If I have no source at hand, convert onto a connection of type demo so the panes draw sample data, and say so. " +
		"When check is clean, give me the guide's report: what converted, what changed, and what was left out."
}
