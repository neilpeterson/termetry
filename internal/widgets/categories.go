package widgets

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
)

// Category is one labeled value read from frames: a bar, a pie slice.
type Category struct {
	Label string
	Value float64
	// Settings are the field settings of the number field it came from
	// (unit, decimals, thresholds).
	Settings config.FieldConfig
	// Other marks the muted category that sums the ones past a limit.
	Other bool
}

// Text is the category's shown name (#213): its number field's displayName
// with ${value} as the category's own name; "" when displayName hides it;
// else its name. Label stays its identity: colors, status classes and
// summing duplicates use Label, so a rename never recolors or merges.
func (c Category) Text() string {
	n := c.Settings.DisplayName
	switch {
	case n == nil:
		return c.Label
	case c.Other && *n != "":
		return c.Label // "other" sums the rest; a template doesn't name it
	}
	return strings.ReplaceAll(*n, "${value}", c.Label)
}

// Name is what hover shows: the shown name, else (hidden) the category's
// own.
func (c Category) Name() string {
	if t := c.Text(); t != "" {
		return t
	}
	return c.Label
}

// SameText warns when two or more categories would all show one name
// (a displayName without ${value}, #213); "" when they don't.
func SameText(cs []Category) string {
	var t string
	n := 0
	for _, c := range cs {
		if c.Other {
			continue
		}
		if n > 0 && c.Text() != t {
			return ""
		}
		t, n = c.Text(), n+1
	}
	if n < 2 || t == "" || cs[0].Settings.DisplayName == nil {
		return ""
	}
	return fmt.Sprintf("every category shows %q: add ${value} to its displayName to tell them apart", t)
}

// LintCategories is the bar and pie widgets' Lint: SameText over the
// frames' categories.
func LintCategories(fs []frame.Frame, fields *config.Fields) string {
	cs, err := ReadCategories(fs, fields)
	if err != nil {
		return ""
	}
	return SameText(cs)
}

// The reasons ReadCategories gives for frames it can't read.
var (
	ErrNoNumber   = errors.New("it has no number field")
	ErrNeedsLabel = errors.New("it needs a text column and a number column")
)

// ReadCategories reads frames as categories, in the order they first
// appear; several frames (queries) are joined, and duplicate labels are
// summed. A table frame gives one category per row: the first string field
// is the label and the first number field the value; a row with no value
// is skipped. A time series (a frame with a time field and no string
// field) gives one category per number field, labeled by its split value
// (else its name) and reduced as the line legend does: the total for sum
// and count aggregations, else the last value.
func ReadCategories(fs []frame.Frame, fields *config.Fields) ([]Category, error) {
	var out []Category
	at := map[string]int{}
	add := func(c Category) {
		if i, ok := at[c.Label]; ok {
			out[i].Value += c.Value
			return
		}
		at[c.Label] = len(out)
		out = append(out, c)
	}
	for _, f := range fs {
		num, hasNum := f.Field(frame.Number)
		str, hasStr := f.Field(frame.String)
		_, hasTime := f.Field(frame.Time)
		switch {
		case !hasNum:
			return nil, ErrNoNumber
		case hasTime && !hasStr:
			for _, fl := range f.Fields {
				if fl.Type != frame.Number {
					continue
				}
				v, ok := reduce(fl)
				if !ok {
					continue
				}
				add(Category{Label: SeriesLabel(fl), Value: v, Settings: Settings(fields, fl)})
			}
		case !hasStr:
			return nil, ErrNeedsLabel
		default:
			set := Settings(fields, num)
			for i := range num.Values {
				v, ok := num.Float(i)
				if !ok || math.IsNaN(v) {
					continue
				}
				var label string
				if i < len(str.Values) {
					label, _ = str.Values[i].(string)
				}
				add(Category{Label: noneIfEmpty(label), Value: v, Settings: set})
			}
		}
	}
	return out, nil
}

// SeriesLabel is a time-series field's category label: its split value
// (the labels' values in key order, joined), else its name.
func SeriesLabel(fl frame.Field) string {
	if len(fl.Labels) == 0 {
		return fl.Name
	}
	keys := make([]string, 0, len(fl.Labels))
	for k := range fl.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	vs := make([]string, len(keys))
	for i, k := range keys {
		vs[i] = fl.Labels[k]
	}
	return noneIfEmpty(strings.Join(vs, ", "))
}

func noneIfEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "None"
	}
	return s
}

