package azure

import (
	"math"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/connect/noise"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// ---------- deterministic noise ----------

var (
	seed   = noise.Seed
	u01    = noise.U01
	smooth = noise.Smooth
	mix    = noise.Mix
)

// daily is a day's cycle around 1: low at night, high mid-afternoon (UTC).
func daily(t time.Time) float64 {
	h := float64(t.UTC().Hour()) + float64(t.UTC().Minute())/60
	return 1 + 0.45*math.Sin(2*math.Pi*(h-8)/24)
}

// spike is a multiplier: now and then a 15-minute slot runs hot.
func spike(s uint64, t time.Time) float64 {
	slot := t.Unix() / (15 * 60)
	if u01(s^0x5b1e, slot) < 0.04 {
		return 1.8 + 1.5*u01(s^0x5b1f, slot)
	}
	return 1
}

// ---------- shapes ----------

// shape is what a value looks like.
type shape int

const (
	shapeCount        shape = iota // events per minute, daily cycle and spikes
	shapeBytes                     // bytes per minute
	shapePercent                   // 0–100
	shapeMs                        // latency in ms, a long tail
	shapeRatio                     // 0–1
	shapeAvailability              // 0–100, near 100 with rare dips
)

// metricShape picks a metric's shape from its name.
func metricShape(name string) shape {
	n := strings.ToLower(name)
	switch {
	case has(n, "availability", "uptime"):
		return shapeAvailability
	case has(n, "bytes", "size", "workingset", "bandwidth"):
		return shapeBytes
	case has(n, "percent", "pct", "cpu", "memory", "utilization", "dtu", "usage", "capacity"):
		return shapePercent
	case has(n, "latency", "duration", "responsetime", "time") || strings.HasSuffix(n, "ms"):
		return shapeMs
	case strings.HasSuffix(n, "ratio"):
		return shapeRatio
	}
	return shapeCount
}

// unit is the unit Azure Monitor would report for a shape.
func (s shape) unit() string {
	switch s {
	case shapeBytes:
		return "Bytes"
	case shapePercent, shapeAvailability:
		return "Percent"
	case shapeMs:
		return "MilliSeconds"
	case shapeRatio:
		return ""
	}
	return "Count"
}

func has(n string, subs ...string) bool {
	for _, s := range subs {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// rate is a shape's instantaneous value at t for seed s, scaled by share
// for counts and bytes.
func rate(sh shape, s uint64, t time.Time) float64 {
	t = t.Truncate(time.Minute)
	jitter := u01(s^0x717, t.Unix()/60) - 0.5
	switch sh {
	case shapeBytes:
		base := 2e5 + 4e6*u01(s, -1)
		return base * daily(t) * (1 + 0.2*smooth(s, t) + 0.1*jitter) * spike(s, t)
	case shapePercent:
		level := 25 + 40*u01(s, -1)
		v := level*(0.8+0.25*daily(t)) + 9*smooth(s, t) + 4*jitter
		if spike(s, t) > 1 {
			v += 22
		}
		return math.Max(1, math.Min(99, v))
	case shapeMs:
		base := 60 + 220*u01(s, -1)
		v := base * (0.85 + 0.15*daily(t)) * (1 + 0.2*smooth(s, t) + 0.1*jitter)
		if u := u01(s^0x7a11, t.Unix()/60); u > 0.96 { // the long tail
			v *= 1.5 + 30*(u-0.96)
		}
		return v * math.Sqrt(spike(s, t))
	case shapeRatio:
		return math.Max(0, math.Min(1, 0.92+0.04*smooth(s, t)+0.02*jitter-0.1*(spike(s, t)-1)))
	case shapeAvailability:
		v := 99.95 - 0.1*math.Abs(smooth(s, t)) - 0.05*math.Abs(jitter)
		if u := u01(s^0xa7a1, t.Unix()/60); u > 0.985 { // a failed test run
			v -= 5 + 40*(u-0.985)/0.015
		}
		if spike(s, t) > 1 {
			v -= 8
		}
		return math.Max(0, math.Min(100, v))
	}
	base := 40 + 400*u01(s, -1)
	return base * daily(t) * (1 + 0.18*smooth(s, t) + 0.12*jitter) * spike(s, t)
}

// bucket is a shape's value for the bucket [t, t+grain) under agg: counts
// and bytes add up over the bucket for sum and count, everything else is
// the mean (or the min or max) of samples across it.
func bucket(sh shape, s uint64, t time.Time, grain time.Duration, agg string, share float64) float64 {
	n := max(1, min(12, int(grain/time.Minute)))
	sum, lo, hi := 0.0, math.Inf(1), math.Inf(-1)
	for k := range n {
		v := rate(sh, s, t.Add(time.Duration(k)*grain/time.Duration(n)))
		sum += v
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	mean := sum / float64(n)
	adds := sh == shapeCount || sh == shapeBytes
	switch agg {
	case "max":
		mean = hi
	case "min":
		mean = lo
	case "avg":
	default: // sum, count
		if adds {
			mean *= math.Max(1, grain.Minutes())
		}
	}
	if adds {
		return math.Round(mean * share)
	}
	return mean
}

// ---------- splits ----------

// statusShares are the status classes and their share of traffic.
var statusShares = []float64{0.90, 0.05, 0.04, 0.01}

// availabilityTests are an availability test split's values (made up).
var availabilityTests = []string{"home page", "checkout api", "sign-in"}

// demoRegions are a region split's values.
var demoRegions = []string{"East US", "West Europe", "Southeast Asia"}

// splitValues are a split's values and each one's share of a count.
func splitValues(split string) ([]string, []float64) {
	n := strings.ToLower(split)
	switch {
	case has(n, "responsecode", "statuscode", "resultcode", "codecategory", "httpstatus", "status"):
		return []string{"2xx", "3xx", "4xx", "5xx"}, statusShares
	case has(n, "region", "location", "geo"):
		return demoRegions, []float64{0.5, 0.3, 0.2}
	case has(n, "availability", "testname"):
		return availabilityTests, []float64{0.4, 0.3, 0.3}
	}
	return []string{"a", "b", "c"}, []float64{0.5, 0.3, 0.2}
}

// ---------- metrics ----------

// demoMetrics is a metrics query's time series: a time field, then one number
// field per series (labeled with its split value), one bucket per grain
// from the window's start.
func demoMetrics(q demoQuery, w data.Window, now time.Time) frame.Frame {
	agg := q.Aggregation
	if agg == "" {
		agg = "sum"
	}
	sh := metricShape(q.Metric)
	base := seed(q.Resource, q.Workspace, q.Metric)
	times := grid(w)
	f := frame.Frame{
		Name:   q.Metric,
		Fields: []frame.Field{{Name: "time", Type: frame.Time, Values: times}},
		Meta:   frame.Meta{Type: frame.Series, Fetched: now, Grain: w.Grain},
	}
	values, shares := []string{""}, []float64{1}
	if q.Split != "" {
		values, shares = splitValues(q.Split)
	}
	for i, sv := range values {
		s := seed(q.Resource, q.Workspace, q.Metric, sv)
		if sv == "" {
			s = base
		}
		vals := make([]any, len(times))
		for k, t := range times {
			tm := t.(time.Time)
			if sh == shapeCount || sh == shapeBytes {
				// a share of the total, with its own wobble and spikes
				v := bucket(sh, base, tm, w.Grain, agg, shares[i])
				if sv != "" {
					v = math.Round(v * (1 + 0.15*smooth(s, tm)) * spike(s, tm))
				}
				vals[k] = v
				continue
			}
			vals[k] = bucket(sh, s, tm, w.Grain, agg, 1)
		}
		fl := frame.Field{Name: q.Metric, Type: frame.Number, Values: vals, Config: frame.FieldConfig{Unit: sh.unit(), Aggregation: agg}}
		if q.Split != "" {
			fl.Labels = map[string]string{q.Split: sv}
		}
		f.Fields = append(f.Fields, fl)
	}
	return f
}

// grid is the window's bucket start times: one per grain from w.Start,
// up to (not including) w.End.
func grid(w data.Window) []any {
	g := w.Grain
	if g <= 0 {
		g = time.Minute
	}
	var out []any
	for t := w.Start; t.Before(w.End); t = t.Add(g) {
		out = append(out, t)
	}
	return out
}
