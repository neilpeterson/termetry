package frame

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Why a long frame can't be read as a time series. The messages finish
// "this <type> pane can't show this data: …".
var (
	// ErrNoGrain: the query didn't bin time by the grain, so the frame has
	// none (termetry never guesses one from row spacing).
	ErrNoGrain = errors.New("it isn't a time series: bin the time column by _grain")
	// ErrNested: a column holds arrays or objects (make-series output).
	ErrNested = errors.New("use summarize … by bin(TimeGenerated, _grain)")
	// ErrNoTime: no time column.
	ErrNoTime = errors.New("it isn't a time series: it has no datetime column")
	// ErrNoValues: no number column.
	ErrNoValues = errors.New("it has no number column")
)

// maxBuckets bounds a pivot's grid, so a stray far-future row can't
// allocate without limit (a zoom has at most 240 buckets, 30d has 120).
const maxBuckets = 100_000

// Shape is how Pivot reads a long frame: its time column, its value
// columns (every number column) and its split columns (every string
// column); bool and later time columns are ignored.
type Shape struct {
	Time   string
	Values []string
	Split  []string
}

// Long reports whether f is rows rather than a wide time series, by its
// declared kind (never by its columns): a SeriesLong frame is pivoted
// before it's charted, and a Table is rows that ShapeOf says why it can't
// be charted.
func Long(f Frame) bool { return f.Meta.Type != Series }

// ShapeOf reads a long frame's columns, or says why it isn't a time
// series.
func ShapeOf(f Frame) (Shape, error) {
	var s Shape
	for _, fl := range f.Fields {
		if fl.Config.Nested {
			return Shape{}, ErrNested
		}
	}
	if f.Meta.Grain <= 0 {
		return Shape{}, ErrNoGrain
	}
	for _, fl := range f.Fields {
		switch fl.Type {
		case Time:
			if s.Time == "" {
				s.Time = fl.Name
			}
		case Number:
			s.Values = append(s.Values, fl.Name)
		case String:
			s.Split = append(s.Split, fl.Name)
		}
	}
	switch {
	case s.Time == "":
		return Shape{}, ErrNoTime
	case len(s.Values) == 0:
		return Shape{}, ErrNoValues
	}
	return s, nil
}

// Pivot turns a long frame into a time series: a time field on a grid of
// the frame's grain starting at start (or the frame's From, when later)
// truncated to the grain, then one
// number field per value column and split (labeled with the split
// columns' values). Rows with the same time and labels are summed; trailing
// buckets with no rows are trimmed. A missing bucket is 0 for count and sum
// aggregations; for others the last value carries forward, so an average
// doesn't dive to 0 (0 before the series' first value). Each field's
// aggregation is the one its connector set; none is "last" (#268: frame
// reads nothing from names).
func Pivot(f Frame, start time.Time) (Frame, error) {
	sh, err := ShapeOf(f)
	if err != nil {
		return Frame{}, err
	}
	g := f.Meta.Grain
	if f.Meta.From.After(start) {
		start = f.Meta.From // a capped read: the grid starts where its data does
	}
	start = start.Truncate(g)
	var tf Field
	var vals, splits []Field
	for _, fl := range f.Fields {
		switch {
		case fl.Type == Time && fl.Name == sh.Time && tf.Name == "":
			tf = fl
		case fl.Type == Number:
			vals = append(vals, fl)
		case fl.Type == String:
			splits = append(splits, fl)
		}
	}

	// one series per (value column, split values)
	type series struct {
		col    int
		labels []string
		sum    map[int]float64
	}
	byKey := map[string]*series{}
	var keys []string
	last := -1
	for r := range f.Len() {
		t, ok := tf.Time(r)
		if !ok || t.Before(start) {
			continue
		}
		i := int(t.Sub(start) / g)
		if i >= maxBuckets {
			continue
		}
		labels := make([]string, len(splits))
		for j, sp := range splits {
			if r < len(sp.Values) {
				if v, ok := sp.Values[r].(string); ok {
					labels[j] = v
				}
			}
		}
		lk := strings.Join(labels, "\x00")
		last = max(last, i)
		for c, vf := range vals {
			v, ok := vf.Float(r)
			if !ok {
				continue
			}
			k := lk + "\x01" + strconv.Itoa(c)
			s := byKey[k]
			if s == nil {
				s = &series{col: c, labels: labels, sum: map[int]float64{}}
				byKey[k] = s
				keys = append(keys, k)
			}
			s.sum[i] += v
		}
	}
	n := last + 1
	times := make([]any, n)
	for i := range times {
		times[i] = start.Add(time.Duration(i) * g)
	}
	out := Frame{Name: f.Name, Meta: f.Meta}
	out.Meta.Type = Series
	out.Fields = []Field{{Name: tf.Name, Type: Time, Values: times, Config: tf.Config}}

	sort.Slice(keys, func(a, b int) bool {
		sa, sb := byKey[keys[a]], byKey[keys[b]]
		if sa.col != sb.col {
			return sa.col < sb.col
		}
		return strings.Join(sa.labels, "\x00") < strings.Join(sb.labels, "\x00")
	})
	for _, k := range keys {
		s := byKey[k]
		src := vals[s.col]
		cfg := src.Config
		if cfg.Aggregation == "" {
			cfg.Aggregation = "last"
		}
		vs := make([]any, n)
		for i := range vs {
			if v, ok := s.sum[i]; ok {
				vs[i] = v
			}
		}
		Fill(vs, cfg.Aggregation)
		fl := Field{Name: src.Name, Type: Number, Values: vs, Config: cfg}
		if len(splits) > 0 {
			fl.Labels = map[string]string{}
			for j, sp := range splits {
				fl.Labels[sp.Name] = s.labels[j]
			}
		}
		out.Fields = append(out.Fields, fl)
	}
	return out, nil
}

// Fill fills a series' missing buckets (nil) in place, by its aggregation:
// 0 for count and sum; for others the last value carries forward, so an
// average doesn't dive to 0 (0 before the first value). This is the rule
// every source's series follows (spec, the connector contract) (#264).
func Fill(vs []any, agg string) {
	carry := agg != "sum" && agg != "count"
	prev := 0.0
	for i, v := range vs {
		if f, ok := v.(float64); ok {
			prev = f
			continue
		}
		if carry {
			vs[i] = prev
		} else {
			vs[i] = 0.0
		}
	}
}
