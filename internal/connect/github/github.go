// Package github is the github connector: a repository's issues, pull
// requests and Actions runs, as tables of items or as counts per time
// bucket (#96). It signs in by asking the GitHub CLI for a token (`gh auth
// token`), holds it in memory only, and calls the GitHub REST API itself,
// through the read-only guard (Allowlist) and the audit log.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
)

// Type is the connector's type name.
const Type = "github"

// Kinds are the query kinds.
var Kinds = []string{"issues", "prs", "runs"}

// DefaultLimit is how many items a table query reads when it sets no
// limit; MaxLimit is the most any query reads (GitHub's search and runs
// APIs stop at 1000 results).
const (
	DefaultLimit = 100
	MaxLimit     = 1000
)

// Connector opens github connections.
type Connector struct {
	// Token gets a token for a host ("github.com" or an Enterprise host);
	// nil asks `gh auth token`. Tests pass a fake.
	Token func(ctx context.Context, host string) (string, error)
	// Transport is the network under the guard; nil is the default.
	Transport http.RoundTripper
	// Now stamps frames; nil is time.Now.
	Now func() time.Time

	once   sync.Once
	tokens *tokens
}

// New is a github connector; tests set its fields.
func New() *Connector { return &Connector{} }

func (*Connector) Type() string { return Type }

// settings are a github connection's settings.
type settings struct {
	Repo string `json:"repo,omitempty"`
	Host string `json:"host,omitempty"`
}

// ConfigSchema: a github connection signs in with gh auth login; it names
// a default repository and, for GitHub Enterprise, the host.
func (*Connector) ConfigSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
		`"repo":{"type":"string","description":` + repoDoc + `},` +
		`"host":{"type":"string","description":"GitHub Enterprise Server host (github.example.com); default github.com"}}}`)
}

const repoDoc = `"repository as owner/name"`

// QuerySchema is one issues, prs or runs query.
func (*Connector) QuerySchema() json.RawMessage {
	common := `"repo":{"type":"string","description":` + repoDoc + `},` +
		`"limit":{"type":"integer","minimum":1,"maximum":1000},`
	cols := func(kind string) string {
		b, _ := json.Marshal(Columns(kind))
		return `"columns":{"type":"array","description":"a table's columns, in order","items":{"enum":` + string(b) + `}},`
	}
	item := common +
		`"labels":{"type":"array","items":{"type":"string"}},"author":{"type":"string"},"assignee":{"type":"string"},` +
		`"search":{"type":"string","description":"more GitHub search qualifiers, e.g. review:required draft:false"},`
	return json.RawMessage(`{"oneOf":[` +
		`{"type":"object","additionalProperties":false,"required":["kind"],"properties":{"kind":{"const":"issues"},` + item + cols("issues") +
		`"state":{"enum":["open","closed","all"]},"count":{"enum":["created","closed"]},"split":{"enum":["state","label","author"]}}},` +
		`{"type":"object","additionalProperties":false,"required":["kind"],"properties":{"kind":{"const":"prs"},` + item + cols("prs") +
		`"state":{"enum":["open","closed","merged","all"]},"count":{"enum":["created","closed","merged"]},"split":{"enum":["state","label","author"]}}},` +
		`{"type":"object","additionalProperties":false,"required":["kind"],"properties":{"kind":{"const":"runs"},` + common + cols("runs") +
		`"workflow":{"type":"string","description":"workflow file name (ci.yml) or ID"},"branch":{"type":"string"},"event":{"type":"string"},` +
		`"status":{"type":"string","description":"queued, in_progress, completed, success, failure, cancelled…"},` +
		`"count":{"enum":["created"]},"split":{"enum":["conclusion","status","workflow","branch","event","author"]}}}]}`)
}

// keys are each kind's keys, after kind; states, counts and splits its
// values.
var (
	itemKeys = []string{"repo", "state", "labels", "author", "assignee", "search", "count", "split", "columns", "limit"}
	keys     = map[string][]string{
		"issues": itemKeys,
		"prs":    itemKeys,
		"runs":   {"repo", "workflow", "branch", "event", "status", "count", "split", "columns", "limit"},
	}
	states = map[string][]string{"issues": {"open", "closed", "all"}, "prs": {"open", "closed", "merged", "all"}}
	counts = map[string][]string{"issues": {"created", "closed"}, "prs": {"created", "closed", "merged"}, "runs": {"created"}}
	splits = map[string][]string{
		"issues": {"state", "label", "author"},
		"prs":    {"state", "label", "author"},
		"runs":   {"conclusion", "status", "workflow", "branch", "event", "author"},
	}
)

var (
	repoRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	hostRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+(:[0-9]+)?$`)
	// placeholder is a value left to fill in: <owner>/<repo>, <repo>.
	placeholder = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9_-]*>`)
)

// checkRepo accepts owner/name, where a <placeholder> stands for a name
// part: with each swapped for a plain name, the rest must be owner/name
// (#262).
func checkRepo(r string) error {
	if repoRE.MatchString(placeholder.ReplaceAllString(r, "x")) {
		return nil
	}
	return fmt.Errorf("repo %q: use owner/name", r)
}

