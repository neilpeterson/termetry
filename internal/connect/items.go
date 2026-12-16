package connect

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Frames from a list of items (issues, operations, runs): a table of
// chosen columns, or a count per bucket with an optional split. For a
// connector whose source answers with records rather than numbers.

// Column is one table column over items of type T: its name, its type and
// how to read it from an item (nil for a missing value).
type Column[T any] struct {
	Name string
	Type frame.FieldType
	Get  func(T) any
}

// Col is the column name, of type typ, that get reads.
func Col[T any](name string, typ frame.FieldType, get func(T) any) Column[T] {
	return Column[T]{Name: name, Type: typ, Get: get}
}

// ColumnNames are cols' names, in order.
func ColumnNames[T any](cols []Column[T]) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.Name
	}
	return out
}

// Table is items as a table frame of the columns names picks from cols, in
// the order named, one row per item. A name that isn't in cols, or is
// repeated, is skipped: the connector's CheckQuery says so.
func Table[T any](cols []Column[T], names []string, items []T) frame.Frame {
	f := frame.Frame{Meta: frame.Meta{Type: frame.Table}}
	seen := map[string]bool{}
	for _, name := range names {
		i := slices.IndexFunc(cols, func(c Column[T]) bool { return c.Name == name })
		if i < 0 || seen[name] {
			continue
		}
		seen[name] = true
		c := cols[i]
		vals := make([]any, len(items))
		for r, it := range items {
			vals[r] = c.Get(it)
		}
		f.Fields = append(f.Fields, frame.Field{Name: c.Name, Type: c.Type, Values: vals})
	}
	return f
}

// Count counts items of type T per bucket of a window's grain.
type Count[T any] struct {
	// At is when an item counts. An item at the zero time, or outside the
	// window, isn't counted.
	At func(T) time.Time
	// Split names the split field ("" for none).
	Split string
	// Values are the split values an item counts under, once under each.
	Values func(T) []string
	// FoldCase makes split values that differ only in case one value,
	// spelled as the first one counted.
	FoldCase bool
}

// Frame is the count of items over w: a series-long frame of time, the
// split (when there is one) and count, with unit and aggregation count,
// its rows by time then split. A window without a grain counts per minute.
func (c Count[T]) Frame(items []T, w data.Window) frame.Frame {
	g := w.Grain
	if g <= 0 {
		g = time.Minute
	}
	type key struct {
		t     time.Time
		split string
	}
	n := map[key]float64{}
	spelled := map[string]string{}
	for _, it := range items {
		t := c.At(it)
		if t.IsZero() || t.Before(w.Start) || !t.Before(w.End) {
			continue
		}
		b := t.Truncate(g)
		if c.Split == "" {
			n[key{t: b}]++
			continue
		}
		for _, s := range c.Values(it) {
			if c.FoldCase {
				if first, ok := spelled[strings.ToLower(s)]; ok {
					s = first
				} else {
					spelled[strings.ToLower(s)] = s
				}
			}
			n[key{b, s}]++
		}
	}
	ks := make([]key, 0, len(n))
	for k := range n {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(a, b int) bool {
		if !ks[a].t.Equal(ks[b].t) {
			return ks[a].t.Before(ks[b].t)
		}
		return ks[a].split < ks[b].split
	})
	times, splits, vals := make([]any, len(ks)), make([]any, len(ks)), make([]any, len(ks))
	for i, k := range ks {
		times[i], splits[i], vals[i] = k.t, k.split, n[k]
	}
	f := frame.Frame{Meta: frame.Meta{Type: frame.SeriesLong, Grain: g}}
	f.Fields = append(f.Fields, frame.Field{Name: "time", Type: frame.Time, Values: times})
	if c.Split != "" {
		f.Fields = append(f.Fields, frame.Field{Name: c.Split, Type: frame.String, Values: splits})
	}
	f.Fields = append(f.Fields, frame.Field{Name: "count", Type: frame.Number, Values: vals,
		Config: frame.FieldConfig{Unit: "count", Aggregation: "count"}})
	return f
}
