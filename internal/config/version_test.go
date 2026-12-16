package config

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var updateMigrations = flag.Bool("update-migrations", false, "rewrite testdata/migrations/*.want.yaml")

// TestMigrationsMatchVersion: every version below Version has its
// migration. Raising Version without adding one fails here.
func TestMigrationsMatchVersion(t *testing.T) {
	if len(migrations) != Version {
		t.Fatalf("Version is %d but there are %d migrations: add the migration from version %d", Version, len(migrations), Version-1)
	}
	for v := 0; v < Version; v++ {
		if _, err := os.Stat(filepath.Join("testdata", "migrations", vfile(v))); err != nil {
			t.Errorf("no fixture for the version %d migration: add testdata/migrations/%s", v, vfile(v))
		}
	}
}

func vfile(v int) string { return "v" + string(rune('0'+v)) + ".yaml" }

// TestMigrationFixtures: each testdata/migrations/vN.yaml, parsed and
// written back, equals vN.want.yaml (-update-migrations rewrites them).
func TestMigrationFixtures(t *testing.T) {
	ins, _ := filepath.Glob(filepath.Join("testdata", "migrations", "v*.yaml"))
	for _, in := range ins {
		if strings.HasSuffix(in, ".want.yaml") {
			continue
		}
		src, _ := os.ReadFile(in)
		src = []byte(strings.ReplaceAll(string(src), "\r\n", "\n"))
		if !IsOld(src) {
			t.Errorf("%s: not detected as an older format", in)
		}
		d, err := parse(src, nil)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		got, err := Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.TrimSuffix(in, ".yaml") + ".want.yaml"
		if *updateMigrations {
			os.WriteFile(want, got, 0o644)
			continue
		}
		w, err := os.ReadFile(want)
		if err != nil || strings.ReplaceAll(string(w), "\r\n", "\n") != string(got) { // git may check it out with CRLF on Windows
			t.Errorf("%s migrated:\n%s\nwant (%s):\n%s", in, got, want, w)
		}
		if IsOld(got) {
			t.Errorf("%s: the migrated file still reads as old", in)
		}
	}
}

func TestVersionRules(t *testing.T) {
	const body = "name: x\npanes:\n  - title: a\n    type: text\n    options:\n      content: hi\n"
	cases := []struct {
		src, err string
		old      bool
	}{
		{src: body},                             // no key: the current format, not rewritten
		{src: "version: 3\n" + body, old: true}, // the previous version
		{src: "version: 5\n" + body},            // the current version
		{src: "version: 1\n" + body, old: true},
		{src: "style: glow\n" + body, old: true}, // no key, but version 1's style key (#154)
		{src: "version: 2\n" + body, old: true},
		{src: "theme: neon\n" + body, old: true}, // no key, but a theme dropped in #111 (version 2)
		{src: "version: 6\n" + body, err: "this file is version 6; this termetry reads up to version 5: upgrade termetry"},
		{src: "version: 0\n" + body, err: "0 isn't a version"},
		{src: "version: two\n" + body, err: "use a whole number"},
		{src: "version: -1\n" + body, err: "use a whole number"},
	}
	for _, c := range cases {
		d, err := parse([]byte(c.src), nil)
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%q: %v", c.src, err)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%q: got %v, want %q", c.src, err, c.err)
		case c.err == "" && d.Version != Version:
			t.Errorf("%q: Version %d in memory, want %d", c.src, d.Version, Version)
		}
		if IsOld([]byte(c.src)) != c.old {
			t.Errorf("%q: reads as old %v, want %v", c.src, !c.old, c.old)
		}
	}
	out, _ := Marshal(&Dashboard{Name: "x"})
	if !strings.HasPrefix(string(out), "version: 5\n") {
		t.Errorf("Marshal writes the version first:\n%s", out)
	}
}

// TestDroppedThemes: every theme the v2 migration renames is gone, and
// each maps to one that is kept.
func TestDroppedThemes(t *testing.T) {
	for from, to := range droppedThemes {
		if slices.Contains(Themes, from) || !slices.Contains(Themes, to) {
			t.Errorf("%s → %s", from, to)
		}
	}
}

// TestMigrateEmptyConnections (#266): a version 3 file with an empty
// connections: key migrates to one connections mapping, not two keys.
func TestMigrateEmptyConnections(t *testing.T) {
	src := "version: 3\nname: x\nconnections:\npanes:\n  - title: a\n    type: line\n    query: {kind: metrics, resource: /subscriptions/s/resourceGroups/r/providers/Microsoft.Web/sites/w, metric: Requests}\n"
	d, err := parse([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Connections["azure"]; !ok {
		t.Errorf("connections: %v", d.Connections)
	}
}
