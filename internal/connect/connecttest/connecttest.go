// Package connecttest checks a connector against the connector contract
// (spec, Widgets and data connections; docs/connectors.md): every
// connector's tests run its queries through Run, so a new connector meets
// the same rules as the azure and demo ones.
package connecttest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/guard"
)

// Case is one query and what its frames must be.
type Case struct {
	Name   string
	Conn   connect.Connection
	Query  connect.Query
	Window data.Window
	// Kind is the kind every frame must declare ("" = any valid kind).
	Kind frame.Kind
}

// Run runs each case and checks its frames against the contract:
//   - the query succeeds, and every frame passes frame.Check;
//   - every frame has the case's kind, and a fetched time;
//   - a series' grain is at least the window's, and its times fall in the
//     window (from its start truncated to the grain, before its end);
//   - the same query run from two goroutines at once gives the same kinds
//     and row counts (run the tests with -race to catch data races).
func Run(t *testing.T, cases []Case) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			fs, err := c.Conn.Query(context.Background(), c.Query, c.Window)
			if err != nil {
				t.Fatalf("query: %v", err)
			}
			Frames(t, fs, c.Window, c.Kind)
			var wg sync.WaitGroup
			got := make([][]frame.Frame, 2)
			for i := range got {
				wg.Add(1)
				go func() {
					defer wg.Done()
					got[i], _ = c.Conn.Query(context.Background(), c.Query, c.Window)
				}()
			}
			wg.Wait()
			for _, g := range got {
				if shape(g) != shape(fs) {
					t.Errorf("concurrent queries gave %s, want %s", shape(g), shape(fs))
				}
			}
		})
	}
}

// Frames checks frames a connection returned for w against the contract;
// kind "" accepts any valid kind.
func Frames(t *testing.T, fs []frame.Frame, w data.Window, kind frame.Kind) {
	t.Helper()
	if err := frame.CheckAll(fs); err != nil {
		t.Fatal(err)
	}
	for i, f := range fs {
		if kind != "" && f.Meta.Type != kind {
			t.Errorf("frame %d is %s, want %s", i, f.Meta.Type, kind)
		}
		if f.Meta.Fetched.IsZero() {
			t.Errorf("frame %d has no fetched time", i)
		}
		if !f.IsSeries() {
			continue
		}
		if f.Meta.Grain < w.Grain {
			t.Errorf("frame %d's grain %v is finer than the window's %v", i, f.Meta.Grain, w.Grain)
		}
		tf, _ := f.Field(frame.Time)
		from := w.Start.Truncate(f.Meta.Grain)
		for r := range tf.Values {
			if tm, ok := tf.Time(r); ok && (tm.Before(from) || !tm.Before(w.End)) {
				t.Errorf("frame %d row %d: %v is outside the window [%v, %v)", i, r, tm, from, w.End)
				break
			}
		}
	}
}

// Error checks an error a connection returned: one that asks for a sign-in
// names its command in its message.
func Error(t *testing.T, err error) {
	t.Helper()
	if cmd := SignInCommand(err); cmd != "" && !strings.Contains(err.Error(), cmd) {
		t.Errorf("%q asks for %q but doesn't say so", err, cmd)
	}
}

// shape is the frames' kinds and row counts, for comparing two runs.
func shape(fs []frame.Frame) string {
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%s:%d ", f.Meta.Type, f.Len())
	}
	return b.String()
}

// Guard checks an HTTP connector's client against the read-only contract.
// build returns the RoundTripper the connector sends its requests through,
// wrapping base (the network). Every URL in reads must reach base as a GET;
// the same URLs with PUT, PATCH, DELETE and POST, and every URL in blocked
// as a GET, must be refused with guard.ErrBlocked before base sees them;
// and every request, allowed or refused, must be in the audit log.
func Guard(t *testing.T, build func(base http.RoundTripper) http.RoundTripper, reads, blocked []string) {
	t.Helper()
	GuardMethod(t, build, "GET", reads, blocked)
}

// GuardMethod is Guard for a connector whose reads use another method
// (adx: POST to a query endpoint that can't write): every URL in reads
// must reach base with read, and with each other method be refused.
func GuardMethod(t *testing.T, build func(base http.RoundTripper) http.RoundTripper, read string, reads, blocked []string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "audit.log")
	guard.SetAuditPath(log)
	t.Cleanup(func() { guard.SetAuditPath("") })
	base := &counter{}
	rt := build(base)
	send := func(method, url string) error {
		req, err := http.NewRequest(method, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := rt.RoundTrip(req)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	requests := 0
	for _, u := range reads {
		before := base.sent
		requests++
		if err := send(read, u); err != nil || base.sent != before+1 {
			t.Errorf("%s %s was not sent: %v", read, u, err)
		}
		for _, m := range []string{"GET", "PUT", "PATCH", "DELETE", "POST"} {
			if m == read {
				continue
			}
			requests++
			if err := send(m, u); !errors.Is(err, guard.ErrBlocked) {
				t.Errorf("%s %s: expected the guard to refuse it, got %v", m, u, err)
			}
		}
	}
	for _, u := range blocked {
		requests++
		if err := send(read, u); !errors.Is(err, guard.ErrBlocked) {
			t.Errorf("%s %s: expected the guard to refuse it, got %v", read, u, err)
		}
	}
	if base.sent != len(reads) {
		t.Errorf("%d requests reached the network, want %d (the reads)", base.sent, len(reads))
	}
	b, _ := os.ReadFile(log)
	if n := strings.Count(string(b), "\n"); n != requests {
		t.Errorf("the audit log has %d lines for %d requests:\n%s", n, requests, b)
	}
}

// counter is the network in Guard: it counts what reaches it.
type counter struct {
	mu   sync.Mutex
	sent int
}

func (c *counter) RoundTrip(*http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.sent++
	c.mu.Unlock()
	return &http.Response{StatusCode: 200, Body: http.NoBody, Header: http.Header{}}, nil
}

// SignInCommand is the command err asks the user to run ("az login", "gh
// auth login"), or "": an error that means signing in with another tool
// has a SignInCommand method, and its message names the command.
func SignInCommand(err error) string {
	var s interface{ SignInCommand() string }
	if errors.As(err, &s) {
		return s.SignInCommand()
	}
	return ""
}
