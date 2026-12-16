package prometheus

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/noise"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

var _ connect.Demoer = (*Connector)(nil)

// Demo answers a range or instant query with a made-up Kubernetes
// cluster's series (demoFrames), and its incident from s.Incident (#358).
func (*Connector) Demo(q connect.Query, w data.Window, s connect.DemoState) ([]frame.Frame, error) {
	return demoFrames(q.Fields, w, s.Now, s.Incident)
}

// DemoDescribe describes a query as a connection would, without a
// connection name.
func (*Connector) DemoDescribe(q connect.Query) connect.Description {
	return describe("", q.Fields)
}

// byClause is the labels an expression groups by: "sum by (a, b) (…)" or
// "… by (a, b)".
var byClause = regexp.MustCompile(`\bby\s*\(([^)]*)\)`)

// demoValues are made-up values for a label, by its name.
var demoValues = map[string][]string{
	"namespace":     {"web", "checkout", "payments", "kube-system", "monitoring", "ingress-nginx"},
	"pod":           {"web-frontend-7d9f8-x2kqp", "checkout-api-84bd6-tn5rc", "payments-api-5c6b9-q8wfn", "coredns-6799f-8hxnq", "prometheus-0", "ingress-nginx-controller-kc7xg"},
	"node":          {"aks-system-0", "aks-system-1", "aks-user-0", "aks-user-1", "aks-user-2", "aks-user-3"},
	"container":     {"api", "worker", "sidecar"},
	"job":           {"kubelet", "cadvisor", "kube-state-metrics"},
	"code":          {"200", "201", "304", "404", "500"},
	"status":        {"200", "201", "304", "404", "500"},
	"service":       {"checkout", "cart", "search"},
	"phase":         {"Running", "Pending", "Succeeded", "Failed"},
	"le":            {"0.05", "0.1", "0.15", "0.2", "0.25", "0.3", "0.35", "0.4", "0.45", "0.5"},
	"zone":          {"eastus-1", "eastus-2", "eastus-3"},
	"instance_type": {"Standard_D4s_v5", "Standard_D8s_v5"},
}

// demoPods and demoNodes are a made-up cluster: a query grouped by their
// labels gets rows that belong together (a pod's own namespace and node).
var demoPods = []map[string]string{
	{"namespace": "web", "pod": "web-frontend-7d9f8-x2kqp", "node": "aks-user-0", "container": "frontend"},
	{"namespace": "web", "pod": "web-frontend-7d9f8-m4tz7", "node": "aks-user-1", "container": "frontend"},
	{"namespace": "checkout", "pod": "checkout-api-84bd6-tn5rc", "node": "aks-user-1", "container": "api"},
	{"namespace": "checkout", "pod": "cart-service-59cc7-zl9vd", "node": "aks-user-2", "container": "cart"},
	{"namespace": "payments", "pod": "payments-api-5c6b9-q8wfn", "node": "aks-user-0", "container": "api"},
	{"namespace": "payments", "pod": "payments-worker-6f7d4-h2jsl", "node": "aks-user-2", "container": "worker"},
	{"namespace": "kube-system", "pod": "coredns-6799f-8hxnq", "node": "aks-system-0", "container": "coredns"},
	{"namespace": "kube-system", "pod": "metrics-server-7b4c8-p6dqw", "node": "aks-system-1", "container": "metrics-server"},
	{"namespace": "monitoring", "pod": "prometheus-0", "node": "aks-system-1", "container": "prometheus"},
	{"namespace": "ingress-nginx", "pod": "ingress-nginx-controller-kc7xg", "node": "aks-system-0", "container": "controller"},
}

var demoNodes = []map[string]string{
	{"node": "aks-system-0", "agentpool": "system", "zone": "eastus-1", "instance_type": "Standard_D4s_v5"},
	{"node": "aks-system-1", "agentpool": "system", "zone": "eastus-2", "instance_type": "Standard_D4s_v5"},
	{"node": "aks-system-2", "agentpool": "system", "zone": "eastus-3", "instance_type": "Standard_D4s_v5"},
	{"node": "aks-user-0", "agentpool": "user", "zone": "eastus-1", "instance_type": "Standard_D8s_v5"},
	{"node": "aks-user-1", "agentpool": "user", "zone": "eastus-2", "instance_type": "Standard_D8s_v5"},
	{"node": "aks-user-2", "agentpool": "user", "zone": "eastus-3", "instance_type": "Standard_D8s_v5"},
	{"node": "aks-user-3", "agentpool": "user", "zone": "eastus-1", "instance_type": "Standard_D8s_v5"},
	{"node": "aks-user-4", "agentpool": "user", "zone": "eastus-2", "instance_type": "Standard_D8s_v5"},
	{"node": "aks-gpu-0", "agentpool": "gpu", "zone": "eastus-1", "instance_type": "Standard_NC6s_v3"},
	{"node": "aks-gpu-1", "agentpool": "gpu", "zone": "eastus-3", "instance_type": "Standard_NC6s_v3"},
}

// maxDemoSeries is the most series a demo query answers.
const maxDemoSeries = 10

