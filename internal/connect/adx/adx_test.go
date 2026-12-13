package adx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/connecttest"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

const cluster = "https://help.westus.kusto.windows.net"

// signer is a test sign-in that adds a fixed token.
type signer struct{ refused error }

func (signer) Sign(_ context.Context, r *http.Request) error {
	r.Header.Set("Authorization", "Bearer test")
	return nil
}
func (s signer) Refused() error { return s.refused }

// fake is the cluster: it answers each request with reply and keeps the
// last body.
type fake struct {
	mu     sync.Mutex
	status int
	reply  string
	header http.Header
	body   request
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &f.body)
	st := f.status
	if st == 0 {
		st = 200
	}
	h := f.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: st, Header: h, Body: io.NopCloser(strings.NewReader(f.reply)), Request: r}, nil
}

func open(t *testing.T, f *fake, cfg string) *Connection {
	t.Helper()
	c := &Connector{Transport: f, Signer: signer{}, Now: func() time.Time { return time.Unix(0, 0) }}
	conn, err := c.Open("logs", json.RawMessage(cfg), connect.Env{})
	if err != nil {
		t.Fatal(err)
	}
	return conn.(*Connection)
}

func q(fields string) connect.Query { return connect.Query{Fields: json.RawMessage(fields)} }

var window = data.Window{
	Start: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
	End:   time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC),
	Grain: time.Minute,
}

// answer is a v2 answer with one primary result.
func answer(cols, rows string) string {
	return `[{"FrameType":"DataSetHeader","IsProgressive":false,"Version":"v2.0"},` +
		`{"FrameType":"DataTable","TableId":0,"TableKind":"QueryProperties","TableName":"@ExtendedProperties","Columns":[{"ColumnName":"Value","ColumnType":"dynamic"}],"Rows":[]},` +
		`{"FrameType":"DataTable","TableId":1,"TableKind":"PrimaryResult","TableName":"PrimaryResult","Columns":` + cols + `,"Rows":` + rows + `},` +
		`{"FrameType":"DataSetCompletion","HasErrors":false,"Cancelled":false}]`
}

func TestConformance(t *testing.T) {
	table := &fake{reply: answer(`[{"ColumnName":"name","ColumnType":"string"},{"ColumnName":"count_","ColumnType":"long"},{"ColumnName":"props","ColumnType":"dynamic"}]`,
		`[["a",3,{"k":1}],["b",5,null]]`)}
	series := &fake{reply: answer(`[{"ColumnName":"Timestamp","ColumnType":"datetime"},{"ColumnName":"Service","ColumnType":"string"},{"ColumnName":"count_","ColumnType":"long"}]`,
		`[["2026-12-13T10:00:00Z","api",3],["2026-12-13T10:01:00Z","api",4]]`)}
	empty := &fake{reply: answer(`[{"ColumnName":"Timestamp","ColumnType":"datetime"},{"ColumnName":"count_","ColumnType":"long"}]`, `[]`)}
	cfg := `{"cluster":"` + cluster + `","database":"Samples"}`
	connecttest.Run(t, []connecttest.Case{
		{Name: "table", Conn: open(t, table, cfg), Query: q(`{"kind":"kql","kql":"T | summarize count() by name"}`), Window: window, Kind: frame.Table},
		{Name: "series", Conn: open(t, series, cfg), Query: q(`{"kind":"kql","kql":"T | where Timestamp between (_start .. _end) | summarize count() by bin(Timestamp, _grain), Service"}`), Window: window, Kind: frame.SeriesLong},
		{Name: "empty", Conn: open(t, empty, cfg), Query: q(`{"kind":"kql","kql":"T | summarize count() by bin(Timestamp, _grain)"}`), Window: window, Kind: frame.SeriesLong},
	})
}

