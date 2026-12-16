// Package connect is how panes get data without knowing where it comes
// from: a Connector (one per kind of data source) opens named Connections,
// and a Connection runs Queries for a time window and returns frames. The
// list of connectors is in internal/catalog (connectors import this
// package, so it can't import them).
package connect

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Connector is one kind of data source.
type Connector interface {
	Type() string                  // "azure"
	ConfigSchema() json.RawMessage // a connection's settings
	QuerySchema() json.RawMessage  // one query's fields (kind and the kind's keys)
	// CheckConfig and CheckQuery validate a connection's settings and a
	// query's fields when a dashboard loads, with messages for the user.
	CheckConfig(cfg json.RawMessage) error
	CheckQuery(fields json.RawMessage) error
	Open(name string, cfg json.RawMessage, env Env) (Connection, error)
}

// ValueFormatter is a connector whose queries can take several values of a
// parameter (#249): ValueFormat is how ${name} of a multi parameter is
// written into a query of kind by default, one of config.Formats (csv,
// pipe, regex, quoted, doublequoted), or "" when that kind can't take
// several. A connector without it takes several only through an explicit
// ${name:<format>}.
type ValueFormatter interface {
	ValueFormat(kind string) string
}

// CacheFiler is a connector that keeps files of its own in the cache folder
// (azure: resources' regions). `termetry cache clear` removes them with
// the data cache (#268).
type CacheFiler interface {
	CacheFiles() []string
}

// ConnectionQueryChecker is a connector whose query check also reads the
// settings of the connection the query runs on (azure: a logs query may
// take its workspace from its connection). Validation calls it in place of
// CheckQuery when the connector has it.
type ConnectionQueryChecker interface {
	CheckQueryOn(cfg, fields json.RawMessage) error
}

// Demoer is a connector that makes up data for its own queries, for the
// demo connection (`termetry demo`, a file's `demo` connection, the docs'
// pictures) (#358). The demo connection imports no connector: it is given
// the Demoers and sends each query to the first whose CheckQuery accepts
// it. Made-up values are a function of the query and the window's buckets,
// never of the clock or a random seed, so refreshes, zooms and tests see
// the same numbers. Found by type assertion on the connector: no
// connection is opened, and a Demoer needs no settings.
type Demoer interface {
	Connector
	// Demo answers q for w with made-up frames, of the kinds and columns
	// the real connection returns for q.
	Demo(q Query, w data.Window, s DemoState) ([]frame.Frame, error)
	// DemoDescribe describes q as the real connection would, without
	// settings or <placeholder> brackets. The demo connection sets From.
	DemoDescribe(q Query) Description
}

// DemoState is what made-up data may depend on besides the query and the
// window.
type DemoState struct {
	Now      time.Time // stamps frames (Meta.Fetched); values never depend on it
	Incident time.Time // when the demo's made-up incident starts; zero for none
}

// Env is what termetry hands a connector when it opens a connection. Empty
// for now. A connector that makes its own HTTP calls builds its client on
// its own allowlist (guard.List.Transport), which also writes the audit
// log.
type Env struct{}

// Connection is an opened data source.
type Connection interface {
	Name() string
	Query(ctx context.Context, q Query, w data.Window) ([]frame.Frame, error)
}

// Query is one query: which connection, and fields only its connector reads.
type Query struct {
	Connection string
	Fields     json.RawMessage
	// Full: the query set incremental: false, so it's always fetched in
	// full (#112). Not part of Fields or the cache key.
	Full bool
}

// FromConfig is a dashboard query as its connection reads it.
func FromConfig(q config.Query) Query {
	return Query{Connection: q.ConnectionName(), Fields: q.Fields(), Full: !q.Incremental()}
}

// Incremental is a connection that says which of its queries a live
// refresh may fetch incrementally: only the newest buckets, spliced onto
// the cached frames (#112). It answers true only when each bucket's value
// depends on that bucket's data alone. A connection without it is always
// fetched in full.
type Incremental interface {
	Incremental(q Query) bool
}

// Batcher is a connection that answers several queries in one call (#80):
// a result per query, in order (frames, or that query's error). The loader
// groups a round's due queries by connection and window and calls it once
// per group; a connection without it gets one Query per query.
type Batcher interface {
	QueryMany(ctx context.Context, qs []Query, w data.Window) []data.Result
}

