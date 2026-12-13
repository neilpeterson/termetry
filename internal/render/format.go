package render

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Width is the display width of s in cells (one per rune; termetry only uses
// single-width glyphs).
func Width(s string) int { return len([]rune(s)) }

// Clip shortens s to n cells, ending with "…" when cut.
func Clip(s string, n int) string {
	rs := []rune(strings.ReplaceAll(s, "\n", " "))
	if n <= 0 {
		return ""
	}
	if len(rs) > n {
		if n == 1 {
			return "…"
		}
		return string(rs[:n-1]) + "…"
	}
	return string(rs)
}

// Num formats a count compactly: 1.23B, 4.56M, 7.8k, one decimal under
// 10 (4.5), two significant digits under 1 (0.13, 0.034), else a whole
// number.
func Num(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1e9:
		return fmt.Sprintf("%.2fB", v/1e9)
	case a >= 1e6:
		return fmt.Sprintf("%.2fM", v/1e6)
	case a >= 1e3:
		return fmt.Sprintf("%.1fk", v/1e3)
	case a > 0 && a < 1:
		return small(v)
	case a < 10 && v != math.Trunc(v):
		return fmt.Sprintf("%.1f", v)
	default:
		return fmt.Sprintf("%.0f", v)
	}
}

// small formats 0 < |v| < 1 to two significant digits, trailing zeros
// dropped: 0.13, 0.034, 0.5, 0.00042 (at most 6 decimals, so tinier is 0),
// so values that differ in the second digit never read the same (#251).
func small(v float64) string {
	d := min(6, max(1, 1-int(math.Floor(math.Log10(math.Abs(v))))))
	s := strconv.FormatFloat(v, 'f', d, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

// Axis is Num without trailing zeros (200k, 1.5M).
func Axis(v float64) string {
	s := Num(v)
	for _, suf := range []string{"k", "M", "B"} {
		s = strings.Replace(s, ".00"+suf, suf, 1)
		s = strings.Replace(s, ".0"+suf, suf, 1)
	}
	return s
}

// Units, as Azure Monitor reports them, normalized.
const (
	UnitCount       = "count"
	UnitBytes       = "bytes"
	UnitSeconds     = "seconds"
	UnitMs          = "ms"
	UnitPercent     = "percent"
	UnitRatio       = "ratio" // 0–1, shown as a percent
	UnitBytesPerSec = "bytes/s"
	UnitCountPerSec = "count/s"
)

// NormalizeUnit maps Azure's unit names (Count, MilliSeconds, …) and the
// dashboard file's `unit:` values to the constants above.
func NormalizeUnit(u string) string {
	switch strings.ToLower(strings.ReplaceAll(u, " ", "")) {
	case "milliseconds", "ms", "millisecond":
		return UnitMs
	case "seconds", "s", "second":
		return UnitSeconds
	case "percent", "%", "percentage":
		return UnitPercent
	case "ratio":
		return UnitRatio
	case "bytes", "byte", "b":
		return UnitBytes
	case "bytespersecond", "bytes/s", "b/s":
		return UnitBytesPerSec
	case "countpersecond", "count/s", "/s":
		return UnitCountPerSec
	default:
		return UnitCount
	}
}

// Value formats v in its unit: 182 ms, 1.2 s, 99.5%, 3.4 MB, 12k.
func Value(v float64, unit string) string {
	switch unit {
	case UnitMs:
		if math.Abs(v) >= 1000 {
			return trimZero(fmt.Sprintf("%.1f", v/1000)) + " s"
		}
		if a := math.Abs(v); a > 0 && a < 1 {
			return small(v) + " ms"
		}
		return fmt.Sprintf("%.0f ms", v)
	case UnitSeconds:
		if math.Abs(v) < 1 && v != 0 {
			return Value(v*1000, UnitMs)
		}
		return trimZero(fmt.Sprintf("%.1f", v)) + " s"
	case UnitPercent:
		if a := math.Abs(v); a > 0 && a < 1 {
			return small(v) + "%"
		}
		return trimZero(fmt.Sprintf("%.1f", v)) + "%"
	case UnitRatio:
		return Value(v*100, UnitPercent)
	case UnitBytes:
		return Bytes(v)
	case UnitBytesPerSec:
		return Bytes(v) + "/s"
	case UnitCountPerSec:
		return Num(v) + "/s"
	}
	return Num(v)
}

// ValueDecimals is Value with a fixed number of decimals (decimals < 0 is
// Value's automatic rules). The unit picks the scale as Value does (ms
// become s at 1000, bytes step by 1024, counts by k, M, B); decimals then
// sets the digits after the point, zeros kept: 99.50%, 1.20 s, 3 MB.
func ValueDecimals(v float64, unit string, decimals int) string {
	if decimals < 0 {
		return Value(v, unit)
	}
	f := func(x float64) string { return strconv.FormatFloat(x, 'f', decimals, 64) }
	switch unit {
	case UnitMs:
		if math.Abs(v) >= 1000 {
			return f(v/1000) + " s"
		}
		return f(v) + " ms"
	case UnitSeconds:
		if math.Abs(v) < 1 && v != 0 {
			return f(v*1000) + " ms"
		}
		return f(v) + " s"
	case UnitPercent:
		return f(v) + "%"
	case UnitRatio:
		return f(v*100) + "%"
	case UnitBytes:
		return bytesDecimals(v, f)
	case UnitBytesPerSec:
		return bytesDecimals(v, f) + "/s"
	case UnitCountPerSec:
		return numDecimals(v, f) + "/s"
	}
	return numDecimals(v, f)
}

// numDecimals is Num's compact scale with f's digits: 1.2346M, 7.8k, 12.00.
func numDecimals(v float64, f func(float64) string) string {
	a := math.Abs(v)
	switch {
	case a >= 1e9:
		return f(v/1e9) + "B"
	case a >= 1e6:
		return f(v/1e6) + "M"
	case a >= 1e3:
		return f(v/1e3) + "k"
	}
	return f(v)
}

// bytesDecimals is Bytes with f's digits.
func bytesDecimals(v float64, f func(float64) string) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for math.Abs(v) >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return f(v) + " " + units[i]
}

// axisWidth is the most columns a y-axis label takes (the line pane's yw).
const axisWidth = 6

// AxisLabels labels the ticks of a y-axis, ascending (#251). Every label shares one scale and one number of decimals, so the
// ticks read as distinct, evenly spaced values (0.04 0.08 0.12, never
// 0.1 0.1 0.1):
//   - decimals: the field's setting when it is 0 or more, else the fewest
//     that write the step (the smallest gap between ticks) exactly in the
//     scale (0.02 → 2, 50k → 0); a step that isn't round in it (a decimal
//     step in 1024-byte units) gets two significant digits (0.95MB);
//   - scale: as Azure and Grafana do, each label on its own takes the
//     largest of the unit's scales (a count's plain, k, M, B; bytes' B, KB,
//     MB…; ms or s) its value reaches, and an automatic choice of decimals
//     drops trailing zeros: 0 500 1k 1.5k 2k; 100% 95% 90%; 0.05 0.1 0.15.
//     When that doesn't fit axisWidth, one scale for every label: the
//     largest the top reaches that fits, else the shortest; a count axis
//     too small to fit plainly takes m, µ or n (50µ);
//   - zero is 0 with its unit (0, 0ms, 0%), never 0.00 or 0k.
func AxisLabels(ticks []float64, unit string, decimals int) []string {
	m, step := 0.0, math.Inf(1)
	for i, t := range ticks {
		m = math.Max(m, math.Abs(t))
		if i > 0 && t-ticks[i-1] > 0 {
			step = math.Min(step, t-ticks[i-1])
		}
	}
	if math.IsInf(step, 1) {
		step = m
	}
	suf := axisSuffix(unit)
	cands := []axisScale{{mul: 1, div: 1, suf: suf, plain: true}}
	var tiny []axisScale
	switch unit {
	case UnitRatio:
		cands[0].mul = 100
	case UnitMs:
		cands = append(cands, axisScale{mul: 1, div: 1000, suf: "s", plain: true})
	case UnitSeconds:
		cands = append(cands, axisScale{mul: 1000, div: 1, suf: "ms", plain: true})
	case UnitBytes, UnitBytesPerSec:
		div := 1.0
		for _, u := range []string{"KB", "MB", "GB", "TB"} {
			div *= 1024
			cands = append(cands, axisScale{mul: 1, div: div, suf: u + strings.TrimPrefix(suf, "B"), plain: true})
		}
	case UnitPercent:
	default:
		cands[0].plain = false
		for _, p := range []axisScale{{div: 1e3, suf: "k"}, {div: 1e6, suf: "M"}, {div: 1e9, suf: "B"}} {
			cands = append(cands, axisScale{mul: 1, div: p.div, suf: p.suf + suf})
		}
		for _, p := range []axisScale{{div: 1e-3, suf: "m"}, {div: 1e-6, suf: "µ"}, {div: 1e-9, suf: "n"}} {
			tiny = append(tiny, axisScale{mul: 1, div: p.div, suf: p.suf + suf})
		}
	}
	if l := perLabel(ticks, step, decimals, cands); maxWidth(l) <= axisWidth {
		return l
	}
	var best []string
	bestW, bestMag := 0, 0.0
	try := func(c axisScale) {
		mag := c.div / c.mul              // what one of the scale's units is worth
		if c.div > 1 && m*c.mul < c.div { // never 0.25k: a scale's unit fits the top
			return
		}
		l, _ := c.labels(ticks, step, decimals)
		w := maxWidth(l)
		reached := m >= mag
		switch {
		case best == nil:
		case w <= axisWidth && bestW > axisWidth: // fitting beats not fitting
		case w > axisWidth && bestW > axisWidth && w < bestW: // neither fits: the shorter
		case w <= axisWidth && bestW <= axisWidth && reached && mag > bestMag: // both fit: the larger the top reaches
		default:
			return
		}
		best, bestW, bestMag = l, w, mag
	}
	for _, c := range cands {
		try(c)
	}
	if bestW > axisWidth && m > 0 && m < 1 {
		best = nil
		for _, c := range tiny {
			if c.div <= m || c == tiny[len(tiny)-1] {
				try(c)
				break
			}
		}
	}
	return best
}

// perLabel writes each tick in the largest scale its own value reaches,
// with the decimals that write the step in that scale; automatic decimals
// drop trailing zeros (1.0k is 1k), as Azure and Grafana label axes.
func perLabel(ticks []float64, step float64, decimals int, cands []axisScale) []string {
	out := make([]string, len(ticks))
	for k, t := range ticks {
		c := cands[0]
		for _, o := range cands[1:] {
			if math.Abs(t)*o.mul >= o.div && o.div/o.mul > c.div/c.mul {
				c = o
			}
		}
		l, _ := c.labels([]float64{t}, step, decimals)
		s := l[0]
		if decimals < 0 {
			num := strings.TrimSuffix(s, c.suf)
			if strings.Contains(num, ".") {
				num = strings.TrimRight(strings.TrimRight(num, "0"), ".")
			}
			s = num + c.suf
			if num == "0" && !c.plain {
				s = "0"
			}
		}
		out[k] = s
	}
	return out
}

// axisScale is one way to write an axis: values × mul / div, then suf.
// plain: suf is a unit, kept on 0 (0ms); else a multiplier (k), dropped.
type axisScale struct {
	mul, div float64
	suf      string
	plain    bool
}

func (c axisScale) labels(ticks []float64, step float64, decimals int) ([]string, int) {
	s := step * c.mul / c.div
	d := decimals
	if d < 0 {
		d = stepDecimals(s)
	}
	out := make([]string, len(ticks))
	for k, t := range ticks {
		v := t * c.mul / c.div
		if math.Abs(v) <= math.Abs(s)*1e-6 {
			out[k] = "0"
			if c.plain {
				out[k] += c.suf
			}
			continue
		}
		out[k] = strconv.FormatFloat(v, 'f', d, 64) + c.suf
	}
	return out, d
}

func maxWidth(ss []string) int {
	w := 0
	for _, s := range ss {
		w = max(w, Width(s))
	}
	return w
}

// axisSuffix is the unit a y-axis label ends with before scaling.
func axisSuffix(unit string) string {
	switch unit {
	case UnitMs:
		return "ms"
	case UnitSeconds:
		return "s"
	case UnitPercent, UnitRatio:
		return "%"
	case UnitBytes:
		return "B"
	case UnitBytesPerSec:
		return "B/s"
	case UnitCountPerSec:
		return "/s"
	}
	return ""
}

// stepDecimals is how many decimals label a tick step: the fewest that
// write it exactly (0.25 → 2, 0.02 → 2, 50 → 0), else (a step that isn't
// round, such as a decimal step in 1024-byte units) two significant digits
// (0.9537 → 2, 976.5625 → 1). At most 6.
func stepDecimals(step float64) int {
	step = math.Abs(step)
	if step == 0 || math.IsNaN(step) || math.IsInf(step, 0) {
		return 0
	}
	apart := min(6, max(0, int(math.Ceil(-math.Log10(step)-1e-9))))
	for d := 0; d <= apart+1 && d <= 6; d++ {
		x := step * math.Pow(10, float64(d))
		if math.Abs(x-math.Round(x)) < 1e-6*math.Max(1, x) {
			return d
		}
	}
	return min(6, apart+1)
}

// AxisValue is Value for axis labels (shorter: no space before the unit).
func AxisValue(v float64, unit string) string {
	switch unit {
	case UnitCount, "":
		return Axis(v)
	case UnitCountPerSec:
		return Axis(v) + "/s"
	}
	return strings.ReplaceAll(Value(v, unit), " ", "")
}

// Bytes formats a byte count with binary multiples.
func Bytes(v float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for math.Abs(v) >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", v)
	}
	return trimZero(fmt.Sprintf("%.1f", v)) + " " + units[i]
}

