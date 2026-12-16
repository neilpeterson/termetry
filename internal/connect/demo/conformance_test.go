package demo_test

import (
	"encoding/json"
	"testing"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/connecttest"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// TestConformance: the demo connector meets the connector contract and
// declares the same kinds as the azure connector for the same queries.
func TestConformance(t *testing.T) {
	w := data.PresetWindow("4h", now)
	c := conn()
	connecttest.Run(t, []connecttest.Case{
		{Name: "metrics", Conn: c, Query: q(map[string]string{"kind": "metrics", "resource": "<r>", "metric": "Requests"}), Window: w, Kind: frame.Series},
		{Name: "metrics split", Conn: c, Query: q(map[string]string{"kind": "metrics", "resource": "<r>", "metric": "Requests", "split": "GatewayResponseCodeCategory"}), Window: w, Kind: frame.Series},
		{Name: "logs by _grain", Conn: c, Query: logsQ("AppRequests | summarize count() by bin(TimeGenerated, _grain), ResultCode"), Window: w, Kind: frame.SeriesLong},
		{Name: "logs summary", Conn: c, Query: logsQ("AppRequests | summarize count() by ResultCode"), Window: w, Kind: frame.Table},
		{Name: "logs rows", Conn: c, Query: logsQ("AzureDiagnostics | project TimeGenerated, url_s, DurationMs"), Window: w, Kind: frame.Table},
		{Name: "github issues", Conn: c, Query: gh(`{"kind":"issues","labels":["bug"]}`), Window: w, Kind: frame.Table},
		{Name: "github prs merged", Conn: c, Query: gh(`{"kind":"prs","count":"merged","split":"author"}`), Window: w, Kind: frame.SeriesLong},
		{Name: "github runs", Conn: c, Query: gh(`{"kind":"runs"}`), Window: w, Kind: frame.Table},
		{Name: "github runs by conclusion", Conn: c, Query: gh(`{"kind":"runs","count":"created","split":"conclusion"}`), Window: w, Kind: frame.SeriesLong},
	})
}

// TestGitHub: demo github answers have rows, the github connector's
// columns, and the same values on every call.
func TestGitHub(t *testing.T) {
	w := data.PresetWindow("1d", now)
	c := conn()
	for _, s := range []string{`{"kind":"issues"}`, `{"kind":"prs","state":"all"}`, `{"kind":"runs"}`, `{"kind":"issues","count":"created"}`} {
		a, err := c.Query(t.Context(), gh(s), w)
		if err != nil || len(a) != 1 || a[0].Len() == 0 {
			t.Fatalf("%s: %v %v", s, err, a)
		}
		b, _ := c.Query(t.Context(), gh(s), w)
		ja, _ := json.Marshal(a[0].Fields)
		jb, _ := json.Marshal(b[0].Fields)
		if string(ja) != string(jb) {
			t.Errorf("%s: values changed between calls", s)
		}
	}
	if d := c.Describe(gh(`{"kind":"prs","count":"merged"}`)); d.Caption != "PRs merged" {
		t.Errorf("caption %q", d.Caption)
	}
}

func gh(s string) connect.Query { return connect.Query{Fields: json.RawMessage(s)} }
