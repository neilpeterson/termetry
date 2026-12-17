package app

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// paramDash uses an env parameter in a line's and a stat's resource and in
// a title. IDs are placeholders.
const paramDash = `name: params
parameters:
  - name: env
    type: choice
    choices: [prod, staging, dev]
  - name: region
    type: text
    default: westus2
panes:
  - title: ${env} requests
    type: line
    query: {kind: metrics, resource: "/subscriptions/s/resourceGroups/rg-${env}/providers/Microsoft.Web/sites/web", metric: Requests}
  - title: failures
    type: stat
    height: 9
    query: {kind: metrics, resource: "/subscriptions/s/resourceGroups/rg-${env}/providers/Microsoft.Web/sites/web", metric: Failures}
`

// recorder wraps conn(5) and records each query's resource and window.
func recorder() (*connect.Fake, func() []string) {
	f := conn(5)
	var mu sync.Mutex
	var asked []string
	inner := f.Fn
	f.SetFn(func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		mu.Lock()
		asked = append(asked, read(q).Metric+" "+read(q).Resource[strings.Index(read(q).Resource, "rg-"):strings.Index(read(q).Resource, "/providers")]+" "+w.Key)
		mu.Unlock()
		return inner(q, w)
	})
	return f, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := asked
		asked = nil
		return out
	}
}

func keyMsg(m *Model, msg tea.KeyMsg) {
	_, cmd := m.Update(msg)
	run(m, cmd)
}

