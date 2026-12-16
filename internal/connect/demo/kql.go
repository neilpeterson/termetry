package demo

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/connect/azure"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// defaultRows is how many rows a row-returning logs query gets, unless it
// takes fewer; at most the azure connector's row cap.
const defaultRows = 50

// plan is what the demo reads from a KQL query: the table, the columns
// (project and extend), a summarize, its order and a row limit.
// Everything else (where, let…) is ignored.
type plan struct {
	table string
	cols  []string // nil = no project: a generic table
	// from is what a renamed column was computed from (status =
	// httpStatusCode_d): its values follow that name when its own says
	// nothing.
	from map[string]string
	sum  *summary
	take int
	// sortBy orders a summary's rows (sort by, order by, top N by);
	// descending unless asc.
	sortBy string
	asc    bool
	// failed: a where keeps only failures (Success == false), so status
	// codes are 4xx and 5xx and success is false.
	failed bool
}

type summary struct {
	aggs []agg
	by   []byCol
}

// agg is one summarize aggregate: count(), avg(DurationMs), p95 = percentile(DurationMs, 95)…
type agg struct {
	name  string // the output column
	fn    string // count, countif, dcount, sum, avg, min, max, percentile…
	arg   string // the column it reads ("" for count)
	param float64
}

// byCol is one summarize by column: a category, or a time or number bin.
type byCol struct {
	name  string
	time  bool          // bin(TimeGenerated, …)
	grain time.Duration // a literal time bin; 0 = _grain
	usesG bool          // bins by _grain
	step  float64       // bin(DurationMs, 100): a number bucket
}

// parseKQL reads q loosely.
func parseKQL(kql string) plan {
	var p plan
	segs := splitTop(kql, '|')
	if len(segs) == 0 {
		return p
	}
	head := segs[0]
	if i := strings.LastIndex(head, ";"); i >= 0 { // let statements
		head = head[i+1:]
	}
	if f := strings.Fields(head); len(f) > 0 {
		p.table = f[0]
	}
	for _, seg := range segs[1:] {
		seg = strings.TrimSpace(seg)
		op, rest, _ := strings.Cut(seg, " ")
		rest = strings.TrimSpace(rest)
		switch strings.ToLower(op) {
		case "project":
			p.cols = nil
			for _, it := range splitTop(rest, ',') {
				p.cols = append(p.cols, p.name(it))
			}
			p.sum = nil
		case "extend":
			for _, it := range splitTop(rest, ',') {
				p.cols = appendCol(p.cols, p.name(it))
			}
		case "where":
			if failedRE.MatchString(rest) {
				p.failed = true
			}
		case "summarize":
			p.sum = parseSummarize(rest)
			p.cols = nil
		case "count":
			p.sum = &summary{aggs: []agg{{name: "Count", fn: "count"}}}
			p.cols = nil
		case "take", "limit", "top":
			f := strings.Fields(rest)
			if len(f) > 0 {
				if n, err := strconv.Atoi(f[0]); err == nil && n > 0 {
					p.take = n
				}
			}
			if len(f) > 2 && strings.EqualFold(f[1], "by") {
				p.sortBy, p.asc = f[2], len(f) > 3 && strings.EqualFold(f[3], "asc")
			}
		case "sort", "order":
			if f := strings.Fields(strings.ReplaceAll(rest, ",", " ")); len(f) > 1 && strings.EqualFold(f[0], "by") {
				p.sortBy, p.asc = f[1], len(f) > 2 && strings.EqualFold(f[2], "asc")
			}
		}
	}
	return p
}

// failedRE matches a where clause that keeps failures.
var failedRE = regexp.MustCompile(`(?i)\bsuccess\w*\s*==\s*(false|"false"|0)\b`)

func appendCol(cols []string, c string) []string {
	if cols == nil {
		cols = append([]string(nil), genericCols...)
	}
	for _, x := range cols {
		if x == c {
			return cols
		}
	}
	return append(cols, c)
}

// genericCols are a logs query's columns when it doesn't project any.
var genericCols = []string{"TimeGenerated", "Level", "Message"}