func TestQueryRequest(t *testing.T) {
	f := &fake{reply: answer(`[{"ColumnName":"name","ColumnType":"string"},{"ColumnName":"props","ColumnType":"dynamic"},{"ColumnName":"n","ColumnType":"long"}]`, `[["a",{"k":1},9007199254740993]]`)}
	c := open(t, f, `{"cluster":"`+cluster+`","database":"Samples"}`)
	fs, err := c.Query(context.Background(), q(`{"kind":"kql","kql":"T | take 5","database":"Other"}`), window)
	if err != nil {
		t.Fatal(err)
	}
	if f.body.DB != "Other" {
		t.Errorf("db = %q, want the query's own", f.body.DB)
	}
	if f.body.Properties.Options["request_readonly"] != true {
		t.Errorf("request_readonly not sent: %v", f.body.Properties.Options)
	}
	for _, want := range []string{"let _start = datetime(2026-12-13T10:00:00Z);", "let _end = datetime(2026-12-13T11:00:00Z);", "let _grain = 1m;", "T | take 5\n| take 200"} {
		if !strings.Contains(f.body.CSL, want) {
			t.Errorf("csl lacks %q:\n%s", want, f.body.CSL)
		}
	}
	fr := fs[0]
	if v, _ := fr.Fields[1].Values[0].(string); v != `{"k":1}` {
		t.Errorf("dynamic = %v, want JSON text", fr.Fields[1].Values[0])
	}
	if fr.Fields[1].Config.Nested != true {
		t.Error("dynamic column isn't nested")
	}
	if fr.Meta.Capped != 0 {
		t.Errorf("capped = %d", fr.Meta.Capped)
	}
}

func TestNeedsDatabase(t *testing.T) {
	c := open(t, &fake{}, `{"cluster":"`+cluster+`"}`)
	_, err := c.Query(context.Background(), q(`{"kind":"kql","kql":"T"}`), window)
	if err == nil || !strings.Contains(err.Error(), "needs database") {
		t.Errorf("err = %v", err)
	}
}

func TestSettings(t *testing.T) {
	cases := map[string]string{
		`{"cluster":"https://help.kusto.windows.net"}`:                        "",
		`{"cluster":"https://<cluster>.<region>.kusto.windows.net"}`:          "",
		`{"cluster":"https://x.y.kusto.fabric.microsoft.com","database":"d"}`: "",
		`{"cluster":"https://help.kusto.windows.net/"}`:                       "",
		`{}`: "cluster is required",
		`{"cluster":"http://help.kusto.windows.net"}`:                    "use https://",
		`{"cluster":"https://help.kusto.windows.net/Samples"}`:           "without a path",
		`{"cluster":"https://evil.example.com"}`:                         "only to *.kusto.windows.net",
		`{"cluster":"https://kusto.windows.net.evil.com"}`:               "only to",
		`{"cluster":"https://help.kusto.windows.net","auth":{}}`:         `unknown setting "auth"`,
		`{"cluster":"https://help.kusto.windows.net","database":"a\nb"}`: "control characters",
	}
	for cfg, want := range cases {
		err := New().CheckConfig(json.RawMessage(cfg))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", cfg, err, want)
		}
	}
}

func TestCheckQuery(t *testing.T) {
	cases := map[string]string{
		`{"kind":"kql","kql":"T | take 1"}`:                   "",
		`{"kind":"kql","kql":"// note\n.show tables"}`:        ".show is a control command",
		`{"kind":"kql","kql":"  .drop table T"}`:              ".drop is a control command",
		`{"kind":"kql","kql":":setDefaultDb(\"Shared\")\nT"}`: ":setDefaultDb is a Kusto Explorer command",
		`{"kind":"kql","kql":"#connect cluster('x')\nT"}`:     "#connect is a Kusto Explorer command",
		`{"kind":"logs","kql":"T"}`:                           `kind "logs": use kql`,
		`{"kind":"kql"}`:                                      "kql is required",
		`{"kind":"kql","kql":"T","resource":"x"}`:             `unknown key "resource"`,
	}
	for fields, want := range cases {
		err := New().CheckQuery(json.RawMessage(fields))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", fields, err, want)
		}
	}
}

