package demo

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

var now = time.Date(2026, 3, 10, 14, 7, 30, 0, time.UTC)

const res = "/subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>"

func conn() *Connection {
	c := New()
	c.Now = func() time.Time { return now }
	return c
}

func q(fields map[string]string) connect.Query {
	b, _ := json.Marshal(fields)
	return connect.Query{Fields: b}
}

func logsQ(kql string) connect.Query {
	return q(map[string]string{"kind": "logs", "resource": res, "kql": kql})
}

func fetch(t *testing.T, cq connect.Query, w data.Window) frame.Frame {
	t.Helper()
	fs, err := conn().Query(context.Background(), cq, w)
	if err != nil || len(fs) != 1 {
		t.Fatalf("query: %v %d frames", err, len(fs))
	}
	return fs[0]
}

func field(t *testing.T, f frame.Frame, name string) frame.Field {
	t.Helper()
	for _, fl := range f.Fields {
		if fl.Name == name {
			return fl
		}
	}
	t.Fatalf("no field %q in %v", name, names(f))
	return frame.Field{}
}

func names(f frame.Frame) []string {
	var out []string
	for _, fl := range f.Fields {
		out = append(out, fl.Name)
	}
	return out
}

func floats(t *testing.T, fl frame.Field) []float64 {
	t.Helper()
	var out []float64
	for i := range fl.Values {
		v, ok := fl.Float(i)
		if !ok {
			t.Fatalf("%s row %d: %v isn't a number", fl.Name, i, fl.Values[i])
		}
		out = append(out, v)
	}
	return out
}

// TestDeterministic: the same query, window and time give identical
// frames, whatever the order or how often it runs.
func TestDeterministic(t *testing.T) {
	w := data.PresetWindow("4h", now)
	qs := []connect.Query{
		q(map[string]string{"kind": "metrics", "resource": res, "metric": "Requests", "split": "GatewayResponseCodeCategory"}),
		logsQ("AzureDiagnostics | project TimeGenerated, url_s, responseCode_d, DurationMs"),
		logsQ("AppRequests | summarize count() by bin(TimeGenerated, _grain), ResultCode"),
	}
	for _, cq := range qs {
		a, b := fetch(t, cq, w), fetch(t, cq, w)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: two fetches differ", cq.Fields)
		}
	}
}

// TestPreviousWindow: values are a function of the bucket, so the window
// before this one agrees wherever the two overlap, and a refresh a minute
// later keeps every bucket it shares.
func TestPreviousWindow(t *testing.T) {
	cq := q(map[string]string{"kind": "metrics", "resource": res, "metric": "Requests"})
	w := data.PresetWindow("1h", now)
	prev := data.Window{Start: w.Start.Add(-30 * time.Minute), End: w.End.Add(-30 * time.Minute), Grain: w.Grain, Key: "prev"}
	a, b := fetch(t, cq, w), fetch(t, cq, prev)
	at := map[time.Time]float64{}
	for i := range a.Fields[0].Values {
		tm, _ := a.Fields[0].Time(i)
		at[tm], _ = a.Fields[1].Float(i)
	}
	shared := 0
	for i := range b.Fields[0].Values {
		tm, _ := b.Fields[0].Time(i)
		v, _ := b.Fields[1].Float(i)
		if x, ok := at[tm]; ok {
			shared++
			if x != v {
				t.Errorf("%s: %v in one window, %v in the other", tm, x, v)
			}
		}
	}
	if shared != 30 {
		t.Errorf("%d shared buckets, want 30", shared)
	}
}

