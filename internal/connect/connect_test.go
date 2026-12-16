package connect

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// TestFromConfig: a file's query becomes the connector's fields, kind
// first, on its connection.
func TestFromConfig(t *testing.T) {
	q := FromConfig(config.Query{Connection: "azure", Kind: "metrics", Params: []config.Param{{Key: "resource", Value: "r"}, {Key: "metric", Value: "M"}}})
	if q.Connection != "azure" || string(q.Fields) != `{"kind":"metrics","resource":"r","metric":"M"}` {
		t.Errorf("%s %s", q.Connection, q.Fields)
	}
	if q := FromConfig(config.Query{Connection: "prod", Kind: "logs"}); q.Connection != "prod" {
		t.Errorf("%s", q.Connection)
	}
}

// TestDescribe: a connection that can't describe its queries gets the kind
// as the caption and its name as the source.
func TestDescribe(t *testing.T) {
	d := Describe(&Fake{N: "x"}, Query{Fields: json.RawMessage(`{"kind":"logs"}`)})
	if d != (Description{Caption: "logs", From: "x"}) {
		t.Errorf("%+v", d)
	}
}

// TestSource: the ID is the connection and the compacted query (so the same
// query in two panes is fetched once), and Fetch runs the query.
func TestSource(t *testing.T) {
	f := &Fake{N: "azure", Fn: func(q Query, w data.Window) ([]frame.Frame, error) {
		return []frame.Frame{{Name: "x", Meta: frame.Meta{Type: frame.Table}}}, nil
	}}
	a := Source{Conn: f, Q: Query{Fields: json.RawMessage(`{"kind": "logs",  "kql": "T"}`)}}
	b := Source{Conn: f, Q: Query{Fields: json.RawMessage(`{"kind":"logs","kql":"T"}`)}}
	if a.ID() != b.ID() || a.ID() != `azure|{"kind":"logs","kql":"T"}` {
		t.Errorf("%q %q", a.ID(), b.ID())
	}
	fs, err := a.Fetch(context.Background(), data.Window{})
	if err != nil || fs[0].Name != "x" || f.Count() != 1 {
		t.Errorf("%v %v %d", fs, err, f.Count())
	}
}

// TestSourceChecksFrames: a frame that breaks the contract comes back as
// an error naming the connection, not as data.
func TestSourceChecksFrames(t *testing.T) {
	f := &Fake{N: "azure", Fn: func(q Query, w data.Window) ([]frame.Frame, error) {
		return []frame.Frame{{Fields: []frame.Field{{Name: "a", Type: frame.Number, Values: []any{1.0}}}}}, nil
	}}
	_, err := Source{Conn: f}.Fetch(context.Background(), data.Window{})
	if err == nil || err.Error() != "the azure connection returned data termetry can't read: the frame doesn't declare its kind" {
		t.Fatalf("%v", err)
	}
}

// TestSourceKey: a connection's Key (its type and a hash of its settings)
// is part of the ID, so two connections with the same name but different
// settings never share cached data.
func TestSourceKey(t *testing.T) {
	q := Query{Fields: json.RawMessage(`{"kind":"logs","kql":"T"}`)}
	k1 := SettingsKey("azure", json.RawMessage(`{"workspace":"00000000-0000-0000-0000-000000000000"}`))
	k2 := SettingsKey("azure", json.RawMessage(`{"workspace":"11111111-1111-1111-1111-111111111111"}`))
	if k1 == k2 || k1 != SettingsKey("azure", json.RawMessage(`{ "workspace": "00000000-0000-0000-0000-000000000000" }`)) {
		t.Fatalf("%s %s", k1, k2)
	}
	if SettingsKey("azure", json.RawMessage(`{}`)) == SettingsKey("other", json.RawMessage(`{}`)) {
		t.Error("the type should be part of the key")
	}
	a := Source{Conn: &Fake{N: "ops-logs", K: k1}, Q: q}
	b := Source{Conn: &Fake{N: "ops-logs", K: k2}, Q: q}
	if a.ID() == b.ID() || a.ID() != `ops-logs@`+k1+`|{"kind":"logs","kql":"T"}` {
		t.Errorf("%q %q", a.ID(), b.ID())
	}
}

// TestChoicesColumns (#241): value-column and label-column pick a
// listing's columns by name; without them the first text column is the
// values and the second their labels.
func TestChoicesColumns(t *testing.T) {
	f := frame.Frame{Fields: []frame.Field{
		{Name: "internal_ip", Type: frame.String, Values: []any{"10.0.0.4", "10.0.0.5"}},
		{Name: "node", Type: frame.String, Values: []any{"node-a", "node-b"}},
		{Name: "value", Type: frame.Number, Values: []any{1.0, 1.0}},
	}}
	fs := []frame.Frame{f}
	cs, err := Choices(fs, "", "")
	if err != nil || len(cs) != 2 || cs[0].Value != "10.0.0.4" || cs[0].Label != "node-a" {
		t.Errorf("by position: %+v %v", cs, err)
	}
	cs, err = Choices(fs, "node", "")
	if err != nil || len(cs) != 2 || cs[0].Value != "node-a" || cs[0].Label != "" {
		t.Errorf("value-column alone: no labels: %+v %v", cs, err)
	}
	cs, err = Choices(fs, "node", "internal_ip")
	if err != nil || cs[1].Value != "node-b" || cs[1].Label != "10.0.0.5" {
		t.Errorf("both: %+v %v", cs, err)
	}
	cs, err = Choices(fs, "", "node")
	if err != nil || cs[0].Value != "10.0.0.4" || cs[0].Label != "node-a" {
		t.Errorf("label-column alone keeps the first text column as values: %+v %v", cs, err)
	}
	for _, c := range []struct{ value, label, want string }{
		{"pod", "", `the query returned no column "pod" (it has internal_ip, node, value)`},
		{"value", "", `column "value" isn't text`},
		{"node", "zone", `the query returned no column "zone" (it has internal_ip, node, value)`},
	} {
		if _, err := Choices(fs, c.value, c.label); err == nil || err.Error() != c.want {
			t.Errorf("%s/%s: %v, want %s", c.value, c.label, err, c.want)
		}
	}
	if cs, err := Choices(nil, "node", ""); err != nil || len(cs) != 0 {
		t.Errorf("nothing came back: no choices, no error: %v %v", cs, err)
	}
	num := []frame.Frame{{Fields: []frame.Field{{Name: "value", Type: frame.Number, Values: []any{1.0}}}}}
	if _, err := Choices(num, "", ""); err == nil || err.Error() != "the query returned no text column to list choices from" {
		t.Errorf("rows but no text: %v", err)
	}
}
