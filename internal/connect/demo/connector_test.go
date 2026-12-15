package demo

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestConnector (#336): demo as a file's connection type takes no settings
// and accepts the azure and prometheus queries it answers.
func TestConnector(t *testing.T) {
	var k Connector
	if err := k.CheckConfig(json.RawMessage(`{}`)); err != nil {
		t.Error(err)
	}
	if err := k.CheckConfig(json.RawMessage(`{"url":"x"}`)); err == nil || !strings.Contains(err.Error(), "url: a demo connection takes no settings") {
		t.Errorf("settings: %v", err)
	}
	for _, q := range []string{
		`{"kind":"logs","kql":"T | count"}`,
		`{"kind":"range","promql":"up"}`,
		`{"kind":"instant","promql":"up"}`,
	} {
		if err := k.CheckQuery(json.RawMessage(q)); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	if err := k.CheckQuery(json.RawMessage(`{"kind":"range"}`)); err == nil {
		t.Error("a range query without promql passed")
	}
	if c, err := k.Open("sample", nil, struct{}{}); err != nil || c.Name() != Name {
		t.Errorf("open: %v", err)
	}
}