func TestCaption(t *testing.T) {
	cases := map[string]string{
		"StormEvents | take 10": "kql · StormEvents",
		"let a = 1;\nlet b = T | take 1;\ncluster('x.kusto.windows.net').database('db').Resources\n| take 10": "kql · Resources",
		"['my table'] | count": "kql · my table",
		"print 1":              "kql",
		"// c; d\nT":           "kql · T",
	}
	for in, want := range cases {
		if got := Caption(in); got != want {
			t.Errorf("Caption(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestErrors(t *testing.T) {
	syntax := `{"error":{"code":"General_BadRequest","message":"Request is invalid and cannot be executed.","@type":"Kusto.Data.Exceptions.SyntaxException","@message":"Syntax error: SYN0002: A query could not be parsed at 'x'","@context":{"activityId":"act-1"}}}`
	cases := []struct {
		name   string
		f      *fake
		signer signer
		want   string
		detail string
		wait   time.Duration
	}{
		{"syntax", &fake{status: 400, reply: syntax}, signer{}, "KQL error: Syntax error: SYN0002", "act-1", 0},
		{"no database", &fake{status: 400, reply: `{"error":{"code":"General_BadRequest","@message":"Entity ID 'Nope' of kind 'Database' was not found."}}`}, signer{}, "not found: Entity ID 'Nope'", "", 0},
		{"forbidden", &fake{status: 403, reply: `{"error":{"code":"Forbidden"}}`}, signer{}, "no read access to database Samples on help.westus.kusto.windows.net", "", 0},
		{"sign in", &fake{status: 401}, signer{refused: errors.New("not signed in to Azure: run az login")}, "not signed in to Azure: run az login", "", 0},
		{"throttled", &fake{status: 429, header: http.Header{"Retry-After": {"7"}}}, signer{}, "refresh delayed", "", 7 * time.Second},
		{"timeout", &fake{status: 504, reply: `{"error":{"code":"Request_ExecutionTimeout","@type":"Kusto.Data.Exceptions.QueryExecutionTimeoutException","@message":"Query execution timed out"}}`}, signer{}, "the query timed out", "", 0},
		{"not an answer", &fake{reply: `<html>`}, signer{}, "didn't answer like a Data Explorer cluster", "", 0},
		{"failed part way", &fake{reply: answer(`[{"ColumnName":"a","ColumnType":"long"}]`, `[[1],{"OneApiErrors":[{"error":{"code":"LimitsExceeded","@message":"Query execution has exceeded the allowed limits"}}]}]`)}, signer{}, "the cluster's limits", "", 0},
		{"completion errors", &fake{reply: strings.Replace(answer(`[{"ColumnName":"a","ColumnType":"long"}]`, `[[1]]`), `"HasErrors":false,"Cancelled":false}`, `"HasErrors":true,"Cancelled":false,"OneApiErrors":[{"error":{"@message":"Partial query failure: `+strings.Repeat("x", 400)+`"}}]}`, 1)}, signer{}, "KQL error: Partial query failure", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Connector{Transport: tc.f, Signer: tc.signer}
			conn, _ := c.Open("x", json.RawMessage(`{"cluster":"`+cluster+`","database":"Samples"}`), connect.Env{})
			_, err := conn.Query(context.Background(), q(`{"kind":"kql","kql":"T"}`), window)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if len([]rune(err.Error())) > 260 {
				t.Errorf("message too long for a pane: %d characters", len(err.Error()))
			}
			var e *Error
			if tc.detail != "" && (!errors.As(err, &e) || !strings.Contains(e.Detail, tc.detail)) {
				t.Errorf("detail lacks %q: %v", tc.detail, err)
			}
			if tc.wait != 0 && (!errors.As(err, &e) || e.Delay() != tc.wait) {
				t.Errorf("delay = %v, want %v", e.Delay(), tc.wait)
			}
			connecttest.Error(t, err)
		})
	}
}

func TestGuard(t *testing.T) {
	u, _ := url.Parse(cluster)
	connecttest.GuardMethod(t, func(base http.RoundTripper) http.RoundTripper {
		return Allowlist(u).Transport(base)
	}, "POST",
		[]string{cluster + "/v2/rest/query"},
		[]string{
			cluster + "/v1/rest/mgmt",
			cluster + "/v2/rest/mgmt",
			cluster + "/v1/rest/query",
			cluster + "/v2/rest/query/../mgmt",
			"https://other.westus.kusto.windows.net/v2/rest/query",
			"http://help.westus.kusto.windows.net/v2/rest/query",
		})
}

// TestControlRefusedBeforeSending: a control command never reaches the
// network.
func TestControlRefusedBeforeSending(t *testing.T) {
	f := &fake{}
	c := open(t, f, `{"cluster":"`+cluster+`","database":"Samples"}`)
	_, err := c.Query(context.Background(), q(`{"kind":"kql","kql":".set-or-append T <| print 1"}`), window)
	if err == nil || f.body.CSL != "" {
		t.Errorf("err = %v, sent %q", err, f.body.CSL)
	}
}
