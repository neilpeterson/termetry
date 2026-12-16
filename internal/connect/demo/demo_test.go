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
	"github.com/neilpeterson/termetry/internal/frame"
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

func fetch(t *testing.T, cq connect.Query, w data.Window) frame.Frame {
	t.Helper()
	fs, err := conn().Query(context.Background(), cq, w)
	if err != nil || len(fs) != 1 {
		t.Fatalf("query: %v %d frames", err, len(fs))
	}
	return fs[0]
}

func field(t *testing.T, f frame.Frame, name string) frame.Field {
	t.Helper()
	for _, fl := range f.Fields {
		if fl.Name == name {
			return fl
		}
	}
	t.Fatalf("no field %q in %v", name, names(f))
	return frame.Field{}
}

func names(f frame.Frame) []string {
	var out []string
	for _, fl := range f.Fields {
		out = append(out, fl.Name)
	}
	return out
}

func floats(t *testing.T, fl frame.Field) []float64 {
	t.Helper()
	var out []float64
	for i := range fl.Values {
		v, ok := fl.Float(i)
		if !ok {
			t.Fatalf("%s row %d: %v isn't a number", fl.Name, i, fl.Values[i])
		}
		out = append(out, v)
	}
	return out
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

// TestChoices (#39): demo mode lists subscription and resource-group
// parameters' choices from built-in fakes.
func TestChoices(t *testing.T) {
	c := catalog.Demo()
	subs, err := c.Choices(context.Background(), connect.ChoiceQuery{Type: "subscription"})
	if err != nil || len(subs) != len(demo.Subscriptions) || subs[0].Label == "" {
		t.Fatalf("%+v %v", subs, err)
	}
	gs, err := c.Choices(context.Background(), connect.ChoiceQuery{Type: "resource-group", Within: subs[0].Value})
	if err != nil || len(gs) != len(demo.ResourceGroups) || gs[0].Value != demo.ResourceGroups[0] {
		t.Fatalf("%+v %v", gs, err)
	}
	for _, ch := range append(subs, gs...) {
		if err := config.CheckValue(ch.Value); err != nil {
			t.Error(err)
		}
	}
	if _, err := c.Choices(context.Background(), connect.ChoiceQuery{Type: "text"}); err == nil {
		t.Error("only discovered types")
	}
}
