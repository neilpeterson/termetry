package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// dashFolders is a temporary home: a current folder, a team folder listed
// in settings.yaml and the personal dashboards folder, each with files.
func dashFolders(t *testing.T) (home, team string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir()) // as Getwd reports it
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(v, home)
	}
	for _, v := range []string{"XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(v, filepath.Join(home, "cfg"))
	}
	team = filepath.Join(home, "team")
	here := filepath.Join(home, "here")
	for dir, names := range map[string][]string{
		here:                          {"zeta", "same"},
		filepath.Join(here, "sub"):    {"inner"},
		team:                          {"alpha", "same"},
		filepath.Join(team, "deeper"): {"hidden"},
		config.DashboardDir():         {"mine"},
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			os.WriteFile(filepath.Join(dir, n+".yaml"), []byte("name: "+n+"\npanes: []\n"), 0o644)
		}
	}
	os.WriteFile(filepath.Join(team, "ci.yaml"), []byte("jobs: {}\n"), 0o644) // not a dashboard
	t.Chdir(here)
	config.SetFolders([]string{team})
	t.Cleanup(func() { config.SetFolders(nil) })
	return home, team
}

// TestFolders (#224): names are found in the current folder, then the
// settings' folders, then the personal one; the first wins, and List shows
// every one, folder by folder.
func TestFolders(t *testing.T) {
	home, team := dashFolders(t)
	for name, dir := range map[string]string{"same": filepath.Join(home, "here"), "alpha": team, "mine": config.DashboardDir()} {
		if p, err := config.Find(name); err != nil || filepath.Dir(p) != dir {
			t.Errorf("Find(%s) = %s, %v; want it in %s", name, p, err, dir)
		}
	}
	if _, err := config.Find("hidden"); err == nil {
		t.Error("subfolders aren't searched")
	} else if want := "in the current folder, " + filepath.Join("~", "team") + " or "; !strings.Contains(err.Error(), want) {
		t.Errorf("error %q doesn't say %q", err, want)
	}
	var got []string
	for _, e := range config.List() {
		got = append(got, e.Folder+":"+e.Name)
	}
	tilde := filepath.Join("~", "team")
	personal := filepath.Join("~", "cfg", config.Name, "dashboards")
	want := []string{"this folder:same", "this folder:zeta", tilde + ":alpha", tilde + ":same", personal + ":mine"}
	if !slices.Equal(got, want) {
		t.Errorf("List = %v\nwant %v", got, want)
	}
	if es := config.ListIn("sub"); len(es) != 1 || es[0].Name != "inner" || es[0].Folder != "sub" {
		t.Errorf("ListIn(sub) = %v", es)
	}
}

// TestFoldersOnce: a folder reached twice is searched once, and one that
// isn't there is skipped but reported.
func TestFoldersOnce(t *testing.T) {
	home, team := dashFolders(t)
	gone := filepath.Join(home, "gone")
	config.SetFolders([]string{filepath.Join(home, "here"), team, team + string(filepath.Separator), gone})
	if n := len(config.List()); n != 5 {
		t.Errorf("%d dashboards, want 5: %v", n, config.List())
	}
	if got := config.MissingFolders(); !slices.Equal(got, []string{gone}) {
		t.Errorf("missing: %v", got)
	}
}

func TestSettingsDashboards(t *testing.T) {
	home, team := dashFolders(t)
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(config.SettingsPath(), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("dashboards: [~/team, '" + team + "', '~']\n")
	s, err := config.LoadSettings(catalog.Catalog{})
	if err != nil || !slices.Equal(s.Dashboards, []string{team, team, home}) {
		t.Errorf("dashboards = %v, %v", s.Dashboards, err)
	}
	for _, bad := range []string{"team", "./team", "''"} {
		write("dashboards: [" + bad + "]\n")
		if _, err := config.LoadSettings(catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), "use a full path") {
			t.Errorf("dashboards: [%s]: %v", bad, err)
		}
	}
}
