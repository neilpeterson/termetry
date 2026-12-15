package demo

import (
	"encoding/json"
	"errors"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/azure"
	"github.com/neilpeterson/termetry/internal/connect/prometheus"
)

// Connector makes demo a connection type a file can name (#336), so a new
// dashboard draws sample data before it's pointed at a real source. It
// takes no settings and accepts the queries it answers: azure-shaped
// (metrics, logs) and prometheus ones, checked by those connectors.
type Connector struct{}

var _ connect.Connector = Connector{}

func (Connector) Type() string { return Name }

func (Connector) ConfigSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`)
}

func (Connector) QuerySchema() json.RawMessage {
	a, p := (&azure.Connector{}).QuerySchema(), prometheus.New().QuerySchema()
	return json.RawMessage(`{"anyOf":[` + string(a) + `,` + string(p) + `]}`)
}

func (Connector) CheckConfig(cfg json.RawMessage) error {
	var m map[string]any
	json.Unmarshal(cfg, &m)
	for k := range m {
		return errors.New(k + ": a demo connection takes no settings")
	}
	return nil
}

// CheckQuery accepts a query the azure or prometheus connector would.
func (Connector) CheckQuery(fields json.RawMessage) error {
	if prometheus.IsQuery(fields) {
		return prometheus.New().CheckQuery(fields)
	}
	return (&azure.Connector{}).CheckQuery(fields)
}

func (Connector) Open(string, json.RawMessage, connect.Env) (connect.Connection, error) {
	return New(), nil
}
