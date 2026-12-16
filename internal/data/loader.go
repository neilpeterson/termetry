package data

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/frame"
)

// RefreshEvery is how often the app checks what's due: the shortest
// refresh interval (Presets).
const RefreshEvery = 60 * time.Second

// Timeout bounds a fetch for a pane that has nothing to show yet.
const Timeout = 45 * time.Second

// Slow is how long a full fetch may take before it counts as slow: the
// pane's caption says so, and check warns (#112).
const Slow = 10 * time.Second

// BackgroundTimeout bounds a refresh while cached data is on screen
// (Log Analytics' own server default), so a slow query still lands in the
// cache.
const BackgroundTimeout = 3 * time.Minute

// fullEvery is the longest a source goes without a full fetch: incremental
// refreshes in between correct only their newest buckets.
const fullEvery = 15 * time.Minute

// previousEvery is how often a previous window (data.Previous) refreshes:
// it's history.
const previousEvery = 15 * time.Minute

// slack absorbs timer jitter, so a source due every 60s isn't skipped by a
// tick that fires a moment early.
const slack = 2 * time.Second

// Msg carries one fetch's outcome back to the app.
type Msg struct {
	Source string // Source.ID()
	Window Window
	Frames []frame.Frame // nil on error
	Err    error
	Cached bool // served from the cache, a fresh fetch follows
	// Full: the whole window was fetched (not an incremental refresh).
	Full bool
	// Took is how long the fetch ran.
	Took time.Duration
}

// Request is one source the app wants for a window in a round.
type Request struct {
	Src    Source
	Window Window
	// Force fetches now and in full: first load, a range change, a zoom,
	// r, a changed dashboard. A timer round leaves it false, so only due
	// sources are fetched, incrementally where they can be.
	Force bool
}

// Job is a request the loader decided to fetch, and the command that does.
type Job struct {
	Request
	Cmd tea.Cmd
}

// Loader fetches sources, caches results and backs off when throttled.
type Loader struct {
	Dir        string // disk cache folder; "" = memory only
	Timeout    time.Duration
	Background time.Duration
	// Every, when set, replaces the per-range refresh intervals (demo mode).
	Every time.Duration
	Now   func() time.Time

	mu      sync.Mutex
	mem     map[string][]frame.Frame
	backoff map[string]time.Time
	state   map[string]*fetchState
	memOnly map[string]bool // connections kept off disk (SetMemoryOnly)
	pruned  time.Time       // the last prune's start

	disk sync.Mutex // held while the disk cache's files change
}

// fetchState is what the loader remembers about a source and window.
type fetchState struct {
	started  time.Time     // the last fetch's start
	full     time.Time     // the last full fetch's start
	took     time.Duration // the last fetch's duration
	inFlight bool
}

// NewLoader caches on disk in dir ("" for memory only).
func NewLoader(dir string) *Loader {
	return &Loader{Dir: dir, Timeout: Timeout, Background: BackgroundTimeout, Now: time.Now,
		mem: map[string][]frame.Frame{}, backoff: map[string]time.Time{}, state: map[string]*fetchState{}}
}

func key(src Source, w Window) string { return src.ID() + "\x00" + w.Key }

func (l *Loader) now() time.Time {
	if l.Now == nil {
		return time.Now()
	}
	return l.Now()
}

// Cached returns the last result for this source and window, from memory or
// disk, however old. The UI draws it at once (marked with its fetch time)
// while a fresh fetch runs.
func (l *Loader) Cached(src Source, w Window) ([]frame.Frame, bool) {
	k := key(src, w)
	l.mu.Lock()
	r, ok := l.mem[k]
	l.mu.Unlock()
	if ok {
		return r, true
	}
	if r, ok = l.readDisk(src, w); ok {
		l.mu.Lock()
		l.mem[k] = r
		l.mu.Unlock()
	}
	return r, ok
}

// Store keeps fs as the last result for this source and window, in
// memory and on disk, for a result fetched outside a round (a parameter's
// list, #241).
func (l *Loader) Store(src Source, w Window, fs []frame.Frame) {
	l.mu.Lock()
	l.mem[key(src, w)] = fs
	l.mu.Unlock()
	l.writeDisk(src, w, fs)
}

