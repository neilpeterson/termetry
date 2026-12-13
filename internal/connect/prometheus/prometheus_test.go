package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/auth"
	"github.com/neilpeterson/termetry/internal/connect/connecttest"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/guard"
)

func init() { guard.SetAuditPath("") }

const base = "https://prom.example.com"

// azBase is an Azure Monitor workspace, where auth: azure may sign in.
const azBase = "https://ws.eastus.prometheus.monitor.azure.com"

// fake is the network: it answers each request with Fn and keeps the last
// request.
type fake struct {
	mu   sync.Mutex
	Fn   func(r *http.Request) (int, string)
	last *http.Request
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.last = r
	f.mu.Unlock()
	code, body := f.Fn(r)
	h := http.Header{"Content-Type": {"application/json"}}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: h, Request: r}, nil
}

func (f *fake) lastURL() *url.URL {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last.URL
}

func open(t *testing.T, cfg string, fn func(r *http.Request) (int, string)) (*Connection, *fake) {
	t.Helper()
	f := &fake{Fn: fn}
	k := &Connector{Transport: f, Now: func() time.Time { return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC) }}
	c, err := k.Open("lab", json.RawMessage(cfg), connect.Env{})
	if err != nil {
		t.Fatal(err)
	}
	return c.(*Connection), f
}

func q(fields string) connect.Query {
	return connect.Query{Connection: "lab", Fields: json.RawMessage(fields)}
}

// window is 1h ending at 12:00, at 1m.
var window = data.Window{Start: time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC), Grain: time.Minute}

func ts(t time.Time) float64 { return float64(t.Unix()) }

func ok(result string) string {
	return `{"status":"success","data":` + result + `}`
}

// TestRange: a range query asks for the window at the grain and turns a
// matrix into one series frame: a field per series, its labels the split,
// nil where a sample is missing or isn't finite.
func TestRange(t *testing.T) {
	t0 := ts(window.Start)
	body := ok(`{"resultType":"matrix","result":[
		{"metric":{"namespace":"web","pod":"b"},"values":[[` + num(t0) + `,"2"],[` + num(t0+60) + `,"NaN"]]},
		{"metric":{"namespace":"web","pod":"a"},"values":[[` + num(t0) + `,"0"],[` + num(t0+120) + `,"+Inf"],[` + num(t0+180) + `,"1.5"]]}
	]}`)
	c, f := open(t, `{"url":"`+base+`/prefix"}`, func(*http.Request) (int, string) { return 200, body })
	fs, err := c.Query(context.Background(), q(`{"kind":"range","promql":"sum by (namespace,pod) (x)"}`), window)
	if err != nil {
		t.Fatal(err)
	}
	u := f.lastURL()
	if u.Path != "/prefix/api/v1/query_range" {
		t.Errorf("path %s", u.Path)
	}
	p := u.Query()
	if p.Get("query") != "sum by (namespace,pod) (x)" || p.Get("start") != num(t0) || p.Get("end") != num(ts(window.End)-60) || p.Get("step") != "60" {
		t.Errorf("params %v", p)
	}
	if err := frame.CheckAll(fs); err != nil || len(fs) != 1 || fs[0].Meta.Type != frame.Series || fs[0].Meta.Grain != time.Minute {
		t.Fatalf("frames %+v %v", fs, err)
	}
	fr := fs[0]
	if fr.Len() != 60 || len(fr.Fields) != 3 {
		t.Fatalf("%d rows, %d fields", fr.Len(), len(fr.Fields))
	}
	a, b := fr.Fields[1], fr.Fields[2]
	if a.Labels["pod"] != "a" || b.Labels["pod"] != "b" || a.Name != "value" || a.Config.Aggregation != "avg" {
		t.Errorf("series in label order, named value: %+v %+v", a.Labels, b.Labels)
	}
	// zero stays zero; a missing sample, NaN and Inf are nil
	if a.Values[0] != 0.0 || a.Values[1] != nil || a.Values[2] != nil || a.Values[3] != 1.5 {
		t.Errorf("a: %v", a.Values[:4])
	}
	if b.Values[0] != 2.0 || b.Values[1] != nil {
		t.Errorf("b: %v", b.Values[:2])
	}
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// TestLegend: a legend names each series from its labels.
func TestLegend(t *testing.T) {
	body := ok(`{"resultType":"matrix","result":[{"metric":{"__name__":"up","namespace":"web","pod":"a"},"values":[]}]}`)
	c, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) { return 200, body })
	fs, err := c.Query(context.Background(), q(`{"kind":"range","promql":"up","legend":"{{namespace}}/{{ pod }} {{missing}}"}`), window)
	if err != nil {
		t.Fatal(err)
	}
	if f := fs[0].Fields[1]; f.Name != "up" || f.Labels["legend"] != "web/a " || len(f.Labels) != 1 {
		t.Errorf("%+v", f)
	}
}

