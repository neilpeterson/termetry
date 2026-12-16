// Package sqlserver is the sqlserver connector (#98): queries against
// Azure SQL Database, SQL Managed Instance and SQL Server reachable with
// Entra sign-in, over TDS through github.com/microsoft/go-mssqldb. It signs
// in with a token from the Azure CLI (az login) and never takes a user,
// password or connection string.
//
// SQL doesn't travel over HTTP, so the read-only guard never sees it.
// Instead every statement must pass Check (a single SELECT) before it's
// sent, and every query, allowed or refused, is written to the audit log.
// The check is a safety net that reads text: for SQL the guarantee is the
// database's permissions (db_datareader only), and the docs say so.
package sqlserver

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	mssql "github.com/microsoft/go-mssqldb"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/auth"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/guard"
)

// Type is the connector's type name; Kind its one query kind.
const (
	Type = "sqlserver"
	Kind = "sql"
)

// RowCap is the most rows a query that doesn't use @_grain returns (a
// table); GrainRowCap the most a time series returns. The same as KQL.
const (
	RowCap      = 200
	GrainRowCap = 10000
)

// Scope is the token's audience: Azure SQL.
const Scope = "https://database.windows.net/.default"

// Hosts are where that token may go: the endpoints that accept its
// audience (Azure SQL Database and Managed Instance, Synapse, Fabric). They
// keep these names behind a private endpoint too. A file someone shares
// can't send the viewer's token anywhere else (#260).
var Hosts = []string{".database.windows.net", ".sql.azuresynapse.net", ".datawarehouse.fabric.microsoft.com"}

// serverHost is a server setting's host, without its ,port.
func serverHost(server string) string {
	h, _, _ := strings.Cut(server, ",")
	return h
}

// prelude declares the window's variables from the query's parameters
// (@p1…@p3), in front of the query and on its first line, so SQL Server's
// line numbers match the query as written. The values are parameters,
// never text.
const prelude = "DECLARE @_start datetime2 = @p1, @_end datetime2 = @p2, @_grain int = @p3; "

// Connector opens sqlserver connections.
type Connector struct {
	// Token gets an Entra token for Azure SQL and when it expires; nil
	// asks the Azure CLI. Tests pass a fake.
	Token func(ctx context.Context) (string, time.Time, error)
	// Dial makes the driver's connector for a DSN, signing in with token;
	// nil is go-mssqldb. Tests pass a fake driver.
	Dial func(dsn string, token func(ctx context.Context) (string, error)) (driver.Connector, error)
	// Now stamps frames; nil is time.Now.
	Now func() time.Time
}

// New is a sqlserver connector; tests set its fields.
func New() *Connector { return &Connector{} }

func (*Connector) Type() string { return Type }

// ValueFormat quotes several values in a SQL query, for IN (${ns}) (#249).
func (*Connector) ValueFormat(string) string { return "quoted" }

// settings are a sqlserver connection's settings.
type settings struct {
	Server   string // host[,port]
	Database string
}

// ConfigSchema: a sqlserver connection names a server and a database, and
// signs in with az login.
func (*Connector) ConfigSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["server","database"],"properties":{` +
		`"server":{"type":"string","description":"the server's host name, with an optional ,port: <server>.database.windows.net"},` +
		`"database":{"type":"string","description":"the database's name"}}}`)
}

// QuerySchema is one sql query.
func (*Connector) QuerySchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["kind","sql"],"properties":{` +
		`"kind":{"const":"sql"},` +
		`"sql":{"type":"string","description":"one SELECT; the window is @_start, @_end (UTC datetime2) and @_grain (seconds)"}}}`)
}

var (
	hostRE      = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*(,[0-9]{1,5})?$`)
	placeholder = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9_-]*>`)
)