func typeText(m *Model, s string) {
	keyMsg(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

// TestParamsCacheKeys: a parameter's value is part of every cache key, the
// stat previous window's included; changing it refetches only what it
// changes, keeps the zoom, and never touches the file's form.
func TestParamsCacheKeys(t *testing.T) {
	d := parse(t, paramDash)
	f, asked := recorder()
	loader := data.NewLoader("")
	m := open(t, Options{Dashboard: d, Connections: conns(f), Loader: loader})
	w := m.Window()
	got := strings.Join(asked(), "\n")
	for _, want := range []string{"Requests rg-prod " + w.Key, "Failures rg-prod " + w.Key, "Failures rg-prod " + data.PrevPrefix + w.Key} {
		if !strings.Contains(got, want) {
			t.Errorf("first load misses %q:\n%s", want, got)
		}
	}
	if m.ps[0].spec.Title != "prod requests" || !strings.Contains(plain(m), "prod requests") {
		t.Errorf("title %q", m.ps[0].spec.Title)
	}
	prodLine, prodStat := m.ps[0].srcs[0], m.ps[1].srcs[0]

	m.zooms = append(m.zooms, data.ZoomWindow(w.Start.Add(w.End.Sub(w.Start)/2), w.End))
	zw := m.Window()
	asked()
	run(m, m.setParam("env", "staging"))
	if len(m.zooms) != 1 {
		t.Error("changing a parameter dropped the zoom")
	}
	got = strings.Join(asked(), "\n")
	for _, want := range []string{"Requests rg-staging " + zw.Key, "Failures rg-staging " + zw.Key, "Failures rg-staging " + data.PrevPrefix + zw.Key} {
		if !strings.Contains(got, want) {
			t.Errorf("after the change, missing %q:\n%s", want, got)
		}
	}
	stLine, stStat := m.ps[0].srcs[0], m.ps[1].srcs[0]
	if stLine.ID() == prodLine.ID() || stStat.ID() == prodStat.ID() {
		t.Fatal("cache keys don't differ by parameter value")
	}
	for _, c := range []struct {
		src connect.Source
		win data.Window
	}{{prodStat, w}, {stStat, zw}} {
		src, win := c.src, c.win
		if _, ok := loader.Cached(src, win); !ok {
			t.Errorf("%s: current window not cached", src.ID())
		}
		if _, ok := loader.Cached(src, data.Previous(win)); !ok {
			t.Errorf("%s: previous window not cached", src.ID())
		}
	}
	if _, ok := loader.Cached(stStat, w); ok {
		t.Error("staging's data was cached under prod's window key")
	}
	if m.ps[0].spec.Title != "staging requests" {
		t.Errorf("title %q", m.ps[0].spec.Title)
	}
	// the dashboard is the file's form: ${env} and the default
	if m.Dashboard().Panes[0].Title != "${env} requests" || m.Dashboard().Parameters[0].Default != "" {
		t.Error("the selection leaked into the dashboard")
	}
	// back to prod: cached data shows at once, without waiting
	m.zooms = nil
	run(m, m.setParam("env", "prod"))
	if m.ps[0].srcs[0].ID() != prodLine.ID() {
		t.Error("back to prod reads prod's key")
	}
}

// TestParamsSurviveApply: a reload or restore keeps the session's
// selection; a selection the new file no longer allows falls back.
func TestParamsSurviveApply(t *testing.T) {
	d := parse(t, paramDash)
	m := open(t, Options{Dashboard: d, Connections: conns(conn(5)), Params: map[string]string{"env": "dev"}})
	if v := config.Values(m.Params())["env"]; v != "dev" {
		t.Fatalf("-param start value: %s", v)
	}
	nd := d.Clone()
	nd.Panes[1].Title = "errors"
	run(m, m.apply(nd))
	if v := config.Values(m.Params())["env"]; v != "dev" || m.ps[0].spec.Title != "dev requests" {
		t.Errorf("after an apply: %s, %q", v, m.ps[0].spec.Title)
	}
	nd = nd.Clone()
	nd.Parameters[0].Choices = []string{"prod", "staging"}
	run(m, m.apply(nd))
	if v := config.Values(m.Params())["env"]; v != "prod" {
		t.Errorf("a removed choice falls back to the default, got %s", v)
	}
}

// TestParamsFlyout: p opens the fly-out; enter opens a parameter's
// choices; typing filters; enter applies; esc backs out.
func TestParamsFlyout(t *testing.T) {
	m := open(t, Options{Dashboard: parse(t, paramDash), Connections: conns(conn(5))})
	out := plain(m)
	if !strings.Contains(out, "env: prod") || !strings.Contains(out, "region: westus2") {
		t.Fatalf("parameter row:\n%s", firstLines(out, 1))
	}
	key(m, "p")
	if !m.pp.open || !strings.Contains(plain(m), "p parameters") {
		t.Fatal("p opens the fly-out")
	}
	key(m, "enter")
	if !m.pp.picking {
		t.Fatal("enter opens the choices")
	}
	typeText(m, "st")
	if opts := m.filtered(m.params[0]); len(opts) != 1 || opts[0].Value != "staging" {
		t.Fatalf("filter st: %+v", opts)
	}
	if out := plain(m); !strings.Contains(out, "› st") || !strings.Contains(out, "staging") || strings.Contains(out, "● prod") {
		t.Errorf("filtered list:\n%s", out)
	}
	key(m, "enter")
	if m.pp.picking || config.Values(m.Params())["env"] != "staging" {
		t.Fatalf("enter applies: %v", config.Values(m.Params()))
	}
	if out := plain(m); !strings.Contains(out, "env: staging") || !strings.Contains(out, "staging requests") {
		t.Errorf("after applying:\n%s", out)
	}
	// keys typed into the filter don't act on the dashboard
	key(m, "enter")
	typeText(m, "q")
	if !m.pp.open || m.pp.filter != "q" {
		t.Error("q in the filter types, it doesn't quit")
	}
	key(m, "enter") // no match: refused, stays open
	if !m.pp.picking || m.pp.err == "" {
		t.Error("enter with no match")
	}
	key(m, "esc")
	if m.pp.picking || !m.pp.open {
		t.Error("esc backs out to the list")
	}
	// a text parameter: the typed value is checked by the value rule
	key(m, "down")
	key(m, "enter")
	if m.pp.filter != "westus2" {
		t.Errorf("a text parameter starts from its value, got %q", m.pp.filter)
	}
	for range len("westus2") {
		keyMsg(m, tea.KeyMsg{Type: tea.KeyBackspace})
	}
	typeText(m, "x' or 1==1")
	key(m, "enter")
	if !m.pp.picking || !strings.Contains(m.pp.err, "letters, digits") {
		t.Errorf("an injected value was accepted: %q", m.pp.err)
	}
	for range len("x' or 1==1") {
		keyMsg(m, tea.KeyMsg{Type: tea.KeyBackspace})
	}
	typeText(m, "eastus")
	key(m, "enter")
	if config.Values(m.Params())["region"] != "eastus" {
		t.Errorf("text value %v", config.Values(m.Params()))
	}
	key(m, "esc")
	if m.pp.open {
		t.Error("esc closes the fly-out")
	}
	// a dashboard without parameters says so
	m2 := newModel(t, 160, 50, 5)
	key(m2, "p")
	if m2.pp.open || !strings.Contains(m2.note, "no parameters") {
		t.Error("p without parameters")
	}
}

func firstLines(s string, n int) string {
	ls := strings.SplitN(s, "\n", n+1)
	return strings.Join(ls[:min(n, len(ls))], "\n")
}

// TestParamsRowWidths (#241): the parameters sit in their own row, so the
// header keeps its name and tabs at any width; the row lists what fits
// and counts the rest.
func TestParamsRowWidths(t *testing.T) {
	src := "name: clip\nparameters:\n"
	for _, n := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"} {
		src += "  - {name: " + n + ", type: text, default: value-" + n + "}\n"
	}
	src += "panes:\n  - {title: a, type: line, query: {kind: metrics, resource: " + res + ", metric: M}}\n"
	m := open(t, Options{Dashboard: parse(t, src), Connections: conns(conn(5))})
	for _, w := range []int{MinW, 100, 140} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		head := strings.Split(plain(m), "\n")[0]
		if !strings.Contains(head, "termetry  ›  clip") || !strings.HasSuffix(strings.TrimSpace(head), "30d") || (w >= 100 && !strings.Contains(head, "? commands")) {
			t.Errorf("at %d columns the name and tabs stay whole:\n%s", w, head)
		}
		if row := strings.Split(plain(m), "\n")[paramRowY]; strings.Contains(head, "alpha") || !strings.Contains(row, "alpha: value-alpha") || strings.Contains(row, "hotel") || !strings.Contains(row, "+") {
			t.Errorf("at %d columns the row clips from the end with +n:\n%s", w, row)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if head := strings.Split(plain(m), "\n")[0]; !strings.Contains(head, "p parameters") {
		t.Errorf("at 120 columns the p hint shows, ahead of the status:\n%s", head)
	}
	m.Update(tea.WindowSizeMsg{Width: 400, Height: 30})
	if row := strings.Split(plain(m), "\n")[paramRowY]; !strings.Contains(row, "hotel: value-hotel") || strings.Contains(row, "+") {
		t.Errorf("wide: every parameter shows:\n%s", row)
	}
}

// TestParamsDiscovered (#241): a query parameter's choices come from its
// query, run on its connection like a pane's (the first text column, the
// second as labels); a list that uses an earlier parameter follows its
// choice; a failed list marks the parameter with ! and keeps the default.
// IDs are placeholders.
func TestParamsDiscovered(t *testing.T) {
	const subA, subB = "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b"
	var mu sync.Mutex
	var lists []string
	fail := false
	text := func(name string, vs ...string) frame.Field {
		out := make([]any, len(vs))
		for i, v := range vs {
			out[i] = v
		}
		return frame.Field{Name: name, Type: frame.String, Values: out}
	}
	ch := conn(5)
	panes := ch.Fn
	ch.Fn = func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		var v struct{ Kind, Subscription string }
		json.Unmarshal(q.Fields, &v)
		if v.Kind != "subscriptions" && v.Kind != "resource-groups" {
			return panes(q, w)
		}
		mu.Lock()
		defer mu.Unlock()
		lists = append(lists, v.Kind+":"+v.Subscription)
		if fail {
			return nil, errors.New("denied")
		}
		f := frame.Frame{Meta: frame.Meta{Type: frame.Table}}
		if v.Kind == "subscriptions" {
			f.Fields = []frame.Field{text("id", subA, subB, "bad value'", subA), text("name", "alpha", "bravo", "x", "again")}
		} else {
			f.Fields = []frame.Field{text("name", "rg-"+v.Subscription[len(v.Subscription)-1:])}
		}
		return []frame.Frame{f}, nil
	}
	d := parse(t, `name: disc
parameters:
  - {name: sub, type: query, default: `+subA+`, query: {connection: azure, kind: subscriptions}}
  - {name: rg, type: query, default: rg-a, query: {connection: azure, kind: resource-groups, subscription: "${sub}"}}
connections:
  azure: {type: azure}
panes:
  - {title: a, type: line, query: {connection: azure, kind: metrics, resource: "/subscriptions/${sub}/resourceGroups/${rg}/providers/Microsoft.Web/sites/w", metric: M}}
`)
	m := New(Options{Dashboard: d, Connections: map[string]connect.Connection{"azure": ch}})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	run2(m, m.listChoices())
	if got := strings.Join(lists, ","); got != "subscriptions:,resource-groups:"+subA {
		t.Errorf("listed %s", got)
	}
	if opts := m.options(m.params[0]); len(opts) != 2 || opts[1].Label != "bravo" {
		t.Errorf("a value the rule refuses is never offered: %+v", opts)
	}
	key(m, "p")
	key(m, "enter")
	typeText(m, "brav")
	key(m, "enter")
	if v := config.Values(m.Params()); v["sub"] != subB {
		t.Fatalf("chose %v", v)
	}
	run2(m, m.listChoices())
	if !strings.Contains(strings.Join(lists, ","), "resource-groups:"+subB) {
		t.Errorf("the group list follows the subscription: %v", lists)
	}
	// rg-a isn't in subB's list, but a default missing from the list stays
	if opts := m.options(m.params[1]); len(opts) != 2 || opts[0].Value != "rg-b" || opts[1].Value != "rg-a" {
		t.Errorf("group options %+v", opts)
	}
	// a failed list: ! on the chip and the row, the default kept
	fail = true
	m2 := New(Options{Dashboard: d, Connections: map[string]connect.Connection{"azure": ch}})
	m2.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	run2(m2, m2.listChoices())
	if !m2.failed("sub") || config.Values(m2.Params())["sub"] != subA {
		t.Error("a failed list keeps the default and marks the parameter")
	}
	if row := strings.Split(plain(m2), "\n")[paramRowY]; !strings.Contains(row, "sub: "+subA+"!") {
		t.Errorf("row:\n%s", row)
	}
}

// run2 is run that also feeds choices back in.
func run2(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			run2(m, c)
		}
	case choicesMsg, data.Msg:
		_, next := m.Update(msg)
		run2(m, next)
	}
}

