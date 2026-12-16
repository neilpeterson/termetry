package catalog_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/theme"
)

var update = flag.Bool("update", false, "rewrite schema/dashboard.schema.json")

// TestSchemaFile keeps schema/dashboard.schema.json in step with the
// widgets and connectors (go test ./internal/catalog -update rewrites it).
func TestSchemaFile(t *testing.T) {
	path := filepath.Join("..", "..", "schema", "dashboard.schema.json")
	want := catalog.Schema()
	if *update {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// a Windows checkout may turn the file's line endings into CRLF
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Error("schema/dashboard.schema.json is out of date: run go test ./internal/catalog -update")
	}
}

// TestSchemaMatchesTypes: the schema's keys are the Go types' keys, and its
// lists are config's.
func TestSchemaMatchesTypes(t *testing.T) {
	var s map[string]any
	if err := json.Unmarshal(catalog.Schema(), &s); err != nil {
		t.Fatal(err)
	}
	keys := func(typ reflect.Type, skip ...string) []string {
		var out []string
		for i := 0; i < typ.NumField(); i++ {
			k := strings.Split(typ.Field(i).Tag.Get("yaml"), ",")[0]
			if k != "" && !strings.Contains(strings.Join(skip, ","), k) {
				out = append(out, k)
			}
		}
		sort.Strings(out)
		return out
	}
	props := func(v any) []string {
		var out []string
		for k := range v.(map[string]any)["properties"].(map[string]any) {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	if got, want := props(s), keys(reflect.TypeOf(config.Dashboard{})); !reflect.DeepEqual(got, want) {
		t.Errorf("dashboard: schema %v, Go %v", got, want)
	}
	pane := s["properties"].(map[string]any)["panes"].(map[string]any)["items"]
	if got, want := props(pane), keys(reflect.TypeOf(config.Pane{})); !reflect.DeepEqual(got, want) {
		t.Errorf("pane: schema %v, Go %v", got, want)
	}
	var names []string
	for _, th := range theme.Named {
		names = append(names, th.Name)
	}
	if !reflect.DeepEqual(config.Themes, names) {
		t.Errorf("theme names out of step: config %v, theme %v", config.Themes, names)
	}
}

// TestTypes: every widget's options schema names its options struct's
// fields, and Accepts says why.
func TestTypes(t *testing.T) {
	for _, k := range catalog.Types() {
		var s map[string]any
		if err := json.Unmarshal(k.Schema, &s); err != nil {
			t.Fatalf("%s: %v", k.Name, err)
		}
		var got []string
		for n := range s["properties"].(map[string]any) {
			got = append(got, n)
		}
		typ := reflect.TypeOf(k.Options()).Elem()
		var want []string
		for i := 0; i < typ.NumField(); i++ {
			want = append(want, strings.Split(typ.Field(i).Tag.Get("json"), ",")[0])
		}
		sort.Strings(got)
		sort.Strings(want)
		if len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
			t.Errorf("%s options: schema %v, Go %v", k.Name, got, want)
		}
	}
	two := []frame.Frame{{}, {}}
	table, _ := catalog.Type("table")
	if err := table.Accepts(two); err == nil || err.Error() != "2 queries; a table shows one" {
		t.Errorf("table: %v", err)
	}
	line, _ := catalog.Type("line")
	if err := line.Accepts([]frame.Frame{{Fields: []frame.Field{{Name: "n", Type: frame.Number}}}}); err == nil {
		t.Error("line takes time series only")
	}
}

// TestTypeSizes: every widget declares its size, and line and table have
// the spec's; a pane's height is checked against its widget's minimum.
func TestTypeSizes(t *testing.T) {
	for _, k := range catalog.Types() {
		if k.MinHeight < 3 || k.MinWidth < 16 {
			t.Errorf("%s: MinHeight %d, MinWidth %d", k.Name, k.MinHeight, k.MinWidth)
		}
	}
	for _, typ := range []string{"line", "table"} {
		k, _ := catalog.Type(typ)
		if k.MinHeight != 16 || k.MinWidth != 48 || !k.Data || k.Fit != nil {
			t.Errorf("%s: %+v", typ, k)
		}
		if got := (catalog.Catalog{}).MinHeight(typ); got != 16 {
			t.Errorf("%s: catalog MinHeight %d", typ, got)
		}
	}
	if k, _ := catalog.Type("text"); k.MinHeight != 3 || k.MinWidth != 20 || k.Data || k.Fit == nil {
		t.Errorf("text: %+v", k)
	}
	if (catalog.Catalog{}).MinHeight("nope") != 0 {
		t.Error("unknown types have no minimum")
	}
}

// TestFieldSchema: the schema's field-setting keys are FieldConfig's, and
// thresholds' are Thresholds'.
func TestFieldSchema(t *testing.T) {
	var file map[string]any
	json.Unmarshal(catalog.Schema(), &file)
	s := file["properties"].(map[string]any)["panes"].(map[string]any)["items"].(map[string]any)
	props := func(v any) []string {
		var out []string
		for k := range v.(map[string]any)["properties"].(map[string]any) {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	yamlKeys := func(typ reflect.Type) []string {
		var out []string
		for i := 0; i < typ.NumField(); i++ {
			out = append(out, strings.Split(typ.Field(i).Tag.Get("yaml"), ",")[0])
		}
		sort.Strings(out)
		return out
	}
	fields := s["properties"].(map[string]any)["fields"].(map[string]any)["properties"].(map[string]any)
	def := fields["defaults"].(map[string]any)
	if got, want := props(def), yamlKeys(reflect.TypeOf(config.FieldConfig{})); !reflect.DeepEqual(got, want) {
		t.Errorf("fields.defaults: schema %v, Go %v", got, want)
	}
	th := def["properties"].(map[string]any)["thresholds"]
	if got, want := props(th), yamlKeys(reflect.TypeOf(config.Thresholds{})); !reflect.DeepEqual(got, want) {
		t.Errorf("thresholds: schema %v, Go %v", got, want)
	}
}

// TestTextPaneChecks: a text pane needs content, takes no query and no
// unknown options.
func TestTextPaneChecks(t *testing.T) {
	c := catalog.Catalog{}
	q := &config.Query{Kind: "logs"}
	for _, tc := range []struct {
		p    config.Pane
		want string
	}{
		{config.Pane{Type: "text", Options: map[string]any{"content": "hi"}}, ""},
		{config.Pane{Type: "text"}, "options: content is required"},
		{config.Pane{Type: "text", Options: map[string]any{"content": "hi", "color": "red"}}, "unknown field"},
		{config.Pane{Type: "text", Options: map[string]any{"content": "hi"}, Query: q}, "a text pane has no query"},
	} {
		err := c.CheckPane(tc.p)
		if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.p, err, tc.want)
		}
	}
}

// TestQueryLabelSchema: queries take label in the file's schema.
func TestQueryLabelSchema(t *testing.T) {
	var c bytes.Buffer
	json.Compact(&c, catalog.Schema())
	if !strings.Contains(c.String(), `"label":{"description":"names this query's series`) {
		t.Error("the schema has no query label")
	}
}

// TestReach (#365): every connector's connections say which hosts they
// contact and how they sign in, from their settings, for termetry check.
func TestReach(t *testing.T) {
	for _, c := range []struct {
		typ, cfg string
		hosts    []string
		signIn   string
	}{
		{"azure", `{}`, []string{"management.azure.com", "api.loganalytics.io", "*.metrics.monitor.azure.com"}, "az login"},
		{"github", `{}`, []string{"api.github.com"}, "gh auth login"},
		{"github", `{"host":"ghe.example.com"}`, []string{"ghe.example.com"}, "gh auth login --hostname ghe.example.com"},
		{"prometheus", `{"url":"http://localhost:9090"}`, []string{"localhost:9090"}, ""},
		{"prometheus", `{"url":"https://ws.eastus.prometheus.monitor.azure.com","auth":{"type":"azure"}}`, []string{"ws.eastus.prometheus.monitor.azure.com"}, "az login"},
		{"adx", `{"cluster":"https://help.kusto.windows.net"}`, []string{"help.kusto.windows.net"}, "az login"},
		{"sqlserver", `{"server":"db.database.windows.net,1433","database":"app"}`, []string{"db.database.windows.net"}, "az login"},
		{"demo", `{}`, nil, ""},
	} {
		var conn connect.Connection
		for _, k := range catalog.Connectors() {
			if k.Type() == c.typ {
				var err error
				if conn, err = k.Open("x", json.RawMessage(c.cfg), connect.Env{}); err != nil {
					t.Fatalf("%s %s: %v", c.typ, c.cfg, err)
				}
			}
		}
		r, ok := conn.(connect.Reacher)
		if !ok {
			t.Errorf("%s: its connection doesn't say where it goes (connect.Reacher)", c.typ)
			continue
		}
		got := r.Reach()
		if !reflect.DeepEqual(got.Hosts, c.hosts) && (len(got.Hosts) > 0 || len(c.hosts) > 0) || got.SignIn != c.signIn {
			t.Errorf("%s %s: %+v, want %v %q", c.typ, c.cfg, got, c.hosts, c.signIn)
		}
	}
}