// Description is what a connection says about a query for a pane's title
// and messages, so widgets never read connector-specific keys.
type Description struct {
	Name    string // a short name for the title (azure: the resource's name)
	Caption string // what the query reads (azure: "Requests (sum) by Code", or the log table)
	From    string // the service, for "loading 4h from …" (azure: Azure Monitor, Log Analytics)
	Empty   string // what to say when a query returns no rows ("" = a plain "no rows")
	// Snapshot: the result doesn't depend on the window (an inventory), so
	// there's no previous window to compare with (#350).
	Snapshot bool
}

// Describer is a connection that describes its queries.
type Describer interface {
	Describe(q Query) Description
}

// Describe asks conn to describe q; a connection that can't gets the
// query's kind as its caption.
func Describe(conn Connection, q Query) Description {
	if d, ok := conn.(Describer); ok {
		return d.Describe(q)
	}
	return describeKind(conn, q)
}

func describeKind(conn Connection, q Query) Description {
	var v struct{ Kind string }
	json.Unmarshal(q.Fields, &v)
	return Description{Caption: v.Kind, From: conn.Name()}
}

// Reach is where a connection's requests go and how it signs in (#365):
// `termetry check` lists it, so a file from someone else says what it will
// contact before it's opened.
type Reach struct {
	// Hosts are the hosts it can contact, from its settings or fixed by its
	// source; a name family is written *.suffix. None: it makes no requests.
	Hosts []string
	// SignIn is how it signs in, as a command or method ("az login",
	// "gh auth login"); "" for no sign-in.
	SignIn string
}

// Reacher is a connection that says where its requests go.
type Reacher interface {
	Reach() Reach
}

// Keyer is a connection that says what it reads from: its type and a hash
// of its resolved settings (see SettingsKey). It goes into the cache key,
// so two connections with the same name but different settings (two
// dashboards whose ops-logs point at different workspaces) never share
// cached data.
type Keyer interface {
	Key() string
}

// SettingsKey is a connection's type and a short hash of its resolved
// settings (cfg is compacted first, so spacing doesn't matter).
func SettingsKey(typ string, cfg json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, cfg) != nil {
		b.Reset()
		b.Write(cfg)
	}
	sum := sha256.Sum256(append([]byte(typ+"\x00"), b.Bytes()...))
	return typ + ":" + hex.EncodeToString(sum[:8])
}

// ---------- sources ----------

// Source runs one query through its connection: it's what a pane hands the
// data loader.
type Source struct {
	Conn Connection
	Q    Query
}

// ID is the connection (its name and, when it says, its Key) and the
// query's fields, compacted: the cache key.
func (s Source) ID() string {
	var b bytes.Buffer
	if json.Compact(&b, s.Q.Fields) != nil {
		b.Reset()
		b.Write(s.Q.Fields)
	}
	return s.ConnectionID() + "|" + b.String()
}

// ConnectionID (data.Connected) is the connection's identity: its name
// and, when it says, its Key.
func (s Source) ConnectionID() string { return ID(s.Conn) }

// ID is a connection's identity: its name and, when it says, its Key.
func ID(conn Connection) string {
	if k, ok := conn.(Keyer); ok && k.Key() != "" {
		return conn.Name() + "@" + k.Key()
	}
	return conn.Name()
}

// Incremental reports whether a live refresh may fetch only the newest
// buckets (data.Incrementaler): the query allows it and its connection
// says it's safe.
func (s Source) Incremental() bool {
	if s.Q.Full {
		return false
	}
	c, ok := s.Conn.(Incremental)
	return ok && c.Incremental(s.Q)
}

// BatchKey (data.Batcher) is the connection's identity when it can batch,
// so the loader groups queries on the same connection; "" otherwise.
func (s Source) BatchKey() string {
	if _, ok := s.Conn.(Batcher); !ok {
		return ""
	}
	return s.ConnectionID()
}

// FetchMany (data.Batcher) runs srcs, all on this source's connection, in
// one QueryMany and checks each result's frames like Fetch.
func (s Source) FetchMany(ctx context.Context, srcs []data.Source, w data.Window) []data.Result {
	qs := make([]Query, len(srcs))
	for i, x := range srcs {
		qs[i] = x.(Source).Q
	}
	rs := s.Conn.(Batcher).QueryMany(ctx, qs, w)
	for i := range rs {
		if rs[i].Err != nil {
			rs[i].Frames = nil
			continue
		}
		if err := frame.CheckAll(rs[i].Frames); err != nil {
			rs[i] = data.Result{Err: fmt.Errorf("the %s connection returned data termetry can't read: %w", s.Conn.Name(), err)}
		}
	}
	return rs
}