// readSettings reads a connection's settings strictly.
func readSettings(cfg json.RawMessage) (settings, error) {
	var s settings
	var m map[string]json.RawMessage
	if t := bytes.TrimSpace(cfg); len(t) > 0 && string(t) != "null" {
		if err := json.Unmarshal(cfg, &m); err != nil {
			return s, err
		}
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		var v string
		if k != "server" && k != "database" {
			return s, fmt.Errorf("unknown setting %q: a sqlserver connection takes type, server and database (it signs in with az login, never a user or password)", k)
		}
		if json.Unmarshal(m[k], &v) != nil {
			return s, fmt.Errorf("%s must be text", k)
		}
		v = strings.TrimSpace(v)
		if strings.IndexFunc(v, unicode.IsControl) >= 0 { // (#262)
			return s, fmt.Errorf("%s has a control character", k)
		}
		switch k {
		case "server":
			// a placeholder stands for a host label: with each one swapped for
			// a plain label, the rest must still be a host (#262)
			if !hostRE.MatchString(placeholder.ReplaceAllString(v, "x")) {
				return s, fmt.Errorf("server %q: use the host name, with an optional ,port (<server>.database.windows.net), without a scheme or a path", v)
			}
			if !auth.HostIn(serverHost(placeholder.ReplaceAllString(v, "x")), Hosts) {
				return s, fmt.Errorf("server %q: termetry signs in to SQL Server with your Azure token, so only to %s", v, auth.Hosts(Hosts))
			}
			s.Server = strings.ToLower(v)
		case "database":
			s.Database = v
		}
	}
	switch {
	case s.Server == "":
		return s, errors.New("server is required (<server>.database.windows.net)")
	case s.Database == "":
		return s, errors.New("database is required")
	}
	return s, nil
}

// CheckConfig checks a sqlserver connection's settings.
func (*Connector) CheckConfig(cfg json.RawMessage) error {
	_, err := readSettings(cfg)
	return err
}

// query is a sql query's fields.
type query struct {
	Kind string `json:"kind"`
	SQL  string `json:"sql"`
}

// decode reads a query's fields strictly.
func decode(fields json.RawMessage) (query, error) {
	var v query
	d := json.NewDecoder(bytes.NewReader(fields))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		var m map[string]any
		json.Unmarshal(fields, &m)
		for k := range m {
			if k != "kind" && k != "sql" {
				return v, fmt.Errorf("unknown key %q: a sql query takes kind and sql", k)
			}
		}
		return v, errors.New("sql must be text")
	}
	switch {
	case v.Kind != Kind:
		return v, fmt.Errorf("unknown sqlserver query kind %q (sql)", v.Kind)
	case strings.TrimSpace(v.SQL) == "":
		return v, errors.New("sql is required: one SELECT")
	}
	return v, nil
}

// CheckQuery checks a query's fields when a file loads. The statement
// check runs when the query does, so a refused statement fails its pane,
// not the file.
func (*Connector) CheckQuery(fields json.RawMessage) error {
	_, err := decode(fields)
	return err
}

// Open opens a connection. Nothing is sent until its first query.
func (c *Connector) Open(name string, cfg json.RawMessage, _ connect.Env) (connect.Connection, error) {
	s, err := readSettings(cfg)
	if err != nil {
		return nil, err
	}
	return &Connection{name: name, s: s, key: connect.SettingsKey(Type, cfg), c: c}, nil
}

// Connection is an opened sqlserver connection: one pool of database
// connections, made on its first query.
type Connection struct {
	name string
	s    settings
	key  string
	c    *Connector

	once sync.Once
	db   *sql.DB
	err  error

	mu      sync.Mutex
	tok     string
	expires time.Time
}

func (c *Connection) Name() string { return c.name }

// Key (connect.Keyer) is the type and a hash of the settings.
func (c *Connection) Key() string { return c.key }

// Reach (connect.Reacher): its server, signed in with az login.
func (c *Connection) Reach() connect.Reach {
	return connect.Reach{Hosts: []string{serverHost(c.s.Server)}, SignIn: "az login"}
}

