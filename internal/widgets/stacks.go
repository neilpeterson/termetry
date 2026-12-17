package widgets

import (
	"errors"
	"math"
	"sort"
	"strconv"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Stacks are categories split into series, for a stacked bar (#386): one
// bar per category, one segment per series.
type Stacks struct {
	// Series are the series' names, largest total first; past
	// MaxCategories the rest are summed into a last "other" series.
	Series []string
	// OtherSeries marks the last series as the sum of the rest.
	OtherSeries bool
	Bars        []Stack
}

// Stack is one stacked bar: a category whose Value is the bar's total,
// split into Parts, one per series (0 where the series has no value).
type Stack struct {
	Category
	Parts []float64
}

// ErrStackNegative is why a stacked bar refuses its data.
var ErrStackNegative = errors.New("a stacked bar can't show negative values")

// ReadStacks reads frames as stacked bars, categories and series in the
// order they first appear (series are then ordered largest total first).
// Several frames (queries) are joined; duplicates are summed. A table frame
// with two text columns gives one bar per value of the first, split by the
// values of the second, sized by the first number column. A table frame
// with one text column gives one bar per row, split by its number columns
// (each named by its column). A time series (a time field and no text
// field) gives one bar per split value, as ReadCategories does, split by
// the number fields' names (two metrics split by region stack per region),
// each reduced as the line legend does. A bar's settings are its first
// number field's.
func ReadStacks(fs []frame.Frame, fields *config.Fields) (Stacks, error) {
	var s Stacks
	at, ser := map[string]int{}, map[string]int{}
	add := func(label, series string, v float64, set config.FieldConfig) error {
		if v < 0 {
			return ErrStackNegative
		}
		j, ok := ser[series]
		if !ok {
			j = len(s.Series)
			ser[series] = j
			s.Series = append(s.Series, series)
		}
		i, ok := at[label]
		if !ok {
			i = len(s.Bars)
			at[label] = i
			s.Bars = append(s.Bars, Stack{Category: Category{Label: label, Settings: set}})
		}
		b := &s.Bars[i]
		for len(b.Parts) <= j {
			b.Parts = append(b.Parts, 0)
		}
		b.Parts[j] += v
		b.Value += v
		return nil
	}
	for _, f := range fs {
		num, hasNum := f.Field(frame.Number)
		_, hasStr := f.Field(frame.String)
		_, hasTime := f.Field(frame.Time)
		switch {
		case !hasNum:
			return Stacks{}, ErrNoNumber
		case hasTime && !hasStr:
			for _, fl := range f.Fields {
				if fl.Type != frame.Number {
					continue
				}
				v, ok := reduce(fl)
				if !ok || math.IsNaN(v) {
					continue
				}
				if err := add(SeriesLabel(fl), fl.Name, v, Settings(fields, fl)); err != nil {
					return Stacks{}, err
				}
			}
		case !hasStr:
			return Stacks{}, ErrNeedsLabel
		default:
			var strs, nums []frame.Field
			for _, fl := range f.Fields {
				switch fl.Type {
				case frame.String:
					strs = append(strs, fl)
				case frame.Number:
					nums = append(nums, fl)
				}
			}
			text := func(fl frame.Field, i int) string {
				var v string
				if i < len(fl.Values) {
					v, _ = fl.Values[i].(string)
				}
				return noneIfEmpty(v)
			}
			set := Settings(fields, num)
			for i := range strs[0].Values {
				label := text(strs[0], i)
				if len(strs) >= 2 {
					v, ok := num.Float(i)
					if !ok || math.IsNaN(v) {
						continue
					}
					if err := add(label, text(strs[1], i), v, set); err != nil {
						return Stacks{}, err
					}
					continue
				}
				for _, fl := range nums {
					v, ok := fl.Float(i)
					if !ok || math.IsNaN(v) {
						continue
					}
					if err := add(label, fl.Name, v, set); err != nil {
						return Stacks{}, err
					}
				}
			}
		}
	}
	for i := range s.Bars {
		for len(s.Bars[i].Parts) < len(s.Series) {
			s.Bars[i].Parts = append(s.Bars[i].Parts, 0)
		}
	}
	s.orderSeries()
	return s, nil
}

// orderSeries puts the series largest total first (ties keep their order),
// or in class order (2xx, 3xx, 4xx, 5xx) when they read as HTTP status
// classes, and sums those past MaxCategories into a last "other" series.
func (s *Stacks) orderSeries() {
	tot := make([]float64, len(s.Series))
	for _, b := range s.Bars {
		for j, v := range b.Parts {
			tot[j] += v
		}
	}
	idx := make([]int, len(s.Series))
	for i := range idx {
		idx[i] = i
	}
	cats := make([]Category, len(s.Series))
	for i, n := range s.Series {
		cats[i] = Category{Label: n}
		if len(s.Bars) > 0 {
			cats[i].Settings = s.Bars[0].Settings
		}
	}
	if StatusCategories(cats) {
		class := func(i int) string {
			if c, ok := statusClass(s.Series[i]); ok {
				return c
			}
			return "~" // not a class (None): last
		}
		sort.SliceStable(idx, func(a, b int) bool { return class(idx[a]) < class(idx[b]) })
	} else {
		sort.SliceStable(idx, func(a, b int) bool { return tot[idx[a]] > tot[idx[b]] })
	}
	keep := len(idx)
	if keep > MaxCategories {
		keep = MaxCategories
	}
	names := make([]string, 0, keep+1)
	for _, j := range idx[:keep] {
		names = append(names, s.Series[j])
	}
	other := keep < len(idx)
	if other {
		names = append(names, "other")
	}
	for i, b := range s.Bars {
		parts := make([]float64, len(names))
		for k, j := range idx {
			if k < keep {
				parts[k] = b.Parts[j]
			} else {
				parts[keep] += b.Parts[j]
			}
		}
		s.Bars[i].Parts = parts
	}
	s.Series, s.OtherSeries = names, other
}

// SortStacks orders bars in place as SortCategories orders categories:
// "value" by total, largest first; "name" by shown name; "query" as read.
func SortStacks(bs []Stack, by string) { sortBy(bs, by, func(b Stack) Category { return b.Category }) }

// LimitStacks keeps the limit largest bars (by total), in their current
// order, and sums the rest, series by series, into one Other bar labeled
// "other" at the end, as LimitCategories does.
func LimitStacks(bs []Stack, limit int) []Stack {
	if limit <= 0 || len(bs) <= limit {
		return bs
	}
	idx := make([]int, len(bs))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return bs[idx[a]].Value > bs[idx[b]].Value })
	keep := make([]bool, len(bs))
	for _, i := range idx[:limit] {
		keep[i] = true
	}
	out := make([]Stack, 0, limit+1)
	other := Stack{Category: Category{Label: "other", Other: true, Settings: bs[0].Settings}, Parts: make([]float64, len(bs[0].Parts))}
	other.Settings.Thresholds = nil // a sum of the rest has no level
	for i, b := range bs {
		if keep[i] {
			out = append(out, b)
			continue
		}
		other.Value += b.Value
		for j, v := range b.Parts {
			other.Parts[j] += v
		}
	}
	return append(out, other)
}

// Percent is a share for a legend or a segment: whole percents from 10%,
// one decimal below, and a sliver to its first significant digit (0.04%).
func Percent(v, total float64) string {
	if !(total > 0) || v <= 0 {
		return "0%"
	}
	p := float64(v / total * 100)
	switch {
	case p >= 9.95:
		return strconv.FormatFloat(math.Round(p), 'f', 0, 64) + "%"
	case p >= 0.095:
		return strconv.FormatFloat(p, 'f', 1, 64) + "%"
	}
	return strconv.FormatFloat(p, 'g', 1, 64) + "%"
}
