package render

import (
	"reflect"
	"strings"
	"testing"
)

// ticks are the five ticks of an axis from lo by step.
func ticks(lo, step float64) []float64 {
	out := make([]float64, 5)
	for k := range out {
		out[k] = lo + float64(k)*step
	}
	return out
}

// zeroBased is the 0-based axis NiceZero picks for mx.
func zeroBased(mx float64) []float64 {
	_, step := NiceZero(mx)
	return ticks(0, step)
}

// decimalsOf is how many digits follow the point in a label's number.
func decimalsOf(l string) int {
	i := strings.IndexByte(l, '.')
	if i < 0 {
		return 0
	}
	n := 0
	for _, r := range l[i+1:] {
		if r < '0' || r > '9' {
			break
		}
		n++
	}
	return n
}

// readable checks what every y-axis must be (#251): distinct labels, none
// wider than axisWidth, and no more decimals than the step needs (each
// label drops trailing zeros).
func readable(t *testing.T, name string, ls []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, l := range ls {
		if seen[l] {
			t.Errorf("%s: %q repeats: %q", name, l, ls)
		}
		seen[l] = true
		if Width(l) > axisWidth {
			t.Errorf("%s: %q is wider than %d: %q", name, l, axisWidth, ls)
		}
		if d := decimalsOf(l); d > 0 && strings.Contains(l, ".") && strings.HasSuffix(strings.TrimRightFunc(l, func(r rune) bool { return r < '0' || r > '9' }), "0") {
			t.Errorf("%s: %q keeps a trailing zero: %q", name, l, ls)
		}
	}
}

// TestAxisLabelsSmall (#251): a chart of 0.03–0.13 labels its axis with
// distinct values, 0-based or fitted, never 0.1 0.1 0.1 0.0.
func TestAxisLabelsSmall(t *testing.T) {
	want := []string{"0", "0.05", "0.1", "0.15", "0.2"}
	if got := AxisLabels(zeroBased(0.13), UnitCount, -1); !reflect.DeepEqual(got, want) {
		t.Errorf("0-based: got %q, want %q", got, want)
	}
	lo, step := NiceRange(0.03, 0.13, false)
	readable(t, "fitted", AxisLabels(ticks(lo, step), UnitCount, -1))
	if got := AxisLabels(ticks(0.02, 0.02), "", -1); !reflect.DeepEqual(got, []string{"0.02", "0.04", "0.06", "0.08", "0.1"}) {
		t.Errorf("0.02 steps: %q", got)
	}
}

// TestAxisLabelsWidth (#251): very small values and large ones with units
// read well within axisWidth, each label in the largest scale it reaches,
// each as short as it reads (0 500 1k 1.5k 2k).
func TestAxisLabelsWidth(t *testing.T) {
	bytes := func(mx float64) []float64 {
		_, step := BinaryNice(0, mx, func(_, mx float64) (float64, float64) { return NiceZero(mx) })
		return ticks(0, step)
	}
	for _, c := range []struct {
		name  string
		ticks []float64
		unit  string
		want  []string
	}{
		{"0.0004–0.0012", zeroBased(0.0012), UnitCount, []string{"0", "0.0005", "0.001", "0.0015", "0.002"}},
		{"0.00004–0.00012", zeroBased(0.00012), UnitCount, []string{"0", "50µ", "100µ", "150µ", "200µ"}},
		{"millions", zeroBased(3.5e6), UnitCount, []string{"0", "1M", "2M", "3M", "4M"}},
		{"millions/s", zeroBased(1.8e6), UnitCountPerSec, []string{"0", "500k/s", "1M/s", "1.5M/s", "2M/s"}},
		{"thousands", zeroBased(1800), UnitCount, []string{"0", "500", "1k", "1.5k", "2k"}},
		{"bytes, millions", bytes(3.5e6), UnitBytes, []string{"0B", "1MB", "2MB", "3MB", "4MB"}},
		{"bytes, decimal steps", zeroBased(3.5e6), UnitBytes, nil},
		{"ms, millions", zeroBased(3.2e6), UnitMs, []string{"0ms", "1000s", "2000s", "3000s", "4000s"}},
		{"ms to s", zeroBased(1800), UnitMs, []string{"0ms", "500ms", "1s", "1.5s", "2s"}},
		{"seconds, tiny", zeroBased(0.0004), UnitSeconds, []string{"0ms", "0.2ms", "0.4ms", "0.6ms", "0.8ms"}},
		{"percent, fitted", ticks(97.5, 0.5), UnitPercent, []string{"97.5%", "98%", "98.5%", "99%", "99.5%"}},
		{"ratio", zeroBased(0.9), UnitRatio, []string{"0%", "25%", "50%", "75%", "100%"}},
	} {
		got := AxisLabels(c.ticks, c.unit, -1)
		readable(t, c.name, got)
		if c.want != nil && !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestAxisLabelsDecimals (#251): a field's decimals setting wins over the
// automatic choice, in the automatic scale.
func TestAxisLabelsDecimals(t *testing.T) {
	for _, c := range []struct {
		ticks    []float64
		unit     string
		decimals int
		want     []string
	}{
		{zeroBased(0.13), UnitCount, 3, []string{"0", "0.050", "0.100", "0.150", "0.200"}},
		{zeroBased(0.13), UnitCount, 1, []string{"0", "0.1", "0.1", "0.2", "0.2"}},
		{zeroBased(3.5e6), UnitCount, 1, []string{"0", "1.0M", "2.0M", "3.0M", "4.0M"}},
		{zeroBased(180), UnitMs, 0, []string{"0ms", "50ms", "100ms", "150ms", "200ms"}},
	} {
		if got := AxisLabels(c.ticks, c.unit, c.decimals); !reflect.DeepEqual(got, c.want) {
			t.Errorf("decimals %d: got %q, want %q", c.decimals, got, c.want)
		}
	}
}

// TestSmallValues (#251): legend, tag and tooltip values under 1 keep two
// significant digits, so 0.03 and 0.13 never both read 0.1.
func TestSmallValues(t *testing.T) {
	for _, c := range []struct {
		v    float64
		unit string
		want string
	}{
		{0.13, UnitCount, "0.13"},
		{0.034, UnitCount, "0.034"},
		{0.1, UnitCount, "0.1"},
		{0.0004, UnitCount, "0.0004"},
		{-0.05, UnitCount, "-0.05"},
		{4.56, UnitCount, "4.6"},
		{0.0004, UnitSeconds, "0.4 ms"},
		{0.42, UnitSeconds, "420 ms"},
		{0.3, UnitMs, "0.3 ms"},
		{0.03, UnitPercent, "0.03%"},
		{0.0005, UnitRatio, "0.05%"},
		{0.13, UnitCountPerSec, "0.13/s"},
	} {
		if got := Value(c.v, c.unit); got != c.want {
			t.Errorf("Value(%v, %s) = %q, want %q", c.v, c.unit, got, c.want)
		}
	}
	if got := ValueDecimals(0.13, UnitCount, 1); got != "0.1" {
		t.Errorf("decimals 1 still wins: %q", got)
	}
}
