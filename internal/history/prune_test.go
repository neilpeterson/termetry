package history

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
)

const day = 24 * time.Hour

func gone(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}

func mustLoad(t *testing.T, s *Store, path string) *index {
	t.Helper()
	ix, err := s.load(path)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// TestVersionCap: a dashboard keeps its newest 200 versions, their files
// included; numbers keep counting up, and undoing past the oldest is
// nothing to undo.
func TestVersionCap(t *testing.T) {
	s, path, _ := setup(t) // version 1
	for i := 2; i <= 205; i++ {
		v, added, err := s.SaveBytes(path, []byte(fmt.Sprintf("%s# %d\n", src, i)), ByFile, "edit")
		if err != nil || !added || v.ID != i {
			t.Fatalf("save %d: %+v %v %v", i, v, added, err)
		}
	}
	vs, cur, err := s.List(path)
	if err != nil || len(vs) != 200 || vs[0].ID != 205 || vs[199].ID != 6 || cur != 205 {
		t.Fatalf("%d versions, current %d, %v", len(vs), cur, err)
	}
	for id, want := range map[int]bool{1: false, 5: false, 6: true, 205: true} {
		if got := !gone(s.versionFile(path, id)); got != want {
			t.Errorf("v%d.yaml there: %v, want %v", id, got, want)
		}
	}
	n := 0
	for {
		if _, _, err := s.Undo(path); err != nil {
			if err != ErrNothing {
				t.Fatal(err)
			}
			break
		}
		n++
	}
	if n != 199 {
		t.Errorf("undid %d versions, want 199", n)
	}
	// A failed undo changes nothing: redo still works.
	if _, v, err := s.Redo(path); err != nil || v.ID != 7 {
		t.Errorf("redo: %+v %v", v, err)
	}
	// A change here is made from version 7, which the cap then deletes.
	if v, _, _ := s.SaveBytes(path, []byte(src+"# new\n"), ByFile, "edit"); v.ID != 206 || v.Parent != 7 {
		t.Errorf("saved %+v", v)
	}
	if v, _, _ := s.SaveBytes(path, []byte(src+"# newer\n"), ByFile, "edit"); v.ID != 207 {
		t.Errorf("saved %+v", v)
	}
	s.Undo(path)
	if _, _, err := s.Undo(path); err != ErrNothing {
		t.Errorf("undo to a deleted version: %v", err)
	}
}

// TestPruneKeeps: the current version and those on the redo list stay,
// however old.
func TestPruneKeeps(t *testing.T) {
	ix := &index{Cur: 1, Redo: []int{3}}
	for id := 1; id <= 6; id++ {
		ix.Versions = append(ix.Versions, Version{ID: id})
	}
	if got := fmt.Sprint(ix.prune(2)); got != "[2 4]" {
		t.Errorf("dropped %s", got)
	}
	var ids []int
	for _, v := range ix.Versions {
		ids = append(ids, v.ID)
	}
	if fmt.Sprint(ids) != "[1 3 5 6]" {
		t.Errorf("kept %v", ids)
	}
}

// TestMemoryCap: a memory store drops the oldest versions too.
func TestMemoryCap(t *testing.T) {
	s := Memory(catalog.Catalog{})
	for i := 1; i <= 201; i++ {
		s.SaveBytes("d.yaml", []byte(fmt.Sprint(i)), ByFile, "edit")
	}
	if _, err := s.content("d.yaml", 1); !os.IsNotExist(err) {
		t.Errorf("version 1: %v", err)
	}
	if _, err := s.content("d.yaml", 2); err != nil {
		t.Error(err)
	}
	s.RemoveMissing(time.Now()) // does nothing
}

// TestRemoveMissing: a history is deleted once its file has been missing
// for 30 days, and not before.
func TestRemoveMissing(t *testing.T) {
	s, path, _ := setup(t)
	there := filepath.Join(filepath.Dir(path), "there.yaml")
	os.WriteFile(there, []byte(src), 0o644)
	s.SaveBytes(there, []byte(src), ByStart, "opened")
	os.Remove(path)

	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s.RemoveMissing(now)
	if ix := mustLoad(t, s, path); !ix.MissingSince.Equal(now) || len(ix.Versions) != 1 {
		t.Fatalf("index after the first check: %+v", ix)
	}
	s.RemoveMissing(now.Add(30*day - time.Second))
	if ix := mustLoad(t, s, path); !ix.MissingSince.Equal(now) {
		t.Fatalf("index before 30 days: %+v", ix)
	}
	s.RemoveMissing(now.Add(30 * day))
	if !gone(s.folder(path)) {
		t.Error("the history is still there after 30 days")
	}
	if gone(s.versionFile(there, 1)) {
		t.Error("the history of a file that exists was deleted")
	}
}

// TestRemoveMissingBack: a file that comes back resets the clock.
func TestRemoveMissingBack(t *testing.T) {
	s, path, _ := setup(t)
	os.Remove(path)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s.RemoveMissing(now)
	os.WriteFile(path, []byte(src), 0o644)
	s.RemoveMissing(now.Add(40 * day))
	if ix := mustLoad(t, s, path); !ix.MissingSince.IsZero() || len(ix.Versions) != 1 {
		t.Fatalf("index once it's back: %+v", ix)
	}
	os.Remove(path)
	again := now.Add(50 * day)
	s.RemoveMissing(again)
	s.RemoveMissing(again.Add(29 * day))
	if ix := mustLoad(t, s, path); !ix.MissingSince.Equal(again) {
		t.Errorf("index when it's missing again: %+v", ix)
	}
}

// TestRemoveMissingUnsure: only a file that doesn't exist counts as
// missing, and a folder without a readable index is left alone.
func TestRemoveMissingUnsure(t *testing.T) {
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t.Run("index", func(t *testing.T) {
		s, path, _ := setup(t)
		os.Remove(path)
		bad, none, other := filepath.Join(s.Dir, "bad"), filepath.Join(s.Dir, "none"), filepath.Join(s.Dir, "other")
		for _, d := range []string{bad, none, other} {
			os.MkdirAll(d, 0o700)
		}
		os.WriteFile(filepath.Join(bad, "index.json"), []byte("{"), 0o600)
		// another dashboard's index, long gone, in a folder that isn't its own
		ix := mustLoad(t, s, path)
		ix.MissingSince = old
		s.store(path, ix)
		b, _ := os.ReadFile(filepath.Join(s.folder(path), "index.json"))
		os.WriteFile(filepath.Join(other, "index.json"), b, 0o600)
		s.RemoveMissing(old.Add(90 * day))
		for _, d := range []string{bad, none, other} {
			if gone(d) {
				t.Errorf("%s was deleted", filepath.Base(d))
			}
		}
		if !gone(s.folder(path)) {
			t.Error("the missing file's own folder is still there")
		}
	})
	t.Run("permission", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a folder that can't be searched")
		}
		dir := t.TempDir()
		s := &Store{Dir: filepath.Join(dir, "state"), Catalog: catalog.Catalog{}}
		locked := filepath.Join(dir, "locked")
		os.Mkdir(locked, 0o755)
		path := filepath.Join(locked, "d.yaml")
		s.SaveBytes(path, []byte(src), ByStart, "opened")
		ix := mustLoad(t, s, path)
		ix.MissingSince = old
		s.store(path, ix)
		os.Chmod(locked, 0)
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
		s.RemoveMissing(old.Add(90 * day))
		if ix := mustLoad(t, s, path); !ix.MissingSince.Equal(old) || len(ix.Versions) != 1 {
			t.Errorf("index: %+v", ix)
		}
	})
}
