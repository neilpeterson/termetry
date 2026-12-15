package main

import (
	"flag"
	"io"

	"github.com/neilpeterson/termetry/internal/config"
)

// commandPages are the help pages of the commands that don't parse flags
// of their own; check, export, new and skills print theirs when their flag
// set sees -h. fs is termetry's own flags (demo takes the opening flags).
// Every command in termetry -h has a page (#322).
var commandPages = map[string]func(w io.Writer, fs *flag.FlagSet){
	"list": func(w io.Writer, _ *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry list")+" · the dashboards termetry can find", helpPage{
			intro: "Lists the dashboards termetry opens by name, from " + config.FolderNames() + ", each with where it lives; given a folder, the dashboards in it. settings.yaml's dashboards: adds folders.",
			usage: []helpRow{
				{"termetry list", "", "every dashboard termetry can find"},
				{"termetry list", "<folder>", "the dashboards in a folder"},
			},
			examples: []string{"termetry list", "termetry list ~/team-dashboards"},
		})
	},
	"edit": func(w io.Writer, _ *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry edit")+" · open a dashboard file in your editor", helpPage{
			intro:    "Opens the file in $VISUAL, else $EDITOR, else vi (notepad on Windows). A dashboard that's open reloads when the file is saved.",
			usage:    []helpRow{{"termetry edit", "<dashboard>", ""}},
			examples: []string{"termetry edit web-app", `EDITOR="code -w" termetry edit web-app`},
		})
	},
	"demo": func(w io.Writer, fs *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry demo")+" · the example on simulated data", helpPage{
			intro:    "Opens the example dashboard on built-in simulated data: no sign-in, no requests and nothing saved. It takes the flags a dashboard opens with.",
			usage:    []helpRow{{"termetry demo", "[flags]", ""}},
			sections: []helpSection{{"flags", flagRows(fs, openFlagArgs, "range", "param", "pixels")}},
			examples: []string{"termetry demo", "termetry demo -range 1d"},
		})
	},
	"validate": func(w io.Writer, _ *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry validate")+" · check a dashboard file offline", helpPage{
			intro:    "Checks a file against the schema without opening it or running its queries, so it needs no sign-in or network. Exit 1 on errors, for CI. termetry check runs the queries too.",
			usage:    []helpRow{{"termetry validate", "<dashboard>", ""}},
			examples: []string{"termetry validate web-app", "termetry validate dashboards/web-app.yaml"},
		})
	},
	"settings": func(w io.Writer, _ *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry settings")+" · your settings file", helpPage{
			intro: "Settings apply to every dashboard: shared connections, more dashboard folders and the coding agent. They live in " + config.SettingsPath() + ". A key termetry doesn't know is a note, not an error, so a file from a newer termetry still loads.",
			usage: []helpRow{
				{"termetry settings", "", "show the file's path and what it sets"},
				{"termetry settings edit", "", "open it in your editor, creating it if needed, and check it when you're done"},
				{"termetry settings delete", "[-y]", "delete it, after asking (-y doesn't ask): termetry goes back to its defaults"},
			},
			examples: []string{"termetry settings", `EDITOR="code -w" termetry settings edit`, "termetry settings delete"},
		})
	},
	"cache": func(w io.Writer, _ *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry cache")+" · the disk cache", helpPage{
			intro: "Query results are cached on disk, so a dashboard shows its last data at once while it refreshes. Clearing it is safe: it all rebuilds.",
			usage: []helpRow{
				{"termetry cache", "", "print its folder, entries and size"},
				{"termetry cache clear", "", "delete every entry"},
			},
			examples: []string{"termetry cache", "termetry cache clear"},
		})
	},
	"audit": func(w io.Writer, _ *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry audit")+" · where the request audit log is", helpPage{
			intro:    "Every request termetry sends is written to the audit log. This prints the log's path; the older log, if any, is audit.log.1 beside it.",
			usage:    []helpRow{{"termetry audit", "", ""}},
			examples: []string{"termetry audit", `tail -f "$(termetry audit)"`},
		})
	},
	"version": func(w io.Writer, _ *flag.FlagSet) {
		writeHelp(w, styleFor(w).bold("termetry version")+" · the version", helpPage{
			intro:    "Prints termetry's version, commit and build date. The -version flag does the same.",
			usage:    []helpRow{{"termetry version", "", ""}},
			examples: []string{"termetry version"},
		})
	},
}

// wantsHelp reports whether args ask for help: -h, -help or --help before
// any "--".
func wantsHelp(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "-h", "-help", "--help":
			return true
		}
	}
	return false
}

// firstOr is args' first, or "".
func firstOr(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