// name is the column an item like `a = expr` or `col` produces,
// remembering what a renamed one came from.
func (p *plan) name(it string) string {
	it = strings.TrimSpace(it)
	if l, r, ok := cutTop(it, '='); ok && identRE.MatchString(strings.TrimSpace(l)) {
		n := strings.TrimSpace(l)
		if p.from == nil {
			p.from = map[string]string{}
		}
		p.from[n] = strings.TrimSpace(r)
		return n
	}
	return it
}

// kind is a column's kind: by its name, else by what it came from.
func (p plan) kind(col string) colKind {
	if k := kindOf(col); k != colString || p.from[col] == "" {
		return k
	}
	return kindOf(p.from[col])
}

var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func parseSummarize(s string) *summary {
	aggPart, byPart := s, ""
	if i := topWord(s, "by"); i >= 0 {
		aggPart, byPart = s[:i], s[i+2:]
	}
	sum := &summary{}
	for _, it := range splitTop(aggPart, ',') {
		if strings.TrimSpace(it) != "" {
			sum.aggs = append(sum.aggs, parseAgg(it))
		}
	}
	for _, it := range splitTop(byPart, ',') {
		if strings.TrimSpace(it) != "" {
			sum.by = append(sum.by, parseBy(it))
		}
	}
	return sum
}

var callRE = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*\((.*)\)$`)

func parseAgg(it string) agg {
	it = strings.TrimSpace(it)
	alias := ""
	if l, r, ok := cutTop(it, '='); ok && identRE.MatchString(strings.TrimSpace(l)) {
		alias, it = strings.TrimSpace(l), strings.TrimSpace(r)
	}
	a := agg{fn: "count"}
	if m := callRE.FindStringSubmatch(it); m != nil {
		a.fn = strings.ToLower(m[1])
		args := splitTop(m[2], ',')
		if len(args) > 0 {
			a.arg = strings.TrimSpace(args[0])
		}
		if len(args) > 1 {
			a.param, _ = strconv.ParseFloat(strings.TrimSpace(args[1]), 64)
		}
	}
	switch {
	case alias != "":
		a.name = alias
	case a.fn == "count" || a.fn == "countif":
		a.name = a.fn + "_"
	case a.fn == "percentile" || a.fn == "percentiles":
		a.name = fmt.Sprintf("percentile_%s_%g", a.arg, a.param)
	default:
		a.name = a.fn + "_" + a.arg
	}
	return a
}

func parseBy(it string) byCol {
	it = strings.TrimSpace(it)
	alias := ""
	if l, r, ok := cutTop(it, '='); ok && identRE.MatchString(strings.TrimSpace(l)) {
		alias, it = strings.TrimSpace(l), strings.TrimSpace(r)
	}
	b := byCol{name: it}
	if m := callRE.FindStringSubmatch(it); m != nil && (strings.EqualFold(m[1], "bin") || strings.EqualFold(m[1], "floor")) {
		args := splitTop(m[2], ',')
		col := strings.TrimSpace(args[0])
		b.name = col
		arg := ""
		if len(args) > 1 {
			arg = strings.TrimSpace(args[1])
		}
		if kindOf(col) == colTime {
			b.time = true
			if arg == "_grain" {
				b.usesG = true
			} else {
				b.grain = timespan(arg)
			}
		} else {
			b.step, _ = strconv.ParseFloat(arg, 64)
			if b.step <= 0 {
				b.step = 1
			}
		}
	}
	if alias != "" {
		b.name = alias
	}
	return b
}

// timespan reads a KQL timespan literal (30s, 5m, 1h, 1d); 0 if it isn't one.
func timespan(s string) time.Duration {
	m := regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*(ms|s|m|h|d)$`).FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	unit := map[string]time.Duration{"ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
	return time.Duration(n * float64(unit))
}

// ---------- splitting KQL at the top level ----------

// splitTop splits s at sep outside parentheses, brackets and quotes.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, quote, start := 0, byte(0), 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// cutTop cuts s at the first top-level sep that isn't part of ==, != , <= or >=.
func cutTop(s string, sep byte) (string, string, bool) {
	parts := splitTop(s, sep)
	if len(parts) < 2 {
		return s, "", false
	}
	l := parts[0]
	if l == "" || strings.ContainsAny(l[len(l)-1:], "=!<>") || strings.HasPrefix(parts[1], "=") {
		return s, "", false
	}
	return l, s[len(l)+1:], true
}

