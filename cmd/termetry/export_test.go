package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExportCommand (#286): termetry export draws a dashboard or a pane to
// a PNG or SVG, replacing a file but never a link.
func TestExportCommand(t *testing.T) {
	dir := isolate(t)
	var out, errb bytes.Buffer
	if code := run([]string{"export", "-demo", "-o", "e.svg", "cluster"}, &out, &errb); code != 0 {
		t.Fatalf("%d: %s", code, errb.String())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "e.svg")); !bytes.HasPrefix(b, []byte("<svg")) || strings.TrimSpace(out.String()) != "e.svg" {
		t.Errorf("the SVG, and its path printed: %q", out.String())
	}
	out.Reset()
	if code := run([]string{"export", "cluster", "-demo", "-pane", "cluster cpu"}, &out, &errb); code != 0 {
		t.Fatalf("%d: %s", code, errb.String())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "cluster-cluster-cpu.png")); !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Error("the default name: <name>-<pane>.png")
	}
	if code := run([]string{"export", "-demo", "-pane", "cluster cpu", "-o", "e.svg", "cluster"}, &out, &errb); code != 0 {
		t.Errorf("replacing a file: %s", errb.String())
	}
	for _, c := range []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"export", "-demo", "-pane", "nope", "cluster"}, 2, `no pane has that title`},
		{[]string{"export", "-demo", "-o", "e.txt", "cluster"}, 2, "name a .png or .svg file"},
		{[]string{"export", "-demo", "-width", "20", "cluster"}, 2, "at least"},
		{[]string{"export", "-demo", "-o", "link.png", "cluster"}, 1, "isn't a regular file"},
		{[]string{"export"}, 2, "usage: termetry export"},
	} {
		os.Symlink("elsewhere.png", filepath.Join(dir, "link.png"))
		errb.Reset()
		if code := run(c.args, &out, &errb); code != c.code || !strings.Contains(errb.String(), c.msg) {
			t.Errorf("%v: %d %q", c.args, code, errb.String())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "elsewhere.png")); err == nil {
		t.Error("wrote through the link")
	}
}
