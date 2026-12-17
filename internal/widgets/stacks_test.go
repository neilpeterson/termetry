package widgets

import (
	"reflect"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/frame"
)

// byTwo is summarize count() by Tenant, Environment.
func byTwo(rows ...[3]any) frame.Frame {
	t := frame.Field{Name: "Tenant", Type: frame.String}
	e := frame.Field{Name: "Environment", Type: frame.String}
	n := frame.Field{Name: "count_", Type: frame.Number}
	for _, r := range rows {
		t.Values, e.Values, n.Values = append(t.Values, r[0]), append(e.Values, r[1]), append(n.Values, r[2])
	}
	return frame.Frame{Meta: frame.Meta{Type: frame.Table}, Fields: []frame.Field{t, e, n}}
}

// TestReadStacksTwoText: the first text column gives the bars, the second
// the series (largest total first), the number the values; duplicates sum.
func TestReadStacksTwoText(t *testing.T) {
	st, err := ReadStacks([]frame.Frame{byTwo(
		[3]any{"contoso", "Production", 10.0},
		[3]any{"contoso", "Non-prod", 30.0},
		[3]any{"fabrikam", "Production", 5.0},
		[3]any{"contoso", "Non-prod", 2.0},
	)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Series, []string{"Non-prod", "Production"}) {
		t.Errorf("series %v", st.Series)
	}
	if len(st.Bars) != 2 || st.Bars[0].Label != "contoso" || st.Bars[0].Value != 42 || !reflect.DeepEqual(st.Bars[0].Parts, []float64{32, 10}) {
		t.Errorf("contoso %+v", st.Bars)
	}
	if !reflect.DeepEqual(st.Bars[1].Parts, []float64{0, 5}) {
		t.Errorf("fabrikam parts %v", st.Bars[1].Parts)
	}
}

// TestReadStacksNumberColumns: one text column, each number column a
// series named by its column.
func TestReadStacksNumberColumns(t *testing.T) {
	f := frame.Frame{Meta: frame.Meta{Type: frame.Table}, Fields: []frame.Field{
		{Name: "Tenant", Type: frame.String, Values: []any{"a", "b"}},
		{Name: "Prod", Type: frame.Number, Values: []any{1.0, 4.0}},
		{Name: "NonProd", Type: frame.Number, Values: []any{2.0, nil}},
	}}
	st, err := ReadStacks([]frame.Frame{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Series, []string{"Prod", "NonProd"}) || st.Bars[1].Value != 4 || !reflect.DeepEqual(st.Bars[1].Parts, []float64{4, 0}) {
		t.Errorf("%+v", st)
	}
}

// TestReadStacksSeries: a time series stacks per split value by field
// name, each reduced (sum totals).
func TestReadStacksSeries(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	num := func(name, region string, vs ...any) frame.Field {
		return frame.Field{Name: name, Type: frame.Number, Labels: map[string]string{"Region": region}, Values: vs, Config: frame.FieldConfig{Aggregation: "sum"}}
	}
	f := frame.Frame{Meta: frame.Meta{Type: frame.Series}, Fields: []frame.Field{
		{Name: "time", Type: frame.Time, Values: []any{t0, t0.Add(time.Minute)}},
		num("Requests", "east", 1.0, 2.0), num("Requests", "west", 4.0, 4.0),
		num("Errors", "east", 1.0, 0.0),
	}}
	st, err := ReadStacks([]frame.Frame{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Series, []string{"Requests", "Errors"}) || st.Bars[0].Label != "east" || !reflect.DeepEqual(st.Bars[0].Parts, []float64{3, 1}) || st.Bars[1].Value != 8 {
		t.Errorf("%+v", st)
	}
}

// TestReadStacksOther: series past the fifth sum into a last "other";
// status classes keep class order; negatives are refused.
func TestReadStacksOther(t *testing.T) {
	var rows [][3]any
	for i, s := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		rows = append(rows, [3]any{"x", s, float64(10 - i)})
	}
	st, _ := ReadStacks([]frame.Frame{byTwo(rows...)}, nil)
	if len(st.Series) != 6 || st.Series[5] != "other" || !st.OtherSeries || st.Bars[0].Parts[5] != 5+4 {
		t.Errorf("other: %v %v", st.Series, st.Bars[0].Parts)
	}
	st, _ = ReadStacks([]frame.Frame{byTwo([3]any{"x", "5xx", 1.0}, [3]any{"x", "2xx", 9.0}, [3]any{"x", "4xx", 3.0}, [3]any{"x", "3xx", 0.5})}, nil)
	if !reflect.DeepEqual(st.Series, []string{"2xx", "3xx", "4xx", "5xx"}) {
		t.Errorf("class order: %v", st.Series)
	}
	if _, err := ReadStacks([]frame.Frame{byTwo([3]any{"x", "a", -1.0})}, nil); err != ErrStackNegative {
		t.Errorf("negative: %v", err)
	}
}

// TestSortLimitStacks: sort by total; the rest summed series by series.
func TestSortLimitStacks(t *testing.T) {
	bs := []Stack{
		{Category: Category{Label: "a", Value: 3}, Parts: []float64{1, 2}},
		{Category: Category{Label: "b", Value: 9}, Parts: []float64{9, 0}},
		{Category: Category{Label: "c", Value: 4}, Parts: []float64{2, 2}},
		{Category: Category{Label: "d", Value: 1}, Parts: []float64{0, 1}},
	}
	SortStacks(bs, "value")
	out := LimitStacks(bs, 2)
	if len(out) != 3 || out[0].Label != "b" || out[1].Label != "c" || !out[2].Other || out[2].Value != 4 || !reflect.DeepEqual(out[2].Parts, []float64{1, 3}) {
		t.Errorf("%+v", out)
	}
}
