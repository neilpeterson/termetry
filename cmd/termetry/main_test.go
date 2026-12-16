package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("APPDATA", filepath.Join(dir, "cfg")) // Windows reads %APPDATA%
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(dir)
	var out, errb bytes.Buffer
	if code := run([]string{"new", "edge"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "wrote edge.yaml") {
		t.Fatalf("new: %d %s %s", code, out.String(), errb.String())
	}
	if code := run([]string{"new", "edge"}, &out, &errb); code == 0 {
		t.Error("new should refuse to overwrite")
	}
	b, _ := os.ReadFile("edge.yaml")
	if !strings.Contains(string(b), "name: edge") || !strings.Contains(string(b), "type: demo") || !strings.Contains(string(b), "type: table") {
		t.Errorf("starter file:\n%s", b)
	}
	out.Reset()
	if code := run([]string{"validate", "edge"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "edge.yaml: valid (2 panes)") {
		t.Errorf("validate: %d %s", code, out.String())
	}
	// the old form still validates
	os.WriteFile("old.yaml", []byte("name: old\npanes:\n- {title: a, type: line, metric: {resource: /subscriptions/s/resourceGroups/g/providers/P.X/y/z, name: M, unit: ms}}\n"), 0o644)
	if code := run([]string{"validate", "old"}, &out, &errb); code != 0 {
		t.Errorf("validate old: %d %s", code, errb.String())
	}
	os.WriteFile("bad.yaml", []byte("name: bad\npanes:\n- {title: a, type: radar}\n"), 0o644)
	errb.Reset()
	if code := run([]string{"validate", "bad"}, &out, &errb); code == 0 || !strings.Contains(errb.String(), `type "radar"`) {
		t.Errorf("validate bad: %d %s", code, errb.String())
	}
	out.Reset()
	run([]string{"list"}, &out, &errb)
	if !strings.Contains(out.String(), "edge") || !strings.Contains(out.String(), "bad") || !strings.Contains(out.String(), "old") {
		t.Errorf("list: %s", out.String())
	}
	if code := run([]string{"-style", "blocks", "edge"}, &out, &errb); code != 2 {
		t.Error("-style is gone (#154)")
	}
	if code := run([]string{"-range", "2h", "edge"}, &out, &errb); code != 2 {
		t.Error("bad range flag")
	}
	if code := run([]string{"missing"}, &out, &errb); code != 1 {
		t.Error("missing dashboard")
	}
}

// TestParamFlag (#39): -param name=value is repeatable and checked against
// the dashboard's parameters before anything opens.
func TestParamFlag(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("APPDATA", filepath.Join(dir, "cfg"))
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(dir)
	os.WriteFile("p.yaml", []byte(`name: p
parameters:
  - {name: env, type: choice, choices: [prod, staging]}
  - {name: region, type: text, default: westus2}
panes:
  - {title: "${env}", type: line, query: {kind: metrics, resource: "/subscriptions/s/resourceGroups/rg-${env}/providers/P.X/y/z", metric: M}}
`), 0o644)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"-param", "env=dev", "p"}, `"dev" is not one of prod, staging`},
		{[]string{"-param", "region=x' or 1==1", "p"}, "letters, digits"},
		{[]string{"-param", "nope=1", "p"}, "no parameter named nope (parameters: env, region)"},
		{[]string{"-param", "env=prod", "-param", "env=staging", "p"}, "given twice"},
		{[]string{"-param", "env", "p"}, "name=value"},
		{[]string{"-param", "x=1", "demo"}, "no parameter"},
		{[]string{"p", "-param", "env=dev"}, `"dev" is not one of prod, staging`}, // flags after the name (#269)
		{[]string{"demo", "-param", "x=1"}, "no parameter"},
	}
	for _, c := range cases {
		var out, errb bytes.Buffer
		if code := run(c.args, &out, &errb); code != 2 || !strings.Contains(errb.String(), c.want) {
			t.Errorf("%v: %d %q, want %q", c.args, code, errb.String(), c.want)
		}
	}
	d, err := config.Load("p.yaml", catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := startParams(d, paramFlag{"env=staging", "region=eastus"})
	if err != nil || got["env"] != "staging" || got["region"] != "eastus" {
		t.Errorf("%v %v", got, err)
	}
}