// Interval is how often w refreshes: its range's interval, a previous
// window's previousEvery, or Every when set.
func (l *Loader) Interval(w Window) time.Duration {
	if l.Every > 0 {
		return l.Every
	}
	k, prev := Compared(w)
	if prev {
		return previousEvery
	}
	for _, p := range Presets {
		if p.Label == k {
			return p.Refresh
		}
	}
	return RefreshEvery
}

// Round decides, for each request, whether to fetch it now, how much of
// its window and with which timeout, and returns a job per fetch it
// starts. Due sources that can be batched (Batcher) with the same key,
// fetch window and timeout share one FetchMany call (#80); results still
// come back as one Msg per source.
func (l *Loader) Round(reqs []Request) []Job {
	var jobs []Job
	var fs []*fetch
	for _, r := range reqs {
		f, cmd := l.plan(r)
		switch {
		case cmd != nil:
			jobs = append(jobs, Job{r, cmd})
		case f != nil:
			fs = append(fs, f)
			jobs = append(jobs, Job{Request: r})
		}
	}
	// group the batchable fetches; the rest run alone
	groups := map[string][]*fetch{}
	var order []string
	for _, f := range fs {
		b, ok := f.src.(Batcher)
		bk := ""
		if ok {
			bk = b.BatchKey()
		}
		if bk == "" {
			f.run = l.single(f)
			continue
		}
		g := fmt.Sprintf("%s\x00%d\x00%d\x00%d\x00%d", bk, f.fw.Start.UnixNano(), f.fw.End.UnixNano(), f.fw.Grain, f.timeout)
		if groups[g] == nil {
			order = append(order, g)
		}
		groups[g] = append(groups[g], f)
	}
	for _, g := range order {
		l.batch(groups[g])
	}
	n := 0
	for i := range jobs {
		if jobs[i].Cmd == nil {
			jobs[i].Cmd = fs[n].run
			n++
		}
	}
	return jobs
}

// Fetch fetches src for w now, in full (a one-request round).
func (l *Loader) Fetch(src Source, w Window) tea.Cmd {
	return l.Round([]Request{{Src: src, Window: w, Force: true}})[0].Cmd
}

// fetch is one fetch the loader decided on.
type fetch struct {
	src         Source
	id, k       string
	w, fw       Window // the window, and the part of it to fetch
	incremental bool
	disk        bool // its result may go to disk: its connection wasn't opted out when it started
	cached      []frame.Frame
	timeout     time.Duration
	started     time.Time
	st          *fetchState
	run         tea.Cmd
}

// plan decides one request: nil, nil when it isn't due; a command when
// it's backing off; otherwise the fetch to run.
func (l *Loader) plan(r Request) (*fetch, tea.Cmd) {
	src, w := r.Src, r.Window
	id, k := src.ID(), key(src, w)
	now := l.now()
	l.mu.Lock()
	until := l.backoff[id]
	st := l.state[k]
	if st == nil {
		st = &fetchState{}
		l.state[k] = st
	}
	if !r.Force && (st.inFlight || !l.due(st, w, now)) {
		l.mu.Unlock()
		return nil, nil
	}
	l.mu.Unlock()
	if now.Before(until) {
		return nil, func() tea.Msg {
			return Msg{Source: id, Window: w, Err: &Delayed{Wait: until.Sub(now)}}
		}
	}
	f := &fetch{src: src, id: id, k: k, w: w, fw: w, timeout: l.Timeout, started: now, st: st, disk: l.onDisk(src)}
	cached, have := l.Cached(src, w)
	if !r.Force && have && now.Sub(st.full) < fullEvery {
		var from time.Time
		if from, f.incremental = l.cut(src, cached, w); f.incremental {
			f.fw.Start, f.cached = from, cached
		}
	}
	if have {
		f.timeout = l.Background
	}
	l.mu.Lock()
	st.started, st.inFlight = now, true
	if !f.incremental {
		st.full = now
	}
	l.mu.Unlock()
	return f, nil
}

// single fetches f on its own.
func (l *Loader) single(f *fetch) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), f.timeout)
		defer cancel()
		r, err := f.src.Fetch(ctx, f.fw)
		return l.finish(f, r, timedOut(ctx, err, f.timeout))
	}
}

// TimedOut is a fetch that ran past its time limit (Timeout on a first
// load, BackgroundTimeout behind cached data); it reads "timed out after
// 45s", as termetry check says, instead of the driver's "context deadline
// exceeded".
type TimedOut struct {
	After time.Duration
	Err   error
}

