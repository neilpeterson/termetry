package app

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// pane is one pane on screen: its widget, plus what the app keeps for it
// (the widget only draws): its queries' sources, what their connections
// say about them, and each source's last outcome per window.
type pane struct {
	widgets.Widget
	spec    config.Pane
	accepts func([]frame.Frame) error
	want    prepare.Want // the shape the widget reads
	// compare: the widget compares with the previous window (Type.Compare),
	// so the app fetches that too.
	compare bool
	srcs    []connect.Source
	desc    []connect.Description
	// placeholder is a <placeholder> left in the pane's queries or their
	// connections: nothing is fetched until it's filled in.
	placeholder string
	// choose is the parameter whose value the placeholder is, to choose
	// before the pane runs (#241); "" when the file has it.
	choose string
	got    map[string][]outcome // window key -> one per source
	// fetchTook is each source's last full fetch duration, per window key.
	fetchTook map[string][]time.Duration
	rejected  map[string]error // window key -> why the widget can't show it
}

// outcome is one source's result for a window, keeping the last good
// frames when a refresh fails.
type outcome struct {
	frames []frame.Frame // nil = none yet
	err    error
	done   bool
}

// newPane builds the pane for spec. A type no widget declares (validation
// rules that out) gets a pane that says so.
func (m *Model) newPane(d *config.Dashboard, spec config.Pane) *pane {
	var w widgets.Widget
	accepts := func([]frame.Frame) error { return nil }
	want := prepare.Raw
	compare := false
	k, ok := catalog.Type(spec.Type)
	if ok {
		var err error
		if w, err = k.New(spec); err != nil {
			w = unknown{spec, err.Error()}
		} else {
			accepts, want = k.Accepts, k.Prepare
			_, cmp := w.(widgets.Comparer)
			compare = k.Compare && cmp
		}
	} else {
		w = unknown{spec, fmt.Sprintf("no widget for type %q", spec.Type)}
	}
	p := &pane{Widget: w, spec: spec, accepts: accepts, want: want, compare: compare, got: map[string][]outcome{}, fetchTook: map[string][]time.Duration{}, rejected: map[string]error{}}
	p.placeholder = m.placeholder(d, spec)
	if r, ok := config.Unpicked(m.params, p.placeholder); ok {
		p.choose = r.Name
	}
	snapshot := true
	for _, q := range spec.AllQueries() {
		conn := m.connection(d, q.ConnectionName())
		cq := connect.FromConfig(q)
		desc := connect.Describe(conn, cq)
		p.desc = append(p.desc, desc)
		snapshot = snapshot && desc.Snapshot
		if p.placeholder == "" {
			p.srcs = append(p.srcs, connect.Source{Conn: conn, Q: cq})
		}
	}
	if snapshot && len(p.desc) > 0 {
		p.compare = false // an inventory has no previous window (#350)
	}
	return p
}

// same reports whether p can stand for spec in d unchanged: the same spec,
// reading through the same connections.
func (p *pane) same(m *Model, d *config.Dashboard, spec config.Pane) bool {
	if p == nil || !reflect.DeepEqual(p.spec, spec) || p.placeholder != m.placeholder(d, spec) {
		return false
	}
	for i, q := range spec.AllQueries() {
		if i < len(p.srcs) && p.srcs[i].Conn != m.connection(d, q.ConnectionName()) {
			return false
		}
	}
	return true
}

// sources are what the pane fetches (none while a placeholder is left).
func (p *pane) sources() []data.Source {
	out := make([]data.Source, len(p.srcs))
	for i, s := range p.srcs {
		out[i] = s
	}
	return out
}

// has reports whether source i already has frames for window k.
func (p *pane) has(k string, i int) bool {
	o := p.got[k]
	return i < len(o) && o[i].frames != nil
}

