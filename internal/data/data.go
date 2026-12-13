// Package data turns dashboard sources and a time window into frames: it
// picks grains, fetches concurrently as Bubble Tea commands, and caches in
// memory and on disk (stale-while-revalidate). It knows nothing about drawing
// or about where data comes from.
package data

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/frame"
)

// Window is the time span every pane shows.
type Window struct {
	Start, End time.Time
	Grain      time.Duration // charts; tables ignore it
	Key        string        // cache key: preset label or zoom id
	Live       bool          // preset ranges refresh; zooms don't
}

// Label is the preset label, or "zoom".
func (w Window) Label() string {
	if w.Live {
		return w.Key
	}
	return "zoom"
}

// Presets are the range labels in order, with their spans and fixed grains
// (matching the Azure portal, so values don't change with window width).
// Refresh is how often a live window of that range refreshes (#112): no
// faster than its data changes.
var Presets = []struct {
	Label   string
	Span    time.Duration
	Grain   time.Duration
	Refresh time.Duration
}{
	{"15m", 15 * time.Minute, time.Minute, time.Minute},
	{"1h", time.Hour, time.Minute, time.Minute},
	{"4h", 4 * time.Hour, 5 * time.Minute, time.Minute},
	{"1d", 24 * time.Hour, 15 * time.Minute, 2 * time.Minute},
	{"7d", 7 * 24 * time.Hour, time.Hour, 5 * time.Minute},
	{"30d", 30 * 24 * time.Hour, 6 * time.Hour, 15 * time.Minute},
}

// PresetIndex returns the index of a range label (4h when unknown).
func PresetIndex(label string) int {
	for i, p := range Presets {
		if p.Label == label {
			return i
		}
	}
	return PresetIndex(DefaultRange)
}

// DefaultRange is used when a dashboard sets none (or an unknown one).
const DefaultRange = "4h"

// PresetWindow ends now, truncated to the minute, and starts on a grain
// boundary (#112), so its first bucket is whole and a refresh's buckets
// line up with the cached ones.
func PresetWindow(label string, now time.Time) Window {
	p := Presets[PresetIndex(label)]
	end := now.Truncate(time.Minute)
	return Window{Start: end.Add(-p.Span).Truncate(p.Grain), End: end, Grain: p.Grain, Key: p.Label, Live: true}
}

// StreamGrain is the grain of termetry demo's 15m range: a point every
// refresh, so the demo's charts scroll (as Grafana's TestData streaming).
// Real sources keep the preset grains.
const StreamGrain = 5 * time.Second

// StreamWindow is the demo's 15m window: it ends now, on a StreamGrain
// boundary, with a point every StreamGrain.
func StreamWindow(now time.Time) Window {
	end := now.Truncate(StreamGrain)
	return Window{Start: end.Add(-15 * time.Minute), End: end, Grain: StreamGrain, Key: "15m", Live: true}
}

// zoomGrains are the grains a zoomed window can use, finest first.
var zoomGrains = []time.Duration{
	time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// maxPoints bounds a zoomed window's points.
const maxPoints = 240

// ZoomWindow uses the finest grain with at most maxPoints points and starts
// at a grain boundary.
func ZoomWindow(start, end time.Time) Window {
	g := zoomGrains[len(zoomGrains)-1]
	for _, c := range zoomGrains {
		if end.Sub(start)/c <= maxPoints {
			g = c
			break
		}
	}
	start = start.Truncate(g)
	if !end.After(start) {
		end = start.Add(g)
	}
	return Window{Start: start, End: end, Grain: g, Key: fmt.Sprintf("zoom:%d-%d", start.Unix(), end.Unix())}
}

// PrevPrefix starts a previous window's key (Previous), so it caches apart
// from the window it is compared with.
const PrevPrefix = "prev:"

// Previous is the window a widget that compares (stat's delta) reads
// beside w: the same length and grain, ending where w starts. Zooms have
// one too. Its key is w's with PrevPrefix, so it is fetched and cached like
// any window, under its own key.
func Previous(w Window) Window {
	span := w.End.Sub(w.Start)
	start := w.Start.Add(-span)
	if w.Grain > 0 {
		start = start.Truncate(w.Grain)
	}
	return Window{Start: start, End: w.Start, Grain: w.Grain, Key: PrevPrefix + w.Key, Live: w.Live}
}

// Compared is the key of the window a previous window is compared with,
// and whether w is a previous window at all.
func Compared(w Window) (string, bool) {
	return strings.CutPrefix(w.Key, PrevPrefix)
}

// ---------- sources ----------

// Source is one query a pane reads: a connection and its query.
type Source interface {
	ID() string // stable, for the cache
	Fetch(ctx context.Context, w Window) ([]frame.Frame, error)
}

// Incrementaler is a source that says whether a live refresh may fetch
// only its newest buckets and splice them onto the cached frames (#112).
// A source without it is always fetched in full.
type Incrementaler interface{ Incremental() bool }

// Batcher is a source that can be fetched in one call with others (#80):
// the loader groups a round's due sources by BatchKey and fetch window and
// hands each group of two or more to FetchMany. A source with an empty key
// is fetched on its own.
type Batcher interface {
	BatchKey() string
	// FetchMany fetches srcs (all with this source's BatchKey) for w: a
	// result per source, in order.
	FetchMany(ctx context.Context, srcs []Source, w Window) []Result
}

// Result is one source's frames, or its error.
type Result struct {
	Frames []frame.Frame
	Err    error
}

// Delayer is an error that says how long to wait before asking again (a
// throttled source); the loader backs off for that long.
type Delayer interface{ Delay() time.Duration }

// Delayed is the error a source reports while it's backing off.
type Delayed struct{ Wait time.Duration }

func (d *Delayed) Error() string        { return "refresh delayed" }
func (d *Delayed) Delay() time.Duration { return d.Wait }

// DelayOf is how long err asks to wait (0 for none).
func DelayOf(err error) time.Duration {
	var d Delayer
	if errors.As(err, &d) {
		return d.Delay()
	}
	return 0
}
