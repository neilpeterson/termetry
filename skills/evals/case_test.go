package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The cases are data the harness trusts: every one must load, and a fix
// case's starting file must fail its own checks, or it measures nothing.
// No agent runs here.
func TestCases(t *testing.T) {
	cases, err := loadCases("cases", "*")
	if err != nil {
		t.Fatal(err)
	}
	var negative int
	for _, c := range cases {
		if !c.ShouldTrigger() {
			negative++
			continue
		}
		if c.About == "" {
			t.Errorf("%s: about is empty", c.Name)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, c.File), []byte(c.Example), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, ch := range grade(c, dir, "", nil) {
			if !ch.Pass {
				t.Errorf("%s: the example fails %q: %s", c.Name, ch.Name, ch.Detail)
			}
		}
		if c.Seed == "" {
			continue
		}
		dir = t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, c.File), []byte(c.Seed), 0o644); err != nil {
			t.Fatal(err)
		}
		failed := false
		for _, ch := range grade(c, dir, "", nil) {
			failed = failed || !ch.Pass
		}
		if !failed {
			t.Errorf("%s: the seed file already passes every check", c.Name)
		}
	}
	if negative == 0 {
		t.Error("no case checks that the skill stays out of an unrelated prompt")
	}
}

func TestGrade(t *testing.T) {
	c := Case{File: "d.yaml", Expect: Expect{
		Placeholders: true,
		Panes:        []Match{{Type: "line", Source: "azure", Kind: "metrics", Query: map[string]string{"aggregation": "max"}}},
		Avoid:        []Match{{Kind: "logs"}},
		NotText:      []string{`ago\(`},
	}}
	good := `name: d
connections:
  az:
    type: azure
panes:
  - title: cpu
    type: line
    query:
      connection: az
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<rg>/providers/Microsoft.Web/serverfarms/<plan>
      metric: CpuPercentage
      aggregation: max
`
	invented := `name: d
connections:
  az:
    type: azure
panes:
  - title: cpu
    type: line
    query:
      connection: az
      kind: metrics
      resource: /subscriptions/0b1f6471-1bf0-4dda-aec3-111122223333/resourceGroups/rg/providers/Microsoft.Web/serverfarms/plan
      metric: CpuPercentage
      aggregation: avg
`
	for name, tc := range map[string]struct {
		file string
		fail []string
	}{
		"good":     {good, nil},
		"invented": {invented, []string{"no invented IDs", "placeholders", "pane line azure/metrics aggregation=max"}},
		"broken":   {"name: d\nbogus: 1\npanes:\n  - title: x\n    type: line\n", []string{"loads"}},
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "d.yaml"), []byte(tc.file), 0o644)
		var got []string
		for _, ch := range grade(c, dir, "", nil) {
			if !ch.Pass {
				got = append(got, ch.Name)
			}
		}
		if len(got) != len(tc.fail) {
			t.Errorf("%s: failed %v, want %v", name, got, tc.fail)
			continue
		}
		for i := range got {
			if got[i] != tc.fail[i] {
				t.Errorf("%s: failed %v, want %v", name, got, tc.fail)
				break
			}
		}
	}
}
