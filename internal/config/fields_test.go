package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

const fres = "/subscriptions/s/resourceGroups/g/providers/P.X/y/z"

// pane is a one-pane file whose pane has the given extra keys.
func pane(typ, extra string) string {
	q := "{connection: azure, kind: metrics, resource: " + fres + ", metric: M}"
	if typ == "table" {
		q = "{connection: azure, kind: logs, resource: " + fres + ", kql: T}"
	}
	return "name: x\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: " + typ + ", " + extra + "query: " + q + "}\n"
}

// TestFieldKeyErrors: the #65 field keys are checked, and each error names
// the key's path.
func TestFieldKeyErrors(t *testing.T) {
	cases := map[string][2]string{
		"decimals high":    {pane("line", "fields: {defaults: {decimals: 7}}, "), "pane 1 (a): fields.defaults.decimals 7: use 0 to 6"},
		"decimals neg":     {pane("line", "fields: {overrides: [{match: M, decimals: -1}]}, "), "fields.overrides[1].decimals -1: use 0 to 6"},
		"color unknown":    {pane("stat", "fields: {overrides: [{match: M, color: red}]}, "), `fields.overrides[1].color "red": use one of blue, teal, violet, pink, lime, sky, purple, sand, ok, info, warn, error`},
		"min over max":     {pane("table", "fields: {defaults: {min: 10, max: 5}}, "), "fields.defaults: min (10) must be less than max (5)"},
		"min equals max":   {pane("table", "fields: {defaults: {min: 5, max: 5}}, "), "min (5) must be less than max (5)"},
		"min vs defaults":  {pane("table", "fields: {defaults: {max: 5}, overrides: [{match: d, min: 8}]}, "), "fields.overrides[1]: min (8) must be less than max (5), with fields.defaults"},
		"bad unit":         {pane("line", "fields: {defaults: {unit: fraction}}, "), "ratio"},
		"bad good":         {pane("line", "fields: {defaults: {thresholds: {good: up, warn: 1}}}, "), "fields.defaults.thresholds.good \"up\": use one of low, high"},
		"no levels":        {pane("line", "fields: {defaults: {thresholds: {good: high}}}, "), "fields.defaults.thresholds: set warn, critical or both"},
		"low order":        {pane("line", "fields: {overrides: [{match: M, thresholds: {warn: 5, critical: 3}}]}, "), "fields.overrides[1].thresholds: with good: low, warn (5) must be less than critical (3)"},
		"low equal":        {pane("line", "fields: {defaults: {thresholds: {warn: 3, critical: 3}}}, "), "warn (3) must be less than critical (3)"},
		"high order":       {pane("line", "fields: {defaults: {thresholds: {good: high, warn: 0.9, critical: 0.95}}}, "), "with good: high, warn (0.9) must be greater than critical (0.95)"},
		"unknown key":      {pane("line", "fields: {defaults: {thresholds: {warn: 1, colour: red}}}, "), "colour"},
		"short line":       {pane("line", "height: 10, "), "pane 1 (a): height 10: a line pane needs at least 16 rows; use 16 or more, or leave it out"},
		"short table":      {pane("table", "height: 15, "), "a table pane needs at least 16 rows"},
		"string decimals":  {pane("line", "fields: {defaults: {decimals: two}}, "), "line 4"},
		"string threshold": {pane("line", "fields: {defaults: {thresholds: {warn: high}}}, "), "line 4"},
	}
	for name, c := range cases {
		_, err := config.Parse([]byte(c[0]), catalog.Catalog{})
		if err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: want an error containing %q, got %v", name, c[1], err)
		}
	}
	ok := []string{
		pane("line", "height: 16, fields: {defaults: {decimals: 0, unit: ratio, min: 0, max: 1, thresholds: {warn: 0.5}}}, "),
		pane("line", "fields: {defaults: {thresholds: {critical: 500}}}, "),
		pane("line", "fields: {defaults: {thresholds: {good: high, warn: 0.99, critical: 0.95}}}, "),
		pane("table", "fields: {defaults: {min: -5}, overrides: [{match: d, max: 10}, {match: e, decimals: 6}]}, "),
	}
	for _, src := range ok {
		if _, err := config.Parse([]byte(src), catalog.Catalog{}); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func f(v float64) *float64 { return &v }
func n(v int) *int         { return &v }

// TestFieldsMerge: overrides merge key by key over defaults, decimals: 0 is
// a real value, and thresholds are replaced whole.
func TestFieldsMerge(t *testing.T) {
	fs := &config.Fields{
		Defaults: config.FieldConfig{Unit: "ms", Decimals: n(2), Min: f(0), Max: f(100),
			Thresholds: &config.Thresholds{Warn: f(200), Critical: f(500)}},
		Overrides: []config.FieldOverride{
			{Match: "p95", FieldConfig: config.FieldConfig{Decimals: n(0), Thresholds: &config.Thresholds{Good: "high", Warn: f(10)}}},
			{Match: "p95", FieldConfig: config.FieldConfig{Max: f(50)}},
			{Match: "avail", FieldConfig: config.FieldConfig{Unit: "ratio"}},
		},
	}
	got := fs.For("p95")
	want := config.FieldConfig{Unit: "ms", Decimals: n(0), Min: f(0), Max: f(50),
		Thresholds: &config.Thresholds{Good: "high", Warn: f(10)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("p95: %s", show(got))
	}
	if got.Thresholds.Critical != nil {
		t.Error("an override replaces thresholds whole: critical shouldn't carry over")
	}
	if a := fs.For("avail"); a.Unit != "ratio" || *a.Decimals != 2 || *a.Thresholds.Critical != 500 {
		t.Errorf("avail: %s", show(a))
	}
	// For hands out copies: changing one doesn't change the file
	got.Thresholds.Warn = f(99)
	*got.Decimals = 5
	if *fs.Overrides[0].Thresholds.Warn != 10 || *fs.Overrides[0].Decimals != 0 {
		t.Error("For shares pointers with the file")
	}
}

func show(c config.FieldConfig) string {
	s := c.Unit
	if c.Decimals != nil {
		s += " decimals " + string(rune('0'+*c.Decimals))
	}
	if c.Thresholds != nil {
		s += " thresholds " + c.Thresholds.Good
	}
	return s
}

// TestFieldKeysRoundTrip: the new keys survive Marshal and Parse, decimals:
// 0 included, and Clone doesn't share them.
func TestFieldKeysRoundTrip(t *testing.T) {
	src := pane("table", "fields: {defaults: {decimals: 0, unit: ratio, min: 0.5, max: 1}, overrides: [{match: d, thresholds: {good: high, warn: 0.99, critical: 0.9}}]}, ")
	d, err := config.Parse([]byte(src), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := config.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "decimals: 0") {
		t.Errorf("decimals: 0 was dropped:\n%s", out)
	}
	d2, err := config.Parse(out, catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d, d2) {
		t.Errorf("round trip changed the dashboard:\n%s", out)
	}
	c := d.Clone()
	*c.Panes[0].Fields.Defaults.Decimals = 3
	*c.Panes[0].Fields.Overrides[0].Thresholds.Warn = 1
	if *d.Panes[0].Fields.Defaults.Decimals != 0 || *d.Panes[0].Fields.Overrides[0].Thresholds.Warn != 0.99 {
		t.Error("Clone shares field settings")
	}
}
