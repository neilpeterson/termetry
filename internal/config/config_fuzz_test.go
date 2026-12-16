package config_test

import (
	"testing"

	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// FuzzParse: a dashboard file is untrusted input. Parse (YAML decoding, the
// old-format upgrade and validation) returns an error for anything it can't
// use and never panics; what it accepts can be written back with Marshal,
// cloned and searched for placeholders.
func FuzzParse(f *testing.F) {
	for _, s := range examples.Samples {
		f.Add(s.YAML)
	}
	f.Add([]byte(`name: old
panes:
  - title: a
    type: line
    metric:
      resource: /subscriptions/s/resourceGroups/g/providers/P.X/y/z
      name: Requests
      split: Code
      unit: ms
  - title: b
    type: table
    query:
      resource: /subscriptions/s/resourceGroups/g/providers/P.X/y/z
      kql: T | take 5
`))
	f.Add([]byte("name: x\npanes: []\n"))
	f.Add([]byte("not: [valid"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_ = config.IsOld(data)
		d, err := config.Parse(data, catalog.Catalog{})
		if err != nil {
			return
		}
		_ = config.Placeholders(d)
		for _, p := range d.Panes {
			_ = p.AllQueries()
			_ = d.Placeholder(p)
		}
		_ = d.Clone()
		if _, err := config.Marshal(d); err != nil {
			t.Fatalf("a dashboard that parsed doesn't marshal: %v", err)
		}
	})
}
