package config_test

import (
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// TestConnectionCache (#225): every connector takes cache, true or false,
// in a dashboard and in settings.yaml; it's not one of its settings, and
// anything but a boolean is an error.
func TestConnectionCache(t *testing.T) {
	file := func(body string) string {
		return "name: x\nconnections:\n  c: " + body + "\npanes:\n- {title: a, type: text, options: {content: x}}\n"
	}
	for _, typ := range []string{"type: azure", "type: github", "type: sqlserver, server: s.database.windows.net, database: d"} {
		for v, want := range map[string]bool{"": false, ", cache: true": false, ", cache: false": true} {
			d, err := config.Parse([]byte(file("{"+typ+v+"}")), catalog.Catalog{})
			if err != nil {
				t.Errorf("%s%s: %v", typ, v, err)
				continue
			}
			c := d.Clone().Connections["c"]
			if _, ok := c.Settings["cache"]; ok || c.MemoryOnly() != want {
				t.Errorf("%s%s: %+v, want %v", typ, v, c, want)
			}
			// it survives a save
			b, err := config.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if d, err = config.Parse(b, catalog.Catalog{}); err != nil || d.Connections["c"].MemoryOnly() != want {
				t.Errorf("saved:\n%s\n%v", b, err)
			}
		}
	}
	for _, v := range []string{`"false"`, "no", "0", "", "null", "[false]", "maybe"} {
		body := "\n    type: azure\n    cache: " + v
		const want = "a connection's cache: use true or false"
		if _, err := config.Parse([]byte(file(body)), catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("cache: %s: %v", v, err)
		}
		writeSettings(t, "connections:\n  c: "+body+"\n")
		if _, err := config.LoadSettings(catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("settings.yaml cache: %s: %v", v, err)
		}
	}
	writeSettings(t, "connections:\n  c: {type: azure, cache: false}\n")
	s, err := config.LoadSettings(catalog.Catalog{})
	if err != nil || !s.Connections["c"].MemoryOnly() {
		t.Errorf("settings.yaml: %+v %v", s, err)
	}
	// the file's declaration wins whole
	config.SetShared(s.Connections)
	defer config.SetShared(nil)
	d, err := config.Parse([]byte(file("{type: azure}")), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := d.Connection("c"); c.MemoryOnly() {
		t.Error("the dashboard's connection should win, cache included")
	}
}