// set stores source i's outcome for w and, once every source has one,
// hands the widget the frames in query order (or the error, when a source
// has nothing to show). A previous window (data.Previous) goes to the
// widget's Comparer instead, for the window it is compared with.
func (p *pane) set(w data.Window, i int, fs []frame.Frame, err error) {
	all, first, ok := p.collect(w.Key, i, fs, err)
	if !ok {
		return
	}
	// Prepare once per fetch, before the widget's check (spec: the data path).
	var perr error
	if all != nil {
		prepared, err := prepare.Frames(all, p.want, w.Start)
		if err != nil {
			perr = err // keep all: the pane shows why, not "no data"
		} else {
			all, perr = prepared, p.accepts(prepared)
		}
	}
	if k, prev := data.Compared(w); prev {
		if c, ok := p.Widget.(widgets.Comparer); ok {
			if all != nil && perr != nil {
				all, first = nil, fmt.Errorf("this %s pane can't show the previous window's data", p.spec.Type)
			}
			c.SetPrevious(k, all, first)
		}
		return
	}
	if all == nil {
		p.Widget.SetData(w, nil, first)
		return
	}
	if perr != nil {
		p.rejected[w.Key] = fmt.Errorf("this %s pane can't show this data: %w", p.spec.Type, perr)
		return
	}
	delete(p.rejected, w.Key)
	p.Widget.SetData(w, all, first)
}

// collect stores source i's outcome for window key k (keeping the last
// good frames when a refresh fails) and, once every source has answered,
// returns all their frames in query order and the first error; ok is
// false while sources are still out. A source with nothing to show gives
// nil frames and its error.
func (p *pane) collect(k string, i int, fs []frame.Frame, err error) ([]frame.Frame, error, bool) {
	o := p.got[k]
	if len(o) != len(p.srcs) {
		o = make([]outcome, len(p.srcs))
		p.got[k] = o
	}
	if fs == nil && err != nil && o[i].frames != nil {
		o[i].err, o[i].done = err, true // keep the last good frames
	} else {
		o[i] = outcome{fs, err, true}
	}
	var all []frame.Frame
	var first error
	for _, x := range o {
		if !x.done {
			return nil, nil, false // wait for the rest
		}
		if first == nil {
			first = x.err
		}
		if x.frames == nil {
			return nil, x.err, true
		}
		all = append(all, x.frames...)
	}
	if len(o) == 1 {
		all = o[0].frames
	}
	return all, first, true
}

// took records how long a full fetch of source id for window k took.
func (p *pane) took(k, id string, d time.Duration) {
	for i, src := range p.srcs {
		if src.ID() != id {
			continue
		}
		t := p.fetchTook[k]
		if len(t) != len(p.srcs) {
			t = make([]time.Duration, len(p.srcs))
			p.fetchTook[k] = t
		}
		t[i] = d
	}
}

// slow is the longest last full fetch of window k when over data.Slow.
func (p *pane) slow(k string) time.Duration {
	var d time.Duration
	for _, t := range p.fetchTook[k] {
		d = max(d, t)
	}
	if d <= data.Slow {
		return 0
	}
	return d
}

// context is what the pane's own state adds to a widget's DrawContext.
func (p *pane) context(ctx widgets.DrawContext) widgets.DrawContext {
	ctx.Slow = p.slow(ctx.Window.Key)
	ctx.Desc = p.desc
	ctx.Subtitle, ctx.CaptionText = p.spec.Subtitle, p.spec.Caption
	ctx.Placeholder = p.placeholder
	ctx.Rejected = p.rejected[ctx.Window.Key]
	return ctx
}

// name is the pane's title with its data's short name, for the header.
func (p *pane) name() string {
	n := ""
	if p.spec.Subtitle != nil {
		n = *p.spec.Subtitle
	} else if len(p.desc) > 0 {
		n = p.desc[0].Name
	}
	return widgets.Title(p.spec.Title, n)
}

