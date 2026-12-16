package azure

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	az "github.com/neilpeterson/termetry/internal/azure"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Placeholder subscription ID.
const subID = "00000000-0000-0000-0000-000000000000"

// TestCheckResourceGraph (#350): kql is required, the scope is a list of
// subscriptions or one management group, never both.
func TestCheckResourceGraph(t *testing.T) {
	c := &Connector{}
	ok := []string{
		`{"kind":"resource-graph","kql":"Resources | summarize count() by type"}`,
		`{"kind":"resource-graph","kql":"Resources","subscriptions":["` + subID + `"]}`,
		`{"kind":"resource-graph","kql":"Resources","subscriptions":["${subscription}"]}`,
		`{"kind":"resource-graph","kql":"Resources","subscriptions":["<subscription-id>"]}`,
		`{"kind":"resource-graph","kql":"Resources","management-group":"mg-root"}`,
	}
	for _, q := range ok {
		if err := c.CheckQuery(json.RawMessage(q)); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	bad := map[string]string{
		`{"kind":"resource-graph"}`: "kql is required",
		`{"kind":"resource-graph","kql":"Resources","subscriptions":"` + subID + `"}`:                           "list of subscription IDs",
		`{"kind":"resource-graph","kql":"Resources","subscriptions":["prod"]}`:                                  "isn't a subscription ID",
		`{"kind":"resource-graph","kql":"Resources","subscriptions":["` + subID + `"],"management-group":"mg"}`: "not both",
		`{"kind":"resource-graph","kql":"Resources","resource":"/subscriptions/s"}`:                             "resource",
		`{"kind":"graph","kql":"Resources"}`:                                                                    "resource-graph",
	}
	for q, want := range bad {
		if err := c.CheckQuery(json.RawMessage(q)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want an error naming %q, got %v", q, want, err)
		}
	}
}

func graphQuery(kql string, subs ...string) connect.Query {
	q := config.Query{Kind: "resource-graph", Params: []config.Param{{Key: "kql", Value: kql}}}
	if len(subs) > 0 {
		q.Params = append(q.Params, config.Param{Key: "subscriptions", Value: subs})
	}
	return connect.FromConfig(q)
}

// TestResourceGraphFrame: always a table, columns typed as logs' are, the
// scope passed through, and a truncated result reported as capped.
func TestResourceGraphFrame(t *testing.T) {
	g := &az.FakeGraph{Resp: az.GraphResponse{LogResponse: az.LogResponse{
		Cols: []az.Column{{Name: "type", Type: "string"}, {Name: "count_", Type: "long"}, {Name: "props", Type: "dynamic"}},
		Rows: [][]any{{"microsoft.web/sites", 3.0, map[string]any{"a": 1.0}}},
	}}}
	q := graphQuery("Resources | summarize count() by type", subID)
	fs, err := open(az.Clients{Graph: g}).Query(context.Background(), q, data.PresetWindow("4h", time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Calls) != 1 || g.Calls[0].KQL != "Resources | summarize count() by type" || !reflect.DeepEqual(g.Calls[0].Subscriptions, []string{subID}) {
		t.Errorf("the query as written, nothing prepended: %+v", g.Calls)
	}
	f := fs[0]
	if f.Meta.Type == frame.SeriesLong || f.Meta.Capped != 0 {
		t.Errorf("a table, not capped: %+v", f.Meta)
	}
	want := []frame.FieldType{frame.String, frame.Number, frame.String}
	for i, fl := range f.Fields {
		if fl.Type != want[i] {
			t.Errorf("%s: %s, want %s", fl.Name, fl.Type, want[i])
		}
	}
	g.Resp.Truncated = true
	fs, _ = open(az.Clients{Graph: g}).Query(context.Background(), q, data.PresetWindow("4h", time.Now()))
	if fs[0].Meta.Capped != 1 {
		t.Errorf("truncated: %+v", fs[0].Meta)
	}
	g.Err = &az.Error{Kind: az.KindThrottled, Msg: "refresh delayed", RetryAfter: 7 * time.Second}
	if _, err := open(az.Clients{Graph: g}).Query(context.Background(), q, data.PresetWindow("4h", time.Now())); data.DelayOf(err) != 7*time.Second {
		t.Errorf("throttle: %v", err)
	}
}

// TestDescribeResourceGraph: caption, scope name, and a snapshot (no
// previous window to compare with).
func TestDescribeResourceGraph(t *testing.T) {
	conn := open(az.Clients{}).(*Connection)
	d := conn.Describe(graphQuery("  Resources | where type =~ 'x'"))
	if d.Caption != "resource graph · Resources" || d.Name != "all subscriptions" || d.From != "Resource Graph" || !d.Snapshot {
		t.Errorf("%+v", d)
	}
	if d := conn.Describe(graphQuery("Resources", subID, subID)); d.Name != "2 subscriptions" {
		t.Errorf("%+v", d)
	}
	if d := conn.Describe(logs("/subscriptions/s/resourceGroups/g/providers/Microsoft.Web/sites/a", "T")); d.Snapshot {
		t.Error("logs depend on the window")
	}
}
