// Command termetry renders Azure dashboards in the terminal.
//
//	termetry <name or path>      open a dashboard
//	termetry <folder>            pick a dashboard in the folder
//	termetry list [folder]       the dashboards termetry finds, or a folder's
//	termetry validate <name>     check a file; non-zero exit on errors
//	termetry check <name>        run its queries; report what each pane would show
//	termetry export <name>       draw it, or one pane, as a PNG or SVG
//	termetry skills [install]    the agent skill: show it, or write it for your AI agent
//	termetry new <name>                  write the example as a starter dashboard here
//	termetry edit <name>         open the file in $EDITOR
//	termetry audit               print the audit log's path
//	termetry cache [clear]       the disk cache: where it is and its size, or delete it
//	termetry demo                open the example on simulated data
//	termetry version             print the version (also -version)
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"
	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/app"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/guard"
	"github.com/neilpeterson/termetry/internal/history"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
)

func main() {
	tidyFolders(os.Stderr)
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// tidyFolders moves an existing user's folders from the product's old name
// on first run (spec, Direction: The name), then deletes the removed
// agent's folder (#203). It's here, not in run, so tests that call run
// never touch the real folders.
func tidyFolders(stderr io.Writer) {
	for _, tidy := range []func() (string, error){config.MoveOldFolders, config.RemoveAgentFolder} {
		notice, err := tidy()
		if notice != "" {
			fmt.Fprintln(stderr, notice)
		}
		if err != nil {
			fail(stderr, err)
		}
	}
}

// commandHelp is termetry -h's commands, grouped by what they're for.
var commandHelp = []helpSection{
	{"dashboards", []helpRow{
		{"list", "[folder]", "the dashboards termetry can find, or a folder's"},
		{"new", "<name>", "write the example as a starter dashboard in this folder"},
		{"import", "<export.json>", "convert a Grafana dashboard with your coding agent"},
		{"edit", "<dashboard>", "open a dashboard file in $EDITOR"},
		{"demo", "", "the example on simulated data, with nothing saved"},
	}},
	{"check and share", []helpRow{
		{"validate", "<dashboard>", "check a file offline; non-zero exit on errors"},
		{"check", "<dashboard>", "run its queries and report what each pane would show"},
		{"export", "<dashboard>", "draw the dashboard, or one pane, as a PNG or SVG"},
	}},
	{"agents", []helpRow{
		{"skills", "[install]", "show the AI agent skill, or install it for your agent"},
	}},
	{"setup", []helpRow{
		{"settings", "[edit | delete]", "show what settings.yaml sets, edit it or delete it"},
		{"cache", "[clear]", "the disk cache's folder and size, or clear it"},
		{"audit", "", "print the audit log's path (the older is audit.log.1)"},
		{"version", "", "print the version, commit and build date"},
		{"help", "", "print this help"},
	}},
}

// openFlagArgs name the opening flags' values in help.
var openFlagArgs = map[string]string{"range": "<range>", "param": "<name=value>", "pixels": "<mode>"}

// printHelp writes termetry -h.
func printHelp(w io.Writer, fs *flag.FlagSet) {
	s := styleFor(w)
	title := s.bold(config.Name) + " " + buildInfo().Version + " · telemetry dashboards in the terminal"
	writeHelp(w, title, helpPage{
		usage: []helpRow{
			{config.Name, "[flags] <dashboard>", "open a dashboard: a name, a file or a folder"},
			{config.Name, "", "pick a dashboard to open"},
			{config.Name, "<command>", "run a command"},
		},
		sections: append(append([]helpSection{}, commandHelp...),
			helpSection{"flags", flagRows(fs, openFlagArgs, "range", "param", "pixels", "version")}),
		examples: []string{
			"termetry demo",
			"termetry web-app -range 4h -param env=staging",
			"termetry check web-app -json",
			"termetry export web-app -pane requests -o requests.png",
		},
		footer: "termetry <command> -h shows a command's own help.",
	})
}

type flags struct {
	startAgent  bool   // termetry new: start the coding agent as it opens (#336)
	agentBrief  string // and its first job
	pixels, rng string
	params      paramFlag
	version     bool
}

// paramFlag is -param name=value, repeatable.
type paramFlag []string

func (p *paramFlag) String() string { return strings.Join(*p, ",") }
func (p *paramFlag) Set(v string) error {
	if !strings.Contains(v, "=") {
		return fmt.Errorf("use name=value")
	}
	*p = append(*p, v)
	return nil
}

// startParams checks -param values against d's parameters: each names a
// parameter once, passes the value rule and, for a choice parameter, is
// one of its choices.
func startParams(d *config.Dashboard, ps paramFlag) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range ps {
		name, v, _ := strings.Cut(kv, "=")
		if _, ok := d.Param(name); !ok {
			var names []string
			for _, p := range d.Parameters {
				names = append(names, p.Name)
			}
			if len(names) == 0 {
				return nil, fmt.Errorf("-param %s: this dashboard has no parameters", name)
			}
			return nil, fmt.Errorf("-param %s: no parameter named %s (parameters: %s)", name, name, strings.Join(names, ", "))
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("-param %s is given twice", name)
		}
		out[name] = v
	}
	if _, err := d.ResolveParams(out); err != nil {
		return nil, fmt.Errorf("-param %s", strings.TrimPrefix(err.Error(), "parameter "))
	}
	return out, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	settings, settingsErr := config.LoadSettings(catalog.Catalog{})
	if settingsErr == nil {
		config.SetShared(settings.Connections) // settings.yaml's connections; commands that need settings report a bad file
		config.SetFolders(settings.Dashboards)
	}
	fs := flag.NewFlagSet(config.Name, flag.ContinueOnError)
	var f flags
	fs.StringVar(&f.pixels, "pixels", "auto", "charts as images where supported: auto, on or off")
	fs.StringVar(&f.rng, "range", "", "the time range: "+rangeList()+"; default the file's")
	fs.Var(&f.params, "param", "a parameter's starting value; repeatable")
	fs.BoolVar(&f.version, "version", false, "print the version and exit")
	quiet(fs)
	if err := fs.Parse(args); err != nil {
		return flagError(err, stdout, stderr, config.Name, func(w io.Writer) { printHelp(w, fs) })
	}
	rest := fs.Args()
	// -h on a command prints its page, never taken as a name or argument (#322)
	if commands[firstOr(rest)] && wantsHelp(rest[1:]) {
		if page, ok := commandPages[rest[0]]; ok {
			page(stdout, fs)
			return 0
		}
		rest = []string{rest[0], "-h"} // the commands with flags print their own
	}
	// opening a dashboard (or the demo) takes its flags after the name too:
	// termetry web-app -param env=staging (#269). Commands parse their own.
	if len(rest) > 0 && (rest[0] == "demo" || !commands[rest[0]]) {
		head := rest[:0:0]
		if rest[0] == "demo" {
			head, rest = []string{"demo"}, rest[1:]
		}
		names, err := parseAnywhere(fs, rest)
		if err != nil {
			return flagError(err, stdout, stderr, config.Name, func(w io.Writer) { printHelp(w, fs) })
		}
		rest = append(head, names...)
	}
	if f.version || len(rest) == 1 && rest[0] == "version" {
		fmt.Fprintln(stdout, buildInfo().styled(styleFor(stdout)))
		return 0
	}
	if len(rest) == 0 {
		if !isatty.IsTerminal(os.Stdout.Fd()) {
			printHelp(stderr, fs)
			return 2
		}
		if code := checkFlags(f, stderr); code != 0 {
			return code
		}
		return open("", f, stderr) // the dashboard picker (#141)
	}
	if rest[0] == "help" {
		printHelp(stdout, fs)
		return 0
	}
	switch rest[0] {
	case "list":
		if len(rest) > 2 {
			usageError(stderr, "termetry list [folder]", "termetry")
			return 2
		}
		if settingsErr != nil {
			fail(stderr, settingsErr) // and list what it can
		}
		return list(rest[1:], stdout, stderr)
	case "validate":
		return need(rest, stderr, func(n string) int { return validate(n, stdout, stderr) })
	case "new":
		return newCommand(rest[1:], stdout, stderr)
	case "import":
		return importCommand(rest[1:], stdout, stderr)
	case "check":
		return checkCommand(rest[1:], stdout, stderr)
	case "export":
		return exportCommand(rest[1:], stdout, stderr)
	case "skills":
		return skillsCommand(rest[1:], stdout, stderr)
	case "edit":
		if settingsErr != nil {
			fail(stderr, settingsErr)
		}
		return need(rest, stderr, func(n string) int { return edit(n, stderr) })
	case "audit":
		fmt.Fprintln(stdout, guard.AuditPath())
		return 0
	case "cache":
		return cacheCommand(rest[1:], stdout, stderr)
	case "settings":
		return settingsCommand(rest[1:], stdout, stderr)
	case "demo":
		if len(rest) > 2 {
			usageError(stderr, "termetry demo [sample]", "termetry")
			return 2
		}
		if code := checkFlags(f, stderr); code != 0 {
			return code
		}
		name := examples.DefaultDemo
		if len(rest) == 2 {
			name = rest[1]
		}
		return openDemo(name, f, stderr)
	}
	if len(rest) > 1 {
		usageError(stderr, "termetry [flags] <dashboard>", config.Name)
		return 2
	}
	if code := checkFlags(f, stderr); code != 0 {
		return code
	}
	if folder, ok := folderArg(rest[0]); ok && !isatty.IsTerminal(os.Stdout.Fd()) {
		failf(stderr, "%s is a folder: name a dashboard in it", folder)
		return 2
	}
	return open(rest[0], f, stderr)
}

