package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

func TestWatch(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "w.yaml")
	good := "name: w\npanes:\n- {title: a, type: table, query: {resource: /subscriptions/s/resourceGroups/g/providers/P.X/y/z, kql: T}}\n"
	os.WriteFile(p, []byte(good), 0o644)
	got := make(chan error, 4)
	stop, err := config.Watch(p, catalog.Catalog{}, func(d *config.Dashboard, raw []byte, err error) {
		if err == nil && d.Name != "w2" {
			err = os.ErrInvalid
		}
		got <- err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	os.WriteFile(p, []byte(good[:7]+"2"+good[7:]), 0o644) // name: w2
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no reload")
	}
	// an editor-style save: write elsewhere, rename over
	tmp := filepath.Join(dir, ".w.yaml.swp")
	os.WriteFile(tmp, []byte("name: w2\npanes: oops\n"), 0o644)
	os.Rename(tmp, p)
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("invalid save should report an error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no reload after rename")
	}
}
