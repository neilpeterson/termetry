// Package demo is the built-in demo connection: `termetry demo` uses it in
// place of every connection, so a dashboard renders without a source. It
// imports no connector (#358): it is given the connectors that make up
// data (connect.Demoer, wired in internal/catalog) and sends each query to
// the first whose CheckQuery accepts it; the first Demoer also answers
// what none accepts, so loose queries still draw. Every value is a
// function of the query and the time bucket, never of the clock or a
// random seed, so refreshes, zooms, a previous window and tests all see
// the same numbers.
package demo

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Name is the demo connection's name.
const Name = "demo"

// From is where a demo pane's data comes from, for "loading … from".
// Captions don't say it: the header's demo badge does.
const From = "demo data"

// Connection is the demo connection.
type Connection struct {
	// Now stamps frames (Meta.Fetched); nil = time.Now. Values never
	// depend on it.
	Now      func() time.Time
	sources  []connect.Demoer
	incident atomic.Int64 // when the made-up incident starts, unix ns; 0 = none
}

// StartIncident sets when the made-up incident starts (prometheus: a bad
// checkout deploy in the made-up cluster), passed to every Demoer as
// connect.DemoState.Incident. Demo mode calls it when the welcome card
// closes.
func (c *Connection) StartIncident(at time.Time) { c.incident.Store(at.UnixNano()) }

func (c *Connection) incidentAt() time.Time {
	if n := c.incident.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// New is a demo connection that answers with sources, asked in order: a
// query goes to the first whose CheckQuery accepts it, and to the first
// when none does.
func New(sources ...connect.Demoer) *Connection { return &Connection{sources: sources} }

// source is the Demoer that answers q (nil when there are none).
func (c *Connection) source(q connect.Query) connect.Demoer {
	for _, s := range c.sources {
		if s.CheckQuery(q.Fields) == nil {
			return s
		}
	}
	if len(c.sources) > 0 {
		return c.sources[0]
	}
	return nil
}

var (
	_ connect.Connection = (*Connection)(nil)
	_ connect.Describer  = (*Connection)(nil)
	_ connect.Chooser    = (*Connection)(nil)
	_ connect.Reacher    = (*Connection)(nil)
)

// Reach (connect.Reacher): made-up data, so no host and no sign-in.
func (c *Connection) Reach() connect.Reach { return connect.Reach{} }

// Subscriptions and ResourceGroups are what demo mode lists for
// subscription and resource-group parameters: made-up names and
// placeholder-shaped IDs, never real ones.
var (
	Subscriptions = []connect.Choice{
		{Value: "00000000-0000-0000-0000-000000000001", Label: "demo-production"},
		{Value: "00000000-0000-0000-0000-000000000002", Label: "demo-staging"},
		{Value: "00000000-0000-0000-0000-000000000003", Label: "demo-sandbox"},
	}
	ResourceGroups = []string{"rg-web", "rg-data", "rg-network", "rg-monitoring"}
)

// Choices lists demo subscriptions and resource groups (the same groups
// for every subscription).
func (c *Connection) Choices(_ context.Context, q connect.ChoiceQuery) ([]connect.Choice, error) {
	switch q.Type {
	case "subscription":
		return append([]connect.Choice(nil), Subscriptions...), nil
	case "resource-group":
		out := make([]connect.Choice, len(ResourceGroups))
		for i, g := range ResourceGroups {
			out[i] = connect.Choice{Value: g}
		}
		return out, nil
	}
	return nil, errors.New("demo lists subscriptions and resource groups")
}

func (c *Connection) Name() string { return Name }

func (c *Connection) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Describe describes q as the connector that answers it does, from demo
// data.
func (c *Connection) Describe(q connect.Query) connect.Description {
	s := c.source(q)
	if s == nil {
		return connect.Description{From: From}
	}
	d := s.DemoDescribe(q)
	d.From = From
	return d
}

// Query answers q for w with made-up data from the connector it belongs to.
func (c *Connection) Query(_ context.Context, q connect.Query, w data.Window) ([]frame.Frame, error) {
	s := c.source(q)
	if s == nil {
		return nil, errors.New("the demo has no data for this query")
	}
	return s.Demo(q, w, connect.DemoState{Now: c.now(), Incident: c.incidentAt()})
}