// commands are the words that aren't a dashboard's name.
var commands = map[string]bool{
	"help": true, "version": true, "list": true, "validate": true, "new": true, "import": true, "check": true, "export": true,
	"skills": true, "edit": true, "audit": true, "cache": true, "settings": true, "demo": true,
}

// checkFlags checks the flags for opening a dashboard.
func checkFlags(f flags, stderr io.Writer) int {
	if f.rng != "" && indexOf(config.Ranges, f.rng) < 0 {
		failf(stderr, "-range %q: use one of %s", f.rng, strings.Join(config.Ranges, ", "))
		return 2
	}
	if f.pixels != "auto" && f.pixels != "on" && f.pixels != "off" {
		fail(stderr, "-pixels: use auto, on or off")
		return 2
	}
	return 0
}

func indexOf(set []string, v string) int {
	for i, s := range set {
		if s == v {
			return i
		}
	}
	return -1
}

func need(rest []string, stderr io.Writer, fn func(string) int) int {
	if len(rest) != 2 {
		usageError(stderr, "termetry "+rest[0]+" <dashboard>", "termetry")
		return 2
	}
	return fn(rest[1])
}

// list prints the dashboards termetry can find, or the ones in a folder.
func list(args []string, stdout, stderr io.Writer) int {
	var es []config.Entry
	where := config.FolderNames()
	if len(args) == 1 {
		if where = args[0]; !config.IsFolder(where) {
			failf(stderr, "%s isn't a folder", where)
			return 1
		}
		es = config.ListIn(where)
	} else {
		for _, dir := range config.MissingFolders() {
			fmt.Fprintf(stderr, "%s%s: dashboards: no folder %s\n", styleFor(stderr).mark("warn"), config.SettingsPath(), dir)
		}
		es = config.List()
	}
	if len(es) == 0 {
		st := styleFor(stdout)
		fmt.Fprintf(stdout, "no dashboards in %s\n%s\n", where, st.dim("start one with: ")+"termetry new <name>")
		return 0
	}
	wd, _ := os.Getwd()
	st := styleFor(stdout)
	for _, e := range es {
		where := e.Path
		if rel, err := filepath.Rel(wd, e.Path); err == nil && !strings.HasPrefix(rel, "..") {
			where = rel
		}
		name := render.Safe(e.Name)
		fmt.Fprintf(stdout, "%s%s %s\n", st.bold(name), strings.Repeat(" ", max(1, 25-width(name))), st.dim(render.Safe(where)))
	}
	return 0
}