// reduce totals a series for sum and count aggregations, else takes its
// last value, as stat and the line legend do (Totals); false when it has no
// values at all.
func reduce(fl frame.Field) (float64, bool) {
	total, last, any := 0.0, 0.0, false
	for i := range fl.Values {
		v, ok := fl.Float(i)
		if !ok || math.IsNaN(v) {
			continue
		}
		total, last, any = total+v, v, true
	}
	if Totals(fl.Config.Aggregation) {
		return total, any
	}
	return last, any
}

// Totals reports whether a series made with aggregation agg is reduced to
// its total over a range (sum and count) rather than its last value (every
// other aggregation, or none): the connector contract's rule, shared by the
// line legend, stat, bar and pie (#265).
func Totals(agg string) bool { return agg == "sum" || agg == "count" }

// SortCategories orders categories in place: "value" largest first,
// "name" by label, "query" (or anything else) as read. Ties keep their
// order.
func SortCategories(cs []Category, by string) { sortBy(cs, by, func(c Category) Category { return c }) }

// sortBy orders xs in place by their categories (cat), as SortCategories
// says.
func sortBy[T any](xs []T, by string, cat func(T) Category) {
	switch by {
	case "value":
		sort.SliceStable(xs, func(i, j int) bool { return cat(xs[i]).Value > cat(xs[j]).Value })
	case "name":
		sort.SliceStable(xs, func(i, j int) bool {
			a, b := strings.ToLower(cat(xs[i]).Name()), strings.ToLower(cat(xs[j]).Name())
			if a != b {
				return a < b
			}
			return cat(xs[i]).Name() < cat(xs[j]).Name()
		})
	}
}

// LimitCategories keeps the limit largest categories (by size, so a large
// negative value counts as large), in their current order, and sums the
// rest into one Other category labeled "other" at the end. With limit or
// fewer categories it returns them unchanged.
func LimitCategories(cs []Category, limit int) []Category {
	if limit <= 0 || len(cs) <= limit {
		return cs
	}
	idx := make([]int, len(cs))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return math.Abs(cs[idx[a]].Value) > math.Abs(cs[idx[b]].Value) })
	keep := make([]bool, len(cs))
	for _, i := range idx[:limit] {
		keep[i] = true
	}
	out := make([]Category, 0, limit+1)
	other := Category{Label: "other", Other: true, Settings: cs[0].Settings}
	other.Settings.Thresholds = nil // a sum of the rest has no level
	for i, c := range cs {
		if keep[i] {
			out = append(out, c)
			continue
		}
		other.Value += c.Value
	}
	return append(out, other)
}

// statusClass reads a category label as an HTTP status class ("2xx",
// "4XX", or a code such as "404"): the class, lower case, and true.
func statusClass(label string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(label))
	switch {
	case len(v) == 3 && v[0] >= '1' && v[0] <= '5' && v[1:] == "xx":
		return v, true
	case len(v) == 3 && v[0] >= '1' && v[0] <= '5' && v[1] >= '0' && v[1] <= '9' && v[2] >= '0' && v[2] <= '9':
		return v[:1] + "xx", true
	}
	return "", false
}

// StatusCategories reports whether categories read as HTTP status classes:
// every label is a class (2xx, 4XX) or None, and at least one is a class;
// or the first category's field settings ask for the http-status mapping
// (then codes such as 404 count too). Such categories take their class
// colors (ClassColor).
func StatusCategories(cs []Category) bool {
	if len(cs) == 0 {
		return false
	}
	if s := cs[0].Settings; s.Mapping == "http-status" || s.Display == "status" {
		return true
	}
	seen := false
	for _, c := range cs {
		if c.Other || c.Label == "None" {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(c.Label))
		if len(v) != 3 || v[0] < '0' || v[0] > '9' || v[1:] != "xx" {
			return false
		}
		seen = true
	}
	return seen
}

// ClassColor is a status category's color, the same in every theme (#111):
// 2xx ok, 3xx info, 4xx warn, 5xx error, anything else slate.
func ClassColor(label string) render.Gradient {
	cl, _ := statusClass(label)
	switch cl {
	case "2xx":
		return render.Flat(render.StatusOK)
	case "3xx":
		return render.Flat(render.StatusInfo)
	case "4xx":
		return render.Flat(render.StatusWarn)
	case "5xx":
		return render.Flat(render.StatusError)
	}
	return render.Flat(render.Other)
}
