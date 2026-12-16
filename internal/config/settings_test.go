package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// Placeholder IDs: never real ones.
const (
	guidA = "00000000-0000-0000-0000-000000000000"
	guidB = "11111111-1111-1111-1111-111111111111"
	wsARM = "/subscriptions/s/resourceGroups/g/providers/Microsoft.OperationalInsights/workspaces/ws"
)

func writeSettings(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir) // Windows reads %APPDATA%
	os.MkdirAll(config.ConfigDir(), 0o755)
	if err := os.WriteFile(config.SettingsPath(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSharedConnections: settings.yaml's connections are known to every
// dashboard, and the dashboard file wins on a name clash.
func TestSharedConnections(t *testing.T) {
	writeSettings(t, "connections:\n  ops-logs: {type: azure, workspace: "+guidA+"}\n  team-logs: {type: azure, workspace: "+guidB+"}\n")
	s, err := config.LoadSettings(catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Connections) != 2 || len(s.Notes) > 0 {
		t.Fatalf("%+v", s)
	}
	const file = "name: x\nconnections:\n  ops-logs: {type: azure, workspace: " + wsARM + "}\npanes:\n" +
		"- {title: a, type: table, query: {connection: ops-logs, kind: logs, kql: T}}\n" +
		"- {title: b, type: table, query: {connection: team-logs, kind: logs, kql: T}}\n"
	if _, err := config.Parse([]byte(file), catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), `no connection named "team-logs"`) {
		t.Fatalf("before SetShared: %v", err)
	}
	config.SetShared(s.Connections)
	defer config.SetShared(nil)
	d, err := config.Parse([]byte(file), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := d.Connection("ops-logs"); c.Settings["workspace"] != wsARM {
		t.Errorf("the dashboard file should win: %+v", c)
	}
	if c, ok := d.Connection("team-logs"); !ok || c.Settings["workspace"] != guidB {
		t.Errorf("shared connection: %+v %v", c, ok)
	}
	if _, ok := d.Connection("azure"); ok {
		t.Error("azure isn't built in (#240)")
	}
	// Saving never copies the shared connections into the file.
	out, _ := config.Marshal(d)
	if strings.Contains(string(out), "team-logs:") || strings.Contains(string(out), guidB+"}") {
		t.Errorf("shared connection written to the file:\n%s", out)
	}
	// A shared azure connection can be the default too.
	config.SetShared(map[string]config.Connection{"azure": {Type: "azure", Settings: map[string]any{"workspace": guidA}}})
	if _, err := config.Parse([]byte("name: x\npanes:\n- {title: a, type: table, query: {kind: logs, kql: T}}\n"), catalog.Catalog{}); err != nil {
		t.Errorf("default connection with a shared workspace: %v", err)
	}
}

func TestSettingsConnectionErrors(t *testing.T) {
	for body, want := range map[string]string{
		"connections:\n  x: {type: azure, workspace: nope}\n":   "connection x: workspace \"nope\" is not a workspace ARM ID",
		"connections:\n  x: {workspace: " + guidA + "}\n":       "connection x: type is required",
		"connections:\n  x: {type: splunk}\n":                   `type "splunk"`,
		"connections:\n  x: {type: azure, key: secret-value}\n": `unknown setting "key"`,
	} {
		writeSettings(t, body)
		if _, err := config.LoadSettings(catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), filepath.Base(config.SettingsPath())) {
			t.Errorf("%q: want %q, got %v", body, want, err)
		}
	}
}

// TestLogsWorkspaceValidation: a logs query takes resource or workspace,
// not both, or its connection's workspace; messages are the spec's.
func TestLogsWorkspaceValidation(t *testing.T) {
	const res = "/subscriptions/s/resourceGroups/g/providers/Microsoft.Web/sites/app"
	ok := []string{
		"name: x\npanes:\n- {title: a, type: table, query: {kind: logs, workspace: " + guidA + ", kql: T}}\n",
		"name: x\npanes:\n- {title: a, type: table, query: {kind: logs, workspace: " + wsARM + ", kql: T}}\n",
		"name: x\nconnections: {ops: {type: azure, workspace: " + guidA + "}}\npanes:\n- {title: a, type: table, query: {connection: ops, kind: logs, kql: T}}\n",
		"name: x\nconnections: {ops: {type: azure, workspace: " + guidA + "}}\npanes:\n- {title: a, type: line, query: {connection: ops, kind: metrics, resource: " + res + ", metric: M}}\n",
	}
	for _, f := range ok {
		if _, err := config.Parse([]byte(f), catalog.Catalog{}); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	bad := map[string]string{
		"name: x\npanes:\n- {title: a, type: table, query: {kind: logs, kql: T}}\n":                                                                     "a logs query needs resource or workspace (or a connection with workspace)",
		"name: x\npanes:\n- {title: a, type: table, query: {kind: logs, resource: " + res + ", workspace: " + guidA + ", kql: T}}\n":                    "use resource or workspace, not both",
		"name: x\npanes:\n- {title: a, type: table, query: {kind: logs, workspace: 1234, kql: T}}\n":                                                    "workspace must be text",
		"name: x\npanes:\n- {title: a, type: table, query: {kind: logs, workspace: not-a-guid, kql: T}}\n":                                              `workspace "not-a-guid" is not a workspace ARM ID`,
		"name: x\nconnections: {ops: {type: azure, workspace: ws1}}\npanes:\n- {title: a, type: table, query: {connection: ops, kind: logs, kql: T}}\n": "connection ops: workspace",
	}
	for f, want := range bad {
		if _, err := config.Parse([]byte(f), catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", f, want, err)
		}
	}
}

// TestSettingsVersion: settings.yaml takes an optional version and
// refuses a newer one.
func TestSettingsVersion(t *testing.T) {
	writeSettings(t, "version: 1\n")
	if _, err := config.LoadSettings(catalog.Catalog{}); err != nil {
		t.Fatal(err)
	}
	writeSettings(t, "version: 2\n")
	if _, err := config.LoadSettings(catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), "is version 2; this termetry reads up to version 1: upgrade termetry") {
		t.Fatalf("got %v", err)
	}
}

// TestSettingsAgentRemoved: an old settings file with the removed agent:
// section still loads, with a note to delete it (#161).
func TestSettingsAgentRemoved(t *testing.T) {
	writeSettings(t, "agent: {model: m, sendData: true}\n")
	s, err := config.LoadSettings(catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Notes) != 1 || !strings.Contains(s.Notes[0], config.AgentRemoved) {
		t.Fatalf("notes %q", s.Notes)
	}
}

// TestSettingsUnknownKeys: a top-level key termetry doesn't know (from a
// newer termetry, or a typo) is a note, and the rest still loads; a near
// miss suggests the key. Inside a known section, keys stay strict (#339).
func TestSettingsUnknownKeys(t *testing.T) {
	writeSettings(t, "future_thing:\n  a: 1\nconections: {}\ndashboards:\n  - ~/d\n")
	s, err := config.LoadSettings(catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Dashboards) != 1 {
		t.Errorf("dashboards didn't load: %q", s.Dashboards)
	}
	if len(s.Notes) != 2 || !strings.Contains(s.Notes[0], "future_thing: isn't a setting this termetry knows (it may be from a newer one); it's ignored") || !strings.Contains(s.Notes[1], "conections: isn't a setting; did you mean connections? It's ignored") {
		t.Fatalf("notes %q", s.Notes)
	}
	writeSettings(t, "coding_agent:\n  nmae: copilot\n")
	if _, err := config.LoadSettings(catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), "nmae") {
		t.Fatalf("unknown key inside a section: %v", err)
	}
	writeSettings(t, "# only comments\n")
	if s, err := config.LoadSettings(catalog.Catalog{}); err != nil || len(s.Notes) != 0 {
		t.Fatalf("comments only: %v %q", err, s.Notes)
	}
}