// readSettings reads a connection's settings; empty or null is none.
func readSettings(cfg json.RawMessage) (settings, error) {
	var s settings
	t := bytes.TrimSpace(cfg)
	if len(t) == 0 || string(t) == "null" {
		return s, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(cfg, &m); err != nil {
		return s, err
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		var v string
		if k != "repo" && k != "host" {
			return s, fmt.Errorf("unknown setting %q: a github connection takes type, repo and host (it signs in with gh auth login)", k)
		}
		if json.Unmarshal(m[k], &v) != nil {
			return s, fmt.Errorf("%s must be text", k)
		}
		switch k {
		case "repo":
			if err := checkRepo(v); err != nil {
				return s, err
			}
			s.Repo = v
		case "host":
			v = strings.ToLower(v)
			if !hostRE.MatchString(placeholder.ReplaceAllString(v, "x")) { // a placeholder is a host label (#262)
				return s, fmt.Errorf("host %q: use a host name such as github.example.com, without https:// or a path", v)
			}
			if v == "github.com" || v == "api.github.com" {
				v = ""
			}
			s.Host = v
		}
	}
	return s, nil
}

// CheckConfig checks a github connection's settings.
func (*Connector) CheckConfig(cfg json.RawMessage) error {
	_, err := readSettings(cfg)
	return err
}

// query is any github query's fields.
type query struct {
	Kind     string   `json:"kind"`
	Repo     string   `json:"repo,omitempty"`
	State    string   `json:"state,omitempty"`
	Labels   []string `json:"labels,omitempty"`
	Author   string   `json:"author,omitempty"`
	Assignee string   `json:"assignee,omitempty"`
	Search   string   `json:"search,omitempty"`
	Workflow string   `json:"workflow,omitempty"`
	Branch   string   `json:"branch,omitempty"`
	Event    string   `json:"event,omitempty"`
	Status   string   `json:"status,omitempty"`
	Count    string   `json:"count,omitempty"`
	Split    string   `json:"split,omitempty"`
	Columns  []string `json:"columns,omitempty"`
	Limit    int      `json:"limit,omitempty"`
}

// decode reads a query's fields strictly.
func decode(fields json.RawMessage) (query, error) {
	var v query
	dec := json.NewDecoder(bytes.NewReader(fields))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, fmt.Errorf("bad github query: %v", err)
	}
	return v, nil
}

// limit is how many items q reads: its limit, else 100 for a table and
// 1000 for a count.
func (q query) limit() int {
	switch {
	case q.Limit > 0:
		return min(q.Limit, MaxLimit)
	case q.Count != "":
		return MaxLimit
	}
	return DefaultLimit
}

// CheckQuery checks a query's keys and values.
func (*Connector) CheckQuery(fields json.RawMessage) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(fields, &raw); err != nil {
		return err
	}
	var kind string
	json.Unmarshal(raw["kind"], &kind)
	allowed, ok := keys[kind]
	if !ok {
		return fmt.Errorf("kind %q: use %s", kind, strings.Join(Kinds, ", "))
	}
	names := make([]string, 0, len(raw))
	for k := range raw {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if k == "kind" {
			continue
		}
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("unknown key %q for kind %s: use %s", k, kind, strings.Join(allowed, ", "))
		}
		switch k {
		case "labels", "columns":
			var ls []string
			if json.Unmarshal(raw[k], &ls) != nil {
				return fmt.Errorf("%s must be a list of text", k)
			}
		case "limit":
			var n int
			if json.Unmarshal(raw[k], &n) != nil || n < 1 || n > MaxLimit {
				return fmt.Errorf("limit must be a whole number from 1 to %d", MaxLimit)
			}
		default:
			var s string
			if json.Unmarshal(raw[k], &s) != nil {
				return fmt.Errorf("%s must be text", k)
			}
		}
	}
	v, err := decode(fields)
	if err != nil {
		return err
	}
	if v.Repo != "" {
		if err := checkRepo(v.Repo); err != nil {
			return err
		}
	}
	oneOf := func(key, val string, vals []string) error {
		if val != "" && !slices.Contains(vals, val) {
			return fmt.Errorf("%s %q for kind %s: use %s", key, val, kind, strings.Join(vals, ", "))
		}
		return nil
	}
	if kind != "runs" {
		if err := oneOf("state", v.State, states[kind]); err != nil {
			return err
		}
	}
	if err := oneOf("count", v.Count, counts[kind]); err != nil {
		return err
	}
	if err := oneOf("split", v.Split, splits[kind]); err != nil {
		return err
	}
	if len(v.Columns) > 0 && v.Count != "" {
		return errors.New("columns is for a table: a count returns time, its split and count")
	}
	for i, c := range v.Columns {
		if !slices.Contains(Columns(kind), c) {
			return fmt.Errorf("column %q for kind %s: use %s", c, kind, strings.Join(Columns(kind), ", "))
		}
		if slices.Contains(v.Columns[:i], c) {
			return fmt.Errorf("column %q is listed twice", c)
		}
	}
	if v.Split != "" && v.Count == "" {
		return errors.New("split needs count: it splits the counts per bucket (a table already has the column)")
	}
	return nil
}