func validate(name string, stdout, stderr io.Writer) int {
	if _, err := config.LoadSettings(catalog.Catalog{}); err != nil { // its connections and folders are part of every dashboard
		fail(stderr, err)
		return 1
	}
	path, err := config.Find(name)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	d, err := config.Load(path, catalog.Catalog{})
	if err != nil {
		fail(stderr, err)
		return 1
	}
	st := styleFor(stdout)
	params, ph := config.ToChoose(d)
	base := oneLine(filepath.Base(path))
	if len(ph) > 0 {
		for i := range ph {
			ph[i] = oneLine(ph[i]) // titles come from the file (#391)
		}
		fmt.Fprintf(stdout, "%s%s: valid; %s\n", st.mark("warn"), st.bold(base), st.dim("fill in the <placeholders> for: "+strings.Join(ph, ", ")))
		return 0
	}
	note := fmt.Sprintf("(%d panes)", len(d.Panes))
	if len(params) > 0 { // a parameter still to choose or list: not the file's to fill in (#241)
		note = fmt.Sprintf("(%d panes; choose %s when it runs, or pass -param)", len(d.Panes), strings.Join(params, ", "))
	}
	fmt.Fprintf(stdout, "%s%s: valid %s\n", st.mark("ok"), st.bold(base), st.dim(note))
	return 0
}

