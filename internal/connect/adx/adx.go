// Package adx is the adx connector (#97): KQL on an Azure Data Explorer
// cluster, or a Microsoft Fabric Eventhouse, which serve the same query
// API. A query is POSTed to the cluster's /v2/rest/query with the window
// contract's lets in front (internal/connect/kql), so a query moves
// between Log Analytics and Data Explorer unchanged.
//
// It signs in with the Azure CLI (az login) through the shared auth layer,
// and sends only POSTs to /v2/rest/query on the connection's cluster,
// through the read-only guard and the audit log. Control commands never
// run: the management endpoint isn't on the allowlist, a query that starts
// with one is refused, and every request asks the cluster to refuse
// anything that writes (request_readonly).
package adx

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/auth"
	"github.com/neilpeterson/termetry/internal/connect/kql"
	"github.com/neilpeterson/termetry/internal/guard"
)

// Type is the connector's type name.
const Type = "adx"

// Kind is the one query kind.
const Kind = "kql"

// QueryPath is the query endpoint: the only path termetry sends to.
const QueryPath = "/v2/rest/query"

// Hosts are where the Azure token may go (#260): Data Explorer clusters,
// Fabric Eventhouses and Synapse Data Explorer pools. Private endpoints
// keep these names.
var Hosts = []string{".kusto.windows.net", ".kusto.fabric.microsoft.com", ".kusto.azuresynapse.net"}