func TestMetricsNoSplit(t *testing.T) {
	w := data.PresetWindow("4h", now)
	f := fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": "RequestCount", "aggregation": "sum"}), w)
	if len(f.Fields) != 2 || f.Fields[0].Type != frame.Time || f.Meta.Grain != w.Grain || !f.Meta.Fetched.Equal(now) {
		t.Fatalf("shape %v grain %v", names(f), f.Meta.Grain)
	}
	if f.Len() != 49 { // 10:05 (the 5m boundary before 10:07) to 14:07
		t.Errorf("%d buckets, want 49 (4h at 5m, from a grain boundary)", f.Len())
	}
	v := f.Fields[1]
	if v.Config.Unit != "Count" || v.Config.Aggregation != "sum" || v.Labels != nil {
		t.Errorf("field %+v", v)
	}
	for _, x := range floats(t, v) {
		if x <= 0 || x != float64(int64(x)) {
			t.Fatalf("a count should be a positive whole number: %v", x)
		}
	}
	// a sum scales with the grain: a 1h window at 1m adds up to about a
	// fifth of the same hour at 5m buckets
	w1 := data.PresetWindow("1h", now)
	if one, five := floats(t, fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": "RequestCount"}), w1).Fields[1])[0], floats(t, v)[40]; five < 2*one {
		t.Errorf("5m bucket %v vs 1m bucket %v", five, one)
	}
}

func TestMetricsSplit(t *testing.T) {
	w := data.PresetWindow("1d", now)
	f := fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": "Requests", "split": "GatewayResponseCodeCategory"}), w)
	if len(f.Fields) != 5 {
		t.Fatalf("fields %v", names(f))
	}
	totals := map[string]float64{}
	all := 0.0
	for _, fl := range f.Fields[1:] {
		for _, x := range floats(t, fl) {
			totals[fl.Labels["GatewayResponseCodeCategory"]] += x
			all += x
		}
	}
	for cls, want := range map[string]float64{"2xx": 0.90, "3xx": 0.05, "4xx": 0.04, "5xx": 0.01} {
		if got := totals[cls] / all; got < want*0.6 || got > want*1.4 {
			t.Errorf("%s share %.3f, want about %.2f", cls, got, want)
		}
	}
	r := fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": "Requests", "split": "Region"}), w)
	if l := r.Fields[1].Labels["Region"]; l != "East US" {
		t.Errorf("region split %q", l)
	}
	o := fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": "Requests", "split": "ApiId"}), w)
	if l := o.Fields[3].Labels["ApiId"]; l != "c" {
		t.Errorf("other split %q", l)
	}
}

func TestMetricShapes(t *testing.T) {
	w := data.PresetWindow("7d", now)
	for metric, want := range map[string][3]float64{ // unit index, lo, hi
		"Percentage CPU":      {0, 0, 100},
		"memoryPercent":       {0, 0, 100},
		"TotalRequestLatency": {1, 10, 1e5},
		"BytesSent":           {2, 1, 1e13},
	} {
		f := fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": metric, "aggregation": "avg"}), w)
		unit := []string{"Percent", "MilliSeconds", "Bytes"}[int(want[0])]
		if f.Fields[1].Config.Unit != unit {
			t.Errorf("%s: unit %q, want %q", metric, f.Fields[1].Config.Unit, unit)
		}
		for _, x := range floats(t, f.Fields[1]) {
			if x < want[1] || x > want[2] {
				t.Errorf("%s: %v outside [%v, %v]", metric, x, want[1], want[2])
				break
			}
		}
	}
}