// ErrNeedRepo is the error for a query with no repository.
var ErrNeedRepo = errors.New("a github query needs repo (on the query or its connection): owner/name")

// CheckQueryOn checks a query as CheckQuery does, and that it has a repo
// of its own or from its connection.
func (c *Connector) CheckQueryOn(cfg, fields json.RawMessage) error {
	if err := c.CheckQuery(fields); err != nil {
		return err
	}
	s, err := readSettings(cfg)
	if err != nil {
		return err
	}
	v, _ := decode(fields)
	if v.Repo == "" && s.Repo == "" {
		return ErrNeedRepo
	}
	return nil
}

// ghTokens are the tokens gh gave this process, shared by every
// connection (the catalog makes a connector per call).
var ghTokens = &tokens{get: ghToken, byHost: map[string]string{}}

// Open opens a connection named name. It makes no request: the token is
// asked for on the first query.
func (c *Connector) Open(name string, cfg json.RawMessage, _ connect.Env) (connect.Connection, error) {
	s, err := readSettings(cfg)
	if err != nil {
		return nil, err
	}
	c.once.Do(func() {
		c.tokens = ghTokens
		if c.Token != nil {
			c.tokens = &tokens{get: c.Token, byHost: map[string]string{}}
		}
	})
	b, _ := json.Marshal(s)
	conn := &Connection{name: name, s: s, key: connect.SettingsKey(Type, b), tokens: c.tokens, now: c.Now}
	conn.client = &http.Client{Timeout: timeout, Transport: Allowlist(s.Host).Transport(&auth{tokens: c.tokens, host: s.host(), next: c.Transport})}
	return conn, nil
}

// host is the host to sign in to: github.com unless set.
func (s settings) host() string {
	if s.Host == "" {
		return "github.com"
	}
	return s.Host
}

var (
	_ connect.Connector              = (*Connector)(nil)
	_ connect.ConnectionQueryChecker = (*Connector)(nil)
	_ connect.Keyer                  = (*Connection)(nil)
	_ connect.Describer              = (*Connection)(nil)
	_ connect.Incremental            = (*Connection)(nil)
	_ connect.Reacher                = (*Connection)(nil)
)

// Reach (connect.Reacher): its REST API host, signed in with gh.
func (c *Connection) Reach() connect.Reach {
	api, _ := apiHost(c.s.Host)
	return connect.Reach{Hosts: []string{api}, SignIn: loginCommand(c.s.Host)}
}

// Connection runs issues, prs and runs queries against one host.
type Connection struct {
	name   string
	s      settings
	key    string
	tokens *tokens
	client *http.Client
	now    func() time.Time
}

func (c *Connection) Name() string { return c.name }

// Key is the connection's type and a hash of its settings (the cache key).
func (c *Connection) Key() string { return c.key }

// repo is where q reads: its own repo, else the connection's.
func (c *Connection) repo(q query) string {
	if q.Repo != "" {
		return q.Repo
	}
	return c.s.Repo
}

// Incremental (connect.Incremental): a count is per bucket, each from its
// own items, so a live refresh may fetch only the newest buckets. Tables
// are fetched in full.
func (c *Connection) Incremental(q connect.Query) bool {
	v, err := decode(q.Fields)
	return err == nil && v.Count != ""
}

// Describe names a query's repository and says what it reads.
func (c *Connection) Describe(q connect.Query) connect.Description {
	v, _ := decode(q.Fields)
	return Describe(v.Kind, c.repo(v), q.Fields)
}

// Describe is the description of a github query on repo (the demo
// connection uses it too).
func Describe(kind, repo string, fields json.RawMessage) connect.Description {
	v, _ := decode(fields)
	if repo == "" {
		repo = v.Repo
	}
	name := repo
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.NewReplacer("<", "", ">", "").Replace(name)
	noun := map[string]string{"issues": "issues", "prs": "PRs", "runs": "runs"}[kind]
	if noun == "" {
		noun = kind
	}
	var caption string
	d := connect.Description{Name: name, From: "GitHub"}
	switch {
	case v.Count != "":
		caption = noun + " " + v.Count
		if v.Split != "" {
			caption += " by " + v.Split
		}
	case kind == "runs":
		caption = noun
		d.Empty = "no runs in this range"
	default:
		state := v.State
		if state == "" {
			state = "open"
		}
		if state == "all" {
			caption = noun
		} else {
			caption = state + " " + noun
		}
		d.Empty = "no " + caption + " match"
	}
	if kind == "runs" && v.Workflow != "" {
		caption += " · " + v.Workflow
	}
	if len(v.Labels) > 0 {
		caption += " · " + strings.Join(v.Labels, ", ")
	}
	d.Caption = caption
	return d
}