func (e *TimedOut) Error() string { return "timed out after " + e.After.String() }
func (e *TimedOut) Unwrap() error { return e.Err }

// timedOut names a fetch's error as a timeout when the fetch's own limit
// ended it and the connector passed the deadline through untranslated.
func timedOut(ctx context.Context, err error, after time.Duration) error {
	if err == nil || ctx.Err() != context.DeadlineExceeded || !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var named interface{ ErrorDetail() string }
	if errors.As(err, &named) {
		return err // the connector already explained it
	}
	return &TimedOut{After: after, Err: err}
}

// batch sets each fetch's command for a group sharing one FetchMany call:
// whichever command runs first makes the call, the rest wait for it.
func (l *Loader) batch(fs []*fetch) {
	if len(fs) == 1 {
		fs[0].run = l.single(fs[0])
		return
	}
	srcs := make([]Source, len(fs))
	for i, f := range fs {
		srcs[i] = f.src
	}
	call := sync.OnceValue(func() []Result {
		ctx, cancel := context.WithTimeout(context.Background(), fs[0].timeout)
		defer cancel()
		rs := fs[0].src.(Batcher).FetchMany(ctx, srcs, fs[0].fw)
		for i := range rs {
			rs[i].Err = timedOut(ctx, rs[i].Err, fs[0].timeout)
		}
		if len(rs) != len(fs) { // a connector bug: don't guess who got what
			err := fmt.Errorf("a batch returned %d results for %d queries", len(rs), len(fs))
			rs = make([]Result, len(fs))
			for i := range rs {
				rs[i].Err = err
			}
		}
		return rs
	})
	for i, f := range fs {
		f.run = func() tea.Msg {
			r := call()[i]
			return l.finish(f, r.Frames, r.Err)
		}
	}
}

// finish records a fetch's outcome: its duration, a backoff when
// throttled, and on success the frames (spliced onto the cache when the
// fetch was incremental), cached in memory and on disk.
func (l *Loader) finish(f *fetch, r []frame.Frame, err error) Msg {
	took := l.now().Sub(f.started)
	l.mu.Lock()
	f.st.inFlight, f.st.took = false, took
	l.mu.Unlock()
	full := !f.incremental
	if err != nil {
		if d := DelayOf(err); d > 0 {
			l.mu.Lock()
			l.backoff[f.id] = l.now().Add(d)
			l.mu.Unlock()
		}
		return Msg{Source: f.id, Window: f.w, Err: err, Full: full, Took: took}
	}
	if f.incremental {
		r = Splice(f.cached, r, f.fw.Start, f.w.Start)
	}
	l.mu.Lock()
	l.mem[f.k] = r
	l.mu.Unlock()
	if f.disk {
		l.writeDisk(f.src, f.w, r)
	}
	return Msg{Source: f.id, Window: f.w, Frames: r, Full: full, Took: took}
}

// due reports whether a timer round should refetch: the window's interval
// has passed, and at least 3× the last fetch's duration (a slow query
// waits longer). Zooms never refresh; a source never fetched is due.
func (l *Loader) due(st *fetchState, w Window, now time.Time) bool {
	if !w.Live {
		return false
	}
	if st.started.IsZero() {
		return true
	}
	wait := max(l.Interval(w), 3*st.took)
	return now.Sub(st.started) >= wait-slack
}

// cut is where an incremental refresh of src starts: one grain before the
// cached frames' last bucket. ok is false when src can't be fetched
// incrementally (it says so, or the cache has no time series to splice).
func (l *Loader) cut(src Source, cached []frame.Frame, w Window) (time.Time, bool) {
	inc, ok := src.(Incrementaler)
	if !ok || !inc.Incremental() || w.Grain <= 0 || len(cached) == 0 {
		return time.Time{}, false
	}
	var last time.Time
	for _, f := range cached {
		if !f.IsSeries() {
			return time.Time{}, false
		}
		t, ok := f.Field(frame.Time)
		if !ok {
			return time.Time{}, false
		}
		for i := range t.Values {
			if v, ok := t.Time(i); ok && v.After(last) {
				last = v
			}
		}
	}
	if last.IsZero() {
		return time.Time{}, false
	}
	from := last.Add(-w.Grain)
	if !from.After(w.Start) {
		return time.Time{}, false // nothing to save: fetch it all
	}
	return from, true
}