// TestRangeEmpty: no series is an empty series frame, not an error, and
// not zeros.
func TestRangeEmpty(t *testing.T) {
	c, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) {
		return 200, ok(`{"resultType":"matrix","result":[]}`)
	})
	fs, err := c.Query(context.Background(), q(`{"kind":"range","promql":"up{job=\"none\"}"}`), window)
	if err != nil || len(fs) != 1 || fs[0].Meta.Type != frame.Series || len(fs[0].Fields) != 1 {
		t.Fatalf("%+v %v", fs, err)
	}
}

// TestInstant: an instant query asks at the window's end; a vector is a
// table of label columns and value; a scalar is one value; a legend is one
// series column.
func TestInstant(t *testing.T) {
	end := ts(window.End)
	body := ok(`{"resultType":"vector","result":[
		{"metric":{"namespace":"web","pod":"b"},"value":[` + num(end) + `,"0"]},
		{"metric":{"namespace":"kube-system","node":"n1"},"value":[` + num(end) + `,"3.25"]}
	]}`)
	c, f := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) { return 200, body })
	fs, err := c.Query(context.Background(), q(`{"kind":"instant","promql":"x"}`), window)
	if err != nil {
		t.Fatal(err)
	}
	if u := f.lastURL(); u.Path != "/api/v1/query" || u.Query().Get("time") != num(end) {
		t.Errorf("url %s", u)
	}
	fr := fs[0]
	if err := frame.Check(fr); err != nil || fr.Meta.Type != frame.Table {
		t.Fatal(err, fr.Meta.Type)
	}
	var names []string
	for _, fl := range fr.Fields {
		names = append(names, fl.Name)
	}
	if strings.Join(names, ",") != "namespace,node,pod,value" {
		t.Errorf("columns %v", names)
	}
	// rows in label order; a label a series lacks is nil; zero is zero
	if fr.Fields[0].Values[0] != "kube-system" || fr.Fields[2].Values[0] != nil || fr.Fields[3].Values[1] != 0.0 {
		t.Errorf("rows %+v", fr.Fields)
	}
	c2, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) { return 200, body })
	fs, _ = c2.Query(context.Background(), q(`{"kind":"instant","promql":"x","legend":"{{namespace}}"}`), window)
	if fl := fs[0].Fields; len(fl) != 2 || fl[0].Name != "series" || fl[0].Values[1] != "web" {
		t.Errorf("legend: %+v", fl)
	}
	c3, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) {
		return 200, ok(`{"resultType":"scalar","result":[` + num(end) + `,"5"]}`)
	})
	fs, _ = c3.Query(context.Background(), q(`{"kind":"instant","promql":"scalar(x)"}`), window)
	if fl := fs[0].Fields; len(fl) != 1 || fl[0].Values[0] != 5.0 {
		t.Errorf("scalar: %+v", fl)
	}
	c4, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) {
		return 200, ok(`{"resultType":"vector","result":[]}`)
	})
	fs, err = c4.Query(context.Background(), q(`{"kind":"instant","promql":"x"}`), window)
	if err != nil || fs[0].Len() != 0 || fs[0].Meta.Type != frame.Table {
		t.Errorf("empty: %+v %v", fs, err)
	}
}