// TestParamPicksConnection (#237): picking a value moves the pane's query to
// another connection, in queries: too, with its own cached data.
func TestParamPicksConnection(t *testing.T) {
	const q = `{connection: "${env}", kind: metrics, resource: "/subscriptions/s/resourceGroups/rg-x/providers/Microsoft.Web/sites/web", metric: Requests}`
	d := parse(t, `name: p
parameters:
  - {name: env, type: choice, choices: [preprod, prod]}
connections:
  preprod: {type: azure}
  prod: {type: azure}
panes:
  - {title: one, type: line, query: `+q+`}
  - {title: two, type: line, queries: [`+q+`]}
`)
	pre, asked1 := recorder()
	prod, asked2 := recorder()
	m := New(Options{Dashboard: d, Connections: map[string]connect.Connection{"preprod": pre, "prod": prod}})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	run(m, m.load())
	if len(asked1()) == 0 || len(asked2()) != 0 {
		t.Fatal("it opens on the first choice")
	}
	run(m, m.setParam("env", "prod"))
	if len(asked1()) != 0 || len(asked2()) == 0 {
		t.Error("picking prod reads prod only")
	}
	for i, p := range m.ps {
		if len(p.srcs) != 1 || p.srcs[0].Conn != connect.Connection(prod) {
			t.Errorf("pane %d isn't on prod", i+1)
		}
	}
}

