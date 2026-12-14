package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// The grader loads files the way termetry does: with every widget's and
// connector's own rules, not only the generic ones.
func init() { catalog.Use() }

// Case is one prompt and what a good answer looks like. Cases are data:
// a new connector adds case files, not harness code.
type Case struct {
	Name    string `yaml:"-"`
	About   string `yaml:"about"`   // one line: what the case measures
	Prompt  string `yaml:"prompt"`  // what the user asks the agent
	Trigger *bool  `yaml:"trigger"` // the skill should load; default true
	File    string `yaml:"file"`    // the dashboard file to grade
	Seed    string `yaml:"seed"`    // the file as it starts (a fix case)
	Expect  Expect `yaml:"expect"`
	// Example is a known-good answer: the tests check it passes, so a
	// case nobody can pass doesn't read as a weak skill.
	Example string `yaml:"example"`
}

// Expect is what the graded file must hold. Every check is on the file,
// never on data.
type Expect struct {
	Panes        []Match  `yaml:"panes"`        // each matches some pane
	Avoid        []Match  `yaml:"avoid"`        // no pane matches any
	Placeholders bool     `yaml:"placeholders"` // <placeholders> left, not invented IDs
	Text         []string `yaml:"text"`         // regexes the file contains
	NotText      []string `yaml:"not_text"`     // regexes it doesn't
}

// Match picks panes. Empty fields match anything.
type Match struct {
	Type   string            `yaml:"type"`   // the pane's type
	Source string            `yaml:"source"` // a query's connection type
	Kind   string            `yaml:"kind"`   // a query's kind
	Query  map[string]string `yaml:"query"`  // a query's fields; "*" = present
	Has    string            `yaml:"has"`    // a regex on the pane's YAML
}

// ShouldTrigger reports whether the skill should load for the prompt.
func (c Case) ShouldTrigger() bool { return c.Trigger == nil || *c.Trigger }

func loadCases(dir, glob string) ([]Case, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []Case
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".yaml")
		if ok, _ := filepath.Match(glob, name); !ok {
			continue
		}
		c, err := loadCase(p)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no cases match %q in %s", glob, dir)
	}
	return out, nil
}

func loadCase(path string) (Case, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Case{}, err
	}
	var c Case
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	c.Name = strings.TrimSuffix(filepath.Base(path), ".yaml")
	switch {
	case strings.TrimSpace(c.Prompt) == "":
		return c, fmt.Errorf("%s: prompt is required", c.Name)
	case c.ShouldTrigger() && c.File == "":
		return c, fmt.Errorf("%s: file is required when the skill should trigger", c.Name)
	case c.ShouldTrigger() && c.Example == "":
		return c, fmt.Errorf("%s: example (a known-good answer) is required", c.Name)
	case !c.ShouldTrigger() && (c.File != "" || c.Seed != "" || c.Example != ""):
		return c, fmt.Errorf("%s: a case that shouldn't trigger grades no file", c.Name)
	}
	for _, re := range slices.Concat(c.Expect.Text, c.Expect.NotText, hasRegexes(c.Expect.Panes), hasRegexes(c.Expect.Avoid)) {
		if _, err := regexp.Compile(re); err != nil {
			return c, fmt.Errorf("%s: %w", c.Name, err)
		}
	}
	return c, nil
}

func hasRegexes(ms []Match) []string {
	var out []string
	for _, m := range ms {
		if m.Has != "" {
			out = append(out, m.Has)
		}
	}
	return out
}

// Check is one graded check of a run.
type Check struct {
	Name   string `json:"name"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail,omitempty"`
}

