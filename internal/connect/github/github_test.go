package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/neilpeterson/termetry/internal/guard"
)

func init() { guard.SetAuditPath("") }

var now = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// fake is GitHub: it answers by path with a status, headers and a body,
// and records what it was asked.
type fake struct {
	mu     sync.Mutex
	pages  map[string][]string // path → bodies, one per page
	status int
	header http.Header
	seen   []*http.Request
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, r)
	status := f.status
	if status == 0 {
		status = 200
	}
	h := f.header
	if h == nil {
		h = http.Header{}
	}
	body := `{"total_count":0,"items":[],"workflow_runs":[]}`
	if ps := f.pages[r.URL.Path]; len(ps) > 0 {
		page := 1
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		body = ps[min(page, len(ps))-1]
	}
	if status != 200 && f.pages == nil {
		body = `{"message":"Bad credentials"}`
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func open(t *testing.T, f *fake, cfg string) *Connection {
	t.Helper()
	c := &Connector{Transport: f, Now: func() time.Time { return now },
		Token: func(context.Context, string) (string, error) { return "test-token", nil }}
	conn, err := c.Open("gh", json.RawMessage(cfg), connect.Env{})
	if err != nil {
		t.Fatal(err)
	}
	return conn.(*Connection)
}

func q(s string) connect.Query { return connect.Query{Connection: "gh", Fields: json.RawMessage(s)} }

const issuesPage = `{"total_count":2,"items":[
 {"number":12,"title":"Crash on start","state":"open","user":{"login":"octocat"},"labels":[{"name":"bug"},{"name":"p1"}],"assignees":[{"login":"hubot"}],"comments":3,
  "created_at":"2026-12-09T11:10:00Z","updated_at":"2026-12-09T11:40:00Z","closed_at":null,"html_url":"https://github.com/o/r/issues/12"},
 {"number":9,"title":"Docs","state":"closed","user":{"login":"mona"},"labels":[],"assignees":[],"comments":0,
  "created_at":"2026-12-09T11:20:00Z","updated_at":"2026-12-09T11:30:00Z","closed_at":"2026-12-09T11:30:00Z","html_url":"https://github.com/o/r/issues/9"}]}`

const prsPage = `{"total_count":2,"items":[
 {"number":30,"title":"Add export","state":"closed","draft":false,"user":{"login":"octocat"},"labels":[{"name":"enhancement"}],
  "created_at":"2026-12-09T10:05:00Z","updated_at":"2026-12-09T11:05:00Z","closed_at":"2026-12-09T11:05:00Z","pull_request":{"merged_at":"2026-12-09T11:05:00Z"}},
 {"number":31,"title":"WIP","state":"open","draft":true,"user":{"login":"mona"},"labels":[],
  "created_at":"2026-12-09T11:25:00Z","updated_at":"2026-12-09T11:26:00Z","pull_request":{"merged_at":null}}]}`

const runsPage = `{"total_count":3,"workflow_runs":[
 {"run_number":101,"name":"CI","display_title":"Fix cache","head_branch":"main","event":"push","status":"completed","conclusion":"failure",
  "created_at":"2026-12-09T11:50:00Z","run_started_at":"2026-12-09T11:50:10Z","updated_at":"2026-12-09T11:52:10Z","actor":{"login":"octocat"},"html_url":"https://github.com/o/r/actions/runs/1"},
 {"run_number":100,"name":"CI","display_title":"Add export","head_branch":"main","event":"push","status":"completed","conclusion":"success",
  "created_at":"2026-12-09T11:20:00Z","run_started_at":"2026-12-09T11:20:05Z","updated_at":"2026-12-09T11:21:05Z","actor":{"login":"mona"}},
 {"run_number":99,"name":"Release","display_title":"v1","head_branch":"main","event":"push","status":"in_progress","conclusion":null,
  "created_at":"2026-12-09T11:05:00Z","run_started_at":"2026-12-09T11:05:05Z","updated_at":"2026-12-09T11:06:00Z","actor":{"login":"mona"}}]}`

func pages() map[string][]string {
	return map[string][]string{
		"/search/issues":                           {issuesPage},
		"/repos/o/r/actions/runs":                  {runsPage},
		"/repos/o/r/actions/workflows/ci.yml/runs": {runsPage},
	}
}

// TestConformance: the github connector meets the connector contract:
// tables of items, counts as series-long, empty answers as typed frames
// with no rows, and a sign-in failure names gh auth login.
func TestConformance(t *testing.T) {
	w := data.PresetWindow("1h", now)
	full := open(t, &fake{pages: pages()}, `{"repo":"o/r"}`)
	prs := open(t, &fake{pages: map[string][]string{"/search/issues": {prsPage}}}, `{"repo":"o/r"}`)
	empty := open(t, &fake{}, `{"repo":"o/r"}`)
	connecttest.Run(t, []connecttest.Case{
		{Name: "issues table", Conn: full, Query: q(`{"kind":"issues","labels":["bug"]}`), Window: w, Kind: frame.Table},
		{Name: "prs table", Conn: prs, Query: q(`{"kind":"prs","state":"all"}`), Window: w, Kind: frame.Table},
		{Name: "runs table", Conn: full, Query: q(`{"kind":"runs","workflow":"ci.yml"}`), Window: w, Kind: frame.Table},
		{Name: "issues count by label", Conn: full, Query: q(`{"kind":"issues","count":"created","split":"label"}`), Window: w, Kind: frame.SeriesLong},
		{Name: "prs merged", Conn: prs, Query: q(`{"kind":"prs","count":"merged"}`), Window: w, Kind: frame.SeriesLong},
		{Name: "runs by conclusion", Conn: full, Query: q(`{"kind":"runs","count":"created","split":"conclusion"}`), Window: w, Kind: frame.SeriesLong},
		{Name: "issues empty", Conn: empty, Query: q(`{"kind":"issues"}`), Window: w, Kind: frame.Table},
		{Name: "runs count empty", Conn: empty, Query: q(`{"kind":"runs","count":"created"}`), Window: w, Kind: frame.SeriesLong},
	})

	// gh not signed in, and a token GitHub no longer takes.
	c := &Connector{Transport: &fake{}, Token: func(context.Context, string) (string, error) { return "", signIn("github.com") }}
	conn, _ := c.Open("gh", json.RawMessage(`{"repo":"o/r"}`), connect.Env{})
	_, err := conn.Query(context.Background(), q(`{"kind":"issues"}`), w)
	if got := connecttest.SignInCommand(err); got != "gh auth login" {
		t.Errorf("not signed in: %v asks for %q", err, got)
	}
	connecttest.Error(t, err)
	_, err = open(t, &fake{status: 401}, `{"repo":"o/r"}`).Query(context.Background(), q(`{"kind":"issues"}`), w)
	if got := connecttest.SignInCommand(err); got != "gh auth login" {
		t.Errorf("401: %v asks for %q", err, got)
	}
	connecttest.Error(t, err)
}

// TestGuard: the connection's own client goes through the github
// allowlist: GET on the three paths it reads passes; writes, GraphQL,
// Actions secrets and variables and every other path are refused before
// they're sent, and all of it is audited. Enterprise hosts get the same
// paths under /api/v3 and nothing on github.com.
func TestGuard(t *testing.T) {
	build := func(host string) func(http.RoundTripper) http.RoundTripper {
		return func(base http.RoundTripper) http.RoundTripper {
			cfg := `{"repo":"o/r"}`
			if host != "" {
				cfg = `{"repo":"o/r","host":"` + host + `"}`
			}
			c := &Connector{Transport: base, Token: func(context.Context, string) (string, error) { return "t", nil }}
			conn, _ := c.Open("gh", json.RawMessage(cfg), connect.Env{})
			return conn.(*Connection).client.Transport
		}
	}
	connecttest.Guard(t, build(""),
		[]string{
			"https://api.github.com/search/issues?q=repo:o/r",
			"https://api.github.com/repos/o/r/actions/runs?created=x",
			"https://api.github.com/repos/o/r/actions/workflows/ci.yml/runs",
		},
		[]string{
			"https://api.github.com/graphql",
			"https://api.github.com/user",
			"https://api.github.com/repos/o/r",
			"https://api.github.com/repos/o/r/issues",
			"https://api.github.com/repos/o/r/actions/secrets",
			"https://api.github.com/repos/o/r/actions/secrets/public-key",
			"https://api.github.com/repos/o/r/actions/variables",
			"https://api.github.com/repos/o/r/actions/variables/X",
			"https://api.github.com/repos/o/r/actions/runs/1/logs",
			"https://api.github.com/repos/o/r/actions/runs/1/rerun",
			"https://api.github.com/search/issues/../../user",
			"https://api.github.com/repos/o/r/actions/workflows/%2e%2e/runs",
			"http://api.github.com/search/issues",
			"https://github.com/search/issues",
			"https://api.github.com.evil.com/search/issues",
			"https://github.example.com/api/v3/search/issues",
		})
	connecttest.Guard(t, build("github.example.com"),
		[]string{
			"https://github.example.com/api/v3/search/issues",
			"https://github.example.com/api/v3/repos/o/r/actions/runs",
		},
		[]string{
			"https://api.github.com/search/issues",
			"https://github.example.com/search/issues",
			"https://github.example.com/api/graphql",
			"https://github.example.com/api/v3/repos/o/r/actions/secrets",
		})
	// A POST to GraphQL is refused too (queries and mutations share it).
	u, _ := url.Parse("https://api.github.com/graphql")
	if err := Allowlist("").Check("POST", u); !errors.Is(err, guard.ErrBlocked) {
		t.Errorf("POST graphql: %v", err)
	}
	if n := len(Allowlist("").Allow); n != 3 {
		t.Errorf("the allowlist changed: %d rules", n)
	}
	for _, r := range Allowlist("").Allow {
		if r.Method != "GET" {
			t.Errorf("a %s rule", r.Method)
		}
	}
}

func TestRequests(t *testing.T) {
	w := data.PresetWindow("1h", now)
	f := &fake{pages: pages()}
	conn := open(t, f, `{"repo":"o/r"}`)
	if _, err := conn.Query(context.Background(), q(`{"kind":"prs","labels":["needs review"],"author":"mona","search":"draft:false","limit":5}`), w); err != nil {
		t.Fatal(err)
	}
	r := f.seen[0]
	if r.Method != "GET" || r.URL.Host != "api.github.com" || r.URL.Path != "/search/issues" {
		t.Fatalf("asked %s %s", r.Method, r.URL)
	}
	if got := r.URL.Query().Get("q"); got != `repo:o/r is:pr is:open label:"needs review" author:mona draft:false` {
		t.Errorf("q = %s", got)
	}
	if r.URL.Query().Get("per_page") != "5" || r.URL.Query().Get("sort") != "updated" {
		t.Errorf("params %s", r.URL.RawQuery)
	}
	if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-GitHub-Api-Version") == "" {
		t.Errorf("headers %v", r.Header)
	}
	// A query's repo wins over its connection's; a count adds the window.
	conn.Query(context.Background(), q(`{"kind":"issues","repo":"x/y","count":"closed"}`), w)
	if got := f.seen[1].URL.Query().Get("q"); got != "repo:x/y is:issue closed:"+w.Start.Format("2006-01-02T15:04:05Z")+".."+w.End.Add(-time.Second).Format("2006-01-02T15:04:05Z") {
		t.Errorf("count q = %s", got)
	}
	// Runs: the window as created, filters as params, a workflow's path.
	conn.Query(context.Background(), q(`{"kind":"runs","workflow":"ci.yml","branch":"main","status":"failure"}`), w)
	r = f.seen[2]
	if r.URL.Path != "/repos/o/r/actions/workflows/ci.yml/runs" || r.URL.Query().Get("branch") != "main" ||
		r.URL.Query().Get("status") != "failure" || !strings.Contains(r.URL.Query().Get("created"), "..") {
		t.Errorf("runs asked %s", r.URL)
	}
	// Enterprise: /api/v3 on the host.
	f2 := &fake{}
	open(t, f2, `{"repo":"o/r","host":"github.example.com"}`).Query(context.Background(), q(`{"kind":"issues"}`), w)
	if got := f2.seen[0].URL.String(); !strings.HasPrefix(got, "https://github.example.com/api/v3/search/issues?") {
		t.Errorf("enterprise asked %s", got)
	}
}