// TestParamsChipClick (#241): clicking a header chip opens that
// parameter's choices; a list waiting on an earlier <placeholder> says so
// without the failure mark.
func TestParamsRowClick(t *testing.T) {
	ch := conn(5)
	d := parse(t, `name: chips
parameters:
  - {name: sub, type: query, default: "<subscription-id>", query: {connection: azure, kind: subscriptions}}
  - {name: rg, type: query, default: rg-a, query: {connection: azure, kind: resource-groups, subscription: "${sub}"}}
connections:
  azure: {type: azure}
panes:
  - {title: a, type: text, options: {content: hi}}
`)
	m := New(Options{Dashboard: d, Connections: map[string]connect.Connection{"azure": ch}})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	run2(m, m.listChoices())
	if m.failed("rg") || m.choices["rg"].err == nil || m.choices["rg"].err.Error() != "choose sub first" {
		t.Errorf("rg waits on sub, and isn't marked failed: %+v", m.choices["rg"])
	}
	lines := strings.Split(plain(m), "\n")
	if !strings.Contains(lines[0], "p parameters") || strings.Contains(lines[0], "rg-a") {
		t.Errorf("the header has the p hint and no parameters:\n%s", lines[0])
	}
	if strings.TrimSpace(lines[1]) != "" || strings.TrimSpace(lines[paramRowY+1]) != "" {
		t.Errorf("blank rows above and below the parameter row:\n%q\n%q", lines[1], lines[paramRowY+1])
	}
	row := lines[paramRowY]
	if strings.Contains(row, "rg-a!") {
		t.Errorf("a waiting list shows !:\n%s", row)
	}
	x := strings.Index(row, "rg: rg-a")
	if x < 0 {
		t.Fatalf("no rg in the parameter row:\n%s", row)
	}
	x = len([]rune(row[:x])) + 1
	m.Update(tea.MouseMsg{X: x, Y: paramRowY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if !m.pp.open || !m.pp.picking || m.pp.idx != 1 {
		t.Errorf("a click on rg in the row opens its choices: %+v", m.pp)
	}
	if out := plain(m); !strings.Contains(out, "choose sub first") || !strings.Contains(out, "or type a value") {
		t.Errorf("the waiting list says why:\n%s", out)
	}
}

func TestParamsRowClips(t *testing.T) {
	d := parse(t, `name: many
parameters:
  - {name: cluster, type: choice, choices: [aks-prometheus-lab-001-msft]}
  - {name: ns, type: choice, choices: [gatekeeper-system]}
  - {name: env, type: choice, choices: [prod]}
  - {name: region, type: choice, choices: [eastus2]}
  - {name: tier, type: choice, choices: [gold]}
panes:
  - {title: a, type: text, options: {content: hi}}
`)
	m := New(Options{Dashboard: d})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	row := strings.Split(plain(m), "\n")[paramRowY]
	if !strings.Contains(row, "cluster: aks-prometheus-lab-001-msft   ns: gatekeeper-system") || !strings.Contains(row, "tier: gold") || strings.Contains(row, "+") {
		t.Errorf("all five fit at 160 columns:\n%s", row)
	}
	if m.paneArea().Y != paramRowY+2 {
		t.Errorf("panes start after a blank row under the parameters: %d", m.paneArea().Y)
	}
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 40})
	row = strings.Split(plain(m), "\n")[paramRowY]
	if !strings.Contains(row, "…") || !strings.Contains(row, "+") || strings.Contains(row, "tier") {
		t.Errorf("at 70 columns long values shorten, then the rest are counted:\n%s", row)
	}
	last := m.paramSpans[len(m.paramSpans)-1]
	m.Update(tea.MouseMsg{X: last.from, Y: paramRowY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if !last.more || !m.pp.open || m.pp.picking || m.pp.idx != last.idx {
		t.Errorf("a click on +n opens p at the first hidden one: %+v %+v", last, m.pp)
	}
}

// TestParamsChooseFirst (#241): a pane whose placeholder is an unpicked
// parameter's value says to choose it; one whose placeholder is the
// file's own still says to fill it in.
func TestParamsChooseFirst(t *testing.T) {
	d := parse(t, `name: choose
parameters:
  - {name: sub, label: Subscription, type: text, default: "<subscription-id>"}
panes:
  - {title: picked, type: line, query: {kind: metrics, resource: "/subscriptions/${sub}/resourceGroups/rg/providers/Microsoft.Web/sites/x", metric: M}}
  - {title: filed, type: line, query: {kind: metrics, resource: "/subscriptions/<sub-id>/resourceGroups/rg/providers/Microsoft.Web/sites/x", metric: M}}
`)
	m := open(t, Options{Dashboard: d, Connections: conns(conn(5))})
	out := plain(m)
	if !strings.Contains(out, "choose Subscription first (press p)") {
		t.Errorf("a parameter's placeholder says to choose it:\n%s", out)
	}
	if !strings.Contains(out, "fill in this pane's <sub-id> in the dashboard") {
		t.Errorf("the file's own placeholder still says to fill it in:\n%s", out)
	}
}

// TestParamsNoValidValue (#241): a list whose values all fail the value
// rule failed, as termetry check says, so its parameter is marked.
func TestParamsNoValidValue(t *testing.T) {
	m := open(t, Options{Dashboard: parse(t, paramDash), Connections: conns(conn(5))})
	if m.choices == nil {
		m.choices = map[string]choiceList{}
	}
	m.choices["env"] = choiceList{key: "k", loading: true}
	m.onChoices(choicesMsg{name: "env", key: "k", items: []connect.Choice{{Value: "repo::tag"}, {Value: "a;b"}}})
	if !m.failed("env") || m.choices["env"].err != config.ErrNoValidValue {
		t.Errorf("all refused: failed with the value rule: %+v", m.choices["env"])
	}
	m.choices["env"] = choiceList{key: "k2", loading: true}
	m.onChoices(choicesMsg{name: "env", key: "k2", items: []connect.Choice{{Value: "repo::tag"}, {Value: "ok"}}})
	if m.failed("env") || len(m.choices["env"].items) != 1 {
		t.Errorf("some pass: the rest are left out quietly: %+v", m.choices["env"])
	}
}

// TestParamsResetCarried (#241): a value picked in p that a new listing
// no longer has moves to the first choice; a -param value is kept.
func TestParamsResetCarried(t *testing.T) {
	d := parse(t, paramDash)
	m := New(Options{Dashboard: d, Params: map[string]string{"region": "westus2"}})
	m.choices = map[string]choiceList{"env": {key: "k", loading: true}, "region": {key: "r", loading: true, relisted: true}}
	m.pick["env"] = "staging"
	m.onChoices(choicesMsg{name: "env", key: "k", items: []connect.Choice{{Value: "dev"}, {Value: "prod"}}})
	if m.pick["env"] != "staging" {
		t.Errorf("not a re-list: a value typed in p stays: %q", m.pick["env"])
	}
	m.choices["env"] = choiceList{key: "k2", loading: true, relisted: true}
	m.onChoices(choicesMsg{name: "env", key: "k2", items: []connect.Choice{{Value: "dev"}, {Value: "prod"}}})
	if m.pick["env"] != "dev" {
		t.Errorf("a carried value a re-list no longer has goes to the first: %q", m.pick["env"])
	}
	m.onChoices(choicesMsg{name: "region", key: "r", items: []connect.Choice{{Value: "eastus"}}})
	if m.pick["region"] != "westus2" {
		t.Errorf("a -param value is kept: %q", m.pick["region"])
	}
}

// TestParamsChoicePaging (#241): pgdown, pgup, home and end move through
// a long list.
func TestParamsChoicePaging(t *testing.T) {
	m := New(Options{Dashboard: parse(t, `name: long
parameters:
  - {name: sub, type: query, default: v000, query: {connection: azure, kind: subscriptions}}
connections: {azure: {type: azure}}
panes:
  - {title: a, type: text, options: {content: hi}}
`)})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	var items []connect.Choice
	for i := range 100 {
		items = append(items, connect.Choice{Value: "v" + strconv.Itoa(1000+i)})
	}
	m.choices = map[string]choiceList{"sub": {items: items}}
	m.pp = paramState{open: true, picking: true}
	plain(m)
	page := m.pp.page
	for _, c := range []struct {
		k    tea.KeyType
		want int
	}{{tea.KeyPgDown, page}, {tea.KeyPgDown, 2 * page}, {tea.KeyPgUp, page}, {tea.KeyEnd, 100}, {tea.KeyHome, 0}} {
		m.Update(tea.KeyMsg{Type: c.k})
		if m.pp.cur != c.want {
			t.Errorf("%v: cursor %d, want %d (page %d)", c.k, m.pp.cur, c.want, page)
		}
	}
}

// TestParamsLabelRoom (#241): a long label gets the room and a long value
// (an ID) shortens first.
func TestParamsLabelRoom(t *testing.T) {
	m := New(Options{Dashboard: parse(t, `name: long
parameters:
  - {name: sub, type: query, default: x, query: {connection: azure, kind: subscriptions}}
connections: {azure: {type: azure}}
panes:
  - {title: a, type: text, options: {content: hi}}
`)})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.choices = map[string]choiceList{"sub": {items: []connect.Choice{{Value: "492dc1f7-1312-4507-8e35-164340c64228", Label: "SC Customer Care Services"}}}}
	m.pp = paramState{open: true, picking: true}
	if out := plain(m); !strings.Contains(out, "SC Customer Care Services") || !strings.Contains(out, "492dc1") {
		t.Errorf("the whole label, and the start of the ID:\n%s", out)
	}
}

// TestHeaderBarNeedsKeys: at a width with no room for a key, the header
// draws no bar after the dashboard's name.
func TestHeaderBarNeedsKeys(t *testing.T) {
	m := New(Options{Dashboard: parse(t, paramDash)})
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 30})
	head := strings.Split(plain(m), "\n")[0]
	if strings.Contains(head, "│") && !strings.Contains(head, "commands") {
		t.Errorf("a bar with no key after it:\n%s", head)
	}
}