// TestErrors: every failure says what's wrong, never an empty success.
func TestErrors(t *testing.T) {
	for _, c := range []struct {
		name, auth string
		code       int
		body       string
		want       string
		detail     string
	}{
		{"bad query", "", 400, `{"status":"error","errorType":"bad_data","error":"1:5: parse error: unclosed left parenthesis. RequestId: abc"}`, "PromQL error: 1:5: parse error: unclosed left parenthesis", "RequestId: abc"},
		{"azure bad query", "", 400, `{"status":"error","errorType":"Bad Request","error":"Bad Request: 1:5: parse error: unclosed left parenthesis. RequestId: abc"}`, "PromQL error: 1:5: parse error: unclosed left parenthesis", "RequestId: abc"},
		{"execution", "", 422, `{"status":"error","errorType":"execution","error":"many-to-many matching not allowed"}`, "Prometheus couldn't run the query: many-to-many", ""},
		{"timeout", "", 503, `{"status":"error","errorType":"timeout","error":"query timed out"}`, "the query timed out", ""},
		{"no sign-in", "", 401, ``, "prom.example.com needs a sign-in: set auth on the connection", ""},
		{"forbidden", "", 403, `{"status":"error","errorType":"Forbidden","error":"denied"}`, "no read access to prom.example.com", ""},
		{"forbidden azure", "azure", 403, ``, "Monitoring Data Reader", ""},
		{"azure 401", "azure", 401, ``, "not signed in to Azure: run az login", ""},
		{"not found", "", 404, `404 page not found`, "has no Prometheus query API", ""},
		{"not json", "", 200, `<html>`, "didn't answer like a Prometheus server", ""},
		{"throttled", "", 429, ``, "refresh delayed", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := `{"url":"` + base + `"}`
			if c.auth != "" {
				cfg = `{"url":"` + azBase + `","auth":{"type":"` + c.auth + `"}}`
				auth.NewCredential = func() (azcore.TokenCredential, error) { return tokenCred{}, nil }
				defer func() { auth.NewCredential = nil }()
			}
			conn, _ := open(t, cfg, func(*http.Request) (int, string) { return c.code, c.body })
			_, err := conn.Query(context.Background(), q(`{"kind":"instant","promql":"x"}`), window)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			connecttest.Error(t, err)
			if c.detail != "" && !strings.Contains(connect.ErrorDetail(err), c.detail) {
				t.Errorf("detail %q", connect.ErrorDetail(err))
			}
		})
	}
	// a range query that returns a vector, an instant one that returns a matrix
	c, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) { return 200, ok(`{"resultType":"matrix","result":[]}`) })
	if _, err := c.Query(context.Background(), q(`{"kind":"instant","promql":"x[5m]"}`), window); err == nil || !strings.Contains(err.Error(), "rate()") {
		t.Errorf("instant matrix: %v", err)
	}
	c, _ = open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) { return 200, ok(`{"resultType":"vector","result":[]}`) })
	if _, err := c.Query(context.Background(), q(`{"kind":"range","promql":"x"}`), window); err == nil || !strings.Contains(err.Error(), "kind: instant") {
		t.Errorf("range vector: %v", err)
	}
}

// tokenCred is a credential that always has a token.
type tokenCred struct{}