// target is where queries go, for the audit log and messages.
func (c *Connection) target() string { return c.s.Server + "/" + c.s.Database }

// Describe names the database; the caption is the server.
func (c *Connection) Describe(connect.Query) connect.Description {
	return connect.Description{Name: c.s.Database, Caption: "sql · " + c.s.Server, From: "SQL Server", Empty: "no rows for this range"}
}

// token is a cached Entra token, asked for again five minutes before it
// expires (each az call takes about a second).
func (c *Connection) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tok != "" && time.Until(c.expires) > 5*time.Minute {
		return c.tok, nil
	}
	if h := serverHost(c.s.Server); !auth.HostIn(h, Hosts) { // checked on load too; never ask for a token for another host (#260)
		return "", &Error{Msg: "termetry signs in to SQL Server with your Azure token, so only to " + auth.Hosts(Hosts) + ", and " + h + " isn't one"}
	}
	get := c.c.Token
	if get == nil {
		get = cliToken
	}
	tok, exp, err := get(ctx)
	if err != nil {
		return "", &Error{Msg: "not signed in to Azure: run az login", signIn: true, Err: err}
	}
	c.tok, c.expires = tok, exp
	return tok, nil
}

// cliToken asks the Azure CLI for a token (az login).
func cliToken(ctx context.Context) (string, time.Time, error) {
	cred, err := azidentity.NewAzureCLICredential(nil)
	if err != nil {
		return "", time.Time{}, err
	}
	t, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{Scope}})
	return t.Token, t.ExpiresOn, err
}

// pool opens the connection pool once.
func (c *Connection) pool() (*sql.DB, error) {
	c.once.Do(func() {
		host, port, _ := strings.Cut(c.s.Server, ",")
		if port != "" {
			host += ":" + port
		}
		u := url.URL{Scheme: "sqlserver", Host: host}
		u.RawQuery = url.Values{"database": {c.s.Database}, "encrypt": {"true"}, "app name": {"termetry"}}.Encode()
		dial := c.c.Dial
		if dial == nil {
			dial = func(dsn string, token func(context.Context) (string, error)) (driver.Connector, error) {
				return mssql.NewConnectorWithAccessTokenProvider(dsn, token)
			}
		}
		dc, err := dial(u.String(), c.token)
		if err != nil {
			c.err = err
			return
		}
		c.db = sql.OpenDB(dc)
		c.db.SetMaxOpenConns(4)
		c.db.SetConnMaxIdleTime(5 * time.Minute)
	})
	return c.db, c.err
}

// Query runs q for w: the statement check and the audit log first, then
// the query with the window as parameters.
func (c *Connection) Query(ctx context.Context, q connect.Query, w data.Window) ([]frame.Frame, error) {
	v, err := decode(q.Fields)
	if err != nil {
		return nil, err
	}
	if err := Check(v.SQL); err != nil {
		guard.AuditQuery("SQL", c.target(), v.SQL, err)
		return nil, err
	}
	if _, err := c.token(ctx); err != nil {
		return nil, err
	}
	db, err := c.pool()
	if err != nil {
		return nil, err
	}
	guard.AuditQuery("SQL", c.target(), v.SQL, nil)
	rows, err := db.QueryContext(ctx, prelude+v.SQL, w.Start.UTC(), w.End.UTC(), int64(w.Grain/time.Second))
	if err != nil {
		return nil, c.explain(ctx, err)
	}
	defer rows.Close()
	series := UsesGrain(v.SQL)
	limit := RowCap
	if series {
		limit = GrainRowCap
	}
	now := time.Now
	if c.c.Now != nil {
		now = c.c.Now
	}
	f, err := readFrame(rows, limit, now())
	if err != nil {
		return nil, c.explain(ctx, err)
	}
	connect.AggregationsFromNames(&f)
	if series {
		f.Meta.Type, f.Meta.Grain = frame.SeriesLong, w.Grain
	}
	return []frame.Frame{f}, nil
}