var guid = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// grade checks the file a run left in dir. termetry is the wrapped binary
// (no network), env the run's isolated environment.
func grade(c Case, dir, termetry string, env []string) []Check {
	path := filepath.Join(dir, c.File)
	data, err := os.ReadFile(path)
	if err != nil {
		return []Check{{Name: "file", Detail: "no " + c.File}}
	}
	checks := []Check{{Name: "file", Pass: true}}
	if termetry != "" { // the tests grade without it
		checks = append(checks, gate(path, termetry, env))
	}
	d, err := config.Load(path)
	if err != nil {
		return append(checks, Check{Name: "loads", Detail: err.Error()})
	}
	if r, err := d.Resolve(nil); err == nil {
		d = r // match panes as they'd open: parameters at their defaults
	}
	text := string(data)
	ids := guid.FindAllString(text, -1)
	checks = append(checks, Check{Name: "no invented IDs", Pass: len(ids) == 0, Detail: strings.Join(ids, ", ")})
	if c.Expect.Placeholders {
		ph := config.Placeholders(d)
		checks = append(checks, Check{Name: "placeholders", Pass: len(ph) > 0, Detail: "no pane has a <placeholder>"})
	}
	for _, m := range c.Expect.Panes {
		checks = append(checks, Check{Name: "pane " + m.String(), Pass: anyPane(d, m)})
	}
	for _, m := range c.Expect.Avoid {
		checks = append(checks, Check{Name: "no pane " + m.String(), Pass: !anyPane(d, m)})
	}
	for _, re := range c.Expect.Text {
		checks = append(checks, Check{Name: "has /" + re + "/", Pass: regexp.MustCompile(re).MatchString(text)})
	}
	for _, re := range c.Expect.NotText {
		checks = append(checks, Check{Name: "lacks /" + re + "/", Pass: !regexp.MustCompile(re).MatchString(text)})
	}
	return checks
}

// gate runs `termetry check -json` with no network: the file must load,
// and no pane may fail for a reason other than its queries (whose errors,
// with no data to reach, say nothing about the file).
func gate(path, termetry string, env []string) Check {
	cmd := exec.Command(termetry, "check", path, "-json")
	cmd.Env = env
	cmd.Dir = filepath.Dir(path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Run()
	var rep struct {
		Panes []struct {
			Title    string   `json:"title"`
			Status   string   `json:"status"`
			Problems []string `json:"problems"`
			Queries  []struct {
				Error string `json:"error"`
			} `json:"queries"`
		} `json:"panes"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		return Check{Name: "termetry check", Detail: firstLine(stderr.String() + stdout.String())}
	}
	for _, p := range rep.Panes {
		if p.Status != "error" {
			continue
		}
		var qerr []string
		for _, q := range p.Queries {
			qerr = append(qerr, q.Error)
		}
		for _, pr := range p.Problems {
			if !slices.Contains(qerr, pr) {
				return Check{Name: "termetry check", Detail: p.Title + ": " + pr}
			}
		}
	}
	return Check{Name: "termetry check", Pass: true}
}

func anyPane(d *config.Dashboard, m Match) bool {
	for _, p := range d.Panes {
		if m.matches(d, p) {
			return true
		}
	}
	return false
}

func (m Match) matches(d *config.Dashboard, p config.Pane) bool {
	if m.Type != "" && !strings.EqualFold(p.Type, m.Type) {
		return false
	}
	if m.Has != "" {
		y, _ := yaml.Marshal(p)
		if !regexp.MustCompile(m.Has).Match(y) {
			return false
		}
	}
	if m.Source == "" && m.Kind == "" && len(m.Query) == 0 {
		return true
	}
	for _, q := range p.AllQueries() {
		if m.queryMatches(d, q) {
			return true
		}
	}
	return false
}

func (m Match) queryMatches(d *config.Dashboard, q config.Query) bool {
	if m.Kind != "" && !strings.EqualFold(q.Kind, m.Kind) {
		return false
	}
	if m.Source != "" {
		c, _ := d.Connection(q.Connection)
		if !strings.EqualFold(c.Type, m.Source) {
			return false
		}
	}
	for k, want := range m.Query {
		v, ok := q.Get(k)
		if !ok || (want != "*" && !strings.EqualFold(fmt.Sprint(v), want)) {
			return false
		}
	}
	return true
}

// String names the match for the report: type, source/kind, then fields.
func (m Match) String() string {
	var parts []string
	if m.Type != "" {
		parts = append(parts, m.Type)
	}
	if m.Source != "" || m.Kind != "" {
		parts = append(parts, strings.Trim(m.Source+"/"+m.Kind, "/"))
	}
	keys := make([]string, 0, len(m.Query))
	for k := range m.Query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, k+"="+m.Query[k])
	}
	if m.Has != "" {
		parts = append(parts, "/"+m.Has+"/")
	}
	if len(parts) == 0 {
		return "any"
	}
	return strings.Join(parts, " ")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