// labelSets are the series a query grouped by labels answers: rows of
// the made-up cluster when it has every label, else every combination of
// made-up values.
func labelSets(labels []string) []map[string]string {
	if len(labels) == 0 {
		return []map[string]string{{}}
	}
	for _, table := range [][]map[string]string{demoPods, demoNodes} {
		if !hasAll(table[0], labels) {
			continue
		}
		var out []map[string]string
		seen := map[string]bool{}
		for _, row := range table {
			s := map[string]string{}
			for _, l := range labels {
				s[l] = row[l]
			}
			if k := labelText(s); !seen[k] {
				seen[k] = true
				out = append(out, s)
			}
		}
		return out
	}
	sets := []map[string]string{{}}
	for _, l := range labels {
		vals := demoValues[l]
		if vals == nil {
			vals = []string{l + "-a", l + "-b", l + "-c"}
		}
		var next []map[string]string
		for _, s := range sets {
			for _, val := range vals {
				c := map[string]string{l: val}
				for k, x := range s {
					c[k] = x
				}
				next = append(next, c)
			}
		}
		sets = next
		if len(sets) > maxDemoSeries {
			sets = sets[:maxDemoSeries]
		}
	}
	return sets
}

func hasAll(row map[string]string, labels []string) bool {
	for _, l := range labels {
		if _, ok := row[l]; !ok {
			return false
		}
	}
	return true
}

// demoShape is how a made-up series reads, from what the query asks for.
type demoShape struct {
	base   float64 // the series' level
	wobble float64 // how far it drifts, as a share of base
	whole  bool    // counts of things: whole numbers
	bucket float64 // a latency bucket's upper bound (0 = not one)
	lo, hi float64 // clamped to (hi 0 = no clamp)
	hitTo  float64 // its level during the incident (0 = untouched)
}

// severity is how far into the demo's incident t is, 0 to 1: a bad
// checkout deploy that ramps up over 10s, holds for 3 minutes and recovers
// over a minute, every 6 minutes from inc. Zero inc: no incident.
func severity(inc, t time.Time) float64 {
	if inc.IsZero() || t.Before(inc) {
		return 0
	}
	d := t.Sub(inc) % (6 * time.Minute)
	ramp := func(x float64) float64 { x = math.Max(0, math.Min(1, x)); return x * x * (3 - 2*x) }
	switch {
	case d < 10*time.Second:
		return ramp(d.Seconds() / 10)
	case d < 3*time.Minute+10*time.Second:
		return 1
	default:
		return ramp(1 - (d-3*time.Minute-10*time.Second).Seconds()/60)
	}
}

// incident sets where a series goes during the incident: checkout's CPU,
// memory and restarts climb, 500s surge, latency doubles, the cluster's
// CPU and checkout's node run hot.
func (d demoShape) incident(q string, s map[string]string) demoShape {
	checkout := s["namespace"] == "checkout" || strings.HasPrefix(s["pod"], "checkout-api")
	switch {
	case strings.Contains(q, "100 *") || strings.Contains(q, "100*"):
		if strings.Contains(q, "node_cpu") && s["node"] == "aks-user-1" {
			d.hitTo = 97
		} else if strings.Contains(q, "cpu") && len(s) == 0 {
			d.hitTo = 93
		}
	case strings.Contains(q, "http_requests") || s["code"] != "":
		switch s["code"] {
		case "500":
			d.hitTo = 140
		case "200":
			d.hitTo = 0.75 * d.base
		}
	case strings.Contains(q, "restarts"):
		if strings.HasPrefix(s["pod"], "checkout-api") {
			d.hitTo = d.base + 9
		}
	case strings.Contains(q, "kube_pod_status_phase"):
		if s["phase"] == "Running" || s["phase"] == "" {
			d.hitTo = d.base - 6
		}
	case strings.Contains(q, "cpu"):
		if checkout {
			d.hitTo = 3.7
		}
	case strings.Contains(q, "memory") || strings.Contains(q, "bytes"):
		if strings.HasPrefix(s["pod"], "checkout-api") {
			d.hitTo = 1.9 * (1 << 30)
		}
	}
	return d
}

