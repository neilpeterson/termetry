package history

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
)

// TestWriteThroughSymlink (#263): saving a symlinked dashboard changes the
// file it points to and keeps the link, with the file's mode.
func TestWriteThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "real.yaml")
	link := filepath.Join(dir, "dash.yaml")
	os.WriteFile(real, []byte("old"), 0o640)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	s := &Store{Dir: filepath.Join(dir, "state"), Catalog: catalog.Catalog{}}
	if err := s.WriteFile(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if b, _ := os.ReadFile(real); string(b) != "new" {
		t.Errorf("the target holds %q", b)
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want 0640", fi.Mode().Perm())
	}
}

// TestTempNameNotFollowed (#263): a link planted at the old fixed temp name
// isn't written through, and no temp file is left behind.
func TestTempNameNotFollowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	dash := filepath.Join(dir, "dash.yaml")
	victim := filepath.Join(dir, "victim")
	os.WriteFile(dash, []byte("old"), 0o644)
	os.WriteFile(victim, []byte("keep"), 0o644)
	os.Symlink(victim, dash+".termetry.tmp")
	s := &Store{Dir: filepath.Join(dir, "state"), Catalog: catalog.Catalog{}}
	if err := s.WriteFile(dash, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Errorf("the planted link was followed: %q", b)
	}
	if b, _ := os.ReadFile(dash); string(b) != "new" {
		t.Errorf("dashboard holds %q", b)
	}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if filepath.Ext(e.Name()) == ".tmp" && e.Name() != "dash.yaml.termetry.tmp" {
			t.Errorf("left behind: %s", e.Name())
		}
	}
}