// listDash has a query parameter with no default, a second that uses it
// only through its connection, and a pane that uses the second.
const listDash = `name: lists
parameters:
  - {name: env, type: query, query: {connection: azure, kind: logs, kql: Envs}}
  - {name: ns, type: query, query: {connection: "${env}", kind: logs, kql: Namespaces}}
connections:
  azure: {type: azure, workspace: 00000000-0000-0000-0000-000000000000}
  a: {type: azure, workspace: 00000000-0000-0000-0000-000000000000}
  b: {type: azure, workspace: 00000000-0000-0000-0000-000000000000}
panes:
  - {title: "pods in ${ns}", type: table, query: {connection: azure, kind: logs, kql: "Pods | where ns == '${ns}'"}}
`

// listFake answers each list query with its rows, counting the calls.
func listFake(calls *int, rows map[string][]any, fail map[string]bool) *connect.Fake {
	return &connect.Fake{Fn: func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		var v struct{ KQL string }
		json.Unmarshal(q.Fields, &v)
		*calls++
		if fail[v.KQL] {
			return nil, errors.New("denied")
		}
		vals, ok := rows[v.KQL]
		if !ok {
			return logRows(1), nil
		}
		return []frame.Frame{{Meta: frame.Meta{Type: frame.Table}, Fields: []frame.Field{{Name: "name", Type: frame.String, Values: vals}}}}, nil
	}}
}