func trimZero(s string) string { return strings.TrimSuffix(s, ".0") }

// Grain formats a bucket size: 5m, 1h, 1d.
func Grain(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default: // the demo's streaming 15m (data.StreamGrain)
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}

// dur formats a span: 12m, 3.5h, 2.0d.
func dur(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%.1fd", d.Hours()/24)
	case d >= 2*time.Hour:
		return fmt.Sprintf("%.1fh", d.Hours())
	default:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
}

// Window formats a time window in local time with its length.
func Window(a, b time.Time) string {
	a, b = a.Local(), b.Local()
	l := "3:04 PM"
	if b.Sub(a) > 20*time.Hour {
		l = "Jan 2 3:04 PM"
	}
	return a.Format(l) + " → " + b.Format(l) + "  (" + dur(b.Sub(a)) + ")"
}

// NiceZero returns a 0-based axis with 4 round steps covering mx, like
// Azure: the top is at least 2% above the max.
func NiceZero(mx float64) (top, step float64) {
	if mx <= 0 {
		return 4, 1
	}
	step = niceStep(mx * 1.02 / 4)
	return 4 * step, step
}

// NiceRange returns an axis [lo, lo+4*step] with round steps that fits
// [mn, mx], for averages of latency and percentages; percent axes stay
// within 0..100.
func NiceRange(mn, mx float64, percent bool) (lo, step float64) {
	if mx <= mn {
		mx = mn + math.Max(1, math.Abs(mn)*0.1)
	}
	pad := (mx - mn) * 0.05
	mn, mx = mn-pad, mx+pad
	if percent && mx > 100 {
		// the padding never carries a percent axis past 100 (#142): a 99%
		// peak would otherwise need a step of 50 and a 0–200% axis
		mx = math.Max(100, mx-pad)
	}
	if mn < 0 && (percent || mn+pad >= 0) {
		mn = 0
	}
	for _, try := range []float64{1, 1.5, 2, 3} {
		step = niceStep((mx - mn) / 4 * try)
		lo = math.Floor(mn/step) * step
		if lo+4*step >= mx {
			break
		}
	}
	if percent && lo+4*step > 100 {
		lo = math.Max(0, 100-4*step)
	}
	return lo, step
}

// BinaryNice runs nice (NiceZero or NiceRange's bounds) on byte values in
// the 1024 multiple their largest magnitude is written in, so a byte axis
// steps by round KB, MB or GB (1 MB, 2 MB…) rather than by round numbers
// of bytes, which read as 0.95 MB, 1.9 MB.
func BinaryNice(mn, mx float64, nice func(mn, mx float64) (a, b float64)) (float64, float64) {
	f, m := 1.0, math.Max(math.Abs(mn), math.Abs(mx))
	for m/f >= 1024 && f < 1<<40 {
		f *= 1024
	}
	a, b := nice(mn/f, mx/f)
	return a * f, b * f
}

// niceStep rounds x up to 1, 2, 2.5 or 5 × a power of ten.
func niceStep(x float64) float64 {
	if x <= 0 {
		return 1
	}
	mag := math.Pow(10, math.Floor(math.Log10(x)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= x*0.9999 {
			return m * mag
		}
	}
	return 10 * mag
}
