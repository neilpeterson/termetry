package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

func root(t *testing.T) string {
	t.Helper()
	wd, _ := os.Getwd()
	return filepath.Join(wd, "..", "..")
}

func TestSampleLoads(t *testing.T) {
	d, err := config.Load(filepath.Join(root(t), "testdata", "dashboards", "edge.yaml"), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "sample" || len(d.Panes) != 3 {
		t.Fatalf("got %q with %d panes", d.Name, len(d.Panes))
	}
	if d.Panes[0].Type != "line" || d.Panes[1].Query.String("split") != "GatewayResponseCodeCategory" || d.Panes[2].Width != "full" {
		t.Errorf("unexpected panes: %+v", d.Panes)
	}
	if got := config.Placeholders(d); len(got) != 3 {
		t.Errorf("placeholders: %v", got)
	}
	if strings.Contains(string(mustRead(t, filepath.Join(root(t), "testdata", "dashboards", "edge.yaml"))), "/subscriptions/0") {
		t.Error("examples must use placeholder IDs")
	}
}

func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestErrors(t *testing.T) {
	const res = "/subscriptions/s/resourceGroups/g/providers/P.X/y/z"
	cases := map[string][2]string{
		"unknown key":       {"name: x\npanes: []\ncolor: red\n", "line 3"},
		"bad range":         {"name: x\nrange: 2h\npanes:\n- {title: a, type: table, query: {kind: logs, resource: " + res + ", kql: T}}\n", "range"},
		"no query":          {"name: x\npanes:\n- {title: a, type: line}\n", "query is required"},
		"bad type":          {"name: x\npanes:\n- {title: a, type: radar, query: {kind: logs, resource: " + res + ", kql: T}}\n", "use one of line, table"},
		"bad agg":           {"name: x\npanes:\n- {title: a, type: line, query: {kind: metrics, resource: " + res + ", metric: M, aggregation: total}}\n", "aggregation"},
		"old bad agg":       {"name: x\npanes:\n- {title: a, type: line, metric: {resource: " + res + ", name: M, aggregation: total}}\n", "aggregation"},
		"short height":      {"name: x\npanes:\n- {title: a, type: table, height: 5, query: {kind: logs, resource: " + res + ", kql: T}}\n", "height"},
		"bad resource":      {"name: x\npanes:\n- {title: a, type: table, query: {kind: logs, resource: nope, kql: T}}\n", "resource"},
		"no kind":           {"name: x\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: table, query: {connection: azure, resource: " + res + "}}\n", "kind is required"},
		"unnamed":           {"version: 4\nname: x\nconnections: {lab: {type: azure}}\npanes:\n- {title: a, type: table, query: {kind: logs, resource: " + res + ", kql: T}}\n", "query: connection is required: use lab"},
		"none declared":     {"version: 4\nname: x\npanes:\n- {title: a, type: table, query: {kind: logs, resource: " + res + ", kql: T}}\n", "connection is required: declare one under connections"},
		"other kinds":       {"name: x\npanes:\n- {title: a, type: table, query: {kind: issues}}\n", "connection is required"},
		"param connection":  {"version: 4\nname: x\nparameters: [{name: s, type: subscription, default: s}]\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: table, query: {connection: azure, kind: logs, resource: " + res + ", kql: T}}\n", "query: connection is required: the connection that lists the choices"},
		"param no query":    {"version: 5\nname: x\nparameters: [{name: s, type: query, default: s}]\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: table, query: {connection: azure, kind: logs, resource: " + res + ", kql: T}}\n", "query is required for type query"},
		"param bad query":   {"version: 5\nname: x\nparameters: [{name: s, type: query, default: s, query: {connection: azure, kind: resource-groups}}]\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: table, query: {connection: azure, kind: logs, resource: " + res + ", kql: T}}\n", "parameters[1] (s): query: subscription is required"},
		"param later ref":   {"version: 5\nname: x\nparameters: [{name: s, type: query, default: s, query: {connection: azure, kind: resource-groups, subscription: '${t}'}}, {name: t, type: text, default: x}]\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: table, query: {connection: azure, kind: logs, resource: " + res + ", kql: T}}\n", "${t} refers to a later parameter"},
		"param no conn":     {"version: 5\nname: x\nparameters: [{name: s, type: query, default: s, query: {connection: nope, kind: subscriptions}}]\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: table, query: {connection: azure, kind: logs, resource: " + res + ", kql: T}}\n", `query: no connection named "nope"`},
		"unknown query key": {"name: x\npanes:\n- {title: a, type: line, query: {kind: metrics, resource: " + res + ", metric: M, colour: red}}\n", "colour"},
		"metric and query":  {"name: x\npanes:\n- {title: a, type: table, metric: {resource: " + res + ", name: M}, query: {kind: logs, resource: " + res + ", kql: T}}\n", "metric"},
		"both forms":        {"name: x\npanes:\n- {title: a, type: line, query: {kind: metrics, resource: " + res + ", metric: M}, queries: [{kind: metrics, resource: " + res + ", metric: N}]}\n", "not both"},
		"no connection":     {"name: x\npanes:\n- {title: a, type: line, query: {connection: prod, kind: metrics, resource: " + res + ", metric: M}}\n", "no connection named"},
		"bad connection":    {"name: x\nconnections: {prod: {type: splunk}}\npanes:\n- {title: a, type: line, query: {connection: prod, kind: metrics, resource: " + res + ", metric: M}}\n", "type \"splunk\""},
		"azure settings":    {"name: x\nconnections: {prod: {type: azure, tenant: t}}\npanes:\n- {title: a, type: line, query: {connection: prod, kind: metrics, resource: " + res + ", metric: M}}\n", "tenant"},
		"bad options":       {"name: x\npanes:\n- {title: a, type: line, options: {stacked: true}, query: {kind: metrics, resource: " + res + ", metric: M}}\n", "stacked"},
		"bad display":       {"name: x\npanes:\n- {title: a, type: line, fields: {defaults: {display: pie}}, query: {kind: metrics, resource: " + res + ", metric: M}}\n", "display"},
		"no match":          {"name: x\npanes:\n- {title: a, type: line, fields: {overrides: [{unit: ms}]}, query: {kind: metrics, resource: " + res + ", metric: M}}\n", "match is required"},
		"bad width":         {"name: x\npanes:\n- {title: a, type: table, width: 1/5, query: {kind: logs, resource: " + res + ", kql: T}}\n", `width "1/5": use one of 1/4, 1/3, 1/2, 2/3, 3/4, full`},
		"bad mapping":       {"name: x\npanes:\n- {title: a, type: line, fields: {overrides: [{match: M, mapping: colors}]}, query: {kind: metrics, resource: " + res + ", metric: M}}\n", "mapping"},
	}
	for name, c := range cases {
		_, err := config.Parse([]byte(c[0]), catalog.Catalog{})
		if err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: want an error naming %q, got %v", name, c[1], err)
		}
	}
}