func TestPagingAndCap(t *testing.T) {
	w := data.PresetWindow("1h", now)
	item := func(n int) string {
		return fmt.Sprintf(`{"number":%d,"title":"t","state":"open","user":{"login":"a"},"created_at":"2026-12-09T11:30:00Z"}`, n)
	}
	page := func(from, n int) string {
		var its []string
		for i := range n {
			its = append(its, item(from+i))
		}
		return `{"total_count":250,"items":[` + strings.Join(its, ",") + `]}`
	}
	f := &fake{pages: map[string][]string{"/search/issues": {page(0, 100), page(100, 100), page(200, 50)}}}
	conn := open(t, f, `{"repo":"o/r"}`)
	fs, err := conn.Query(context.Background(), q(`{"kind":"issues","limit":150}`), w)
	if err != nil {
		t.Fatal(err)
	}
	if fs[0].Len() != 150 || fs[0].Meta.Capped != 150 || fs[0].Meta.CappedOf != "items" || len(f.seen) != 2 {
		t.Errorf("%d rows, capped %d, %d requests", fs[0].Len(), fs[0].Meta.Capped, len(f.seen))
	}
	f.seen = nil
	fs, _ = conn.Query(context.Background(), q(`{"kind":"issues","count":"created"}`), w)
	if len(f.seen) != 3 || fs[0].Meta.Capped != 0 || fs[0].Meta.CappedOf != "" {
		t.Errorf("count: %d requests, capped %d", len(f.seen), fs[0].Meta.Capped)
	}
	if v, _ := fs[0].Fields[1].Float(0); v != 250 {
		t.Errorf("count = %v", v)
	}
}