// unknown stands in for a widget that couldn't be built: a box that says why.
type unknown struct {
	spec config.Pane
	why  string
}

func (unknown) SetData(data.Window, []frame.Frame, error) {}
func (u unknown) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	in := c.Box(r, widgets.Title(u.spec.Type, u.spec.Title), "")
	widgets.Border(c, r, ctx)
	widgets.Center(c, in, u.why, render.Accent)
}
func (unknown) Key(string) bool         { return false }
func (unknown) Mouse(tea.MouseMsg) bool { return false }
func (unknown) Hints() []widgets.Hint   { return nil }

// placeholder is the <placeholder> that keeps spec from fetching: the
// first one left in it, except in demo mode, where demo data fills them.
func (m *Model) placeholder(d *config.Dashboard, spec config.Pane) string {
	if m.o.Demo != nil {
		return ""
	}
	return d.Placeholder(spec)
}

// ---------- connections ----------

// connection is the open connection called name in d (opened on first
// use, and again when its settings change). One that can't open, or that
// d doesn't declare, fails every query with why, so its panes say so.
func (m *Model) connection(d *config.Dashboard, name string) connect.Connection {
	if m.o.Demo != nil {
		return m.o.Demo
	}
	if c, ok := m.o.Connections[name]; ok {
		return c
	}
	cfg, ok := d.Connection(name)
	if !ok {
		return connect.Open(d, m.o.Connectors, name)
	}
	b, _ := json.Marshal(cfg.Settings)
	key := name + "\x00" + cfg.Type + "\x00" + string(b)
	if c, ok := m.conns[key]; ok {
		return c
	}
	c := connect.Open(d, m.o.Connectors, name)
	m.conns[key] = c
	return c
}

// memoryOnly are the IDs of d's connections whose results stay off disk
// (cache: false): the ones it declares and the ones its queries use.
func (m *Model) memoryOnly(d *config.Dashboard) []string {
	if m.o.Demo != nil {
		return nil
	}
	names := map[string]bool{}
	for n := range d.Connections {
		names[n] = true
	}
	for _, p := range d.Panes {
		for _, q := range p.AllQueries() {
			names[q.ConnectionName()] = true
		}
	}
	if rs, err := d.ResolveParams(m.pick); err == nil { // a list's connection too (#241)
		for _, r := range rs {
			if r.Query != nil {
				names[r.Query.Connection] = true
			}
		}
	}
	var ids []string
	for n := range names {
		if cfg, ok := d.Connection(n); ok && cfg.MemoryOnly() {
			ids = append(ids, connect.ID(m.connection(d, n)))
		}
	}
	return ids
}

// paneContext is p's DrawContext, with what the pane says while a
// parameter it uses has no value (#241).
func (m *Model) paneContext(p *pane, ctx widgets.DrawContext) widgets.DrawContext {
	ctx = p.context(ctx)
	if p.choose != "" {
		ctx.Choose = m.chooseNote(p.choose)
	}
	return ctx
}

// chooseNote says why parameter name has no value: its list is running,
// failed or empty, or it waits to be chosen (#241).
func (m *Model) chooseNote(name string) string {
	for _, r := range m.params {
		if r.Name != name {
			continue
		}
		cl, listed := m.choices[name]
		if !listed || cl.waiting { // its list waits on an earlier one: say why that has none
			for _, e := range m.params {
				if e.Name != name && slices.Contains(r.Refs, e.Name) && config.CheckValue(e.Value) != nil {
					return m.chooseNote(e.Name)
				}
			}
		}
		switch {
		case !r.Discovered() || !listed || cl.waiting:
		case cl.loading && len(cl.items) == 0:
			return "listing " + r.Title() + "…"
		case cl.err != nil:
			return r.Title() + " couldn't be listed (press p)"
		case len(cl.items) == 0:
			return "no choices for " + r.Title()
		}
		return "choose " + r.Title() + " first (press p)"
	}
	return ""
}
