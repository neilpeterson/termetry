package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestHelpLayout (#197): every section's text starts at one column and
// fits 80 columns; plain output has no escape codes.
func TestHelpLayout(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-h"}, &out, &errb); code != 0 || errb.Len() > 0 {
		t.Fatalf("-h: exit %d, stderr %q", code, errb.String())
	}
	help := out.String()
	if strings.Contains(help, "\x1b") {
		t.Error("plain help has escape codes")
	}
	for _, want := range []string{"\nUSAGE\n", "\nDASHBOARDS\n", "\nCHECK AND SHARE\n", "\nAGENTS\n", "\nSETUP\n", "\nFLAGS\n", "\nEXAMPLES\n", "  $ termetry demo\n"} {
		if !strings.Contains(help, want) {
			t.Errorf("help has no %q", want)
		}
	}
	col := -1
	section := ""
	for _, l := range strings.Split(help, "\n") {
		if width(l) > helpWidth {
			t.Errorf("wider than %d: %q", helpWidth, l)
		}
		if l != "" && l[0] != ' ' {
			section = l
			continue
		}
		if section == "USAGE" || section == "EXAMPLES" || !strings.HasPrefix(l, "  ") || strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Fields(l)
		i := strings.Index(l, "   ") // the gap before the text
		if i < 0 {
			continue
		}
		at := i + len(l[i:]) - len(strings.TrimLeft(l[i:], " "))
		if col < 0 {
			col = at
		} else if at != col {
			t.Errorf("%s: %q starts its text at %d, not %d", section, f[0], at, col)
		}
	}
}

// TestStyled: on a terminal, help and errors are colored and marked;
// plain, the same words.
func TestStyled(t *testing.T) {
	on := style{on: true}
	if s := on.mark("error"); !strings.Contains(s, "✗") || !strings.Contains(s, "\x1b[31m") {
		t.Errorf("error mark %q", s)
	}
	if s := (style{}).mark("ok") + (style{}).bold("x"); s != "x" {
		t.Errorf("plain %q", s)
	}
	var b bytes.Buffer
	fail(&b, "bad\x1b]52;c;eA==\x07 thing", "a hint")
	if strings.ContainsRune(b.String(), '\x1b') || !strings.HasSuffix(b.String(), " thing\n  a hint\n") {
		t.Errorf("fail: %q", b.String())
	}
	t.Setenv("NO_COLOR", "1")
	if styleFor(nil).on {
		t.Error("NO_COLOR is colored")
	}
}

// TestCommandHelp (#197): a command's -h is its help on stdout, exit 0;
// a bad flag is one error line and where the help is, exit 2.
func TestCommandHelp(t *testing.T) {
	for _, args := range [][]string{{"check", "-h"}, {"export", "-h"}, {"new", "-h"}, {"skills", "-h"}, {"skills", "install", "-h"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 || !strings.Contains(out.String(), "\nUSAGE\n") || errb.Len() > 0 {
			t.Errorf("%v: exit %d\n%s%s", args, code, out.String(), errb.String())
		}
	}
	// every command in termetry -h has its own page, and -h, -help and
	// --help after it are never a name or an argument (#322)
	for _, sec := range commandHelp {
		for _, r := range sec.rows {
			if r.name == "help" {
				continue // the general help
			}
			for _, h := range []string{"-h", "-help", "--help"} {
				for _, args := range [][]string{{r.name, h}, {r.name, "web-app", h}} {
					var out, errb bytes.Buffer
					code := run(args, &out, &errb)
					title, _, _ := strings.Cut(out.String(), "\n")
					if code != 0 || errb.Len() > 0 || !strings.HasPrefix(title, "termetry "+r.name+" · ") || !strings.Contains(out.String(), "\nUSAGE\n") {
						t.Errorf("%v: exit %d\n%s%s", args, code, out.String(), errb.String())
					}
				}
			}
		}
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-nope"}, &out, &errb); code != 2 || errb.String() != "flag provided but not defined: -nope\n  termetry -h shows the flags\n" {
		t.Errorf("-nope: exit %d, %q", code, errb.String())
	}
}