// TestWidths: every width a pane may take loads, and round-trips.
func TestWidths(t *testing.T) {
	const res = "/subscriptions/s/resourceGroups/g/providers/P.X/y/z"
	for _, w := range append([]string{""}, config.Widths...) {
		y := "name: x\npanes:\n- {title: a, type: table, query: {kind: logs, resource: " + res + ", kql: T}"
		if w != "" {
			y += ", width: " + w
		}
		d, err := config.Parse([]byte(y+"}\n"), catalog.Catalog{})
		if err != nil {
			t.Fatalf("width %q: %v", w, err)
		}
		b, _ := config.Marshal(d)
		if d2, err := config.Parse(b, catalog.Catalog{}); err != nil || d2.Panes[0].Width != w {
			t.Errorf("width %q round trip: %v %q", w, err, b)
		}
	}
}

// TestUpgrade: the old metric: and query: {resource, kql} keys load as the
// new form (unit into fields.defaults), and Marshal writes only the new form.
func TestUpgrade(t *testing.T) {
	src := `name: old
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
`
	d, err := config.Parse([]byte(src), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	a, b := d.Panes[0], d.Panes[1]
	if a.Query == nil || a.Query.Kind != "metrics" || a.Query.String("metric") != "Requests" ||
		a.Query.String("split") != "Code" || a.Fields == nil || a.Fields.Defaults.Unit != "ms" {
		t.Fatalf("metric: %+v %+v", a.Query, a.Fields)
	}
	if _, ok := a.Query.Get("aggregation"); ok {
		t.Error("an aggregation left out stays out (sum is the default)")
	}
	if b.Query.Kind != "logs" || b.Query.String("kql") != "T | take 5" {
		t.Fatalf("logs: %+v", b.Query)
	}
	out, _ := config.Marshal(d)
	if strings.Contains(string(out), "metric:\n") || !strings.Contains(string(out), "kind: metrics") {
		t.Errorf("marshal writes the new form:\n%s", out)
	}
	if !strings.Contains(string(out), "kind: metrics\n      resource:") {
		t.Errorf("keys keep their order (kind, resource, metric…):\n%s", out)
	}
}

// TestQueryOrder: a query's keys are written in the order they were read,
// in YAML and JSON.
func TestQueryOrder(t *testing.T) {
	d, err := config.Parse([]byte("version: 4\nname: x\nconnections: {azure: {type: azure}}\npanes:\n- {title: a, type: line, query: {connection: azure, metric: M, kind: metrics, split: S, resource: /subscriptions/s/resourceGroups/g/providers/P.X/y/z}}\n"), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	q := *d.Panes[0].Query
	j, _ := json.Marshal(q)
	const fields = `"kind":"metrics","metric":"M","split":"S","resource":"/subscriptions/s/resourceGroups/g/providers/P.X/y/z"}`
	if string(j) != `{"connection":"azure",`+fields {
		t.Errorf("json %s", j)
	}
	var back config.Query
	if err := json.Unmarshal(j, &back); err != nil || !reflect.DeepEqual(back, q) {
		t.Errorf("json round trip: %+v %v", back, err)
	}
	if string(q.Fields()) != "{"+fields {
		t.Errorf("fields %s", q.Fields())
	}
}

// TestPlaceholder: any <placeholder> in a query or its connection's
// settings counts; a KQL comparison doesn't.
func TestPlaceholder(t *testing.T) {
	d, err := config.Parse([]byte(`name: x
panes:
  - {title: a, type: table, query: {kind: logs, resource: /subscriptions/<sub>/resourceGroups/g/providers/P.X/y/z, kql: T}}
  - {title: b, type: table, query: {kind: logs, resource: /subscriptions/s/resourceGroups/g/providers/P.X/y/z, kql: "T | where a < b and c > d"}}
  - {title: c, type: table, query: {kind: logs, resource: /subscriptions/s/resourceGroups/g/providers/P.X/y/z, kql: "T | where name == '<api-name>'"}}
`), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{d.Placeholder(d.Panes[0]), d.Placeholder(d.Panes[1]), d.Placeholder(d.Panes[2])}
	if !reflect.DeepEqual(got, []string{"<sub>", "", "<api-name>"}) {
		t.Errorf("placeholders %q", got)
	}
	if ps := config.Placeholders(d); !reflect.DeepEqual(ps, []string{"a", "c"}) {
		t.Errorf("panes %v", ps)
	}
}

// TestFieldsFor: an override matching the field's exact name wins over the
// defaults, key by key.
func TestFieldsFor(t *testing.T) {
	f := &config.Fields{
		Defaults:  config.FieldConfig{Unit: "ms", Display: "number"},
		Overrides: []config.FieldOverride{{Match: "code", FieldConfig: config.FieldConfig{Display: "status", Mapping: "http-status"}}},
	}
	if got := f.For("code"); got != (config.FieldConfig{Unit: "ms", Display: "status", Mapping: "http-status"}) {
		t.Errorf("code %+v", got)
	}
	if got := f.For("Code"); got != f.Defaults {
		t.Errorf("match is exact: %+v", got)
	}
	var none *config.Fields
	if none.For("x") != (config.FieldConfig{}) {
		t.Error("no fields")
	}
}

func TestRoundTrip(t *testing.T) {
	d, err := config.Load(filepath.Join(root(t), "testdata", "dashboards", "edge.yaml"), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := config.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := config.Parse(out, catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d, d2) {
		t.Error("marshal/parse round trip changed the dashboard")
	}
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("APPDATA", filepath.Join(dir, "cfg")) // Windows reads %APPDATA%
	os.MkdirAll(config.DashboardDir(), 0o755)
	os.WriteFile(filepath.Join(config.DashboardDir(), "personal.yaml"), []byte("name: p\npanes: []\n"), 0o644)
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(dir)
	os.WriteFile("local.yaml", []byte("name: l\npanes: []\n"), 0o644)
	if p, err := config.Find("local"); err != nil || filepath.Base(p) != "local.yaml" {
		t.Errorf("local: %v %v", p, err)
	}
	if p, err := config.Find("personal"); err != nil || !strings.Contains(p, "cfg") {
		t.Errorf("personal: %v %v", p, err)
	}
	if _, err := config.Find("missing"); err == nil {
		t.Error("missing should fail")
	}
	if got := config.List(); len(got) != 2 {
		t.Errorf("list: %v", got)
	}
}

func TestIsOld(t *testing.T) {
	for _, c := range []struct {
		src string
		old bool
	}{
		{"name: x\npanes:\n  - title: a\n    type: line\n    metric: { resource: r, name: n }\n", true},
		{"name: x\npanes:\n  - title: a\n    type: table\n    query: { resource: r, kql: T }\n", true},
		{"name: x\npanes:\n  - title: a\n    type: table\n    query: { kind: logs, resource: r, kql: T }\n", true}, // the built-in azure connection (#240)
		{"name: x\nconnections: {azure: {type: azure}}\npanes:\n  - title: a\n    type: table\n    query: { connection: azure, kind: logs, resource: r, kql: T }\n", false},
		{"name: x\npanes: [", false},
	} {
		if got := config.IsOld([]byte(c.src)); got != c.old {
			t.Errorf("IsOld(%q) = %v", c.src, got)
		}
	}
}

// TestFileLimits (#392): a file over MaxFileSize, or one whose aliases
// expand past maxValues, is refused before it's decoded.
func TestFileLimits(t *testing.T) {
	big := "name: x\n# " + strings.Repeat("a", config.MaxFileSize) + "\npanes: []\n"
	if _, err := config.Parse([]byte(big), catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), "at most 1 MiB") {
		t.Errorf("big file: %v", err)
	}
	path := filepath.Join(t.TempDir(), "big.yaml")
	os.WriteFile(path, []byte(big), 0o644)
	if _, err := config.ReadFile(path); err == nil || !strings.Contains(err.Error(), "at most 1 MiB") {
		t.Errorf("big file read: %v", err)
	}
	// each level doubles: 2^20 values from a few hundred bytes
	var b strings.Builder
	b.WriteString("name: x\nx0: &a0 [1, 1]\n")
	for i := 1; i <= 20; i++ {
		b.WriteString("x" + strconv.Itoa(i) + ": &a" + strconv.Itoa(i) + " [*a" + strconv.Itoa(i-1) + ", *a" + strconv.Itoa(i-1) + "]\n")
	}
	b.WriteString("panes: []\n")
	if _, err := config.Parse([]byte(b.String()), catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), "expands to more than") {
		t.Errorf("alias bomb: %v", err)
	}
}
