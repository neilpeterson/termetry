package connect

import (
	"context"
	"sync"

	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Fake is a Connection for tests: Fn answers each query, and calls are
// counted.
type Fake struct {
	N  string // name
	Fn func(q Query, w data.Window) ([]frame.Frame, error)
	// Desc describes queries; nil = by kind, as for any connection.
	Desc func(q Query) Description
	// K is the connection's Key ("" = none, as for a connection that
	// doesn't say).
	K string

	mu    sync.Mutex
	calls int
}

func (f *Fake) Name() string { return f.N }

// Key is K.
func (f *Fake) Key() string { return f.K }

func (f *Fake) Query(_ context.Context, q Query, w data.Window) ([]frame.Frame, error) {
	f.mu.Lock()
	f.calls++
	fn := f.Fn
	f.mu.Unlock()
	if fn == nil {
		return []frame.Frame{}, nil
	}
	return fn(q, w)
}

func (f *Fake) Describe(q Query) Description {
	if f.Desc != nil {
		return f.Desc(q)
	}
	return describeKind(f, q)
}

// SetFn replaces Fn safely while fetches may be running.
func (f *Fake) SetFn(fn func(q Query, w data.Window) ([]frame.Frame, error)) {
	f.mu.Lock()
	f.Fn = fn
	f.mu.Unlock()
}

// Count is how many queries ran.
func (f *Fake) Count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }
