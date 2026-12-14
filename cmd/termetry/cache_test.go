package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect/azure"
)

// TestCacheCommand (#225): cache prints the folder, entries and size;
// clear deletes the entries and regions.json; anything else is a usage
// error.
func TestCacheCommand(t *testing.T) {
	dir := isolate(t)
	if !strings.HasPrefix(config.CacheDir(), dir) {
		t.Fatalf("the cache isn't isolated: %s", config.CacheDir())
	}
	cmd := func(want int, args ...string) (string, string) {
		t.Helper()
		var out, errb bytes.Buffer
		if code := run(append([]string{"cache"}, args...), &out, &errb); code != want {
			t.Fatalf("cache %v: exit %d, want %d: %s", args, code, want, errb.String())
		}
		return out.String(), errb.String()
	}
	if out, _ := cmd(0); out != "folder   "+config.CacheDir()+"\nentries  0\nsize     0 B\n" {
		t.Errorf("no folder: %q", out)
	}
	if out, _ := cmd(0, "clear"); out != "deleted 0 entries (0 B)\n" {
		t.Errorf("no folder: %q", out)
	}
	fill := func(names ...string) {
		os.MkdirAll(cacheData(), 0o700)
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(cacheData(), strings.Repeat(n, 16)+"-"+strings.Repeat(n, 24)+".json"), make([]byte, 1024), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	fill("a", "b")
	os.WriteFile(azure.RegionsPath(), []byte("{}"), 0o600)
	if out, _ := cmd(0); !strings.Contains(out, "entries  2\nsize     2 KB\n") {
		t.Errorf("%q", out)
	}
	if out, _ := cmd(0, "clear"); out != "deleted 2 entries (2 KB)\n" {
		t.Errorf("%q", out)
	}
	if left := files(t, config.CacheDir()); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	fill("a")
	if out, _ := cmd(0, "clear"); out != "deleted 1 entry (1 KB)\n" {
		t.Errorf("%q", out)
	}
	for _, args := range [][]string{{"x"}, {"clear", "x"}} {
		if out, e := cmd(2, args...); out != "" || !strings.Contains(e, "usage: termetry cache [clear]") {
			t.Errorf("%v: %q %q", args, out, e)
		}
	}
	// a folder that can't be read is an error
	if runtime.GOOS == "windows" {
		return // a file in a folder's place reads as missing there
	}
	os.RemoveAll(cacheData())
	os.WriteFile(cacheData(), nil, 0o600)
	for _, args := range [][]string{nil, {"clear"}} {
		if _, e := cmd(1, args...); e == "" {
			t.Errorf("%v: no error", args)
		}
	}
}