// newFlags are `termetry new`'s flags.
func newFlags(stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("termetry new", flag.ContinueOnError)
	fs.Bool("no-agent", false, "open the new dashboard without starting your coding agent")
	quiet(fs)
	return fs
}

// newCommand runs `termetry new <name>`: it writes the example.
func newCommand(args []string, stdout, stderr io.Writer) int {
	fs := newFlags(stderr)
	if err := fs.Parse(args); err != nil {
		return flagError(err, stdout, stderr, "termetry new", func(w io.Writer) {
			s := styleFor(w)
			writeHelp(w, s.bold("termetry new")+" "+"· start a dashboard", helpPage{
				intro:    "Writes <name>.yaml in this folder: a line chart and a table on sample data. In a terminal it then opens it and starts your coding agent beside it, which asks what you'd like to build. It never overwrites a file.",
				usage:    []helpRow{{"termetry new", "<name>", ""}},
				sections: []helpSection{{"flags", flagRows(fs, nil, "no-agent")}},
				examples: []string{"termetry new web-app", "termetry new web-app -no-agent"},
			})
		})
	}
	args = fs.Args()
	// -no-agent may come after the name and source too
	noAgent := fs.Lookup("no-agent").Value.String() == "true"
	var pos []string
	for _, a := range args {
		if a == "-no-agent" || a == "--no-agent" {
			noAgent = true
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) != 1 {
		usageError(stderr, "termetry new <name>", "termetry new")
		return 2
	}
	path, code := newDashboard(pos[0], examples.Named{Name: "starter", File: "starter.yaml", YAML: examples.Starter}, "", stdout, stderr)
	if code != 0 || !isatty.IsTerminal(os.Stdout.Fd()) {
		return code
	}
	return openNew(path, !noAgent, stderr)
}

// topName is the dashboard's name line (panes' keys are indented).
var topName = regexp.MustCompile(`(?m)^name: [^\r\n]*`)

// newDashboard writes sample s as <name>.yaml in the current folder.
// openNew opens a dashboard new just wrote, starting the coding agent with
// the starter's brief unless agent is false.
func openNew(path string, agent bool, stderr io.Writer) int {
	return open(path, flags{pixels: "auto", startAgent: agent, agentBrief: examples.StarterBrief}, stderr)
}

// note follows "wrote <path>:" ("" = new's).
func newDashboard(name string, s examples.Named, note string, stdout, stderr io.Writer) (string, int) {
	base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(name), ".yaml"), ".yml")
	if strings.Trim(base, ". ") == "" || base == string(filepath.Separator) {
		failf(stderr, "%q isn't a dashboard name: use letters, such as web-app", name)
		return "", 2
	}
	path := base + ".yaml"
	// every save writes version: first (spec, Versions), before name:
	nl := "\n"
	if bytes.Contains(s.YAML, []byte("\r\n")) {
		nl = "\r\n"
	}
	src := topName.ReplaceAll(s.YAML, []byte(fmt.Sprintf("version: %d%sname: %s", config.Version, nl, base)))
	src = bytes.Replace(src, []byte("termetry examples/"+s.File), []byte("termetry "+base), 1)
	// O_EXCL: never overwrite, and never follow a link at path (#263)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		failf(stderr, "%s already exists", path)
		return "", 1
	}
	if err == nil {
		_, err = f.Write(src)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		fail(stderr, err)
		return "", 1
	}
	st := styleFor(stdout)
	if note == "" {
		note = "its panes show sample data until you point them at yours; open it with"
	}
	fmt.Fprintf(stdout, "%swrote %s: %s %s\n", st.mark("ok"), st.bold(oneLine(path)), st.dim(note), "termetry "+base)
	return path, 0
}

