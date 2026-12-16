package azure

import (
	"context"
	"strings"
	"sync"
	"time"
)

// FakeMetrics is a MetricsAPI for tests: it returns Resp (or Err) and counts
// calls. Fn, when set, decides instead.
type FakeMetrics struct {
	mu    sync.Mutex
	Resp  MetricResponse
	Err   error
	Fn    func(resource string, q MetricQuery) (MetricResponse, error)
	Calls []MetricQuery
}

func (f *FakeMetrics) List(_ context.Context, resource string, q MetricQuery) (MetricResponse, error) {
	f.mu.Lock()
	f.Calls = append(f.Calls, q)
	fn, resp, err := f.Fn, f.Resp, f.Err
	f.mu.Unlock()
	if fn != nil {
		return fn(resource, q)
	}
	return resp, err
}

// Count returns how many calls were made.
func (f *FakeMetrics) Count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.Calls) }

// FakeLogs is a LogsAPI for tests. Calls are the KQL of each query and
// Targets what it ran against: "resource:<ID>" or "workspace:<GUID>".
type FakeLogs struct {
	mu      sync.Mutex
	Resp    LogResponse
	Err     error
	Calls   []string
	Targets []string
}

func (f *FakeLogs) QueryResource(_ context.Context, resource, kql string, start, end time.Time) (LogResponse, error) {
	return f.record("resource:"+resource, kql)
}

func (f *FakeLogs) QueryWorkspace(_ context.Context, workspaceID, kql string, start, end time.Time) (LogResponse, error) {
	return f.record("workspace:"+workspaceID, kql)
}

func (f *FakeLogs) record(target, kql string) (LogResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, kql)
	f.Targets = append(f.Targets, target)
	return f.Resp, f.Err
}

// Count returns how many calls were made.
func (f *FakeLogs) Count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.Calls) }

// FakeDiscovery is a DiscoveryAPI for tests.
type FakeDiscovery struct {
	mu  sync.Mutex
	Err error
	// Subs and Groups (by subscription) are what the parameter lists return.
	Subs   []Named
	Groups map[string][]Named
	Types  map[string][]Named // by subscription
}

func (f *FakeDiscovery) Subscriptions(context.Context) ([]Named, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	return append([]Named(nil), f.Subs...), nil
}

func (f *FakeDiscovery) ResourceGroups(_ context.Context, sub string) ([]Named, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	return append([]Named(nil), f.Groups[sub]...), nil
}

func (f *FakeDiscovery) ResourceTypes(_ context.Context, sub string) ([]Named, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	return append([]Named(nil), f.Types[sub]...), nil
}

// FakeBatch is a BatchAPI for tests. Fn answers each call (nil = every
// resource gets an empty response); Calls records them.
type FakeBatch struct {
	mu    sync.Mutex
	Fn    func(b Batch) (map[string]BatchResult, error)
	Calls []Batch
}

func (f *FakeBatch) QueryBatch(_ context.Context, b Batch) (map[string]BatchResult, error) {
	f.mu.Lock()
	f.Calls = append(f.Calls, b)
	fn := f.Fn
	f.mu.Unlock()
	if fn != nil {
		return fn(b)
	}
	out := map[string]BatchResult{}
	for _, r := range b.Resources {
		out[strings.ToLower(r)] = BatchResult{}
	}
	return out, nil
}

// Count returns how many calls were made.
func (f *FakeBatch) Count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.Calls) }

// FakeGraph answers Resource Graph queries with Resp, recording each.
type FakeGraph struct {
	mu    sync.Mutex
	Resp  GraphResponse
	Err   error
	Calls []GraphQuery
}

func (f *FakeGraph) Resources(_ context.Context, q GraphQuery) (GraphResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, q)
	return f.Resp, f.Err
}

// FakeActivity answers Activity Log reads with Resp (or Err), recording
// each query.
type FakeActivity struct {
	mu        sync.Mutex
	Resp      []Event
	Truncated bool
	Err       error
	Calls     []ActivityQuery
}

func (f *FakeActivity) Events(_ context.Context, q ActivityQuery) ([]Event, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, q)
	return append([]Event(nil), f.Resp...), f.Truncated, f.Err
}