// topWord finds word w (case-insensitive, whole word) outside parentheses.
func topWord(s, w string) int {
	depth := 0
	ls := strings.ToLower(s)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		}
		if depth == 0 && strings.HasPrefix(ls[i:], w) &&
			(i == 0 || !isIdent(s[i-1])) && (i+len(w) == len(s) || !isIdent(s[i+len(w)])) {
			return i
		}
	}
	return -1
}

func isIdent(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ---------- columns by name ----------

type colKind int

const (
	colString colKind = iota
	colTime
	colDuration
	colStatus
	colBytes
	colRatio
	colPercent
	colCount
	colURL
	colMethod
	colRegion
	colLevel
	colMessage
	colOperation
	colHost
	colIP
	colBool
	colNamespace
	colPod
	colContainer
	colExceptionType
	// Resource Graph inventory (#350)
	colResourceType
	colResourceGroup
	colSKU
	colPowerState
	colErrorMessage
)

// kindOf picks a column's values from its name (a KQL type suffix such as
// _d or _s is ignored).
func kindOf(name string) colKind {
	n := strings.ToLower(name)
	for _, suf := range []string{"_d", "_s", "_b", "_g", "_t"} {
		n = strings.TrimSuffix(n, suf)
	}
	switch {
	case has(n, "duration", "latency", "timetaken", "elapsed") || strings.HasSuffix(n, "ms"):
		return colDuration
	case has(n, "responsecode", "statuscode", "resultcode", "httpstatus", "codecategory"):
		return colStatus
	case has(n, "bytes", "size"):
		return colBytes
	case strings.HasSuffix(n, "ratio") || strings.HasSuffix(n, "rate"):
		return colRatio
	case has(n, "percent", "pct", "cpu", "utilization"):
		return colPercent
	case n == "timestamp" || has(n, "time"):
		return colTime
	case has(n, "count", "requests", "total", "calls", "errors", "hits", "executions", "failures"):
		return colCount
	case has(n, "url", "uri", "path"):
		return colURL
	case has(n, "method", "verb"):
		return colMethod
	case has(n, "region", "location", "geo"):
		return colRegion
	case has(n, "level", "severity"):
		return colLevel
	case has(n, "namespace"):
		return colNamespace
	case n == "pod" || has(n, "podname"):
		return colPod
	case n == "container" || has(n, "containername"):
		return colContainer
	case n == "type" || has(n, "resourcetype"):
		return colResourceType
	case has(n, "resourcegroup"):
		return colResourceGroup
	case has(n, "sku", "tier", "vmsize"):
		return colSKU
	case has(n, "powerstate", "provisioningstate"):
		return colPowerState
	case has(n, "exceptiontype", "problemid"):
		return colExceptionType
	case has(n, "outermessage", "innermostmessage", "errormessage"):
		return colErrorMessage
	case has(n, "message", "msg", "detail", "exception"):
		return colMessage
	case has(n, "operation", "name", "api", "endpoint"):
		return colOperation
	case has(n, "host", "computer", "server", "node", "instance", "pod", "resource"):
		return colHost
	case n == "ip" || strings.HasSuffix(n, "ip") || has(n, "ipaddress"):
		return colIP
	case has(n, "success"):
		return colBool
	}
	return colString
}

// categories are the values a summarize by column takes, and each one's
// share of the rows.
func categories(name string) (frame.FieldType, []any, []float64) {
	k := kindOf(name)
	strs := func(vs ...string) []any {
		out := make([]any, len(vs))
		for i, v := range vs {
			out[i] = v
		}
		return out
	}
	switch k {
	case colStatus:
		if strings.Contains(strings.ToLower(name), "category") {
			return frame.String, strs("2xx", "3xx", "4xx", "5xx"), statusShares
		}
		if strings.HasSuffix(strings.ToLower(name), "_s") {
			return frame.String, strs("200", "304", "404", "500"), statusShares
		}
		return frame.Number, []any{200.0, 304.0, 404.0, 500.0}, statusShares
	case colRegion:
		return frame.String, strs(regions...), []float64{0.5, 0.3, 0.2}
	case colURL:
		return frame.String, strs(paths...), pathShares
	case colMethod:
		return frame.String, strs(methods...), methodShares
	case colLevel:
		return frame.String, strs(levels...), levelShares
	case colOperation:
		return frame.String, strs(operations...), pathShares
	case colHost:
		return frame.String, strs(hosts...), []float64{0.4, 0.35, 0.25}
	case colBool:
		return frame.Bool, []any{true, false}, []float64{0.95, 0.05}
	case colNamespace:
		return frame.String, strs(namespaces...), namespaceShares
	case colPod:
		return frame.String, strs(pods...), podShares
	case colContainer:
		return frame.String, strs(containers...), podShares
	case colExceptionType:
		return frame.String, strs(exceptionTypes...), exceptionShares
	case colResourceType, colResourceGroup, colSKU, colPowerState:
		vs, sh := inventory(k)
		return frame.String, strs(vs...), sh
	}
	return frame.String, strs("a", "b", "c"), []float64{0.5, 0.3, 0.2}
}

var (
	paths        = []string{"/api/orders", "/api/products", "/api/users", "/api/cart", "/api/search", "/health"}
	pathShares   = []float64{0.3, 0.22, 0.18, 0.12, 0.1, 0.08}
	operations   = []string{"GET /api/orders", "GET /api/products", "POST /api/orders", "GET /api/users", "PUT /api/cart", "GET /health"}
	methods      = []string{"GET", "POST", "PUT", "DELETE"}
	methodShares = []float64{0.7, 0.2, 0.07, 0.03}
	levels       = []string{"Information", "Warning", "Error"}
	levelShares  = []float64{0.85, 0.12, 0.03}
	hosts        = []string{"web-01", "web-02", "web-03"}
	messages     = map[string][]string{
		"Information": {"request completed", "cache hit", "token refreshed", "health probe ok"},
		"Warning":     {"slow dependency call", "retrying request", "cache miss storm"},
		"Error":       {"dependency timeout", "upstream returned 503", "connection reset"},
	}
	namespaces      = []string{"shop", "payments", "ingress-nginx", "kube-system", "monitoring"}
	namespaceShares = []float64{0.38, 0.24, 0.18, 0.12, 0.08}
	pods            = []string{"orders-api-7c9d8b6f5-x2k4q", "orders-api-7c9d8b6f5-m8tzr", "payments-6f4b9c7d8-q7wpl", "ingress-nginx-controller-5d88495688-hn2vc", "coredns-7db6d8ff4d-9kz7s"}
	containers      = []string{"orders-api", "orders-api", "payments", "controller", "coredns"}
	podShares       = []float64{0.3, 0.25, 0.2, 0.15, 0.1}
	exceptionTypes  = []string{"System.TimeoutException", "System.Net.Http.HttpRequestException", "Azure.Messaging.ServiceBus.ServiceBusException", "System.InvalidOperationException", "System.NullReferenceException"}
	exceptionShares = []float64{0.34, 0.26, 0.18, 0.13, 0.09}
	statusCodes     = [][]float64{{200, 200, 200, 201, 204}, {301, 304}, {400, 404, 404, 429}, {500, 502, 503}}
)

// pick chooses an index by shares with u in [0, 1).
func pick(u float64, shares []float64) int {
	total := 0.0
	for _, s := range shares {
		total += s
	}
	acc := 0.0
	for i, s := range shares {
		acc += s / total
		if u < acc {
			return i
		}
	}
	return len(shares) - 1
}

// cell is one row's value for a column of kind k: s seeds the row, t is its time.
func cell(k colKind, name string, s uint64, t time.Time) (frame.FieldType, any) {
	u := u01(s, int64(len(name))*7919+int64(k))
	switch k {
	case colTime:
		return frame.Time, t
	case colDuration:
		v := rate(shapeMs, s, t) * (0.3 + 1.4*u)
		if u > 0.95 {
			v *= 4
		}
		return frame.Number, math.Round(v)
	case colStatus:
		c := statusCodes[pick(u, statusShares)]
		code := c[int(u01(s, 31)*float64(len(c)))]
		if strings.HasSuffix(strings.ToLower(name), "_s") {
			return frame.String, strconv.Itoa(int(code))
		}
		return frame.Number, code
	case colBytes:
		return frame.Number, math.Round(math.Exp(6 + 7*u))
	case colRatio:
		return frame.Number, math.Round((0.55+0.44*u)*100) / 100
	case colPercent:
		return frame.Number, math.Round(rate(shapePercent, s, t)*10) / 10
	case colCount:
		return frame.Number, math.Round(1 + 20*u*u)
	case colURL:
		return frame.String, "https://api.example.com" + paths[pick(u, pathShares)]
	case colMethod:
		return frame.String, methods[pick(u, methodShares)]
	case colRegion:
		return frame.String, regions[int(u*float64(len(regions)))]
	case colLevel:
		return frame.String, levels[pick(u, levelShares)]
	case colMessage:
		l := levels[pick(u01(s, 3), levelShares)]
		ms := messages[l]
		return frame.String, ms[int(u*float64(len(ms)))]
	case colOperation:
		return frame.String, operations[pick(u, pathShares)]
	case colHost:
		return frame.String, hosts[int(u*float64(len(hosts)))]
	case colIP:
		return frame.String, fmt.Sprintf("10.0.%d.%d", int(u*8), 2+int(u01(s, 11)*250))
	case colBool:
		return frame.Bool, u < 0.95
	case colNamespace:
		return frame.String, namespaces[pick(u, namespaceShares)]
	case colPod:
		return frame.String, pods[pick(u, podShares)]
	case colContainer:
		return frame.String, containers[pick(u, podShares)]
	case colExceptionType:
		return frame.String, exceptionTypes[pick(u, exceptionShares)]
	case colErrorMessage:
		ms := messages["Error"]
		return frame.String, ms[int(u*float64(len(ms)))]
	case colResourceType, colResourceGroup, colSKU, colPowerState:
		vs, sh := inventory(k)
		return frame.String, vs[pick(u, sh)]
	}
	return frame.String, []string{"a", "b", "c"}[int(u*3)]
}

// ---------- answering logs queries ----------

// logs answers a logs query: a summarize gives one row per category (or
// one row with no by, or a time series with bin(TimeGenerated, _grain));
// otherwise rows with the projected (or generic) columns.
func logs(q query, w data.Window, now time.Time) frame.Frame {
	p := parseKQL(q.KQL)
	if p.table == "" {
		p.table = "logs"
	}
	var f frame.Frame
	if p.sum != nil {
		f = summarize(q, p, w)
	} else {
		f = rows(q, p, w)
	}
	f.Meta.Fetched = now
	f.Meta.Type = frame.Table
	if f.Meta.Grain > 0 { // binned by _grain: a time series, as the azure connector says
		f.Meta.Type = frame.SeriesLong
	}
	return f
}

// rows are the newest rows in the window, about one every 7 seconds,
// newest first; each row's values come from its time.
func rows(q query, p plan, w data.Window) frame.Frame {
	cols := p.cols
	if cols == nil {
		cols = genericCols
	}
	n := defaultRows
	if p.take > 0 {
		n = min(p.take, azure.RowCap)
	}
	base := seed(q.Resource, q.Workspace, p.table)
	const step = 7
	anchor := w.End.Unix() / step * step
	f := frame.Frame{}
	for _, c := range cols {
		f.Fields = append(f.Fields, frame.Field{Name: c})
	}
	for i := range n {
		slot := anchor - int64(i)*step
		t := time.Unix(slot-int64(u01(base, slot)*step), 0).UTC()
		if t.Before(w.Start) {
			break
		}
		rs := mix(base ^ mix(uint64(slot)))
		for j, c := range cols {
			typ, v := cell(p.kind(c), p.fromName(c), rs, t)
			if p.failed {
				v = failure(p.kind(c), p.fromName(c), rs, v)
			}
			f.Fields[j].Type = typ
			f.Fields[j].Values = append(f.Fields[j].Values, v)
		}
	}
	for j := range f.Fields { // no rows: still type the columns
		if f.Fields[j].Type == "" {
			f.Fields[j].Type, _ = cell(p.kind(cols[j]), p.fromName(cols[j]), base, w.End)
		}
	}
	return f
}

// failure is a cell's value v in a row a where kept as a failure: status
// codes are 4xx or 5xx, success is false.
func failure(k colKind, name string, s uint64, v any) any {
	switch k {
	case colStatus:
		c := statusCodes[2+int(u01(s, 37)*2)]
		code := c[int(u01(s, 31)*float64(len(c)))]
		if strings.HasSuffix(strings.ToLower(name), "_s") {
			return strconv.Itoa(int(code))
		}
		return code
	case colBool:
		return false
	}
	return v
}

// fromName is the name a column's values follow (a _s suffix makes codes text).
func (p plan) fromName(col string) string {
	if kindOf(col) == colString && p.from[col] != "" {
		return p.from[col]
	}
	return col
}

// combo is one combination of by-column categories.
type combo struct {
	vals  []any
	share float64
	key   string
}

// summarize answers a summarize: rows for every time bucket (when it bins
// by time) and combination of categories, with each aggregate's value.
func summarize(q query, p plan, w data.Window) frame.Frame {
	s := p.sum
	combos := []combo{{share: 1}}
	var catTypes []frame.FieldType
	var timeBy *byCol
	f := frame.Frame{}
	for i := range s.by {
		b := s.by[i]
		if b.time && timeBy == nil {
			timeBy = &s.by[i]
			continue
		}
		var typ frame.FieldType
		var vals []any
		var shares []float64
		if b.step > 0 { // a number bin: a peak near the low end and a long tail, like latency
			typ = frame.Number
			for k := range 12 {
				vals = append(vals, float64(k)*b.step)
				shares = append(shares, math.Exp(-math.Pow(float64(k)-2.5, 2)/5)+0.04*math.Pow(0.8, float64(k)))
			}
		} else {
			typ, vals, shares = categories(b.name)
		}
		catTypes = append(catTypes, typ)
		var next []combo
		for _, c := range combos {
			for k, v := range vals {
				next = append(next, combo{
					vals:  append(append([]any(nil), c.vals...), v),
					share: c.share * shares[k],
					key:   c.key + "\x00" + fmt.Sprint(v),
				})
			}
		}
		combos = next
	}
	// columns: the time bin, the categories in by order, then the aggregates
	if timeBy != nil {
		f.Fields = append(f.Fields, frame.Field{Name: timeBy.name, Type: frame.Time})
	}
	ci := 0
	for _, b := range s.by {
		if timeBy != nil && b.name == timeBy.name && b.time {
			continue
		}
		f.Fields = append(f.Fields, frame.Field{Name: b.name, Type: catTypes[ci]})
		ci++
	}
	first := len(f.Fields)
	for _, a := range s.aggs {
		f.Fields = append(f.Fields, frame.Field{Name: a.name, Type: frame.Number})
	}
	add := func(t time.Time, grain time.Duration, c combo) {
		col := 0
		if timeBy != nil {
			f.Fields[0].Values = append(f.Fields[0].Values, t)
			col = 1
		}
		for _, v := range c.vals {
			f.Fields[col].Values = append(f.Fields[col].Values, v)
			col++
		}
		for k, a := range s.aggs {
			f.Fields[first+k].Values = append(f.Fields[first+k].Values, aggValue(q, p, a, c, t, grain))
		}
	}
	if timeBy != nil {
		g := timeBy.grain
		if timeBy.usesG || g <= 0 {
			g = w.Grain
		}
		if timeBy.usesG {
			f.Meta.Grain = w.Grain
		}
		for _, t := range grid(data.Window{Start: w.Start.Truncate(g), End: w.End, Grain: g}) {
			for _, c := range combos {
				add(t.(time.Time), g, c)
			}
		}
		return f
	}
	for _, c := range combos {
		add(w.Start, w.End.Sub(w.Start), c)
	}
	if len(s.aggs) > 0 && len(combos) > 1 { // biggest first, unless the query sorts
		col, asc := first, false
		for i, fl := range f.Fields {
			if p.sortBy != "" && fl.Name == p.sortBy {
				col, asc = i, p.asc
			}
		}
		sortRows(&f, col, asc)
	}
	if p.take > 0 && f.Len() > p.take {
		for j := range f.Fields {
			f.Fields[j].Values = f.Fields[j].Values[:p.take]
		}
	}
	return f
}

// aggValue is aggregate a's value for one combination over [t, t+grain).
func aggValue(q query, p plan, a agg, c combo, t time.Time, grain time.Duration) float64 {
	s := seed(q.Resource, q.Workspace, p.table, a.fn, a.arg, c.key)
	sh, how := shapeCount, "sum"
	switch a.fn {
	case "count", "countif", "sum", "dcount":
		if a.fn == "sum" && kindOf(a.arg) == colBytes {
			sh = shapeBytes
		}
	default: // avg, min, max, percentile…
		how = "avg"
		if a.fn == "min" || a.fn == "max" {
			how = a.fn
		}
		switch kindOf(a.arg) {
		case colDuration:
			sh = shapeMs
		case colBytes:
			sh = shapeBytes
		case colPercent:
			sh = shapePercent
		case colRatio:
			sh = shapeRatio
		}
	}
	switch kindOf(a.name) { // an alias like errorRate or cpuPercent wins
	case colRatio:
		sh, how = shapeRatio, "avg"
	case colPercent:
		sh, how = shapePercent, "avg"
	}
	if a.fn == "dcount" {
		return math.Round(5 + 200*u01(s, -2)*c.share)
	}
	v := bucket(sh, s, t, grain, how, c.share)
	switch {
	case a.fn == "countif":
		v = math.Round(v * 0.03)
	case strings.HasPrefix(a.fn, "percentile") && sh == shapeMs:
		v *= math.Exp((a.param - 50) / 50)
	case sh == shapeRatio:
		v = math.Round(v*1000) / 1000
	}
	if sh == shapeMs || sh == shapePercent {
		v = math.Round(v*10) / 10
	}
	return v
}

// sortRows orders a frame's rows by field col, largest first unless asc.
func sortRows(f *frame.Frame, col int, asc bool) {
	n := f.Len()
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	key := f.Fields[col]
	sort.SliceStable(idx, func(a, b int) bool {
		x, _ := key.Float(idx[a])
		y, _ := key.Float(idx[b])
		if asc {
			return x < y
		}
		return x > y
	})
	for j := range f.Fields {
		vals := make([]any, n)
		for i, k := range idx {
			vals[i] = f.Fields[j].Values[k]
		}
		f.Fields[j].Values = vals
	}
}

// inventory are the made-up values of a Resource Graph column, and their
// shares (#350).
func inventory(k colKind) ([]string, []float64) {
	switch k {
	case colResourceType:
		return resourceTypes, resourceTypeShares
	case colResourceGroup:
		return resourceGroups, resourceGroupShares
	case colSKU:
		return skus, skuShares
	}
	return powerStates, powerStateShares
}

var (
	resourceTypes       = []string{"microsoft.network/networkinterfaces", "microsoft.compute/disks", "microsoft.compute/virtualmachines", "microsoft.storage/storageaccounts", "microsoft.network/publicipaddresses", "microsoft.web/sites", "microsoft.keyvault/vaults", "microsoft.insights/components"}
	resourceTypeShares  = []float64{0.22, 0.2, 0.16, 0.12, 0.1, 0.09, 0.06, 0.05}
	resourceGroups      = []string{"rg-web", "rg-data", "rg-network", "rg-monitoring"}
	resourceGroupShares = []float64{0.4, 0.25, 0.2, 0.15}
	skus                = []string{"Standard_D2s_v5", "Standard_D4s_v5", "Standard_B2ms", "Standard_E8s_v5"}
	skuShares           = []float64{0.45, 0.3, 0.15, 0.1}
	powerStates         = []string{"PowerState/running", "PowerState/deallocated", "PowerState/stopped"}
	powerStateShares    = []float64{0.75, 0.2, 0.05}
)
