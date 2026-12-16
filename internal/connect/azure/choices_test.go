package azure

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	az "github.com/neilpeterson/termetry/internal/azure"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// TestLists (#241): the subscriptions, resource-groups and resource-types
// kinds answer with a table a query parameter reads its choices from. IDs
// are placeholders.
func TestLists(t *testing.T) {
	const sub = "00000000-0000-0000-0000-000000000000"
	fd := &az.FakeDiscovery{
		Subs:   []az.Named{{ID: sub, Name: "prod"}},
		Groups: map[string][]az.Named{sub: {{ID: "rg-app", Name: "rg-app"}}},
		Types:  map[string][]az.Named{sub: {{ID: "Microsoft.Web/sites", Name: "Microsoft.Web/sites"}}},
	}
	c := &Connection{name: "azure", c: az.Clients{Discovery: fd}}
	k := &Connector{}
	run := func(fields string) ([]connect.Choice, []frame.Frame, error) {
		t.Helper()
		if err := k.CheckQuery(json.RawMessage(fields)); err != nil {
			return nil, nil, err
		}
		fs, err := c.Query(context.Background(), connect.Query{Connection: "azure", Fields: json.RawMessage(fields)}, data.Window{})
		if err != nil {
			return nil, nil, err
		}
		for _, f := range fs {
			if err := frame.Check(f); err != nil {
				t.Errorf("%s: %v", fields, err)
			}
		}
		ch, err := connect.Choices(fs, "", "")
		return ch, fs, err
	}
	subs, _, err := run(`{"kind":"subscriptions"}`)
	if err != nil || len(subs) != 1 || subs[0].Value != sub || subs[0].Label != "prod" {
		t.Fatalf("subscriptions %+v %v", subs, err)
	}
	gs, _, err := run(`{"kind":"resource-groups","subscription":"` + sub + `"}`)
	if err != nil || len(gs) != 1 || gs[0].Value != "rg-app" || gs[0].Label != "" {
		t.Fatalf("groups %+v %v", gs, err)
	}
	ts, fs, err := run(`{"kind":"resource-types","subscription":"` + sub + `"}`)
	if err != nil || len(ts) != 1 || ts[0].Value != "Microsoft.Web/sites" || fs[0].Fields[0].Name != "type" {
		t.Fatalf("types %+v %v", ts, err)
	}
	for fields, want := range map[string]string{
		`{"kind":"resource-groups"}`:                  "subscription is required: a subscription ID, or ${sub}",
		`{"kind":"subscriptions","subscription":"x"}`: `unknown key "subscription": a subscriptions query takes only kind`,
		`{"kind":"resources"}`:                        `kind "resources": use metrics, logs, resource-graph, activity-log, subscriptions, resource-groups, resource-types`,
	} {
		if _, _, err := run(fields); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", fields, err, want)
		}
	}
	fd.Err = errors.New("denied")
	if _, _, err := run(`{"kind":"subscriptions"}`); err == nil {
		t.Error("a failed list fails")
	}
	if _, err := Offline().Query(context.Background(), connect.Query{Fields: json.RawMessage(`{"kind":"subscriptions"}`)}, data.Window{}); err == nil {
		t.Error("offline lists nothing")
	}
}