// TestLogsRows: project columns get values by name: times in the window,
// newest first, durations (a meter in a table), bytes, ratios and codes.
func TestLogsRows(t *testing.T) {
	w := data.PresetWindow("4h", now)
	f := fetch(t, logsQ("AzureDiagnostics\n| where TimeGenerated > ago(1h)\n| project TimeGenerated, url_s, responseCode_d, DurationMs, BytesSent = responseSize_d, hitRatio, method_s\n| sort by TimeGenerated desc"), w)
	if got := strings.Join(names(f), ","); got != "TimeGenerated,url_s,responseCode_d,DurationMs,BytesSent,hitRatio,method_s" {
		t.Fatalf("columns %s", got)
	}
	if f.Len() != defaultRows {
		t.Errorf("%d rows", f.Len())
	}
	ts := field(t, f, "TimeGenerated")
	prev := w.End.Add(time.Second)
	for i := range ts.Values {
		tm, ok := ts.Time(i)
		if !ok || tm.After(prev) || tm.Before(w.Start) || tm.After(w.End) {
			t.Fatalf("row %d time %v", i, ts.Values[i])
		}
		prev = tm
	}
	if u := field(t, f, "url_s"); u.Type != frame.String || !strings.HasPrefix(u.Values[0].(string), "https://") {
		t.Errorf("url %v", u.Values[0])
	}
	codes := map[float64]int{}
	for _, c := range floats(t, field(t, f, "responseCode_d")) {
		codes[c]++
	}
	if codes[200] < 25 {
		t.Errorf("codes %v: mostly 200s expected", codes)
	}
	if m := field(t, f, "method_s"); m.Type != frame.String || m.Values[0] == "" {
		t.Errorf("method %v", m.Values)
	}
	// a renamed column follows what it came from
	a := fetch(t, logsQ("AzureDiagnostics | project status = httpStatusCode_d, OperationName"), w)
	if s := field(t, a, "status"); s.Type != frame.Number || s.Values[0] == nil {
		t.Errorf("status = httpStatusCode_d: %+v", s.Values[:3])
	}
	if op := field(t, a, "OperationName"); !strings.Contains(op.Values[0].(string), "/") {
		t.Errorf("OperationName: %v", op.Values[0])
	}
}

// TestDurationColumn: a duration column is milliseconds with a long tail,
// which a table draws as a meter.
func TestDurationColumn(t *testing.T) {
	f := fetch(t, logsQ("AppRequests | project TimeGenerated, DurationMs"), data.PresetWindow("4h", now))
	ds := floats(t, field(t, f, "DurationMs"))
	lo, hi, sum := ds[0], ds[0], 0.0
	for _, d := range ds {
		lo, hi, sum = min(lo, d), max(hi, d), sum+d
	}
	if lo < 0 || hi < 2*sum/float64(len(ds)) {
		t.Errorf("durations %v…%v (mean %v): want a long tail", lo, hi, sum/float64(len(ds)))
	}
}

func TestBytesColumn(t *testing.T) {
	f := fetch(t, logsQ("AzureDiagnostics | project TimeGenerated, responseSize_d, BytesReceived"), data.PresetWindow("4h", now))
	for _, c := range []string{"responseSize_d", "BytesReceived"} {
		for _, b := range floats(t, field(t, f, c)) {
			if b < 100 || b > 1e7 || b != float64(int64(b)) {
				t.Fatalf("%s: %v isn't a byte count", c, b)
			}
		}
	}
}

func TestRatioColumn(t *testing.T) {
	w := data.PresetWindow("4h", now)
	f := fetch(t, logsQ("AzureDiagnostics | project TimeGenerated, cacheHitRatio, successRate"), w)
	s := fetch(t, logsQ("AppRequests | summarize successRate = avg(toint(Success)) by bin(TimeGenerated, _grain)"), w)
	for _, fl := range []frame.Field{field(t, f, "cacheHitRatio"), field(t, f, "successRate"), field(t, s, "successRate")} {
		for _, r := range floats(t, fl) {
			if r < 0 || r > 1 {
				t.Fatalf("%s: %v isn't a ratio", fl.Name, r)
			}
		}
	}
}

