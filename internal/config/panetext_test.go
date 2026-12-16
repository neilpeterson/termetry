package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const commented = `# my dashboard
name: edge   # the header
range: 4h
panes:
  # the main chart
  - title: front door
    type: line
    query:
      kind: logs
      kql: |
        AppRequests

        | summarize count() by bin(TimeGenerated, _grain)
    # a comment inside the pane

  # the table, below
  - title: requests
    type: table
    query: {kind: logs, kql: AppRequests}
# trailing notes
theme: ember
`

// TestPaneText (#181): a pane's text comes out without its list indent,
// comments inside it included and the ones around it left out.
func TestPaneText(t *testing.T) {
	got, err := PaneText([]byte(commented), 0)
	want := "title: front door\ntype: line\nquery:\n  kind: logs\n  kql: |\n    AppRequests\n\n    | summarize count() by bin(TimeGenerated, _grain)\n# a comment inside the pane\n"
	if err != nil || got != want {
		t.Fatalf("pane 1: %v\n%q\nwant\n%q", err, got, want)
	}
	got, _ = PaneText([]byte(commented), 1)
	if got != "title: requests\ntype: table\nquery: {kind: logs, kql: AppRequests}\n" {
		t.Errorf("pane 2 (last, before a top-level key): %q", got)
	}
	if _, err := PaneText([]byte(commented), 2); err == nil {
		t.Error("no pane 3")
	}
	if _, err := PaneText([]byte("name: x\npanes: [{title: a, type: text}]\n"), 0); err == nil || !strings.Contains(err.Error(), "inline") {
		t.Errorf("inline list: %v", err)
	}
}

// TestSplicePane: an edit replaces only that pane; everything else,
// comments included, is byte-for-byte the same.
func TestSplicePane(t *testing.T) {
	raw := []byte(commented)
	out, err := SplicePane(raw, 1, "title: recent requests\ntype: table\n# why\nquery: {kind: logs, kql: AppRequests | take 5}\n")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(commented, "  - title: requests\n    type: table\n    query: {kind: logs, kql: AppRequests}\n",
		"  - title: recent requests\n    type: table\n    # why\n    query: {kind: logs, kql: AppRequests | take 5}\n", 1)
	if string(out) != want {
		t.Errorf("splice:\n%s", out)
	}
	if _, err := SplicePane(raw, 0, "  \n"); err == nil {
		t.Error("an empty pane is refused")
	}
	crlf := []byte(strings.ReplaceAll(commented, "\n", "\r\n"))
	out, _ = SplicePane(crlf, 1, "title: x\ntype: text\n")
	if bytes.Contains(bytes.ReplaceAll(out, []byte("\r\n"), nil), []byte("\n")) {
		t.Error("a CRLF file keeps CRLF")
	}
}

// TestSpliceRoundTrip: splicing every pane's own text back gives the same
// file, for the example and the test dashboards, and the result parses the same.
func TestSpliceRoundTrip(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "examples", "*.yaml"))
	files = append(files, filepath.Join("..", "..", "testdata", "dashboards", "*.yaml"))
	more, _ := filepath.Glob(files[len(files)-1])
	files = append(files[:len(files)-1], more...)
	if len(files) < 3 {
		t.Fatalf("files: %v", files)
	}
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		d, err := parse(raw, nil)
		if err != nil {
			continue // a fixture that's invalid on purpose
		}
		for i := range d.Panes {
			txt, err := PaneText(raw, i)
			if err != nil {
				t.Errorf("%s pane %d: %v", filepath.Base(f), i+1, err)
				continue
			}
			out, err := SplicePane(raw, i, txt)
			if err != nil || !bytes.Equal(out, raw) {
				t.Errorf("%s pane %d: the round trip changed the file: %v", filepath.Base(f), i+1, err)
			}
		}
	}
}