func TestFrames(t *testing.T) {
	w := data.PresetWindow("1h", now) // 1m grain
	conn := open(t, &fake{pages: pages()}, `{"repo":"o/r"}`)
	fs, _ := conn.Query(context.Background(), q(`{"kind":"runs"}`), w)
	if got := strings.Join(names(fs[0]), ","); got != "workflow,title,branch,conclusion,createdAt,duration" {
		t.Errorf("default runs columns %s", got)
	}
	all, _ := json.Marshal(Columns("runs"))
	fs, _ = conn.Query(context.Background(), q(`{"kind":"runs","columns":`+string(all)+`}`), w)
	f := fs[0]
	if got := strings.Join(names(f), ","); got != strings.Join(Columns("runs"), ",") {
		t.Errorf("runs columns %s", got)
	}
	fs, _ = conn.Query(context.Background(), q(`{"kind":"issues","columns":["url","number","url"]}`), w)
	if got := strings.Join(names(fs[0]), ","); got != "url,number" {
		t.Errorf("chosen columns %s", got)
	}
	dur, _ := field(f, "duration")
	if v, _ := dur.Float(0); v != 120 || dur.Values[2] != nil || dur.Config.Unit != "seconds" {
		t.Errorf("durations %v", dur.Values)
	}
	concl, _ := field(f, "conclusion")
	if concl.Values[2] != nil {
		t.Errorf("an unfinished run's conclusion: %v", concl.Values[2])
	}
	// A run still going counts under its status.
	fs, _ = conn.Query(context.Background(), q(`{"kind":"runs","count":"created","split":"conclusion"}`), w)
	sp, _ := field(fs[0], "conclusion")
	if fmt.Sprint(sp.Values) != "[in_progress success failure]" {
		t.Errorf("split %v", sp.Values)
	}
	// Labels: an item counts under each; none is "none".
	fs, _ = conn.Query(context.Background(), q(`{"kind":"issues","count":"created","split":"label"}`), w)
	sp, _ = field(fs[0], "label")
	if fmt.Sprint(sp.Values) != "[bug p1 none]" {
		t.Errorf("labels %v", sp.Values)
	}
	tf, _ := field(fs[0], "time")
	if tt, _ := tf.Time(0); !tt.Equal(time.Date(2026, 12, 9, 11, 10, 0, 0, time.UTC)) {
		t.Errorf("bucket %v", tt)
	}
	// A merged PR's state is merged.
	prs := open(t, &fake{pages: map[string][]string{"/search/issues": {prsPage}}}, `{"repo":"o/r"}`)
	fs, _ = prs.Query(context.Background(), q(`{"kind":"prs","state":"all","columns":["number","state"]}`), w)
	st, _ := field(fs[0], "state")
	if fmt.Sprint(st.Values) != "[merged open]" {
		t.Errorf("states %v", st.Values)
	}
	// Items outside the window, or at its end, aren't counted.
	items := []Item{{Created: w.Start.Add(-time.Second)}, {Created: w.End}, {Created: w.Start}}
	f = frames(mustDecode(t, `{"kind":"issues","count":"created"}`), items, w, now, 0)[0]
	if f.Len() != 1 {
		t.Errorf("%d buckets", f.Len())
	}
}

