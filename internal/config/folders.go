package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Where dashboards are found (#224): the current folder, then settings.yaml's
// dashboards: folders in order, then the personal dashboards folder. Only the
// files directly in a folder count.

// extraFolders are settings.yaml's dashboards: folders.
var extraFolders []string

// SetFolders makes settings.yaml's dashboards: folders searched by Find and
// List. cmd/termetry calls it at startup, like SetShared.
func SetFolders(dirs []string) { extraFolders = dirs }

// DashboardDir is where personal dashboards live.
func DashboardDir() string { return filepath.Join(ConfigDir(), "dashboards") }

// Folders are the folders searched for dashboards, in order, each once. One
// that doesn't exist is included.
func Folders() []string {
	var out []string
	var infos []os.FileInfo
next:
	for _, dir := range append(append([]string{"."}, extraFolders...), DashboardDir()) {
		dir = filepath.Clean(dir)
		fi, err := os.Stat(dir)
		for i, have := range out {
			if have == dir || err == nil && infos[i] != nil && os.SameFile(fi, infos[i]) {
				continue next
			}
		}
		if err != nil {
			fi = nil
		}
		out, infos = append(out, dir), append(infos, fi)
	}
	return out
}

// MissingFolders are settings.yaml's folders that aren't there.
func MissingFolders() []string {
	var out []string
	for _, dir := range extraFolders {
		if !IsFolder(dir) {
			out = append(out, dir)
		}
	}
	return out
}

// IsFolder reports whether path is a folder.
func IsFolder(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// Find resolves a dashboard name or path: a path to a file, else
// <name>.yaml in the first of Folders that has it.
func Find(name string) (string, error) {
	if name == "" {
		return "", errors.New("name a dashboard (termetry list shows what's available)")
	}
	if fi, err := os.Stat(name); err == nil && !fi.IsDir() {
		return filepath.Abs(name)
	}
	base := name
	if !strings.HasSuffix(base, ".yaml") && !strings.HasSuffix(base, ".yml") {
		base += ".yaml"
	}
	for _, dir := range Folders() {
		p := filepath.Join(dir, base)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return filepath.Abs(p)
		}
	}
	return "", fmt.Errorf("no dashboard %q in %s", name, FolderNames())
}

// FolderNames is Folders as a phrase: "the current folder, ~/team or
// ~/.config/termetry/dashboards".
func FolderNames() string {
	var names []string
	for _, dir := range Folders() {
		n := folderName(dir)
		if dir == "." {
			n = "the current folder"
		}
		names = append(names, n)
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// folderName is how a folder reads on screen: "this folder", a path from
// the current folder for one inside it, one from ~, or the whole path.
func folderName(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	under := func(root string) (string, bool) {
		rel, err := filepath.Rel(root, abs)
		return rel, err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if wd, err := os.Getwd(); err == nil {
		if rel, ok := under(wd); ok && rel == "." {
			return "this folder"
		} else if ok {
			return rel
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if rel, ok := under(home); ok && rel == "." {
			return "~"
		} else if ok {
			return filepath.Join("~", rel)
		}
	}
	return abs
}

// expandFolder is a dashboards: entry as a path: absolute, or starting with
// ~ for the home folder.
func expandFolder(s string) (string, error) {
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, s[1:]), nil
	}
	if !filepath.IsAbs(s) {
		return "", fmt.Errorf("dashboards: %q: use a full path, or one that starts with ~/", s)
	}
	return filepath.Clean(s), nil
}

// Entry is a dashboard file found by List: its name, its path and the
// folder it's in, as it reads on screen.
type Entry struct{ Name, Path, Folder string }

// List finds the dashboards in Folders: folder by folder in that order, by
// name in each. A file must look like a dashboard (have panes).
func List() []Entry { return listIn(Folders()) }

// ListIn finds the dashboards in one folder.
func ListIn(dir string) []Entry { return listIn([]string{dir}) }

func listIn(dirs []string) []Entry {
	var out []Entry
	seen := map[string]bool{}
	for _, dir := range dirs {
		var in []Entry
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			ext := filepath.Ext(f.Name())
			if ext != ".yaml" && ext != ".yml" {
				continue
			}
			abs, err := filepath.Abs(filepath.Join(dir, f.Name()))
			if err != nil || seen[abs] {
				continue
			}
			data, err := ReadFile(abs)
			if err != nil || !bytes.Contains(data, []byte("panes:")) {
				continue
			}
			seen[abs] = true
			in = append(in, Entry{Name: strings.TrimSuffix(f.Name(), ext), Path: abs, Folder: folderName(dir)})
		}
		sort.SliceStable(in, func(i, j int) bool { return in[i].Name < in[j].Name })
		out = append(out, in...)
	}
	return out
}
