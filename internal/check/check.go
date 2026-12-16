// Package check runs a dashboard's queries the way its panes would and
// reports what each pane would show (`termetry check`, #167): rows and
// series, the time span covered, errors with the pane's own messages, a hit
// row cap, the fetch time, and data the widget can't show. It reads through
// the same connections and the same prepare step as the app, and never
// reads or writes the cache.
package check

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// Timeout bounds each query: the app's background limit, so a query that
// would only land in the cache on the first launch is still reported.
const Timeout = data.BackgroundTimeout

// Status is a pane's or a report's outcome.
type Status string

const (
	OK    Status = "ok"
	Warn  Status = "warn"  // shows, but not what was meant: no data, a row cap, slow, not run
	Error Status = "error" // the pane would show an error
)

// Report is what `termetry check` prints (and, with -json, writes).
type Report struct {
	File  string    `json:"file"`
	Range string    `json:"range"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Grain string    `json:"grain"`
	// Connections are the connections the panes use, in the order the file
	// first uses them, and where their requests go (#365).
	Connections []Connection `json:"connections"`
	Panes       []Pane       `json:"panes"`
	// Params are the query parameters' listings (#241), in file order.
	Params []Param `json:"parameters,omitempty"`
	Status Status  `json:"status"` // the worst pane's or listing's
	// Counts per status.
	OK, Warnings, Errors int `json:"-"`
}

// Connection is one connection the file's panes use: its type, the hosts
// it can contact and how it signs in (connect.Reacher), so a file from
// someone else says where it will send requests before it's opened.
type Connection struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Hosts: empty for a connection that contacts nothing (demo), null for
	// one that doesn't say.
	Hosts  []string `json:"hosts"`
	SignIn string   `json:"sign_in,omitempty"` // "" = no sign-in
}

// Param is one query parameter's listing (#241): what the p panel would
// offer.
type Param struct {
	Name    string `json:"name"`
	Status  Status `json:"status"`
	Choices int    `json:"choices"`
	// Value is its value: a string, a list for a multi parameter, or "All"
	// (#249). A <placeholder> is one still to be chosen or listed.
	Value   any           `json:"value,omitempty"`
	Problem string        `json:"problem,omitempty"`
	Took    time.Duration `json:"-"`
	Ms      int64         `json:"took_ms"`
	// spaced is a listing with a value that has a space (#241).
	spaced bool
}

// Pane is one pane's outcome.
type Pane struct {
	Index   int     `json:"index"` // 1-based, the pane's position in the file
	Title   string  `json:"title"`
	Type    string  `json:"type"`
	Status  Status  `json:"status"`
	Rows    int     `json:"rows"`
	Series  int     `json:"series"`
	Queries []Query `json:"queries,omitempty"`
	// Problems are why the pane isn't ok, in the words the pane would use.
	Problems []string `json:"problems,omitempty"`
	// Took is the slowest query's fetch time.
	Took time.Duration `json:"-"`
	Ms   int64         `json:"took_ms"`
}

// Query is one of a pane's queries.
type Query struct {
	Connection string        `json:"connection"`
	Caption    string        `json:"caption,omitempty"` // what it reads, as the pane's caption says
	Rows       int           `json:"rows"`
	Series     int           `json:"series"`
	First      *time.Time    `json:"first,omitempty"` // the time span its rows cover
	Last       *time.Time    `json:"last,omitempty"`
	Capped     int           `json:"capped,omitempty"`    // the cap it hit
	CappedOf   string        `json:"capped_of,omitempty"` // what the cap counts, when not rows ("events")
	Error      string        `json:"error,omitempty"`
	Took       time.Duration `json:"-"` // Ms is what -json reports (#266)
	Ms         int64         `json:"took_ms"`
}

// Options are what Run needs besides the dashboard.
type Options struct {
	File       string
	Window     data.Window
	Connectors []connect.Connector
	// Connections are already open, by name (the default connection).
	Connections map[string]connect.Connection
	Timeout     time.Duration // per query; 0 = Timeout
	// Params are the resolved parameters (their values and queries); each
	// query parameter's listing is run and reported (#241).
	Params []config.Resolved
	// Raw is the dashboard before substitution, to find a ${name} used
	// outside quotes (#241); nil skips that check.
	Raw *config.Dashboard
}

// Run runs every pane's queries in d (parameters already substituted),
// all at once, and reports each pane.
func Run(ctx context.Context, d *config.Dashboard, o Options) Report {
	if o.Timeout == 0 {
		o.Timeout = Timeout
	}
	r := Report{File: o.File, Range: o.Window.Label(), Start: o.Window.Start, End: o.Window.End, Grain: o.Window.Grain.String()}
	conns := &opener{o: o, d: d, open: map[string]connect.Connection{}}
	r.Connections = reach(d, conns)
	r.Panes = make([]Pane, len(d.Panes))
	var wg sync.WaitGroup
	for i, spec := range d.Panes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Panes[i] = pane(ctx, d, i, spec, conns, o)
		}()
	}
	r.Params = params(ctx, conns, o)
	wg.Wait()
	unquoted(&r, o)
	for _, p := range r.Params {
		switch p.Status {
		case Warn:
			r.Warnings++
		case Error:
			r.Errors++
		}
	}
	for _, p := range r.Panes {
		switch p.Status {
		case OK:
			r.OK++
		case Warn:
			r.Warnings++
		default:
			r.Errors++
		}
	}
	r.Status = OK
	if r.Warnings > 0 {
		r.Status = Warn
	}
	if r.Errors > 0 {
		r.Status = Error
	}
	return r
}

// value is r's value for -json: a list for a multi parameter (#249).
func value(r config.Resolved) any {
	switch {
	case r.Value == config.AllToken:
		return config.AllName
	case r.Multi && !r.Pending():
		return config.Picked(r.Value)
	}
	return r.Value
}

// params runs each query parameter's listing as the p panel would, one
// after another (a listing is small), and judges it: an error if it fails
// or lists nothing usable, a warning if its value isn't in the list.
func params(ctx context.Context, conns *opener, o Options) []Param {
	var out []Param
	for i, r := range o.Params {
		if r.Query == nil {
			continue
		}
		p := Param{Name: r.Name, Status: OK, Value: value(r)}
		q := connect.FromConfig(*r.Query)
		if wait, ok := config.WaitingOn(o.Params[:i], r.Refs); ok {
			p.Status, p.Problem = Warn, "not listed: choose "+wait.Name+" first (-param "+wait.Name+"=…)"
			out = append(out, p)
			continue
		}
		qctx, cancel := context.WithTimeout(ctx, o.Timeout)
		start := time.Now()
		fs, err := query(qctx, conns.get(q.Connection), q, o.Window)
		cancel()
		p.Took = time.Since(start)
		p.Ms = p.Took.Milliseconds()
		var cs []connect.Choice
		if err == nil {
			cs, err = connect.Choices(fs, r.ValueColumn, r.LabelColumn)
		}
		if err != nil {
			p.Status, p.Problem = Error, Describe(Query{}, nil, err, 0).Error
			out = append(out, p)
			continue
		}
		in := false
		var listed []string
		for _, c := range cs {
			if config.CheckValue(c.Value) == nil {
				p.spaced = p.spaced || strings.Contains(c.Value, " ")
				p.Choices++
				in = in || c.Value == r.Value
				listed = append(listed, c.Value)
			}
		}
		missing := ""
		for _, v := range config.Picked(r.Value) { // each of several (#249)
			if config.CheckValue(v) == nil && !slices.Contains(listed, v) && missing == "" {
				missing = v
			}
		}
		switch {
		case p.Choices == 0 && len(cs) > 0:
			p.Status, p.Problem = Error, config.ErrNoValidValue.Error()
		case p.Choices == 0:
			p.Status, p.Problem = Warn, "lists no choices"
		case missing != "" && !in:
			p.Status, p.Problem = Warn, fmt.Sprintf("%s isn't in the list", missing)
		}
		out = append(out, p)
	}
	return out
}

// unquoted warns where a parameter that may have a space (its value, a
// choice, or a listed value has one) is used outside quotes in a pane's
// or a listing's query (#241).
func unquoted(r *Report, o Options) {
	if o.Raw == nil {
		return
	}
	spaced := map[string]bool{}
	for _, p := range o.Raw.Parameters {
		for _, c := range p.Choices {
			spaced[p.Name] = spaced[p.Name] || strings.Contains(c, " ")
		}
	}
	for _, p := range o.Params {
		spaced[p.Name] = spaced[p.Name] || strings.Contains(p.Value, " ")
	}
	for _, p := range r.Params {
		spaced[p.Name] = spaced[p.Name] || p.spaced
	}
	msg := func(names []string) string {
		for i, n := range names {
			names[i] = "${" + n + "}"
		}
		return strings.Join(names, ", ") + " can have spaces: put it in quotes"
	}
	for i := range r.Panes {
		if i >= len(o.Raw.Panes) {
			break
		}
		var names []string
		for _, q := range o.Raw.Panes[i].AllQueries() {
			names = append(names, config.Unquoted(q, spaced)...)
		}
		if len(names) > 0 {
			r.Panes[i].problem(Warn, msg(names))
		}
	}
	for i := range r.Params {
		for _, p := range o.Raw.Parameters {
			if p.Name != r.Params[i].Name || p.Query == nil {
				continue
			}
			if names := config.Unquoted(*p.Query, spaced); len(names) > 0 && r.Params[i].Status == OK {
				r.Params[i].Status, r.Params[i].Problem = Warn, msg(names)
			}
		}
	}
}

// waitingOn is the earlier parameter whose value is still a <placeholder>

// FirstListed picks, for each query parameter with no default and no
// value in sel, its first listed value, in order, so later lists and the
// panes use it (#241); sel gains them. A list that can't run or lists
// nothing usable leaves its parameter unset: params reports why. A query
// parameter set to All gets its listed values too, which All stands for
// (#249).
func FirstListed(ctx context.Context, d *config.Dashboard, sel map[string]string, o Options) {
	if o.Timeout == 0 {
		o.Timeout = Timeout
	}
	for _, p := range d.Parameters {
		rs, err := d.ResolveParams(sel)
		if err != nil {
			return
		}
		res, err := d.Resolve(sel) // its connection's settings may use an earlier pick
		if err != nil {
			res = d
		}
		conns := &opener{o: o, d: res, open: map[string]connect.Connection{}}
		var r config.Resolved
		i := slices.IndexFunc(rs, func(r config.Resolved) bool { return r.Name == p.Name })
		r = rs[i]
		first := r.FirstListed && sel[r.Name] == ""
		if r.Query == nil || !first && !r.NeedsListing() {
			continue
		}
		if _, wait := config.WaitingOn(rs[:i], r.Refs); wait {
			continue
		}
		q := connect.FromConfig(*r.Query)
		qctx, cancel := context.WithTimeout(ctx, o.Timeout)
		fs, err := query(qctx, conns.get(q.Connection), q, o.Window)
		cancel()
		if err != nil {
			continue
		}
		cs, _ := connect.Choices(fs, r.ValueColumn, r.LabelColumn)
		var listed []string
		for _, c := range cs {
			if config.CheckValue(c.Value) == nil {
				listed = append(listed, c.Value)
			}
		}
		if len(listed) == 0 {
			continue
		}
		if r.All { // All stands for every listed value (#249)
			sel[config.ListedKey(r.Name)] = config.Join(listed)
		}
		if first {
			sel[r.Name] = listed[0]
		}
	}
}

// pane runs one pane's queries and judges the result as the pane would.
func pane(ctx context.Context, d *config.Dashboard, i int, spec config.Pane, conns *opener, o Options) Pane {
	p := Pane{Index: i + 1, Title: spec.Title, Type: spec.Type, Status: OK}
	k, ok := catalog.Type(spec.Type)
	if !ok {
		return p.fail(Error, fmt.Sprintf("no widget for type %q", spec.Type))
	}
	if _, err := k.New(spec); err != nil {
		return p.fail(Error, err.Error())
	}
	qs := spec.AllQueries()
	if !k.Data || len(qs) == 0 {
		return p // text: nothing to fetch
	}
	if ph := d.Placeholder(spec); ph != "" {
		if r, ok := config.Unpicked(o.Params, ph); ok { // a choice, not the file (#241)
			return p.fail(Warn, fmt.Sprintf("not run: choose %s first (-param %s=…)", r.Name, r.Name))
		}
		return p.fail(Warn, fmt.Sprintf("not run: fill in %s", ph))
	}
	p.Queries = make([]Query, len(qs))
	results := make([][]frame.Frame, len(qs))
	var wg sync.WaitGroup
	for j, q := range qs {
		conn := conns.get(q.ConnectionName())
		cq := connect.FromConfig(q)
		desc := connect.Describe(conn, cq)
		if p.Title == "" && desc.Name != "" {
			p.Title = desc.Name
		}
		p.Queries[j] = Query{Connection: q.ConnectionName(), Caption: desc.Caption}
		wg.Add(1)
		go func() {
			defer wg.Done()
			qctx, cancel := context.WithTimeout(ctx, o.Timeout)
			defer cancel()
			start := time.Now()
			fs, err := query(qctx, conn, cq, o.Window)
			took := time.Since(start)
			if errors.Is(qctx.Err(), context.DeadlineExceeded) {
				fs, err = nil, fmt.Errorf("timed out after %s", o.Timeout)
			}
			results[j] = fs
			p.Queries[j] = Describe(p.Queries[j], fs, err, took)
		}()
	}
	wg.Wait()

	return Judge(p, k, spec.Fields, results, o.Window)
}

// Judge fills in a pane's totals and status from its queries' outcomes
// (p.Queries, from Describe) and their frames (results, by query), the
// way the pane would show them: errors, no data, a row cap, data the
// widget can't show, slow. The query editor uses it for its preview.
func Judge(p Pane, k widgets.Type, fields *config.Fields, results [][]frame.Frame, w data.Window) Pane {
	var all []frame.Frame
	for j, q := range p.Queries {
		p.Rows += q.Rows
		p.Series += q.Series
		p.Took = max(p.Took, q.Took)
		if q.Error != "" {
			p.problem(Error, q.Error)
			continue
		}
		all = append(all, results[j]...)
		if q.Capped > 0 {
			p.problem(Warn, capWarning(q))
		}
	}
	p.Ms = p.Took.Milliseconds()
	if p.Status == Error {
		return p
	}
	if p.Rows == 0 {
		return p.fail(Warn, "no data: the queries returned no rows for "+w.Label())
	}
	// the app's data path: prepare to the widget's shape, then its check
	prepared, err := prepare.Frames(all, k.Prepare, w.Start)
	if err == nil && k.Accepts != nil {
		err = k.Accepts(prepared)
	}
	if err != nil {
		p.problem(Error, fmt.Sprintf("this %s pane can't show this data: %v", k.Name, err))
	} else if k.Lint != nil {
		if msg := k.Lint(prepared, fields); msg != "" {
			p.problem(Warn, msg)
		}
	}
	if p.Took > data.Slow {
		p.problem(Warn, fmt.Sprintf("slow (%ds): the caption says so; a first load waits up to %ds", int(p.Took.Seconds()), int(data.Timeout.Seconds())))
	}
	return p
}

// reach lists the connections d's data panes use, in the order the file
// first uses them, and where each one's requests go.
func reach(d *config.Dashboard, conns *opener) []Connection {
	out := []Connection{}
	seen := map[string]bool{}
	for _, spec := range d.Panes {
		if k, ok := catalog.Type(spec.Type); !ok || !k.Data {
			continue
		}
		for _, q := range spec.AllQueries() {
			name := q.ConnectionName()
			if seen[name] {
				continue
			}
			seen[name] = true
			c := Connection{Name: name}
			if cfg, ok := d.Connection(name); ok {
				c.Type = cfg.Type
			}
			if r, ok := conns.get(name).(connect.Reacher); ok {
				re := r.Reach()
				c.Hosts, c.SignIn = append([]string{}, re.Hosts...), re.SignIn
			}
			out = append(out, c)
		}
	}
	return out
}

// query runs q, giving up when ctx ends even if the connection doesn't.
func query(ctx context.Context, conn connect.Connection, q connect.Query, w data.Window) ([]frame.Frame, error) {
	type answer struct {
		fs  []frame.Frame
		err error
	}
	got := make(chan answer, 1)
	go func() {
		fs, err := conn.Query(ctx, q, w)
		got <- answer{fs, err}
	}()
	select {
	case a := <-got:
		return a.fs, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Describe fills a query's outcome from its frames (or its error).
func Describe(q Query, fs []frame.Frame, err error, took time.Duration) Query {
	q.Took, q.Ms = took, took.Milliseconds()
	if err != nil {
		q.Error = err.Error()
		if d := connect.ErrorDetail(err); d != "" && !strings.Contains(q.Error, d) {
			q.Error += ": " + d // the source's reason: where KQL failed to parse, say
		}
		return q
	}
	for _, f := range fs {
		q.Rows += f.Len()
		if f.Meta.Capped > q.Capped {
			q.Capped, q.CappedOf = f.Meta.Capped, f.Meta.CappedOf
		}
		for _, fl := range f.Fields {
			if fl.Type == frame.Number {
				q.Series++
			}
		}
		tf, ok := f.Field(frame.Time)
		if !ok {
			continue
		}
		for i := range tf.Values {
			t, ok := tf.Time(i)
			if !ok {
				continue
			}
			if q.First == nil || t.Before(*q.First) {
				q.First = &t
			}
			if q.Last == nil || t.After(*q.Last) {
				q.Last = &t
			}
		}
	}
	return q
}

func (p Pane) fail(s Status, msg string) Pane {
	p.problem(s, msg)
	return p
}

// problem adds msg and raises the pane's status to s.
func (p *Pane) problem(s Status, msg string) {
	p.Problems = append(p.Problems, msg)
	if s == Error || p.Status == OK {
		p.Status = s
	}
}

// opener opens each connection once, as the app does: one that can't open,
// or that d doesn't declare, fails every query with why.
type opener struct {
	o    Options
	d    *config.Dashboard
	mu   sync.Mutex
	open map[string]connect.Connection
}

func (c *opener) get(name string) connect.Connection {
	if conn, ok := c.o.Connections[name]; ok {
		return conn
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if conn, ok := c.open[name]; ok {
		return conn
	}
	conn := connect.Open(c.d, c.o.Connectors, name)
	c.open[name] = conn
	return conn
}

// capWarning says what a query's cap left out: rows, or the records the
// source makes rows from (events, items), which it names (#379).
func capWarning(q Query) string {
	if q.CappedOf == "" {
		return fmt.Sprintf("hit the %d-row cap: the pane shows only the first %d rows", q.Capped, q.Capped)
	}
	return fmt.Sprintf("stopped at %d %s (the query's limit): the pane leaves out the rest", q.Capped, q.CappedOf)
}