func edit(name string, stderr io.Writer) int {
	path, err := config.Find(name)
	if err != nil {
		fail(stderr, err)
		return 1
	}
	if err := runEditor(path); err != nil {
		fail(stderr, err)
		return 1
	}
	return 0
}

// runEditor opens path in $VISUAL, else $EDITOR, else vi (notepad on
// Windows), and waits for it.
func runEditor(path string) error {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	if ed == "" {
		ed = "vi"
		if runtime.GOOS == "windows" {
			ed = "notepad"
		}
	}
	parts := strings.Fields(ed)
	cmd := exec.Command(parts[0], append(parts[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// folderArg is the folder name asks for, if it does (#224): it ends with a
// slash, or it's a folder and no dashboard has the name.
func folderArg(name string) (string, bool) {
	if name == "" || !config.IsFolder(name) {
		return "", false
	}
	if os.IsPathSeparator(name[len(name)-1]) {
		return name, true
	}
	_, err := config.Find(name)
	return name, err != nil
}

// open opens a dashboard, or the picker: on every dashboard termetry finds
// (name is ""), or on a folder's.
func open(name string, f flags, stderr io.Writer) int {
	var (
		path string
		raw  []byte
		d    = &config.Dashboard{} // the picker: nothing open until picked
	)
	settings, err := config.LoadSettings(catalog.Catalog{})
	if err != nil {
		fail(stderr, err)
		return 1
	}
	folder, isFolder := folderArg(name)
	if isFolder {
		name = ""
		if folder, err = filepath.Abs(folder); err != nil {
			fail(stderr, err)
			return 1
		}
	}
	if name != "" {
		if path, raw, d, err = load(name); err != nil {
			fail(stderr, err)
			return 1
		}
	} else if len(f.params) > 0 {
		fail(stderr, "-param needs a dashboard name")
		return 2
	}
	params, err := startParams(d, f.params)
	if err != nil {
		fail(stderr, err)
		return 2
	}
	for _, n := range settings.Notes {
		fmt.Fprintln(stderr, n)
	}

	cs := catalog.Connectors()
	s := &session{hist: history.Default(catalog.Catalog{})}
	defer s.stopWatch()

	comp := compositor(f)
	m := app.New(app.Options{
		Path:       path,
		Dashboard:  d,
		Connectors: cs,
		Loader:     data.NewLoader(cacheData()),
		Range:      f.rng,
		Pixels:     comp,
		History:    s.hist,
		Params:     params,
		Dashboards: func() []app.Choice { return choices(folder) },
		Folder:     folder,
		Open:       s.open,
		Pick:       name == "",
		Version:    buildInfo().Version,
		Agent:      settings.CodingAgent,
		StartAgent: f.startAgent,
		AgentBrief: f.agentBrief,
	})
	s.prog = program(m, comp)
	if path != "" {
		s.watch(path, raw, d)
	}
	return runProgram(s.prog, comp, stderr)
}

// load finds, reads and parses the dashboard called name (or at a path).
func load(name string) (string, []byte, *config.Dashboard, error) {
	path, err := config.Find(name)
	if err != nil {
		return "", nil, nil, err
	}
	raw, err := config.ReadFile(path)
	if err != nil {
		return "", nil, nil, err
	}
	d, err := config.Parse(raw, catalog.Catalog{})
	if err != nil {
		return "", nil, nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return path, raw, d, nil
}

// choices are the dashboards the picker offers (#141): the ones `termetry
// list` finds, or the ones in folder, each with its load error if it has one.
func choices(folder string) []app.Choice {
	var es []config.Entry
	if folder != "" {
		es = config.ListIn(folder)
	} else {
		es = config.List()
	}
	var out []app.Choice
	for _, e := range es {
		c := app.Choice{Name: e.Name, Path: e.Path, Folder: e.Folder}
		if _, _, _, err := load(e.Path); err != nil {
			c.Err = err
		}
		out = append(out, c)
	}
	return out
}

// session is the open dashboard's file: its history and the watch that
// reloads it. The picker moves both to the dashboard it opens.
type session struct {
	hist *history.Store
	prog *tea.Program
	stop func()
	tidy sync.Once
}

// open loads a dashboard the picker chose and watches it instead.
func (s *session) open(c app.Choice) (string, *config.Dashboard, error) {
	path, raw, d, err := load(c.Path)
	if err != nil {
		return "", nil, err
	}
	s.watch(path, raw, d)
	return path, d, nil
}

// watch records path's opening in history and reloads it when it changes,
// ending the watch on the file before it.
func (s *session) watch(path string, raw []byte, d *config.Dashboard) {
	s.stopWatch()
	s.hist.SaveBytes(path, raw, history.ByStart, "opened")
	s.tidy.Do(func() { go s.hist.RemoveMissing(time.Now()) }) // the first dashboard opened (#203)
	prev := d
	stop, err := config.Watch(path, catalog.Catalog{}, func(nd *config.Dashboard, raw []byte, err error) {
		if err != nil {
			s.prog.Send(app.ReloadMsg{Err: err})
			return
		}
		s.hist.SaveBytes(path, raw, history.ByFile, history.Summarize(prev, nd))
		prev = nd
		s.prog.Send(app.ReloadMsg{Dashboard: nd})
	})
	if err == nil {
		s.stop = stop
	}
}

func (s *session) stopWatch() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}

// compositor is the pixels compositor the -pixels flag asks for.
func compositor(f flags) *pixels.Compositor {
	on := f.pixels == "on" || (f.pixels == "auto" && pixels.Detect(os.Getenv))
	cw, ch := pixels.CellSize()
	return pixels.New(on, cw, ch)
}

// program is the full-screen program for m, wired to the compositor.
func program(m tea.Model, comp *pixels.Compositor) *tea.Program {
	prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseAllMotion())
	comp.Send = prog.Send
	return prog
}

func runProgram(prog *tea.Program, comp *pixels.Compositor, stderr io.Writer) int {
	_, err := prog.Run()
	if comp.Enabled {
		fmt.Print(pixels.Cleanup)
	}
	if err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		fail(stderr, err)
		return 1
	}
	return 0
}

// oneLine is text from a dashboard file (a title, a file name) made safe to
// print on one line of the terminal: no control characters, no line breaks
// (#391).
func oneLine(s string) string {
	return strings.ReplaceAll(render.Safe(s), "\n", " ")
}
