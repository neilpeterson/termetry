package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// TestCatalogRequired (#356): validation takes the catalog as an argument,
// so it can't silently skip the type, option and query checks. Every entry
// point that validates panics without one, and with one the checks run
// with no other setup.
func TestCatalogRequired(t *testing.T) {
	const bad = "name: x\nconnections: {c: {type: nope}}\npanes:\n- {title: a, type: sparkle, query: {connection: c, kind: logs, kql: T}}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "d.yaml")
	os.WriteFile(path, []byte(bad), 0o644)
	t.Setenv("XDG_CONFIG_HOME", dir) // LoadSettings reads no real settings
	for name, call := range map[string]func(){
		"Parse":        func() { config.Parse([]byte(bad), nil) },
		"Load":         func() { config.Load(path, nil) },
		"Validate":     func() { config.Validate(&config.Dashboard{}, nil) },
		"LoadSettings": func() { config.LoadSettings(nil) },
		"Watch":        func() { config.Watch(path, nil, func(*config.Dashboard, []byte, error) {}) },
	} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), "nil Catalog") {
					t.Errorf("%s with a nil catalog: got %v, want a panic", name, r)
				}
			}()
			call()
		}()
	}
	_, err := config.Parse([]byte(bad), catalog.Catalog{})
	if err == nil {
		t.Fatal("an unknown pane and connection type validated")
	}
	for _, want := range []string{`type "sparkle": use one of`, `connection c: type "nope": use one of`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
}
