package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	Command []string `yaml:"command,omitempty"` // starts it instead, e.g. [agency, copilot]
	Split   string   `yaml:"split,omitempty"`   // where it opens: right (default), left, below, above
}

// AgentRemoved is the note for a settings file with an agent: section.
const AgentRemoved = "agent: is no longer used (termetry has no built-in agent since v0.3.0); delete it"

// SettingsPath is the user settings file.
func SettingsPath() string { return filepath.Join(ConfigDir(), "settings.yaml") }

// LoadSettings reads the settings file and checks its connections; a
// missing file gives defaults. It doesn't share the connections: SetShared
// does that.
func LoadSettings() (Settings, error) {
	var s Settings
	data, err := os.ReadFile(SettingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil && err.Error() != "EOF" {
		return s, fmt.Errorf("%s: %v", SettingsPath(), err)
	}
	if s.Version > SettingsVersion {
		return Settings{}, fmt.Errorf("%s is version %d; this termetry reads up to version %d: upgrade termetry", SettingsPath(), s.Version, SettingsVersion)
	}
	if s.Version < 0 {
		return Settings{}, fmt.Errorf("%s: version: use a whole number (%d)", SettingsPath(), SettingsVersion)
	}
	if errs := checkConnections(s.Connections); len(errs) > 0 {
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
