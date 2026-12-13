package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-isatty"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/render"
)

// The command line's look (#197): bold for titles and names, gray for
// what's secondary, and green, yellow and red only where a line says ok,
// warn or error. The terminal's own 16 colors, not truecolor, so the
// output follows the user's terminal theme, light or dark. Color only on
// a terminal: a pipe, a file, NO_COLOR or TERM=dumb get the same words,
// plain.
const (
	sgrBold   = "1"
	sgrGray   = "90"
	sgrGreen  = "32"
	sgrYellow = "33"
	sgrRed    = "31"
)

// helpWidth is the width help is wrapped to.
const helpWidth = 80

// style writes color when its writer is a terminal.
type style struct{ on bool }

// styleFor is the style for w: color when w is a terminal and neither
// NO_COLOR nor TERM=dumb is set.
func styleFor(w io.Writer) style {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return style{}
	}
	return style{on: isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())}
}

func (s style) paint(sgr, t string) string {
	if !s.on || t == "" {
		return t
	}
	return "\x1b[" + sgr + "m" + t + "\x1b[0m"
}

func (s style) bold(t string) string { return s.paint(sgrBold, t) }
func (s style) dim(t string) string  { return s.paint(sgrGray, t) }

// head is a section title: capitals, bold.
func (s style) head(t string) string { return s.bold(strings.ToUpper(t)) }

// status colors a status word: ok green, warn yellow, error red.
func (s style) status(st, t string) string {
	switch st {
	case "ok":
		return s.paint(sgrGreen, t)
	case "warn":
		return s.paint(sgrYellow, t)
	case "error":
		return s.paint(sgrRed, t)
	}
	return t
}

// mark is a line's leading sign on a terminal: ✓ ok, ! warn, ✗ error.
// Plain output has none, so scripts read the same words either way.
func (s style) mark(st string) string {
	if !s.on {
		return ""
	}
	return s.status(st, map[string]string{"ok": "✓", "warn": "!", "error": "✗"}[st]) + " "
}

// fail writes an error line to w: on a terminal a red ✗ and the message
// bright, then any hints dim and indented; plain, the same words.
func fail(w io.Writer, msg any, hints ...string) {
	s := styleFor(w)
	fmt.Fprintln(w, s.mark("error")+s.bold(render.Safe(fmt.Sprint(msg))))
	for _, h := range hints {
		fmt.Fprintln(w, "  "+s.dim(h))
	}
}

// failf is fail with a format.
func failf(w io.Writer, format string, a ...any) { fail(w, fmt.Sprintf(format, a...)) }

// usageError is a usage error: the command's usage line, and where its
// help is. Not the whole help: the mistake stays on screen.
func usageError(w io.Writer, line, cmd string) {
	s := styleFor(w)
	fmt.Fprintln(w, s.mark("error")+s.bold("usage: ")+line)
	fmt.Fprintln(w, "  "+s.dim(cmd+" -h shows the details"))
}

// helpRow is a line of a help section: a command or flag, its arguments,
// and what it does.
type helpRow struct{ name, args, text string }

// helpSection is a titled block of rows.
type helpSection struct {
	title string
	rows  []helpRow
}

// helpPage is a command's help.
type helpPage struct {
	intro    string // a line under the title, or the command's purpose
	usage    []helpRow
	sections []helpSection
	examples []string
	footer   string
}

// writeHelp writes p to w, every section's text in one aligned column; a
// row too long for the column puts its text on the next line, at the column.
func writeHelp(w io.Writer, title string, p helpPage) {
	s := styleFor(w)
	var b strings.Builder
	b.WriteString(title + "\n")
	if p.intro != "" {
		b.WriteString("\n")
		for _, l := range wrap(p.intro, helpWidth) {
			b.WriteString(l + "\n")
		}
	}
	all := append([]helpSection{{title: "usage", rows: p.usage}}, p.sections...)
	// the usage lines have their own column; the sections share one
	column := func(secs []helpSection) int {
		col := 0
		for _, sec := range secs {
			for _, r := range sec.rows {
				if n := width(r.name + " " + r.args); n > col && n <= 28 {
					col = n
				}
			}
		}
		return col + 2 + 3 // indent, gap
	}
	for i, sec := range all {
		if len(sec.rows) == 0 {
			continue
		}
		col := column(all[1:])
		if i == 0 {
			col = column(all[:1])
		}
		b.WriteString("\n" + s.head(sec.title) + "\n")
		for _, r := range sec.rows {
			left := strings.TrimSpace(r.name + " " + r.args)
			line := "  " + left
			pad := col - 2 - width(left)
			var text []string
			if r.text != "" {
				text = wrap(r.text, helpWidth-col)
			}
			if len(text) == 0 {
				b.WriteString(line + "\n")
				continue
			}
			if pad < 3 {
				b.WriteString(line + "\n")
				pad, line = col, ""
			}
			for i, t := range text {
				if i > 0 {
					line, pad = "", col
				}
				b.WriteString(line + strings.Repeat(" ", pad) + t + "\n")
			}
		}
	}
	if len(p.examples) > 0 {
		b.WriteString("\n" + s.head("examples") + "\n")
		for _, e := range p.examples {
			b.WriteString("  $ " + e + "\n")
		}
	}
	if p.footer != "" {
		b.WriteString("\n")
		for _, l := range wrap(p.footer, helpWidth) {
			b.WriteString(l + "\n")
		}
	}
	io.WriteString(w, b.String())
}

// flagRows are fs's flags as help rows, in the order given by order (the
// rest sorted after), with args naming each flag's value.
func flagRows(fs *flag.FlagSet, args map[string]string, order ...string) []helpRow {
	seen := map[string]bool{}
	var names []string
	for _, n := range order {
		if fs.Lookup(n) != nil {
			names, seen[n] = append(names, n), true
		}
	}
	var rest []string
	fs.VisitAll(func(f *flag.Flag) {
		if !seen[f.Name] {
			rest = append(rest, f.Name)
		}
	})
	sort.Strings(rest)
	var rows []helpRow
	for _, n := range append(names, rest...) {
		f := fs.Lookup(n)
		rows = append(rows, helpRow{name: "-" + n, args: args[n], text: f.Usage})
	}
	return rows
}

// rangeList is the ranges, for flag help.
func rangeList() string { return strings.Join(config.Ranges, " ") }

func width(s string) int { return utf8.RuneCountInString(s) }

// wrap breaks s into lines of at most n runes, at spaces.
func wrap(s string, n int) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, w := range strings.Fields(para) {
			if line != "" && width(line)+1+width(w) > n {
				lines = append(lines, line)
				line = ""
			}
			if line != "" {
				line += " "
			}
			line += w
		}
		lines = append(lines, line)
	}
	return lines
}

// quiet stops fs printing its own errors and help: flagError writes them.
func quiet(fs *flag.FlagSet) {
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
}

// flagError handles a flag parse error: -h prints the help to stdout and
// exits 0; anything else is a usage error, with where the help is.
func flagError(err error, stdout, stderr io.Writer, cmd string, help func(io.Writer)) int {
	if errors.Is(err, flag.ErrHelp) {
		help(stdout)
		return 0
	}
	fail(stderr, err, cmd+" -h shows the flags")
	return 2
}