// TestParamsFirstListed (#241): a query parameter with no default takes
// its first listed value, and a list that uses it only in its connection
// waits for it (it follows ${env}, not the value's text).
func TestParamsFirstListed(t *testing.T) {
	calls := 0
	f := listFake(&calls, map[string][]any{"Envs": {"a", "b"}, "Namespaces": {"kube-system", "default"}}, nil)
	m := New(Options{Dashboard: parse(t, listDash), Connections: map[string]connect.Connection{"azure": f, "a": f, "b": f}})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if m.params[0].Value != "<env>" || m.params[1].Value != "<ns>" {
		t.Fatalf("before listing: %q %q", m.params[0].Value, m.params[1].Value)
	}
	cmd := m.listChoices()
	if c := m.choices["ns"]; !c.waiting {
		t.Errorf("ns waits on env through its connection: %+v", c)
	}
	run(m, cmd)
	if m.pick["env"] != "a" || m.pick["ns"] != "kube-system" {
		t.Errorf("first listed: env %q ns %q", m.pick["env"], m.pick["ns"])
	}
}

// TestParamsChooseNote (#241): a pane whose parameter has no value says
// why: listing, couldn't be listed, or no choices.
func TestParamsChooseNote(t *testing.T) {
	m := New(Options{Dashboard: parse(t, listDash), Connections: conns(conn(1))})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	for _, c := range []struct {
		cl   choiceList
		want string
	}{
		{choiceList{loading: true}, "listing env…"},
		{choiceList{err: errors.New("denied")}, "env couldn't be listed (press p)"},
		{choiceList{}, "no choices for env"},
		{choiceList{items: []connect.Choice{{Value: "a"}}}, "choose env first (press p)"},
	} {
		m.choices = map[string]choiceList{"env": c.cl}
		if got := m.chooseNote("env"); got != c.want {
			t.Errorf("%+v: %q, want %q", c.cl, got, c.want)
		}
	}
	m.choices = map[string]choiceList{"env": {loading: true}}
	if out := plain(m); !strings.Contains(out, "listing env…") {
		t.Errorf("the pane says why:\n%s", out)
	}
	m.choices = map[string]choiceList{"env": {}}
	m.pp = paramState{open: true, picking: true}
	if out := plain(m); !strings.Contains(out, "no choices listed; type a value") {
		t.Errorf("p says the list is empty:\n%s", out)
	}
}