// TestSummaryOneRow: summarize with no by gives one row.
func TestSummaryOneRow(t *testing.T) {
	f := fetch(t, logsQ("AppRequests | summarize requests = count(), avg(DurationMs), p95 = percentile(DurationMs, 95), sum(BytesSent)"), data.PresetWindow("1d", now))
	if f.Len() != 1 || strings.Join(names(f), ",") != "requests,avg_DurationMs,p95,sum_BytesSent" {
		t.Fatalf("%d rows %v", f.Len(), names(f))
	}
	avg, _ := field(t, f, "avg_DurationMs").Float(0)
	p95, _ := field(t, f, "p95").Float(0)
	if n, _ := field(t, f, "requests").Float(0); n < 1000 || avg <= 0 || p95 <= avg {
		t.Errorf("requests %v avg %v p95 %v", n, avg, p95)
	}
	c := fetch(t, logsQ("AppRequests | count"), data.PresetWindow("1d", now))
	if c.Len() != 1 || c.Fields[0].Name != "Count" {
		t.Errorf("count: %v", names(c))
	}
}

// TestSummarizeBy: one row per category, biggest first.
func TestSummarizeBy(t *testing.T) {
	f := fetch(t, logsQ("AzureDiagnostics | summarize count() by responseCode_d"), data.PresetWindow("4h", now))
	if f.Len() != 4 || strings.Join(names(f), ",") != "responseCode_d,count_" {
		t.Fatalf("%d rows %v", f.Len(), names(f))
	}
	if c, _ := f.Fields[0].Float(0); c != 200 {
		t.Errorf("first row %v, want 200 (the most)", c)
	}
	counts := floats(t, f.Fields[1])
	for i := 1; i < len(counts); i++ {
		if counts[i] > counts[i-1] {
			t.Errorf("not sorted: %v", counts)
		}
	}
	o := fetch(t, logsQ("AppRequests | summarize n = count(), p95 = percentile(DurationMs, 95) by OperationName | top 3 by p95 asc"), data.PresetWindow("4h", now))
	if o.Len() != 3 || o.Fields[0].Type != frame.String || !strings.Contains(o.Fields[0].Values[0].(string), " /") {
		t.Errorf("operations: %d rows %v", o.Len(), o.Fields[0].Values)
	}
	if p := floats(t, field(t, o, "p95")); p[0] > p[1] || p[1] > p[2] {
		t.Errorf("top 3 by p95 asc: %v", p)
	}
	r := fetch(t, logsQ("AppRequests | summarize n = count(), avg(DurationMs) by Url, Region"), data.PresetWindow("4h", now))
	if r.Len() != len(paths)*len(regions) || r.Fields[0].Type != frame.String {
		t.Errorf("two by columns: %d rows %v", r.Len(), names(r))
	}
}

// TestTimeSeries: bin(TimeGenerated, _grain) is a time series marked with
// the window's grain; a literal bin isn't.
func TestTimeSeries(t *testing.T) {
	w := data.PresetWindow("4h", now)
	f := fetch(t, logsQ("AppRequests\n| summarize count() by bin(TimeGenerated, _grain), ResultCode"), w)
	if f.Meta.Grain != w.Grain || strings.Join(names(f), ",") != "TimeGenerated,ResultCode,count_" {
		t.Fatalf("grain %v fields %v", f.Meta.Grain, names(f))
	}
	if f.Fields[0].Type != frame.Time || f.Len() < 4*47 {
		t.Errorf("%d rows", f.Len())
	}
	tm, _ := f.Fields[0].Time(0)
	if !tm.Equal(w.Start.Truncate(w.Grain)) {
		t.Errorf("first bucket %v", tm)
	}
	single := fetch(t, logsQ("AppRequests | summarize avg(DurationMs) by bin(TimeGenerated, _grain)"), w)
	if single.Len() != 49 || // the grid starts at the window start truncated to the grain
		single.Meta.Grain != w.Grain {
		t.Errorf("one series: %d rows", single.Len())
	}
	lit := fetch(t, logsQ("AppRequests | summarize count() by bin(TimeGenerated, 5m)"), w)
	if lit.Meta.Grain != 0 || lit.Len() == 0 {
		t.Errorf("a literal bin has no grain: %v", lit.Meta.Grain)
	}
	h := fetch(t, logsQ("AppRequests | summarize count() by bin(TimeGenerated, _grain), bucket = bin(DurationMs, 100)"), w)
	if b := field(t, h, "bucket"); b.Type != frame.Number {
		t.Errorf("number bin: %+v", b)
	}
}

