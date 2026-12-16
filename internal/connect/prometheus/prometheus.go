// Package prometheus is the prometheus connector (#217): PromQL through the
// Prometheus HTTP API, on any server that speaks it (Prometheus itself,
// Azure Monitor managed Prometheus, Thanos, Mimir and the like). `kind:
// range` reads /api/v1/query_range over the window, as a time series;
// `kind: instant` reads /api/v1/query at the window's end, as a table.
//
// It signs in through the shared auth layer (internal/connect/auth) and
// sends only GETs to those two paths, through the read-only guard and the
// audit log.
package prometheus

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/auth"
	"github.com/neilpeterson/termetry/internal/guard"
)

// Type is the connector's type name.
const Type = "prometheus"

// Kinds are the query kinds.
var Kinds = []string{"range", "instant"}

// AzureScope is the token scope for Azure Monitor managed Prometheus.
const AzureScope = "https://prometheus.monitor.azure.com/.default"

// placeholder is a value left to fill in, such as <workspace>.
var placeholder = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9_-]*>`)

// AzureHosts are where that token may go: Azure Monitor workspaces' query
// endpoints, which keep this name behind a private endpoint too (#260).
var AzureHosts = []string{".prometheus.monitor.azure.com"}

// Connector opens prometheus connections.
type Connector struct {
	// Transport is the network under the guard and the sign-in; nil is
	// the default. Tests pass a fake.
	Transport http.RoundTripper
	// Now stamps frames; nil is time.Now.
	Now func() time.Time
}

// New is a prometheus connector; tests set its fields.
func New() *Connector { return &Connector{} }

func (*Connector) Type() string { return Type }

// ValueFormat joins several values as a regex alternation, for a label
// matcher's =~"${ns}" (#249).
func (*Connector) ValueFormat(string) string { return "regex" }

// settings are a connection's settings.
type settings struct {
	URL            string          `json:"url"`
	Auth           json.RawMessage `json:"auth,omitempty"`
	ScrapeInterval string          `json:"scrapeInterval,omitempty"`
}

// ConfigSchema: url, an auth block and the scrape interval.
func (*Connector) ConfigSchema() json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"url"},
		"properties": map[string]any{
			"url":            map[string]any{"type": "string", "description": "the server's root, where /api/v1/query is found: https://, or http:// to this machine only (a kubectl port-forward)"},
			auth.Key:         auth.Schema(),
			"scrapeInterval": map[string]any{"type": "string", "description": "how often the server scrapes its targets, as Grafana's data source setting: 15s (the default), 30s, 1m. The step is never shorter, and $__rate_interval is computed from it"},
		},
	})
	return b
}

// QuerySchema: kind, promql and an optional legend.
func (*Connector) QuerySchema() json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"kind", "promql"},
		"properties": map[string]any{
			"kind":   map[string]any{"enum": Kinds, "description": "range: a time series over the dashboard's range (line, heatmap, stat); instant: one row per series at the range's end (table, bar, pie, stat)"},
			"promql": map[string]any{"type": "string", "description": "the PromQL expression"},
			"legend": map[string]any{"type": "string", "description": "names each series from its labels, as in Grafana: {{namespace}}/{{pod}}"},
		},
	})
	return b
}

// readSettings parses and checks a connection's settings.
func readSettings(cfg json.RawMessage) (settings, *url.URL, auth.Config, error) {
	const takes = "a prometheus connection takes url, auth and scrapeInterval"
	var raw map[string]json.RawMessage
	if len(cfg) > 0 {
		if err := json.Unmarshal(cfg, &raw); err != nil {
			return settings{}, nil, auth.Config{}, errors.New(takes)
		}
	}
	for k := range raw {
		if k != "url" && k != auth.Key && k != "scrapeInterval" {
			return settings{}, nil, auth.Config{}, fmt.Errorf("unknown setting %q: %s", k, takes)
		}
	}
	var s settings
	json.Unmarshal(cfg, &s)
	if strings.TrimSpace(s.URL) == "" {
		return s, nil, auth.Config{}, errors.New("url is required: the Prometheus server's root, such as https://prometheus.example.com")
	}
	u, err := url.Parse(s.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return s, nil, auth.Config{}, fmt.Errorf("url %q: use https://<host>[/path]", s.URL)
	}
	if u.Scheme == "http" && !guard.IsLoopback(u.Hostname()) {
		return s, nil, auth.Config{}, fmt.Errorf("url %q: plain http is only for this machine (localhost); use https", s.URL)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return s, nil, auth.Config{}, fmt.Errorf("url %q: give the server's root, without a query, fragment or user", s.URL)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(u.Path, "/api/v1") {
		return s, nil, auth.Config{}, fmt.Errorf("url %q: leave out /api/v1; termetry adds it", s.URL)
	}
	if _, err := scrapeOf(s); err != nil {
		return s, nil, auth.Config{}, err
	}
	a, err := auth.Parse(s.Auth)
	if err != nil {
		return s, nil, auth.Config{}, err
	}
	// a <placeholder> stands for a host label
	if h := placeholder.ReplaceAllString(u.Hostname(), "x"); a.Type == "azure" && !auth.HostIn(h, AzureHosts) {
		return s, nil, auth.Config{}, fmt.Errorf("url %q: auth: azure signs in only to an Azure Monitor workspace (%s); use auth: none, or leave auth out, for another server", s.URL, auth.Hosts(AzureHosts))
	}
	return s, u, a, nil
}

// scrapeOf is a connection's scrape interval: scrapeInterval, else 15s.
func scrapeOf(s settings) (time.Duration, error) {
	if s.ScrapeInterval == "" {
		return defaultScrape, nil
	}
	d, err := time.ParseDuration(s.ScrapeInterval)
	if err != nil || d < time.Second {
		return 0, fmt.Errorf("scrapeInterval %q: use a duration of a second or more, such as 15s, 30s or 1m", s.ScrapeInterval)
	}
	return d, nil
}

func (*Connector) CheckConfig(cfg json.RawMessage) error {
	_, _, _, err := readSettings(cfg)
	return err
}

// query is one query's fields.
type query struct {
	Kind   string `json:"kind"`
	PromQL string `json:"promql"`
	Legend string `json:"legend,omitempty"`
}

func readQuery(fields json.RawMessage) (query, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(fields, &raw); err != nil {
		return query{}, err
	}
	for k := range raw {
		if k != "kind" && k != "promql" && k != "legend" {
			return query{}, fmt.Errorf("unknown key %q: a prometheus query takes kind, promql and legend", k)
		}
	}
	var q query
	if err := json.Unmarshal(fields, &q); err != nil {
		return q, errors.New("kind, promql and legend are text")
	}
	switch {
	case q.Kind != "range" && q.Kind != "instant":
		return q, fmt.Errorf("kind %q: use range (a time series) or instant (current values)", q.Kind)
	case strings.TrimSpace(q.PromQL) == "":
		return q, errors.New("promql is required")
	}
	if err := checkLegend(q.Legend); err != nil {
		return q, err
	}
	return q, nil
}

func (*Connector) CheckQuery(fields json.RawMessage) error {
	_, err := readQuery(fields)
	return err
}

// Allowlist is a connection's read-only allowlist for its url: GET to the
// two query paths under it, nothing else. Plain http only to this machine.
func Allowlist(u *url.URL) guard.List {
	host := regexp.MustCompile(`^` + regexp.QuoteMeta(strings.ToLower(u.Hostname())) + `$`)
	p := regexp.QuoteMeta(u.Path)
	return guard.List{
		Name: Type,
		Allow: []guard.Rule{
			{Method: "GET", Host: host, Path: regexp.MustCompile(`^` + p + `/api/v1/query$`)},
			{Method: "GET", Host: host, Path: regexp.MustCompile(`^` + p + `/api/v1/query_range$`)},
		},
		Loopback: true,
	}
}

// Open opens a connection. Settings were checked when the file loaded; a
// bad one here fails each query with why.
func (c *Connector) Open(name string, cfg json.RawMessage, _ connect.Env) (connect.Connection, error) {
	st, u, a, err := readSettings(cfg)
	if err != nil {
		return nil, err
	}
	scrape, _ := scrapeOf(st)
	s, err := a.Open(auth.Options{AzureScope: AzureScope, AzureHosts: AzureHosts})
	if err != nil {
		return nil, err
	}
	return &Connection{
		name: name, base: u, auth: a.Type, signer: s,
		key:    connect.SettingsKey(Type, cfg), // it compacts
		client: &http.Client{Transport: auth.Transport(Allowlist(u), s, c.Transport), Timeout: timeout},
		now:    c.Now,
		scrape: scrape,
	}, nil
}

// timeout bounds one request; the loader's context bounds the query.
const timeout = 60 * time.Second

// Connection is an opened prometheus connection.
type Connection struct {
	name   string
	base   *url.URL
	auth   string
	signer auth.Signer
	key    string
	client *http.Client
	now    func() time.Time
	scrape time.Duration // the scrape interval: the shortest step
}

var (
	_ connect.Connection = (*Connection)(nil)
	_ connect.Describer  = (*Connection)(nil)
	_ connect.Keyer      = (*Connection)(nil)
	_ connect.Reacher    = (*Connection)(nil)
)

// Reach (connect.Reacher): its url's host (and port), signed in as auth says.
func (c *Connection) Reach() connect.Reach {
	r := connect.Reach{Hosts: []string{c.base.Host}}
	if c.auth == "azure" {
		r.SignIn = "az login"
	}
	return r
}

func (c *Connection) Name() string { return c.name }

// Key (connect.Keyer): the type and a hash of the settings, which hold no
// secret.
func (c *Connection) Key() string { return c.key }

// Describe: the connection's name, a summary of the expression (Caption)
// and the service.
func (c *Connection) Describe(q connect.Query) connect.Description {
	return describe(c.name, q.Fields)
}

// describe describes a query on a connection called name.
func describe(name string, fields json.RawMessage) connect.Description {
	var v query
	json.Unmarshal(fields, &v)
	return connect.Description{
		Name:    name,
		Caption: Caption(v.PromQL),
		From:    "Prometheus",
		Empty:   "no series matched",
	}
}

func (c *Connection) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// ---------- legend ----------

// legendRef is a {{label}} in a legend.
var legendRef = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

// labelName is a valid Prometheus label name.
var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func checkLegend(s string) error {
	for _, m := range legendRef.FindAllStringSubmatch(s, -1) {
		if !labelName.MatchString(m[1]) {
			return fmt.Errorf("legend: {{%s}} isn't a label name", m[1])
		}
	}
	return nil
}

// render fills a legend's {{label}}s from a series' labels; a label the
// series doesn't have is empty.
func render(legend string, labels map[string]string) string {
	return legendRef.ReplaceAllStringFunc(legend, func(m string) string {
		return labels[legendRef.FindStringSubmatch(m)[1]]
	})
}

// labelText is a series' labels as name=value, sorted, without __name__.
func labelText(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if k != "__name__" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + labels[k]
	}
	return strings.Join(parts, ", ")
}
