package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// Settings are per-user, not per-dashboard (settings.yaml in ConfigDir).
type Settings struct {
	// Version is settings.yaml's format version (SettingsVersion), optional;
	// a newer one than this build reads is refused.
	Version int `yaml:"version,omitempty"`
	// Connections are shared by every dashboard, in the same shape as a
	// dashboard file's connections:. A dashboard that declares the same
	// name wins.
	Connections map[string]Connection `yaml:"connections,omitempty"`
	// Dashboards are more folders to find dashboards in (#224), searched
	// after the current folder: full paths, once loaded.
	Dashboards []string `yaml:"dashboards,omitempty"`
	// CodingAgent is the coding agent the a key opens beside a dashboard
	// (#337): which one, and optionally the command that starts it.
	CodingAgent CodingAgent `yaml:"coding_agent,omitempty"`
	// Agent is the removed built-in agent's section (#161): still read, so
	// an old file loads, and otherwise ignored.
	Agent yaml.Node `yaml:"agent,omitempty"`
	// Notes are things the user should fix in the file that don't stop it
	// loading.
	Notes []string `yaml:"-"`
}

// CodingAgent is settings.yaml's coding_agent: section. It's per user, never
// in a dashboard, since its command runs on the user's machine.
type CodingAgent struct {
	Name    string   `yaml:"name,omitempty"`    // claude (default) or copilot
	Command []string `yaml:"command,omitempty"` // starts it instead, e.g. a wrapper: [my-wrapper, copilot]
	Split   string   `yaml:"split,omitempty"`   // where it opens: right (default), left, below, above
}

// AgentRemoved is the note for a settings file with an agent: section.
const AgentRemoved = "agent: is no longer used (termetry has no built-in agent since v0.3.0); delete it"

// SettingsPath is the user settings file.
func SettingsPath() string { return filepath.Join(ConfigDir(), "settings.yaml") }

// LoadSettings reads the settings file and checks its connections against
// cat (pass catalog.Catalog{}; nil panics); a missing file gives defaults.
// It doesn't share the connections: SetShared does that.
func LoadSettings(cat Catalog) (Settings, error) {
	mustCatalog(cat, "LoadSettings")
	var s Settings
	data, err := os.ReadFile(SettingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	data, unknown, err := dropUnknown(data)
	if err != nil {
		return s, fmt.Errorf("%s: %v", SettingsPath(), err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil && err.Error() != "EOF" {
		return s, fmt.Errorf("%s: %v", SettingsPath(), err)
	}
	for _, k := range unknown {
		s.Notes = append(s.Notes, SettingsPath()+": "+UnknownSetting(k))
	}
	if s.Version > SettingsVersion {
		return Settings{}, fmt.Errorf("%s is version %d; this termetry reads up to version %d: upgrade termetry", SettingsPath(), s.Version, SettingsVersion)
	}
	if s.Version < 0 {
		return Settings{}, fmt.Errorf("%s: version: use a whole number (%d)", SettingsPath(), SettingsVersion)
	}
	if errs := checkConnections(s.Connections, cat); len(errs) > 0 {
		return s, fmt.Errorf("%s: %w", SettingsPath(), errors.Join(errs...))
	}
	for i, dir := range s.Dashboards {
		p, err := expandFolder(dir)
		if err != nil {
			return s, fmt.Errorf("%s: %w", SettingsPath(), err)
		}
		s.Dashboards[i] = p
	}
	if !s.Agent.IsZero() {
		s.Notes = append(s.Notes, SettingsPath()+": "+AgentRemoved)
	}
	return s, nil
}

// SettingsVersion is settings.yaml's format version. It changes, like the
// dashboard Version, only for a breaking change; termetry never writes the
// file, so a change also documents how to update it by hand.
const SettingsVersion = 1

// shared are settings.yaml's connections, known to every dashboard.
var shared map[string]Connection

// SetShared makes connections (settings.yaml's) known to every dashboard:
// Dashboard.Connection finds them when the file doesn't declare the name.
// cmd/termetry calls it once at startup, before loading a dashboard.
func SetShared(connections map[string]Connection) { shared = connections }

// settingsKeys are settings.yaml's top-level keys, from Settings' tags.
func settingsKeys() []string {
	var keys []string
	t := reflect.TypeOf(Settings{})
	for i := range t.NumField() {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ","); name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

// dropUnknown takes top-level keys termetry doesn't know out of the file
// (#339), so one from a newer termetry, or a typo, is a note rather than an
// error and the rest still loads. Keys inside a known section are still
// checked strictly.
func dropUnknown(data []byte) ([]byte, []string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return data, nil, nil
	}
	known := map[string]bool{}
	for _, k := range settingsKeys() {
		known[k] = true
	}
	m := doc.Content[0]
	var keep []*yaml.Node
	var unknown []string
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := m.Content[i].Value; !known[k] {
			unknown = append(unknown, k)
			continue
		}
		keep = append(keep, m.Content[i], m.Content[i+1])
	}
	if len(unknown) == 0 {
		return data, nil, nil
	}
	m.Content = keep
	out, err := yaml.Marshal(&doc)
	return out, unknown, err
}

// UnknownSetting is the note for a top-level key termetry doesn't know:
// a near miss of a known key suggests it.
func UnknownSetting(key string) string {
	best, dist := "", 3
	for _, k := range settingsKeys() {
		if k == "agent" {
			continue
		}
		if d := editDistance(key, k); d < dist {
			best, dist = k, d
		}
	}
	if best != "" {
		return key + ": isn't a setting; did you mean " + best + "? It's ignored"
	}
	return key + ": isn't a setting this termetry knows (it may be from a newer one); it's ignored"
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