// TestGenericTable: a query without project or summarize gets a generic
// table, and take bounds the rows.
func TestGenericTable(t *testing.T) {
	f := fetch(t, logsQ("ContainerLog | where LogEntry has 'error' | take 12"), data.PresetWindow("1h", now))
	if strings.Join(names(f), ",") != "TimeGenerated,Level,Message" || f.Len() != 12 {
		t.Errorf("%d rows %v", f.Len(), names(f))
	}
}

// TestLoose: unknown keys and kinds are ignored, not errors.
func TestLoose(t *testing.T) {
	fs, err := conn().Query(context.Background(), q(map[string]string{"kind": "resource-graph", "query": "Resources | take 5", "label": "x"}), data.PresetWindow("1h", now))
	if err != nil || len(fs) != 1 || fs[0].Len() == 0 {
		t.Errorf("%v %v", err, fs)
	}
	ws := q(map[string]string{"kind": "logs", "workspace": "/subscriptions/<subscription-id>/resourceGroups/<rg>/providers/Microsoft.OperationalInsights/workspaces/<ops-workspace>", "kql": "AppTraces"})
	if d := conn().Describe(ws); d.Name != "ops-workspace" || d.Caption != "logs · AppTraces" {
		t.Errorf("describe %+v", d)
	}
}

func TestDescribe(t *testing.T) {
	d := conn().Describe(q(map[string]string{"kind": "metrics", "resource": res, "metric": "Requests", "split": "GatewayResponseCodeCategory"}))
	if d.Name != "apim-service" || d.Caption != "Requests (sum) by GatewayResponseCodeCategory" || d.From != "demo data" {
		t.Errorf("%+v", d)
	}
}

// TestChoices (#39): demo mode lists subscription and resource-group
// parameters' choices from built-in fakes.
func TestChoices(t *testing.T) {
	c := New()
	subs, err := c.Choices(context.Background(), connect.ChoiceQuery{Type: "subscription"})
	if err != nil || len(subs) != len(Subscriptions) || subs[0].Label == "" {
		t.Fatalf("%+v %v", subs, err)
	}
	gs, err := c.Choices(context.Background(), connect.ChoiceQuery{Type: "resource-group", Within: subs[0].Value})
	if err != nil || len(gs) != len(ResourceGroups) || gs[0].Value != ResourceGroups[0] {
		t.Fatalf("%+v %v", gs, err)
	}
	for _, ch := range append(subs, gs...) {
		if err := config.CheckValue(ch.Value); err != nil {
			t.Error(err)
		}
	}
	if _, err := c.Choices(context.Background(), connect.ChoiceQuery{Type: "text"}); err == nil {
		t.Error("only discovered types")
	}
}

// TestFailedRows: a where that keeps failures gives 4xx and 5xx codes and
// success false.
func TestFailedRows(t *testing.T) {
	f := fetch(t, logsQ("AppRequests\n| where Success == false\n| project TimeGenerated, ResultCode, Success"), data.PresetWindow("4h", now))
	for i, v := range field(t, f, "ResultCode").Values {
		if c := v.(float64); c < 400 {
			t.Errorf("row %d: code %v in a failures query", i, c)
		}
	}
	for i, v := range field(t, f, "Success").Values {
		if v != false {
			t.Errorf("row %d: success %v", i, v)
		}
	}
}