func (tokenCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "t0ken", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// failCred is a credential with no sign-in.
type failCred struct{}

func (failCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{}, errors.New("AzureCLICredential: Please run 'az login' to set up an account")
}

// TestAzureAuth: the azure method sends a bearer token for Prometheus's
// scope; no sign-in says run az login, and nothing is sent.
func TestAzureAuth(t *testing.T) {
	var scopes []string
	auth.NewCredential = func() (azcore.TokenCredential, error) { return scopeCred{&scopes}, nil }
	defer func() { auth.NewCredential = nil }()
	c, f := open(t, `{"url":"`+azBase+`","auth":{"type":"azure"}}`, func(*http.Request) (int, string) { return 200, ok(`{"resultType":"vector","result":[]}`) })
	if _, err := c.Query(context.Background(), q(`{"kind":"instant","promql":"x"}`), window); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	h := f.last.Header.Get("Authorization")
	f.mu.Unlock()
	if h != "Bearer t0ken" || len(scopes) != 1 || scopes[0] != AzureScope {
		t.Errorf("header %q, scopes %v", h, scopes)
	}
	auth.NewCredential = func() (azcore.TokenCredential, error) { return failCred{}, nil }
	c, f = open(t, `{"url":"`+azBase+`","auth":{"type":"azure"}}`, func(*http.Request) (int, string) { return 200, "" })
	_, err := c.Query(context.Background(), q(`{"kind":"instant","promql":"x"}`), window)
	if err == nil || err.Error() != "not signed in to Azure: run az login" || f.last != nil {
		t.Errorf("no sign-in: %v (sent: %v)", err, f.last != nil)
	}
	connecttest.Error(t, err)
}

type scopeCred struct{ got *[]string }

func (s scopeCred) GetToken(_ context.Context, o policy.TokenRequestOptions) (azcore.AccessToken, error) {
	*s.got = append(*s.got, o.Scopes...)
	return azcore.AccessToken{Token: "t0ken", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// TestChecks: settings and queries are checked when a file loads.
func TestChecks(t *testing.T) {
	k := New()
	for cfg, want := range map[string]string{
		`{}`:                                                "url is required",
		`{"url":"prom.example.com"}`:                        "use https://",
		`{"url":"http://prom.example.com"}`:                 "plain http is only for this machine",
		`{"url":"https://p.example.com/api/v1"}`:            "leave out /api/v1",
		`{"url":"https://p.example.com?x=1"}`:               "without a query",
		`{"url":"https://p","token":"x"}`:                   `unknown setting "token"`,
		`{"url":"https://p","auth":{}}`:                     "auth: type is required: use none, azure",
		`{"url":"https://p","auth":{"type":"aws"}}`:         `auth type "aws": use none, azure`,
		`{"url":"https://p","auth":{"type":"azure","x":1}}`: `unknown setting "x" for type azure`,
		`{"url":"http://localhost:9090"}`:                   "",
		`{"url":"https://p.eastus.prometheus.monitor.azure.com/","auth":{"type":"azure"}}`:            "",
		`{"url":"https://<workspace>.<region>.prometheus.monitor.azure.com","auth":{"type":"azure"}}`: "",
		`{"url":"https://p.example.com/","auth":{"type":"azure"}}`:                                    "auth: azure signs in only to an Azure Monitor workspace",
		`{"url":"https://prometheus.monitor.azure.com.example.com","auth":{"type":"azure"}}`:          "auth: azure signs in only",
		`{"url":"https://p.example.com/"}`:                                                            "",
	} {
		err := k.CheckConfig(json.RawMessage(cfg))
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", cfg, err, want)
		}
	}
	for fields, want := range map[string]string{
		`{"kind":"range"}`:                                   "promql is required",
		`{"kind":"vector","promql":"x"}`:                     "use range",
		`{"kind":"range","promql":"x","step":5}`:             `unknown key "step"`,
		`{"kind":"range","promql":"x","legend":"{{a-b}}"}`:   "isn't a label name",
		`{"kind":"instant","promql":"x","legend":"{{pod}}"}`: "",
	} {
		err := k.CheckQuery(json.RawMessage(fields))
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", fields, err, want)
		}
	}
}

// TestGuard: only GETs to the two query paths under the url leave.
func TestGuard(t *testing.T) {
	u, _ := url.Parse(base + "/prefix")
	connecttest.Guard(t, func(next http.RoundTripper) http.RoundTripper {
		return auth.Transport(Allowlist(u), noSign{}, next)
	}, []string{
		base + "/prefix/api/v1/query?query=up",
		base + "/prefix/api/v1/query_range?query=up&start=1&end=2&step=60",
	}, []string{
		base + "/api/v1/query",                           // outside the url
		base + "/prefix/api/v1/admin/tsdb/delete_series", // writes
		base + "/prefix/api/v1/write",
		base + "/prefix/api/v1/label/__name__/values",
		"https://other.example.com/prefix/api/v1/query",
		"http://prom.example.com/prefix/api/v1/query", // http off this machine
		base + "/prefix/api/v1/../v1/query",
	})
}

type noSign struct{}

func (noSign) Sign(context.Context, *http.Request) error { return nil }
func (noSign) Refused() error                            { return nil }

// TestConformance: frames meet the connector contract.
func TestConformance(t *testing.T) {
	t0 := ts(window.Start)
	c, _ := open(t, `{"url":"`+base+`"}`, func(r *http.Request) (int, string) {
		if strings.HasSuffix(r.URL.Path, "_range") {
			if strings.Contains(r.URL.Query().Get("query"), "none") {
				return 200, ok(`{"resultType":"matrix","result":[]}`)
			}
			return 200, ok(`{"resultType":"matrix","result":[{"metric":{"pod":"a"},"values":[[` + num(t0) + `,"1"]]},{"metric":{"pod":"b"},"values":[[` + num(t0+60) + `,"2"]]}]}`)
		}
		return 200, ok(`{"resultType":"vector","result":[{"metric":{"pod":"a"},"value":[` + num(t0) + `,"1"]}]}`)
	})
	zoom := data.Window{Start: window.Start.Add(7 * time.Minute), End: window.Start.Add(52 * time.Minute), Grain: 5 * time.Minute}
	connecttest.Run(t, []connecttest.Case{
		{Name: "range", Conn: c, Query: q(`{"kind":"range","promql":"x"}`), Window: window, Kind: frame.Series},
		{Name: "range zoomed", Conn: c, Query: q(`{"kind":"range","promql":"x"}`), Window: zoom, Kind: frame.Series},
		{Name: "range empty", Conn: c, Query: q(`{"kind":"range","promql":"none"}`), Window: window, Kind: frame.Series},
		{Name: "instant", Conn: c, Query: q(`{"kind":"instant","promql":"x"}`), Window: window, Kind: frame.Table},
	})
}

// TestLegendClash: two series the legend names alike stay apart.
func TestLegendClash(t *testing.T) {
	body := ok(`{"resultType":"matrix","result":[{"metric":{"pod":"a","c":"1"},"values":[]},{"metric":{"pod":"a","c":"2"},"values":[]}]}`)
	c, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) { return 200, body })
	fs, err := c.Query(context.Background(), q(`{"kind":"range","promql":"x","legend":"{{pod}}"}`), window)
	if err != nil || frame.CheckAll(fs) != nil || fs[0].Fields[2].Labels["legend"] != "a (2)" {
		t.Fatalf("%v %v", fs, err)
	}
}