// TestNewFrom: `termetry new` writes the example, named after the file,
// and it validates.
func TestNewFrom(t *testing.T) {
	isolate(t)
	var out, errb bytes.Buffer
	if code := run([]string{"new", "my-cluster"}, &out, &errb); code != 0 {
		t.Fatalf("new: %d %s", code, errb.String())
	}
	b, _ := os.ReadFile("my-cluster.yaml")
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) // a Windows checkout may be CRLF
	if !strings.Contains(string(b), "\nname: my-cluster\n") || strings.Contains(string(b), "examples/cluster.yaml") {
		t.Errorf("the starter file keeps the example's name or path:\n%s", b)
	}
	out.Reset()
	if code := run([]string{"validate", "my-cluster"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "valid") {
		t.Errorf("validate: %d %s %s", code, out.String(), errb.String())
	}
	if code := run([]string{"new", "-from", "cluster", "x"}, &out, &errb); code != 2 {
		t.Errorf("-from is gone: %d", code)
	}
	if code := run([]string{"new"}, &out, &errb); code != 2 {
		t.Errorf("no name: %d", code)
	}
	// a CRLF checkout (Windows) keeps its line endings
	crlf := examples.Named{Name: "cluster", File: "cluster.yaml", YAML: bytes.ReplaceAll(bytes.ReplaceAll(examples.Cluster, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))}
	if _, code := newDashboard("crlf", crlf, "", &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	if got, _ := os.ReadFile("crlf.yaml"); !bytes.Contains(got, []byte("\nname: crlf\r\n")) {
		t.Errorf("the name line lost its CRLF:\n%q", got)
	}
	// plain new is the blank starter (#336)
	if code := run([]string{"new", "plain"}, &out, &errb); code != 0 {
		t.Fatal(errb.String())
	}
	got, _ := os.ReadFile("plain.yaml")
	nl := "\n" // a Windows checkout has CRLF, and version: follows the file's line ending
	if bytes.Contains(examples.Starter, []byte("\r\n")) {
		nl = "\r\n"
	}
	if want := strings.Replace(string(examples.Starter), "name: starter", fmt.Sprintf("version: %d%sname: plain", config.Version, nl), 1); string(got) != want {
		t.Errorf("plain new isn't the blank starter, with version: before name:\n%s", got)
	}
	// no sources: a second word is a usage error
	errb.Reset()
	if code := run([]string{"new", "x", "azure"}, &out, &errb); code != 2 {
		t.Errorf("new x azure: %d %s", code, errb.String())
	}
	if got, _ := os.ReadFile("crlf.yaml"); !bytes.Contains(got, []byte(fmt.Sprintf("\nversion: %d\r\nname: crlf\r\n", config.Version))) {
		t.Errorf("version: in a CRLF file:\n%q", got)
	}
	// never through a link, never an empty name (#263)
	os.Symlink("elsewhere.yaml", "linked.yaml")
	if code := run([]string{"new", "linked"}, &out, &errb); code == 0 {
		t.Error("new wrote through a dangling symlink")
	}
	if _, err := os.Stat("elsewhere.yaml"); err == nil {
		t.Error("new created the symlink's target")
	}
	for _, bad := range []string{"", ".", ".yaml"} {
		if code := run([]string{"new", bad}, &out, &errb); code != 2 {
			t.Errorf("new %q: exit %d, want 2", bad, code)
		}
	}
}

// TestValidateSafe (#391): text from the file that validate prints (the
// titles of panes waiting on a placeholder) has no control characters.
func TestValidateSafe(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("APPDATA", filepath.Join(dir, "cfg"))
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(dir)
	src := "name: t\npanes:\n- {title: \"a\\e]0;x\\a\\nb\", type: line, metric: {resource: /subscriptions/<sub>/resourceGroups/g/providers/P.X/y/z, name: M, unit: ms}}\n"
	os.WriteFile("t.yaml", []byte(src), 0o644)
	var out, errb bytes.Buffer
	if code := run([]string{"validate", "t"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "<placeholders> for") {
		t.Fatalf("validate: %d %q %q", code, out.String(), errb.String())
	}
	s := out.String()
	if strings.ContainsAny(s, "\x1b\a") || strings.Count(s, "\n") != 1 {
		t.Errorf("control characters reached the output: %q", s)
	}
}