// TestKubernetesAndExceptionColumns: namespaces, pods, containers,
// exception types and error messages look like what they name.
func TestKubernetesAndExceptionColumns(t *testing.T) {
	f := fetch(t, logsQ("ContainerLogV2 | project PodNamespace, PodName, ContainerName"), data.PresetWindow("4h", now))
	in := func(col string, set []string) {
		t.Helper()
		for _, v := range field(t, f, col).Values {
			if !slices.Contains(set, v.(string)) {
				t.Errorf("%s: %v", col, v)
			}
		}
	}
	in("PodNamespace", namespaces)
	in("PodName", pods)
	in("ContainerName", containers)
	f = fetch(t, logsQ("AppExceptions | project ExceptionType, OuterMessage"), data.PresetWindow("4h", now))
	in("ExceptionType", exceptionTypes)
	in("OuterMessage", messages["Error"])
	f = fetch(t, logsQ("ContainerLogV2 | summarize lines = count() by PodNamespace"), data.PresetWindow("4h", now))
	in("PodNamespace", namespaces)
}

// TestAvailabilityAndCapacity: an availability metric reads near 100% and
// splits by made-up test names; capacity is a percentage, split by region.
func TestAvailabilityAndCapacity(t *testing.T) {
	w := data.PresetWindow("1d", now)
	f := fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": "availabilityResults/availabilityPercentage", "aggregation": "avg", "split": "availabilityResult/name"}), w)
	if len(f.Fields) != 4 || f.Fields[1].Labels["availabilityResult/name"] == "a" {
		t.Fatalf("availability fields %v", names(f))
	}
	for _, fl := range f.Fields[1:] {
		lo, sum := 100.0, 0.0
		for i := range fl.Values {
			v, _ := fl.Float(i)
			lo, sum = min(lo, v), sum+v
		}
		if mean := sum / float64(len(fl.Values)); fl.Config.Unit != "Percent" || mean < 97 || mean > 100 || lo < 0 {
			t.Errorf("%v: unit %q, mean %.2f, min %.2f", fl.Labels, fl.Config.Unit, mean, lo)
		}
	}
	c := fetch(t, q(map[string]string{"kind": "metrics", "resource": res, "metric": "Capacity", "aggregation": "avg", "split": "Location"}), w)
	if len(c.Fields) != 4 || c.Fields[1].Config.Unit != "Percent" || c.Fields[1].Labels["Location"] != "East US" {
		t.Fatalf("capacity %v %+v", names(c), c.Fields[1].Config)
	}
	for _, fl := range c.Fields[1:] {
		for i := range fl.Values {
			if v, _ := fl.Float(i); v < 0 || v > 100 {
				t.Fatalf("capacity %v = %v", fl.Labels, v)
			}
		}
	}
}

// TestResourceGraph (#350): an inventory read from its KQL, with resource
// names, the same whatever the range; described as a snapshot.
func TestResourceGraph(t *testing.T) {
	g := q(map[string]string{"kind": "resource-graph", "kql": "Resources | summarize count() by type"})
	a := fetch(t, g, data.PresetWindow("15m", now))
	b := fetch(t, g, data.PresetWindow("30d", now.Add(time.Hour)))
	ty := field(t, a, "type")
	if !strings.HasPrefix(ty.Values[0].(string), "microsoft.") {
		t.Errorf("resource types: %v", ty.Values)
	}
	if !reflect.DeepEqual(a.Fields, b.Fields) || a.Meta.Type == frame.SeriesLong {
		t.Error("an inventory is a table that doesn't change with the range")
	}
	p := fetch(t, q(map[string]string{"kind": "resource-graph", "kql": "Resources | project name, resourceGroup, location"}), data.PresetWindow("4h", now))
	if n := field(t, p, "name").Values[0]; n != "vm-web-01" || !strings.HasPrefix(field(t, p, "resourceGroup").Values[0].(string), "rg-") {
		t.Errorf("names and groups: %v", names(p))
	}
	if d := conn().Describe(g); d.Caption != "resource graph · Resources" || !d.Snapshot {
		t.Errorf("%+v", d)
	}
}