// TestDemo: demo frames meet the contract, one series per grouped label
// value, the same each time.
func TestDemo(t *testing.T) {
	now := window.End
	r, err := DemoFrames(json.RawMessage(`{"kind":"range","promql":"sum by (namespace) (rate(x[5m]))","legend":"{{namespace}}"}`), window, now, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	connecttest.Frames(t, r, window, frame.Series)
	if len(r[0].Fields) < 4 || r[0].Fields[1].Labels["legend"] != "checkout" {
		t.Errorf("%+v", r[0].Fields[1].Labels)
	}
	again, _ := DemoFrames(json.RawMessage(`{"kind":"range","promql":"sum by (namespace) (rate(x[5m]))","legend":"{{namespace}}"}`), window, now, time.Time{})
	if r[0].Fields[2].Values[7] != again[0].Fields[2].Values[7] {
		t.Error("demo values change between runs")
	}
	i, err := DemoFrames(json.RawMessage(`{"kind":"instant","promql":"sum(up)"}`), window, now, time.Time{})
	if err != nil || i[0].Meta.Type != frame.Table || i[0].Len() != 1 {
		t.Errorf("%+v %v", i, err)
	}
}

// TestLimits (#262): more than MaxSeries series are cut and marked capped;
// an answer over the body limit is an error that says so.
func TestLimits(t *testing.T) {
	var b strings.Builder
	for i := 0; i <= MaxSeries; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"metric":{"pod":"p%04d"},"values":[]}`, i)
	}
	body := ok(`{"resultType":"matrix","result":[` + b.String() + `]}`)
	c, _ := open(t, `{"url":"`+base+`"}`, func(*http.Request) (int, string) { return 200, body })
	fs, err := c.Query(context.Background(), q(`{"kind":"range","promql":"up"}`), window)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(fs[0].Fields) - 1; n != MaxSeries || fs[0].Meta.Capped != MaxSeries {
		t.Errorf("%d series, capped %d", n, fs[0].Meta.Capped)
	}
	old := maxBody
	maxBody = 100
	defer func() { maxBody = old }()
	if _, err := c.Query(context.Background(), q(`{"kind":"range","promql":"up"}`), window); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("over the body limit: %v", err)
	}
}