// placeholder is a value left to fill in, such as <cluster>.
var placeholder = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9_-]*>`)

// Connector opens adx connections.
type Connector struct {
	// Transport is the network under the guard and the sign-in; nil is
	// the default. Tests pass a fake.
	Transport http.RoundTripper
	// Signer replaces the az login sign-in (tests).
	Signer auth.Signer
	// Now stamps frames; nil is time.Now.
	Now func() time.Time
}

// New is an adx connector; tests set its fields.
func New() *Connector { return &Connector{} }

func (*Connector) Type() string { return Type }

// ValueFormat quotes several values in a KQL query, for in (${ns}) (#249).
func (*Connector) ValueFormat(string) string { return "quoted" }

// settings are a connection's settings.
type settings struct {
	Cluster  string `json:"cluster"`
	Database string `json:"database,omitempty"`
}

// ConfigSchema: the cluster and a default database.
func (*Connector) ConfigSchema() json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"cluster"},
		"properties": map[string]any{
			"cluster":  map[string]any{"type": "string", "description": "the cluster's URI: https://<cluster>.<region>.kusto.windows.net, or a Fabric Eventhouse's query URI"},
			"database": map[string]any{"type": "string", "description": "the database queries read by default; a query's own database wins"},
		},
	})
	return b
}

// QuerySchema: kind, kql and an optional database.
func (*Connector) QuerySchema() json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"kind", "kql"},
		"properties": map[string]any{
			"kind":     map[string]any{"const": Kind, "description": "kql: a KQL query (no control commands)"},
			"kql":      map[string]any{"type": "string", "description": "the KQL query; _start, _end and _grain hold the window. A query that bins by _grain is a time series"},
			"database": map[string]any{"type": "string", "description": "the database to read, instead of the connection's"},
		},
	})
	return b
}

const takes = "an adx connection takes cluster and database (it signs in with az login)"

// readSettings parses and checks a connection's settings, returning the
// cluster's URL (https://host, no path).
func readSettings(cfg json.RawMessage) (settings, *url.URL, error) {
	var raw map[string]json.RawMessage
	if len(cfg) > 0 && string(cfg) != "null" {
		if err := json.Unmarshal(cfg, &raw); err != nil {
			return settings{}, nil, errors.New(takes)
		}
	}
	for k := range raw {
		if k != "cluster" && k != "database" {
			return settings{}, nil, fmt.Errorf("unknown setting %q: %s", k, takes)
		}
	}
	var s settings
	if err := json.Unmarshal(cfg, &s); err != nil {
		return s, nil, errors.New("cluster and database are text")
	}
	if strings.TrimSpace(s.Cluster) == "" {
		return s, nil, errors.New("cluster is required: the cluster's URI, such as https://<cluster>.<region>.kusto.windows.net")
	}
	if hasControl(s.Cluster) || hasControl(s.Database) {
		return s, nil, errors.New("cluster and database can't hold control characters")
	}
	u, err := url.Parse(strings.TrimSpace(s.Cluster))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return s, nil, fmt.Errorf("cluster %q: use https://<cluster>.<region>.kusto.windows.net", s.Cluster)
	}
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return s, nil, fmt.Errorf("cluster %q: give only the cluster's URI, without a path or database (set database on its own)", s.Cluster)
	}
	// a <placeholder> stands for a host label
	if h := placeholder.ReplaceAllString(u.Hostname(), "x"); !auth.HostIn(h, Hosts) {
		return s, nil, fmt.Errorf("cluster %q: termetry signs in to Data Explorer with your Azure token, so only to %s", s.Cluster, auth.Hosts(Hosts))
	}
	return s, &url.URL{Scheme: "https", Host: strings.ToLower(u.Host)}, nil
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func (*Connector) CheckConfig(cfg json.RawMessage) error {
	_, _, err := readSettings(cfg)
	return err
}

// query is one query's fields.
type query struct {
	Kind     string `json:"kind"`
	KQL      string `json:"kql"`
	Database string `json:"database,omitempty"`
}

func readQuery(fields json.RawMessage) (query, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(fields, &raw); err != nil {
		return query{}, err
	}
	for k := range raw {
		if k != "kind" && k != "kql" && k != "database" {
			return query{}, fmt.Errorf("unknown key %q: an adx query takes kind, kql and database", k)
		}
	}
	var q query
	if err := json.Unmarshal(fields, &q); err != nil {
		return q, errors.New("kind, kql and database are text")
	}
	switch {
	case q.Kind != Kind:
		return q, fmt.Errorf("kind %q: use kql", q.Kind)
	case strings.TrimSpace(q.KQL) == "":
		return q, errors.New("kql is required")
	case hasControl(q.Database):
		return q, errors.New("database can't hold control characters")
	}
	return q, Check(q.KQL)
}

func (*Connector) CheckQuery(fields json.RawMessage) error {
	_, err := readQuery(fields)
	return err
}

// Check refuses what isn't a query: a control command (.show, .set…) or
// a Kusto Explorer directive (:setDefaultDb, #connect) at the start of the
// text, after any blank lines and // comments. The cluster refuses writes
// too (request_readonly); this says why sooner, in words.
func Check(text string) error {
	first := firstStatement(text)
	switch {
	case strings.HasPrefix(first, "."):
		return fmt.Errorf("%s is a control command: only queries run", word(first))
	case strings.HasPrefix(first, ":"), strings.HasPrefix(first, "#"):
		return fmt.Errorf("%s is a Kusto Explorer command, not KQL: set cluster and database on the connection, and leave it out", word(first))
	}
	return nil
}

// firstStatement is text from its first character that isn't space or
// part of a // comment.
func firstStatement(text string) string {
	for {
		text = strings.TrimLeft(text, " \t\r\n")
		if !strings.HasPrefix(text, "//") {
			return text
		}
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			return ""
		}
		text = text[i+1:]
	}
}

// word is s's first word, cut at 40 characters.
func word(s string) string {
	if i := strings.IndexAny(s, " \t\r\n(;"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 40 {
		s = s[:40] + "…"
	}
	return s
}

// Allowlist is a connection's read-only allowlist: POST to the query
// endpoint on its cluster, nothing else (no management endpoint, no other
// host).
func Allowlist(cluster *url.URL) guard.List {
	return guard.List{
		Name: Type,
		Allow: []guard.Rule{{
			Method: "POST",
			Host:   regexp.MustCompile(`^` + regexp.QuoteMeta(strings.ToLower(cluster.Hostname())) + `$`),
			Path:   regexp.MustCompile(`^` + regexp.QuoteMeta(QueryPath) + `$`),
		}},
	}
}

// Open opens a connection. Settings were checked when the file loaded; a
// bad one here fails each query with why. Opening sends nothing.
func (c *Connector) Open(name string, cfg json.RawMessage, _ connect.Env) (connect.Connection, error) {
	st, u, err := readSettings(cfg)
	if err != nil {
		return nil, err
	}
	s := c.Signer
	if s == nil {
		s, err = auth.Config{Type: "azure"}.Open(auth.Options{AzureScope: u.String() + "/.default", AzureHosts: Hosts})
		if err != nil {
			return nil, err
		}
	}
	return &Connection{
		name: name, cluster: u, database: st.Database, signer: s,
		key:    connect.SettingsKey(Type, cfg),
		client: &http.Client{Transport: auth.Transport(Allowlist(u), s, c.Transport)},
		now:    c.Now,
	}, nil
}

// Connection is an opened adx connection.
type Connection struct {
	name     string
	cluster  *url.URL
	database string // the default database
	signer   auth.Signer
	key      string
	client   *http.Client
	now      func() time.Time
}

var (
	_ connect.Connection  = (*Connection)(nil)
	_ connect.Describer   = (*Connection)(nil)
	_ connect.Keyer       = (*Connection)(nil)
	_ connect.Incremental = (*Connection)(nil)
	_ connect.Reacher     = (*Connection)(nil)
)

// Reach (connect.Reacher): its cluster, signed in with az login.
func (c *Connection) Reach() connect.Reach {
	return connect.Reach{Hosts: []string{c.cluster.Hostname()}, SignIn: "az login"}
}

func (c *Connection) Name() string { return c.name }

// Key (connect.Keyer): the type and a hash of the settings, which hold no
// secret.
func (c *Connection) Key() string { return c.key }

// Incremental (connect.Incremental): a query that bins by _grain, limits
// itself to the window with _start, and doesn't span buckets
// (kql.SpansBuckets). The cluster doesn't apply the window itself, so a
// query that doesn't filter on _start is always fetched in full.
func (c *Connection) Incremental(q connect.Query) bool {
	v, err := readQuery(q.Fields)
	return err == nil && kql.UsesGrain(v.KQL) && kql.UsesStart(v.KQL) && !kql.SpansBuckets(v.KQL)
}

// databaseOf is the database a query reads: its own, else the
// connection's.
func (c *Connection) databaseOf(v query) string {
	if d := strings.TrimSpace(v.Database); d != "" {
		return d
	}
	return strings.TrimSpace(c.database)
}

// Describe: the database, a caption naming the table read, and the
// service.
func (c *Connection) Describe(q connect.Query) connect.Description {
	v, _ := readQuery(q.Fields)
	name := c.databaseOf(v)
	if name == "" {
		name = c.name
	}
	return connect.Description{
		Name:    name,
		Caption: Caption(v.KQL),
		From:    "Azure Data Explorer",
		Empty:   "no rows for this range",
	}
}

// tableRef is the table a tabular statement starts from: a name, maybe
// reached through cluster('…').database('…'), or ['quoted'].
var tableRef = regexp.MustCompile(`^(?:(?:cluster|database)\([^)]*\)\.)*(\[['"][^'"]+['"]\]|[A-Za-z_][\w]*)`)

// Caption is a query's caption: kql · <the table its last statement
// reads>, or kql alone.
func Caption(text string) string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if i := strings.Index(l, "//"); i >= 0 {
			l = l[:i]
		}
		lines = append(lines, l)
	}
	parts := strings.Split(strings.Join(lines, "\n"), ";")
	last := ""
	for i := len(parts) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(parts[i]); s != "" {
			last = s
			break
		}
	}
	m := tableRef.FindStringSubmatch(last)
	if m == nil {
		return "kql"
	}
	t := strings.Trim(m[1], `[]'"`)
	switch strings.ToLower(t) {
	case "let", "print", "range", "datatable", "evaluate", "union", "find", "search", "set":
		return "kql"
	}
	return "kql · " + t
}

func (c *Connection) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}