// Fetch runs the query for w and checks the frames against the frame
// contract (frame.Check), so a connector's bad frame shows as a pane error
// instead of being drawn wrong.
func (s Source) Fetch(ctx context.Context, w data.Window) ([]frame.Frame, error) {
	fs, err := s.Conn.Query(ctx, s.Q, w)
	if err != nil {
		return nil, err
	}
	if err := frame.CheckAll(fs); err != nil {
		return nil, fmt.Errorf("the %s connection returned data termetry can't read: %w", s.Conn.Name(), err)
	}
	return fs, nil
}

// Explained is implemented by an error that carries the source's own,
// longer explanation (where a query failed to parse, say) beside its short
// message: panes show the message; check and the query editor add this.
type Explained interface{ ErrorDetail() string }

// ErrorDetail is err's longer explanation, or "".
func ErrorDetail(err error) string {
	var e Explained
	if errors.As(err, &e) {
		return e.ErrorDetail()
	}
	return ""
}

// ---------- parameter choices ----------

// Choice is one value a dashboard parameter can take: the value
// substituted into queries, and what to show for it.
type Choice struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"` // "" = the value
}

// Choices reads a query parameter's choices from a query's frames (#241):
// the first text field holds the values, and a second text field, if any,
// their labels. Rows without a value, and repeats, are skipped; the order
// is the query's.
func Choices(frames []frame.Frame, value, label string) ([]Choice, error) {
	for _, f := range frames {
		var vals, labels *frame.Field
		if value == "" { // the first text column, and the second as labels
			var text []*frame.Field
			for i := range f.Fields {
				if f.Fields[i].Type == frame.String {
					text = append(text, &f.Fields[i])
				}
			}
			if len(text) == 0 {
				continue
			}
			vals = text[0]
			if len(text) > 1 && label == "" {
				labels = text[1]
			}
		} else {
			var err error
			if vals, err = column(f, value); err != nil {
				return nil, err
			}
		}
		if label != "" {
			var err error
			if labels, err = column(f, label); err != nil {
				return nil, err
			}
		}
		seen := map[string]bool{}
		var out []Choice
		for i, v := range vals.Values {
			s, _ := v.(string)
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			c := Choice{Value: s}
			if labels != nil && i < len(labels.Values) {
				if l, _ := labels.Values[i].(string); l != s {
					c.Label = l
				}
			}
			out = append(out, c)
		}
		return out, nil
	}
	rows := 0
	for _, f := range frames {
		for _, fl := range f.Fields {
			rows = max(rows, len(fl.Values))
		}
	}
	if rows == 0 {
		return nil, nil // nothing came back: no choices, not a missing column
	}
	if value != "" {
		return nil, fmt.Errorf("the query returned no column %q to list choices from", value)
	}
	return nil, errors.New("the query returned no text column to list choices from")
}

// column is f's text field called name, for a listing's value-column or
// label-column (#241).
func column(f frame.Frame, name string) (*frame.Field, error) {
	var names []string
	for i := range f.Fields {
		if f.Fields[i].Name == name {
			if f.Fields[i].Type != frame.String {
				return nil, fmt.Errorf("column %q isn't text", name)
			}
			return &f.Fields[i], nil
		}
		names = append(names, f.Fields[i].Name)
	}
	return nil, fmt.Errorf("the query returned no column %q (it has %s)", name, strings.Join(names, ", "))
}

// Open opens d's connection name with the connector of its type. One that
// d doesn't declare, or that has no connector or can't open, is a failing
// connection, so every query on it says why.
func Open(d *config.Dashboard, connectors []Connector, name string) Connection {
	cfg, ok := d.Connection(name)
	if !ok {
		return failing{name, fmt.Errorf("no connection named %q (declare it under connections)", name)}
	}
	b, _ := json.Marshal(cfg.Settings)
	for _, k := range connectors {
		if k.Type() != cfg.Type {
			continue
		}
		conn, err := k.Open(name, b, Env{})
		if err != nil {
			return failing{name, err}
		}
		return conn
	}
	return failing{name, fmt.Errorf("no connector for connection type %q", cfg.Type)}
}

// failing is a connection that couldn't open: every query fails with Err.
type failing struct {
	N   string
	Err error
}

func (f failing) Name() string { return f.N }
func (f failing) Query(context.Context, Query, data.Window) ([]frame.Frame, error) {
	return nil, f.Err
}
