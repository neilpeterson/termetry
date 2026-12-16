package demo

import (
	"encoding/json"
	"errors"

	"github.com/neilpeterson/termetry/internal/connect"
)

// Connector makes demo a connection type a file can name (#336), so a new
// dashboard draws sample data before it's pointed at a real source. It
// takes no settings and accepts the queries Accepts' connectors accept.
// internal/catalog fills both lists.
type Connector struct {
	// Sources answer an opened connection's queries (see New).
	Sources []connect.Demoer
	// Accepts are the connectors whose queries a file's demo connection
	// takes; a query none accepts gets the first's error.
	Accepts []connect.Demoer
}

var _ connect.Connector = Connector{}

func (Connector) Type() string { return Name }

func (Connector) ConfigSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`)
}

// QuerySchema is any of Accepts' query schemas.
func (k Connector) QuerySchema() json.RawMessage {
	b := []byte(`{"anyOf":[`)
	for i, a := range k.Accepts {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, a.QuerySchema()...)
	}
	return append(b, "]}"...)
}

func (Connector) CheckConfig(cfg json.RawMessage) error {
	var m map[string]any
	json.Unmarshal(cfg, &m)
	for k := range m {
		return errors.New(k + ": a demo connection takes no settings")
	}
	return nil
}

// ValueFormat is the first of Accepts' default formats for kind (#249).
func (k Connector) ValueFormat(kind string) string {
	for _, a := range k.Accepts {
		if f, ok := a.(connect.ValueFormatter); ok {
			if v := f.ValueFormat(kind); v != "" {
				return v
			}
		}
	}
	return ""
}

// CheckQuery accepts a query one of Accepts would.
func (k Connector) CheckQuery(fields json.RawMessage) error {
	var first error
	for _, a := range k.Accepts {
		err := a.CheckQuery(fields)
		if err == nil {
			return nil
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		return errors.New("the demo connection accepts no queries")
	}
	return first
}

func (k Connector) Open(string, json.RawMessage, connect.Env) (connect.Connection, error) {
	return New(k.Sources...), nil
}