func names(f frame.Frame) []string {
	var out []string
	for _, fl := range f.Fields {
		out = append(out, fl.Name)
	}
	return out
}

func field(f frame.Frame, name string) (frame.Field, bool) {
	for _, fl := range f.Fields {
		if fl.Name == name {
			return fl, true
		}
	}
	return frame.Field{}, false
}

func TestErrors(t *testing.T) {
	w := data.PresetWindow("1h", now)
	run := func(f *fake, fields string) error {
		_, err := open(t, f, `{"repo":"o/r"}`).Query(context.Background(), q(fields), w)
		return err
	}
	reset := fmt.Sprint(now.Add(3 * time.Minute).Unix())
	err := run(&fake{status: 403, pages: map[string][]string{}, header: http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {reset}}}, `{"kind":"issues"}`)
	var d data.Delayer
	if !errors.As(err, &d) || d.Delay() != 3*time.Minute || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("rate limit: %v", err)
	}
	err = run(&fake{status: 429, pages: map[string][]string{}, header: http.Header{"Retry-After": {"30"}}}, `{"kind":"issues"}`)
	if !errors.As(err, &d) || d.Delay() != 30*time.Second {
		t.Errorf("secondary limit: %v", err)
	}
	if err := run(&fake{status: 404, pages: map[string][]string{}}, `{"kind":"runs","workflow":"ci.yml"}`); err == nil || err.Error() != "not found: workflow ci.yml in o/r (or no read access)" {
		t.Errorf("404: %v", err)
	}
	if err := run(&fake{status: 403, pages: map[string][]string{}}, `{"kind":"issues"}`); err == nil || err.Error() != "no read access to o/r" {
		t.Errorf("403: %v", err)
	}
	if err := run(&fake{status: 422, pages: map[string][]string{"/search/issues": {`{"message":"Validation Failed","errors":[{"message":"The listed users cannot be searched"}]}`}}}, `{"kind":"issues","author":"nobody"}`); err == nil || err.Error() != "GitHub rejected the query: The listed users cannot be searched" {
		t.Errorf("422: %v", err)
	}
	// A 401 drops the token, so the next query asks gh again.
	asked := 0
	c := &Connector{Transport: &fake{status: 401}, Token: func(context.Context, string) (string, error) { asked++; return "t", nil }}
	conn, _ := c.Open("gh", json.RawMessage(`{"repo":"o/r","host":"github.example.com"}`), connect.Env{})
	_, err = conn.Query(context.Background(), q(`{"kind":"issues"}`), w)
	conn.Query(context.Background(), q(`{"kind":"issues"}`), w)
	if asked != 2 || connecttest.SignInCommand(err) != "gh auth login --hostname github.example.com" || !strings.Contains(err.Error(), "github.example.com") {
		t.Errorf("asked %d times; %v", asked, err)
	}
	// Signed in: the token is asked for once.
	asked = 0
	c = &Connector{Transport: &fake{}, Token: func(context.Context, string) (string, error) { asked++; return "t", nil }}
	conn, _ = c.Open("gh", json.RawMessage(`{"repo":"o/r"}`), connect.Env{})
	for range 3 {
		conn.Query(context.Background(), q(`{"kind":"issues"}`), w)
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}

