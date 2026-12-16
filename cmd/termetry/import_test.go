package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

func TestGrafanaTitle(t *testing.T) {
	for in, want := range map[string]string{
		`{"title":"Node Exporter Full","panels":[]}`:                                         "Node Exporter Full",
		`{"title":"Old","rows":[]}`:                                                          "Old",
		`{"dashboard":{"title":"Ops","panels":[]},"meta":{}}`:                                "Ops",
		`{"apiVersion":"dashboard.grafana.app/v2beta1","spec":{"title":"V2","elements":{}}}`: "V2",
	} {
		if got, err := grafanaTitle([]byte(in)); got != want || err != nil {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, in := range []string{`not json`, `{"name":"x"}`, `{"title":"no panels"}`, `[]`} {
		if _, err := grafanaTitle([]byte(in)); err == nil {
			t.Errorf("%s: no error", in)
		}
	}
	for in, want := range map[string]string{"Node Exporter Full!": "node-exporter-full", "  ": "imported", strings.Repeat("ab ", 40): strings.TrimRight(strings.Repeat("ab-", 20), "-")} {
		if s := slug(in); s != want {
			t.Errorf("slug(%q) = %q", in, s)
		}
	}
}

// TestImport (#314): piped, import writes the placeholder dashboard, which
// loads, and prints the agent's brief with both paths; it never overwrites,
// and refuses a file that isn't a Grafana export.
func TestImport(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.WriteFile("ops.json", []byte(`{"title":"Ops Board","panels":[]}`), 0o644)
	var out, errb bytes.Buffer
	if code := run([]string{"import", "ops.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	abs, _ := filepath.Abs("ops-board.yaml")
	src, _ := filepath.Abs("ops.json")
	for _, want := range []string{"wrote ops-board.yaml", "the brief for your coding agent", abs, src, "references/import-grafana.md", "never edit the export"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out.String())
		}
	}
	raw, err := os.ReadFile("ops-board.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := config.Parse(raw, catalog.Catalog{})
	if err != nil || d.Name != "ops-board" || len(d.Panes) != 1 || !strings.Contains(string(raw), "## Importing ops.json") {
		t.Fatalf("placeholder: %v\n%s", err, raw)
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"import", "ops.json"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "already exists") {
		t.Errorf("overwrite: exit %d %s", code, errb.String())
	}
	if code := run([]string{"import", "-o", "mine", "ops.json"}, &out, &errb); code != 0 {
		t.Errorf("-o: exit %d %s", code, errb.String())
	} else if _, err := os.Stat("mine.yaml"); err != nil {
		t.Error("-o: no mine.yaml")
	}
	os.WriteFile("x.json", []byte(`{"name":"x"}`), 0o644)
	errb.Reset()
	if code := run([]string{"import", "x.json"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "isn't a Grafana dashboard export") {
		t.Errorf("not an export: exit %d %s", code, errb.String())
	}
	if code := run([]string{"import"}, &out, &errb); code != 2 {
		t.Errorf("no file: exit %d", code)
	}
}