// shapeOf picks a series' shape from the expression and its labels, so the
// demo reads like a real cluster: percentages in 0-100, CPU in cores,
// memory in bytes, request rates mostly 2xx, latency buckets peaked around
// 100ms, whole counts of nodes, pods and restarts.
func shapeOf(promql string, s map[string]string, seed uint64) demoShape {
	q := strings.ToLower(promql)
	u := noise.U01(seed, 7) // the series' own place in its range
	switch {
	case strings.Contains(q, "100 *") || strings.Contains(q, "100*"):
		return demoShape{base: 35 + 35*u, wobble: 0.3, lo: 1, hi: 99}
	case strings.Contains(q, "_bucket"):
		le, err := strconv.ParseFloat(s["le"], 64)
		if err != nil {
			return demoShape{base: 50, wobble: 0.25}
		}
		return demoShape{base: 400, wobble: 0.1, bucket: le}
	case strings.Contains(q, "http_requests") || s["code"] != "" || s["status"] != "":
		code := s["code"] + s["status"]
		rates := map[string]float64{"200": 420, "201": 60, "304": 35, "404": 14, "500": 3}
		r, ok := rates[code]
		if !ok {
			r = 50
		}
		return demoShape{base: r, wobble: 0.25}
	case strings.Contains(q, "restarts"):
		return demoShape{base: math.Floor(12 * u * u), wobble: 0.1, whole: true}
	case strings.Contains(q, "kube_node_status_condition"):
		return demoShape{base: 5, whole: true}
	case strings.Contains(q, "kube_pod_status_phase"):
		phases := map[string]float64{"Running": 118, "Pending": 3, "Succeeded": 14, "Failed": 1, "": 118}
		return demoShape{base: phases[s["phase"]], wobble: 0.04, whole: true}
	case strings.Contains(q, "cpu"):
		return demoShape{base: 0.3 + 2.5*u, wobble: 0.3}
	case strings.Contains(q, "memory") || strings.Contains(q, "bytes"):
		if s["pod"] != "" {
			return demoShape{base: (120 + 1400*u) * (1 << 20), wobble: 0.1}
		}
		return demoShape{base: (0.6 + 5*u) * (1 << 30), wobble: 0.1}
	}
	return demoShape{base: 1 + float64(seed%90), wobble: 0.3}
}

// at is a series' value at t: its level drifting slowly (about 20
// minutes), with a quicker swell and a little jitter per point, so a
// streaming demo moves every refresh. A function of the time only.
func (d demoShape) at(seed uint64, t time.Time, step time.Duration, sev float64) float64 {
	fast := noise.Smooth(seed^0x5bd1e995, time.Unix(t.Unix()*12, 0)) // a swell over about 100s
	jit := 2*noise.U01(seed, t.Unix()/int64(max(time.Second, step)/time.Second)) - 1
	base := d.base
	if d.bucket > 0 {
		// requests by latency: a peak that drifts between about 120 and
		// 300ms, with a long tail
		c := 0.21 + 0.09*noise.Smooth(noise.Seed("latency"), time.Unix(t.Unix()*3, 0)) + 0.22*sev
		z := (d.bucket - c) / 0.1
		base = d.base*math.Exp(-z*z/2) + 4
	}
	v := base * (1 + d.wobble*(0.75*noise.Smooth(seed, t)+0.2*fast+0.05*jit))
	if d.hitTo > 0 && sev > 0 {
		hit := d.hitTo * (1 + 0.04*fast + 0.02*jit)
		v += (hit - v) * sev
	}
	if d.whole {
		v = math.Round(v)
	} else {
		v = math.Round(v*100) / 100
	}
	if d.hi > 0 {
		v = math.Max(d.lo, math.Min(d.hi, v))
	}
	return math.Max(0, v)
}

// demoFrames are made-up frames for a prometheus query in w, for termetry
// demo: one series per value of the labels it groups by (rows of a
// made-up cluster for pod and node labels), shaped through the
// connector's own frames. Values depend only on the query and the time,
// never on the clock.
//
// inc starts the demo's incident (see severity); zero for none.
func demoFrames(fields json.RawMessage, w data.Window, now, inc time.Time) ([]frame.Frame, error) {
	v, err := readQuery(fields)
	if err != nil {
		return nil, err
	}
	var labels []string
	if m := byClause.FindStringSubmatch(v.PromQL); m != nil {
		for _, l := range strings.Split(m[1], ",") {
			if l = strings.TrimSpace(l); l != "" {
				labels = append(labels, l)
			}
		}
	}
	sets := labelSets(labels)
	if len(sets) > maxDemoSeries {
		sets = sets[:maxDemoSeries]
	}
	step := w.Grain
	if step <= 0 {
		step = time.Minute
	}
	start, end := w.Start.Truncate(step), w.End.Add(-time.Nanosecond).Truncate(step)
	ss := make([]series, len(sets))
	for i, s := range sets {
		seed := noise.Seed(v.PromQL, labelText(s))
		shape := shapeOf(v.PromQL, s, seed).incident(strings.ToLower(v.PromQL), s)
		ss[i].Metric = s
		at := func(t time.Time) sample { return sample{T: t, V: shape.at(seed, t, step, severity(inc, t))} }
		if v.Kind == "range" {
			for t := start; !t.After(end); t = t.Add(step) {
				ss[i].Values = append(ss[i].Values, at(t))
			}
		} else {
			ss[i].Value = at(w.End.Truncate(step))
		}
	}
	b, err := json.Marshal(ss)
	if err != nil {
		return nil, err
	}
	if v.Kind == "range" {
		return rangeFrames(result{Type: "matrix", Result: b}, v.Legend, start, end, step, now)
	}
	return instantFrames(result{Type: "vector", Result: b}, v.Legend, now)
}

// MarshalJSON writes a sample as the API does.
func (s sample) MarshalJSON() ([]byte, error) {
	val := "NaN"
	if f, ok := s.V.(float64); ok {
		val = fmt.Sprint(f)
	}
	return json.Marshal([]any{float64(s.T.UnixMilli()) / 1000, val})
}
