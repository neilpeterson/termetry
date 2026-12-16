package data

import (
	"sort"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/frame"
)

// Splice joins an incremental refresh onto cached time-series frames
// (#112): cached rows from cut on are replaced by the fresh rows, rows
// before start (the window's new start) are trimmed, series that appear
// only in the fresh answer are added, and a wide series left with no
// values is dropped. Frames are matched by name, fields by name, type and
// labels; a value one side lacks is missing (nil). The fresh frames' meta
// wins (their fetch time), keeping the larger row cap.
func Splice(cached, fresh []frame.Frame, cut, start time.Time) []frame.Frame {
	used := make([]bool, len(cached))
	var out []frame.Frame
	for _, nf := range fresh {
		oi := -1
		for i, of := range cached {
			if !used[i] && of.Name == nf.Name {
				oi = i
				break
			}
		}
		var of *frame.Frame
		if oi >= 0 {
			used[oi] = true
			of = &cached[oi]
		}
		out = append(out, merge(of, nf, cut, start))
	}
	for i, of := range cached { // gone from the fresh answer: keep its history
		if used[i] {
			continue
		}
		if f := merge(&of, frame.Frame{Name: of.Name, Meta: of.Meta}, cut, start); f.Len() > 0 {
			out = append(out, f)
		}
	}
	return out
}

type fieldKey struct {
	name   string
	typ    frame.FieldType
	labels string
}

func keyOf(f frame.Field) fieldKey {
	ks := make([]string, 0, len(f.Labels))
	for k, v := range f.Labels {
		ks = append(ks, k+"\x00"+v)
	}
	sort.Strings(ks)
	return fieldKey{f.Name, f.Type, strings.Join(ks, "\x01")}
}

// rows are the indexes of f's rows whose time is in [from, to) (zero to =
// no upper bound).
func rows(f frame.Frame, from, to time.Time) []int {
	t, ok := f.Field(frame.Time)
	if !ok {
		return nil
	}
	var out []int
	for i := range t.Values {
		v, ok := t.Time(i)
		if !ok || v.Before(from) || (!to.IsZero() && !v.Before(to)) {
			continue
		}
		out = append(out, i)
	}
	return out
}

func merge(of *frame.Frame, nf frame.Frame, cut, start time.Time) frame.Frame {
	var oldRows []int
	var old frame.Frame
	if of != nil {
		old = *of
		oldRows = rows(old, start, cut)
	}
	newRows := rows(nf, maxTime(cut, start), time.Time{})
	if len(nf.Fields) == 0 {
		newRows = nil
	}

	// fields: the cached order, then fields only the fresh answer has
	var keys []fieldKey
	tmpl := map[fieldKey]frame.Field{}
	oldIdx, newIdx := map[fieldKey]int{}, map[fieldKey]int{}
	for i, f := range old.Fields {
		k := keyOf(f)
		if _, dup := oldIdx[k]; dup {
			continue
		}
		oldIdx[k] = i
		keys = append(keys, k)
		tmpl[k] = f
	}
	for i, f := range nf.Fields {
		k := keyOf(f)
		if _, dup := newIdx[k]; dup {
			continue
		}
		newIdx[k] = i
		if _, ok := tmpl[k]; !ok {
			keys = append(keys, k)
		}
		tmpl[k] = f // the fresh field's config (unit) wins
	}

	out := frame.Frame{Name: nf.Name, Meta: nf.Meta}
	if of != nil && of.Meta.Capped > out.Meta.Capped {
		out.Meta.Capped, out.Meta.CappedOf = of.Meta.Capped, of.Meta.CappedOf
	}
	for _, k := range keys {
		f := tmpl[k]
		vals := make([]any, 0, len(oldRows)+len(newRows))
		empty := true
		if i, ok := oldIdx[k]; ok {
			for _, r := range oldRows {
				vals = append(vals, old.Fields[i].Values[r])
			}
		} else {
			vals = append(vals, make([]any, len(oldRows))...)
		}
		if i, ok := newIdx[k]; ok {
			for _, r := range newRows {
				vals = append(vals, nf.Fields[i].Values[r])
			}
		} else {
			vals = append(vals, make([]any, len(newRows))...)
		}
		for _, v := range vals {
			if v != nil {
				empty = false
				break
			}
		}
		if empty && f.Type != frame.Time && out.Meta.Type == frame.Series {
			continue // a series with nothing left
		}
		f.Values = vals
		out.Fields = append(out.Fields, f)
	}
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
