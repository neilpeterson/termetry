package azure

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// graphPages answers Resource Graph POSTs with pages keyed by $skipToken
// ("" for the first), and records each request body.
type graphPages struct {
	pages  map[string]string
	status int
	header http.Header
	bodies []map[string]any
	reqs   []*http.Request
}

func (g *graphPages) Do(req *http.Request) (*http.Response, error) {
	g.reqs = append(g.reqs, req)
	var body map[string]any
	b, _ := io.ReadAll(req.Body)
	_ = json.Unmarshal(b, &body)
	g.bodies = append(g.bodies, body)
	h := http.Header{"Content-Type": {"application/json"}}
	for k, v := range g.header {
		h[k] = v
	}
	if g.status != 0 {
		return &http.Response{StatusCode: g.status, Header: h, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"RateLimiting","message":"too many"}}`)), Request: req}, nil
	}
	opts, _ := body["options"].(map[string]any)
	tok, _ := opts["$skipToken"].(string)
	return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(g.pages[tok])), Request: req}, nil
}

func graphPage(rows int, from int, token, truncated string) string {
	var rs []string
	for i := 0; i < rows; i++ {
		rs = append(rs, `["r`+string(rune('a'+(from+i)%26))+`",1,{"a":1}]`)
	}
	tok := ""
	if token != "" {
		tok = `,"$skipToken":"` + token + `"`
	}
	return `{"totalRecords":99999,"count":` + itoa(rows) + `,"resultTruncated":"` + truncated + `"` + tok +
		`,"data":{"columns":[{"name":"name","type":"string"},{"name":"n","type":"integer"},{"name":"props","type":"object"}],"rows":[` + strings.Join(rs, ",") + `]}}`
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestGraphPages(t *testing.T) {
	tr := &graphPages{pages: map[string]string{
		"":   graphPage(1000, 0, "p2", "false"),
		"p2": graphPage(500, 1000, "", "false"),
	}}
	c, err := newWith(staticCred{}, tr)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Graph.Resources(context.Background(), GraphQuery{KQL: "Resources", Subscriptions: []string{sub0}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 1500 || r.Truncated {
		t.Fatalf("both pages, not truncated: %d rows, truncated %v", len(r.Rows), r.Truncated)
	}
	if got := []string{r.Cols[0].Type, r.Cols[1].Type, r.Cols[2].Type}; got[0] != "string" || got[1] != "long" || got[2] != "dynamic" {
		t.Errorf("column types mapped to KQL's: %v", got)
	}
	for _, q := range tr.reqs {
		if q.Method != http.MethodPost || q.URL.Host != "management.azure.com" || q.URL.Path != "/providers/Microsoft.ResourceGraph/resources" {
			t.Errorf("request %s %s", q.Method, q.URL)
		}
	}
	b := tr.bodies[0]
	if subs, _ := b["subscriptions"].([]any); len(subs) != 1 || subs[0] != sub0 || b["managementGroups"] != nil {
		t.Errorf("scope: %v", b)
	}
	if o := b["options"].(map[string]any); o["$top"] != 1000.0 || o["resultFormat"] != "table" {
		t.Errorf("options: %v", o)
	}
}

func TestGraphManagementGroup(t *testing.T) {
	tr := &graphPages{pages: map[string]string{"": graphPage(2, 0, "", "false")}}
	c, _ := newWith(staticCred{}, tr)
	if _, err := c.Graph.Resources(context.Background(), GraphQuery{KQL: "Resources", ManagementGroup: "mg-root"}); err != nil {
		t.Fatal(err)
	}
	if mg, _ := tr.bodies[0]["managementGroups"].([]any); len(mg) != 1 || mg[0] != "mg-root" || tr.bodies[0]["subscriptions"] != nil {
		t.Errorf("scope: %v", tr.bodies[0])
	}
}

func TestGraphCap(t *testing.T) {
	pages := map[string]string{}
	for i := 0; i < 12; i++ {
		tok, next := "", "p"+itoa(i+1)
		if i > 0 {
			tok = "p" + itoa(i)
		}
		pages[tok] = graphPage(1000, i*1000, next, "false")
	}
	tr := &graphPages{pages: pages}
	c, _ := newWith(staticCred{}, tr)
	r, err := c.Graph.Resources(context.Background(), GraphQuery{KQL: "Resources"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != GraphMaxRows || !r.Truncated || len(tr.reqs) != 10 {
		t.Fatalf("stops at the cap: %d rows, truncated %v, %d requests", len(r.Rows), r.Truncated, len(tr.reqs))
	}
	if b := tr.bodies[0]; b["subscriptions"] != nil || b["managementGroups"] != nil {
		t.Errorf("no scope sends neither: %v", b)
	}
}

func TestGraphResultTruncated(t *testing.T) {
	tr := &graphPages{pages: map[string]string{"": graphPage(3, 0, "", "true")}}
	c, _ := newWith(staticCred{}, tr)
	r, err := c.Graph.Resources(context.Background(), GraphQuery{KQL: "Resources | summarize count() by type"})
	if err != nil || !r.Truncated || len(r.Rows) != 3 {
		t.Fatalf("a result Resource Graph can't page is truncated: %v %v %d", err, r.Truncated, len(r.Rows))
	}
}

func TestGraphThrottled(t *testing.T) {
	tr := &graphPages{status: http.StatusTooManyRequests, header: http.Header{"X-Ms-User-Quota-Resets-After": {"00:00:07"}}}
	c, _ := newWith(staticCred{}, tr)
	_, err := c.Graph.Resources(context.Background(), GraphQuery{KQL: "Resources"})
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindThrottled || e.RetryAfter != 7*time.Second {
		t.Fatalf("throttled, retry from the quota header: %#v", err)
	}
}