// TestParamsListCache (#241): a list is cached; the next run shows the
// cached choices at once while it lists again, and a failed refresh keeps
// them, marked failed.
func TestParamsListCache(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	rows := map[string][]any{"Envs": {"a", "b"}}
	f := listFake(&calls, rows, nil)
	m := New(Options{Dashboard: parse(t, listDash), Connections: map[string]connect.Connection{"azure": f, "a": f, "b": f}, Loader: data.NewLoader(dir)})
	run(m, m.listChoices())

	fail := map[string]bool{"Envs": true}
	f2 := listFake(&calls, rows, fail)
	m2 := New(Options{Dashboard: parse(t, listDash), Connections: map[string]connect.Connection{"azure": f2, "a": f2, "b": f2}, Loader: data.NewLoader(dir)})
	cmd := m2.listChoices()
	msgs := cmd().(tea.BatchMsg)
	first := msgs[0]()
	if cm, ok := first.(choicesMsg); !ok || !cm.cached || len(cm.items) != 2 {
		t.Fatalf("the cached list comes first: %+v", first)
	}
	run(m2, cmd)
	if c := m2.choices["env"]; len(c.items) != 2 || c.err == nil {
		t.Errorf("a failed refresh keeps the cached list, marked failed: %+v", c)
	}
	if m2.pick["env"] != "a" {
		t.Errorf("the first listed value comes from the cache: %q", m2.pick["env"])
	}
}

// TestParamsCachedKeptOnFailure (#241, review): a fresh listing that fails
// before the cached message is handled still keeps the cached choices.
func TestParamsCachedKeptOnFailure(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	f := listFake(&calls, map[string][]any{"Envs": {"a", "b"}}, nil)
	m := New(Options{Dashboard: parse(t, listDash), Connections: map[string]connect.Connection{"azure": f, "a": f, "b": f}, Loader: data.NewLoader(dir)})
	run(m, m.listChoices())
	f2 := listFake(&calls, nil, map[string]bool{"Envs": true})
	m2 := New(Options{Dashboard: parse(t, listDash), Connections: map[string]connect.Connection{"azure": f2, "a": f2, "b": f2}, Loader: data.NewLoader(dir)})
	msgs := m2.listChoices()().(tea.BatchMsg)
	fresh := msgs[len(msgs)-1]()
	m2.Update(fresh) // the failure arrives first
	if c := m2.choices["env"]; len(c.items) != 2 || c.err == nil {
		t.Errorf("the cached choices stay, marked failed: %+v", c)
	}
}
