package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mattn/go-isatty"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// settingsStarter is what `termetry settings edit` writes when there's no
// settings file: every section, commented out, so nothing changes until
// the user uncomments it.
const settingsStarter = `# termetry's settings: shared by every dashboard. Uncomment what you need.
# termetry settings shows what's set; the guide lists every key.

# Connections every dashboard can use by name. A dashboard that declares
# the same name wins.
# connections:
#   azure:
#     type: azure

# More folders to open dashboards from by name: full paths, or ~/.
# dashboards:
#   - ~/team/dashboards

# The coding agent the a key opens beside a dashboard.
# coding_agent:
#   name: claude      # claude (the default) or copilot
#   command:          # optional: a command that starts it instead, such as a wrapper
#     - my-wrapper
#     - claude
#   split: right      # right (the default), left, below or above
`

// stdinAnswer reads the answer to a question, for tests.
var stdinAnswer = func() (string, bool) {
	if !isatty.IsTerminal(os.Stdin.Fd()) {
		return "", false
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line), err == nil
}

// openEditor opens path in the user's editor; swapped in tests.
var openEditor = runEditor

// settingsCommand runs `termetry settings [edit]` (#339).
func settingsCommand(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		return showSettings(stdout, stderr)
	case len(args) == 1 && args[0] == "edit":
		return editSettings(stdout, stderr)
	case args[0] == "delete" && (len(args) == 1 || len(args) == 2 && args[1] == "-y"):
		return deleteSettings(len(args) == 2, stdout, stderr)
	}
	usageError(stderr, "termetry settings [edit | delete [-y]]", "termetry settings")
	return 2
}

func showSettings(stdout, stderr io.Writer) int {
	st := styleFor(stdout)
	path := config.SettingsPath()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stdout, "%s  %s\n%s\n", st.dim("file"), st.bold(tilde(path)), st.dim("Not created yet: termetry settings edit makes one."))
		return 0
	}
	s, err := config.LoadSettings(catalog.Catalog{})
	fmt.Fprintf(stdout, "%s          %s\n", st.dim("file"), st.bold(tilde(path)))
	if err != nil {
		fail(stderr, err, "termetry settings edit opens it")
		return 1
	}
	row := func(label, value string) {
		fmt.Fprintf(stdout, "%s  %s\n", st.dim(fmt.Sprintf("%-12s", label)), value)
	}
	if len(s.Connections) == 0 {
		row("connections", st.dim("none"))
	}
	names := make([]string, 0, len(s.Connections))
	for n := range s.Connections {
		names = append(names, n)
	}
	sort.Strings(names)
	for i, n := range names {
		label := ""
		if i == 0 {
			label = "connections"
		}
		row(label, st.bold(n)+" "+st.dim(s.Connections[n].Type))
	}
	if len(s.Dashboards) == 0 {
		row("dashboards", st.dim("none"))
	}
	for i, d := range s.Dashboards {
		label := ""
		if i == 0 {
			label = "dashboards"
		}
		v := st.bold(tilde(d))
		if _, err := os.Stat(d); err != nil {
			v += " " + st.dim("(not there)")
		}
		row(label, v)
	}
	a := s.CodingAgent
	agent := st.dim("the first installed: Claude Code, then GitHub Copilot")
	if a.Name != "" {
		agent = st.bold(a.Name)
		if len(a.Command) > 0 {
			agent += " " + st.dim("started with") + " " + strings.Join(a.Command, " ")
		}
	}
	split := a.Split
	if split == "" {
		split = "right"
	}
	row("coding agent", agent+st.dim(", opens "+split))
	if s.Version > 0 {
		row("version", fmt.Sprint(s.Version))
	}
	for _, n := range s.Notes {
		fmt.Fprintln(stdout, st.mark("warn")+strings.TrimPrefix(n, path+": "))
	}
	return 0
}

func editSettings(stdout, stderr io.Writer) int {
	st := styleFor(stdout)
	path := config.SettingsPath()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fail(stderr, err)
			return 1
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			_, err = f.WriteString(settingsStarter)
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			fail(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%screated %s\n", st.mark("ok"), st.bold(tilde(path)))
	}
	for {
		if err := openEditor(path); err != nil {
			fail(stderr, err)
			return 1
		}
		s, err := config.LoadSettings(catalog.Catalog{})
		if err == nil {
			fmt.Fprintf(stdout, "%s%s loads\n", st.mark("ok"), st.bold(tilde(path)))
			for _, n := range s.Notes {
				fmt.Fprintln(stdout, st.mark("warn")+strings.TrimPrefix(n, path+": "))
			}
			return 0
		}
		fail(stderr, err)
		fmt.Fprint(stderr, "Edit it again? [Y/n] ")
		ans, ok := stdinAnswer()
		if !ok || strings.HasPrefix(strings.ToLower(ans), "n") {
			if !ok {
				fmt.Fprintln(stderr)
			}
			return 1
		}
	}
}

// deleteSettings removes settings.yaml, after asking unless yes (-y).
// Nothing else needs it: with no file termetry uses its defaults.
func deleteSettings(yes bool, stdout, stderr io.Writer) int {
	st := styleFor(stdout)
	path := config.SettingsPath()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stdout, "%s isn't there: nothing to delete\n", st.bold(tilde(path)))
		return 0
	}
	if !yes {
		fmt.Fprintf(stderr, "Delete %s? termetry goes back to its defaults; this can't be undone. [y/N] ", tilde(path))
		ans, ok := stdinAnswer()
		if !ok {
			fmt.Fprintln(stderr)
			fail(stderr, "not deleted: can't ask without a terminal", "termetry settings delete -y deletes it without asking")
			return 1
		}
		if a := strings.ToLower(ans); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "not deleted")
			return 0
		}
	}
	if err := os.Remove(path); err != nil {
		fail(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "%sdeleted %s\n", st.mark("ok"), st.bold(tilde(path)))
	return 0
}

// tilde shows a path under the home folder as ~/….
func tilde(p string) string {
	if h, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, h+string(filepath.Separator)) {
		return "~" + p[len(h):]
	}
	return p
}
