package connect

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

type thing struct {
	at   time.Time
	tags []string
	n    int
}

var t0 = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

var thingCols = []Column[thing]{
	Col("at", frame.Time, func(t thing) any { return t.at }),
	Col("n", frame.Number, func(t thing) any { return float64(t.n) }),
	Col("tags", frame.String, func(t thing) any { return strings.Join(t.tags, ", ") }),
}

// TestTable: the named columns in the order named, unknown and repeated
// names skipped, one row per item.
func TestTable(t *testing.T) {
	items := []thing{{at: t0, n: 1, tags: []string{"a"}}, {at: t0.Add(time.Minute), n: 2}}
	f := Table(thingCols, []string{"n", "nope", "at", "n"}, items)
	if f.Meta.Type != frame.Table || len(f.Fields) != 2 {
		t.Fatalf("want a table of 2 fields, got %v %d", f.Meta.Type, len(f.Fields))
	}
	if f.Fields[0].Name != "n" || f.Fields[0].Type != frame.Number || f.Fields[1].Name != "at" || f.Fields[1].Type != frame.Time {
		t.Errorf("fields: %+v", f.Fields)
	}
	if !reflect.DeepEqual(f.Fields[0].Values, []any{1.0, 2.0}) {
		t.Errorf("values: %v", f.Fields[0].Values)
	}
	if got := ColumnNames(thingCols); !reflect.DeepEqual(got, []string{"at", "n", "tags"}) {
		t.Errorf("names: %v", got)
	}
	if err := frame.Check(f); err != nil {
		t.Error(err)
	}
}

func rows(f frame.Frame) []string {
	var out []string
	for i := range f.Fields[0].Values {
		tm, _ := f.Fields[0].Time(i)
		r := tm.Format("15:04")
		for _, fl := range f.Fields[1:] {
			r += fmt.Sprint(" ", fl.Values[i])
		}
		out = append(out, r)
	}
	return out
}

// TestCount: items per bucket of the grain, by time then split; an item
// counts under each of its values; the zero time and times outside the
// window aren't counted; case folds only when asked, to the first spelling.
func TestCount(t *testing.T) {
	items := []thing{
		{at: t0.Add(7 * time.Minute), tags: []string{"Web"}},
		{at: t0.Add(6 * time.Minute), tags: []string{"web", "db"}},
		{at: t0.Add(1 * time.Minute), tags: []string{"db"}},
		{tags: []string{"db"}},                           // no time
		{at: t0.Add(time.Hour), tags: []string{"db"}},    // the window's end
		{at: t0.Add(-time.Second), tags: []string{"db"}}, // before it
	}
	w := data.Window{Start: t0, End: t0.Add(time.Hour), Grain: 5 * time.Minute}
	at := func(t thing) time.Time { return t.at }
	tags := func(t thing) []string { return t.tags }

	f := Count[thing]{At: at}.Frame(items, w)
	if got, want := rows(f), []string{"10:00 1", "10:05 2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("no split:\n got %v\nwant %v", got, want)
	}
	if f.Meta.Type != frame.SeriesLong || f.Meta.Grain != w.Grain || len(f.Fields) != 2 {
		t.Errorf("frame: %+v", f.Meta)
	}
	if c := f.Fields[1]; c.Name != "count" || c.Config.Unit != "count" || c.Config.Aggregation != "count" {
		t.Errorf("count field: %+v", c)
	}

	f = Count[thing]{At: at, Split: "tag", Values: tags}.Frame(items, w)
	if got, want := rows(f), []string{"10:00 db 1", "10:05 Web 1", "10:05 db 1", "10:05 web 1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("split:\n got %v\nwant %v", got, want)
	}
	if f.Fields[1].Name != "tag" || f.Fields[1].Type != frame.String {
		t.Errorf("split field: %+v", f.Fields[1])
	}

	f = Count[thing]{At: at, Split: "tag", Values: tags, FoldCase: true}.Frame(items, w)
	if got, want := rows(f), []string{"10:00 db 1", "10:05 Web 2", "10:05 db 1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("folded:\n got %v\nwant %v", got, want)
	}
	if err := frame.Check(f); err != nil {
		t.Error(err)
	}

	if f := (Count[thing]{At: at}).Frame(items, data.Window{Start: t0, End: t0.Add(time.Hour)}); f.Meta.Grain != time.Minute {
		t.Errorf("no grain counts per minute: %v", f.Meta.Grain)
	}
}