func TestChecks(t *testing.T) {
	c := New()
	okCfg := []string{``, `null`, `{}`, `{"repo":"o/r"}`, `{"repo":"<owner>/<repo>"}`, `{"host":"github.example.com"}`, `{"host":"GitHub.com"}`}
	for _, s := range okCfg {
		if err := c.CheckConfig(json.RawMessage(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	badCfg := map[string]string{
		`{"token":"x"}`:                 `unknown setting "token": a github connection takes type, repo and host (it signs in with gh auth login)`,
		`{"repo":"o"}`:                  `repo "o": use owner/name`,
		`{"host":"https://gh.example"}`: `host "https://gh.example": use a host name such as github.example.com, without https:// or a path`,
	}
	for s, want := range badCfg {
		if err := c.CheckConfig(json.RawMessage(s)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", s, err)
		}
	}
	okQ := []string{
		`{"kind":"issues"}`, `{"kind":"issues","state":"all","labels":["bug"],"limit":50}`,
		`{"kind":"prs","state":"merged","count":"merged","split":"author"}`,
		`{"kind":"runs","workflow":"ci.yml","count":"created","split":"conclusion"}`,
	}
	for _, s := range okQ {
		if err := c.CheckQuery(json.RawMessage(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	badQ := map[string]string{
		`{"kind":"commits"}`:                                `kind "commits": use issues, prs, runs`,
		`{"kind":"issues","state":"merged"}`:                `state "merged" for kind issues: use open, closed, all`,
		`{"kind":"issues","count":"merged"}`:                `count "merged" for kind issues: use created, closed`,
		`{"kind":"runs","labels":["x"]}`:                    `unknown key "labels" for kind runs: use repo, workflow, branch, event, status, count, split, columns, limit`,
		`{"kind":"issues","split":"label"}`:                 `split needs count: it splits the counts per bucket (a table already has the column)`,
		`{"kind":"issues","limit":5000}`:                    `limit must be a whole number from 1 to 1000`,
		`{"kind":"issues","labels":"bug"}`:                  `labels must be a list of text`,
		`{"kind":"issues","columns":["title","sha"]}`:       `column "sha" for kind issues: use number, title, state, author, labels, assignees, comments, createdAt, updatedAt, closedAt, url`,
		`{"kind":"issues","columns":["title","title"]}`:     `column "title" is listed twice`,
		`{"kind":"runs","count":"created","columns":["x"]}`: `columns is for a table: a count returns time, its split and count`,
		`{"kind":"runs","split":"label","count":"created"}`: `split "label" for kind runs: use conclusion, status, workflow, branch, event, author`,
		`{"kind":"issues","repo":"nope"}`:                   `repo "nope": use owner/name`,
	}
	for s, want := range badQ {
		if err := c.CheckQuery(json.RawMessage(s)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", s, err)
		}
	}
	if err := c.CheckQueryOn(json.RawMessage(`{}`), json.RawMessage(`{"kind":"issues"}`)); err != ErrNeedRepo {
		t.Errorf("no repo: %v", err)
	}
	if err := c.CheckQueryOn(json.RawMessage(`{"repo":"o/r"}`), json.RawMessage(`{"kind":"issues"}`)); err != nil {
		t.Errorf("connection repo: %v", err)
	}
}

func TestDescribeAndIncremental(t *testing.T) {
	conn := open(t, &fake{}, `{"repo":"o/termetry"}`)
	cases := map[string]string{
		`{"kind":"issues","labels":["bug"]}`:               "open issues · bug",
		`{"kind":"prs","state":"all"}`:                     "PRs",
		`{"kind":"prs","count":"merged","split":"author"}`: "PRs merged by author",
		`{"kind":"runs","workflow":"ci.yml"}`:              "runs · ci.yml",
	}
	for s, want := range cases {
		d := conn.Describe(q(s))
		if d.Caption != want || d.Name != "termetry" || d.From != "GitHub" {
			t.Errorf("%s: %+v", s, d)
		}
	}
	if !conn.Incremental(q(`{"kind":"runs","count":"created"}`)) || conn.Incremental(q(`{"kind":"runs"}`)) {
		t.Error("only counts are incremental")
	}
	if a, b := open(t, &fake{}, `{"repo":"o/r"}`).Key(), open(t, &fake{}, `{"repo":"o/r","host":"github.example.com"}`).Key(); a == b {
		t.Error("the host isn't in the cache key")
	}
}

// TestGhEnv (#260): environment tokens go to gh only for github.com and the
// user's own $GH_HOST; for any other host gh returns only its stored token.
func TestGhEnv(t *testing.T) {
	env := []string{"PATH=/bin", "GH_TOKEN=a", "GITHUB_TOKEN=b", "GH_ENTERPRISE_TOKEN=c", "GITHUB_ENTERPRISE_TOKEN=d", "GH_HOST=ghe.corp.example"}
	if got := ghEnv("github.com", env); len(got) != len(env) {
		t.Errorf("github.com: %v", got)
	}
	if got := ghEnv("GHE.corp.example", env); len(got) != len(env) {
		t.Errorf("GH_HOST: %v", got)
	}
	got := ghEnv("evil.example", env)
	if strings.Join(got, " ") != "PATH=/bin GH_HOST=ghe.corp.example" {
		t.Errorf("another host: %v", got)
	}
}

// failingTransport can't reach anything.
type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

// TestHarden (#262): placeholders stand for name parts only, and a
// transport error doesn't repeat the request URL.
func TestHarden(t *testing.T) {
	c := New()
	for cfg, ok := range map[string]bool{
		`{"repo":"<owner>/<repo>"}`:      true,
		`{"repo":"<owner>/x/../<repo>"}`: false,
		`{"host":"<host>.example.com"}`:  true,
		`{"host":"evil.example/<x>"}`:    false,
		`{"repo":"o/r?x=<y>"}`:           false,
	} {
		if err := c.CheckConfig(json.RawMessage(cfg)); (err == nil) != ok {
			t.Errorf("%s: %v, want ok %v", cfg, err, ok)
		}
	}
	conn := &Connector{Transport: failingTransport{}, Now: func() time.Time { return now },
		Token: func(context.Context, string) (string, error) { return "test-token", nil }}
	cn, err := conn.Open("gh", json.RawMessage(`{"repo":"o/r"}`), connect.Env{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = cn.Query(context.Background(), q(`{"kind":"issues"}`), data.Window{Start: now.Add(-time.Hour), End: now})
	if err == nil || strings.Contains(err.Error(), "https://") || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("error: %v", err)
	}
}

func mustDecode(t *testing.T, s string) query {
	t.Helper()
	v, err := decode(json.RawMessage(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}
