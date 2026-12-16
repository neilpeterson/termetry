package demo_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/demo"
	"github.com/neilpeterson/termetry/internal/data"
)

var now = time.Date(2026, 3, 10, 14, 7, 30, 0, time.UTC)

const res = "/subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>"

func conn() *demo.Connection {
	c := catalog.Demo()
	c.Now = func() time.Time { return now }
	return c
}

func q(fields map[string]string) connect.Query {
	b, _ := json.Marshal(fields)
	return connect.Query{Fields: b}
}

func logsQ(kql string) connect.Query {
	return q(map[string]string{"kind": "logs", "resource": res, "kql": kql})
}

// TestLoose: unknown keys and kinds are ignored, not errors.
func TestLoose(t *testing.T) {
	fs, err := conn().Query(context.Background(), q(map[string]string{"kind": "resource-graph", "query": "Resources | take 5", "label": "x"}), data.PresetWindow("1h", now))
	if err != nil || len(fs) != 1 || fs[0].Len() == 0 {
		t.Errorf("%v %v", err, fs)
	}
	ws := q(map[string]string{"kind": "logs", "workspace": "/subscriptions/<subscription-id>/resourceGroups/<rg>/providers/Microsoft.OperationalInsights/workspaces/<ops-workspace>", "kql": "AppTraces"})
	if d := conn().Describe(ws); d.Name != "ops-workspace" || d.Caption != "logs · AppTraces" {
		t.Errorf("describe %+v", d)
	}
}

func TestDescribe(t *testing.T) {
	d := conn().Describe(q(map[string]string{"kind": "metrics", "resource": res, "metric": "Requests", "split": "GatewayResponseCodeCategory"}))
	if d.Name != "apim-service" || d.Caption != "Requests (sum) by GatewayResponseCodeCategory" || d.From != "demo data" {
		t.Errorf("%+v", d)
	}
}

// TestLists (#241): demo mode answers the azure list kinds from made-up
// subscriptions, groups and types, each a value the rule allows.
func TestLists(t *testing.T) {
	c := catalog.Demo()
	run := func(fields string) []connect.Choice {
		t.Helper()
		fs, err := c.Query(context.Background(), connect.Query{Fields: json.RawMessage(fields)}, data.Window{})
		if err != nil {
			t.Fatal(err)
		}
		cs, err := connect.Choices(fs, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return cs
	}
	subs := run(`{"kind":"subscriptions"}`)
	if len(subs) < 2 || subs[0].Label == "" {
		t.Fatalf("%+v", subs)
	}
	gs := run(`{"kind":"resource-groups","subscription":"` + subs[0].Value + `"}`)
	if len(gs) < 2 || gs[0].Label != "" {
		t.Fatalf("%+v", gs)
	}
	ts := run(`{"kind":"resource-types","subscription":"` + subs[0].Value + `"}`)
	for _, ch := range append(append(subs, gs...), ts...) {
		if err := config.CheckValue(ch.Value); err != nil {
			t.Error(err)
		}
	}
}
