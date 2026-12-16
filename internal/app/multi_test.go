package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
)

// multiDash has a multi choice parameter with All, used in a KQL query,
// and a multi query parameter (#249). IDs are placeholders.
const multiDash = `name: multi
parameters:
  - name: ns
    type: choice
    choices: [web, api, jobs]
    multi: true
    all: true
    default: [web, api]
  - name: pod
    type: query
    query: {connection: la, kind: logs, kql: 'Pods | where ns in (${ns}) | project name'}
    multi: true
    all: true
connections:
  la: {type: azure, workspace: 00000000-0000-0000-0000-000000000001}
panes:
  - title: ${ns} requests
    type: table
    query: {connection: la, kind: logs, kql: 'Requests | where ns in (${ns}) and pod in (${pod})'}
`

func kql(m *Model) string {
	for _, p := range m.res.Panes[0].Query.Params {
		if p.Key == "kql" {
			return p.Value.(string)
		}
	}
	return ""
}

func space(m *Model) { keyMsg(m, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}) }

// TestMultiPick (#249): space toggles, enter applies, All clears the
// others, nothing ticked is All; the row shows the first value and +n.
func TestMultiPick(t *testing.T) {
	m := New(Options{Dashboard: parse(t, multiDash)})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	if got := m.shownValue(m.params[0]); got != "web, +1" {
		t.Errorf("row: %q", got)
	}
	if m.res.Panes[0].Title != "web, api requests" {
		t.Errorf("title: %q", m.res.Panes[0].Title)
	}
	m.pickParam(0)
	opts := m.filtered(m.params[0])
	if opts[0].Value != config.AllToken || len(opts) != 4 {
		t.Fatalf("All first: %v", opts)
	}
	if m.pp.cur != 1 || !m.pp.picking {
		t.Errorf("cursor on the first picked: %d", m.pp.cur)
	}
	keyMsg(m, tea.KeyMsg{Type: tea.KeyEnd})
	space(m) // jobs
	if strings.Join(m.pp.ticked, ",") != "web,api,jobs" || m.pp.filter != "" {
		t.Fatalf("toggle: %v %q", m.pp.ticked, m.pp.filter)
	}
	keyMsg(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.pick["ns"] != "web,api,jobs" || !strings.Contains(kql(m), "ns in ('web','api','jobs')") {
		t.Errorf("apply: %q %q", m.pick["ns"], kql(m))
	}
	if got := m.flyValue(m.params[0]); got != "3 of 3" {
		t.Errorf("fly-out: %q", got)
	}
	// All clears the others; esc cancels
	m.pickParam(0)
	keyMsg(m, tea.KeyMsg{Type: tea.KeyHome})
	space(m)
	if !m.pp.all || len(m.pp.ticked) != 0 {
		t.Errorf("All: %v %v", m.pp.all, m.pp.ticked)
	}
	keyMsg(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.pick["ns"] != "web,api,jobs" {
		t.Errorf("esc cancels: %q", m.pick["ns"])
	}
	// unticking everything is All
	m.pickParam(0)
	for i := 1; i <= 3; i++ {
		m.pp.cur = i
		space(m)
	}
	keyMsg(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.pick["ns"] != config.AllToken || m.shownValue(m.params[0]) != "All" || m.res.Panes[0].Title != "All requests" {
		t.Errorf("none ticked: %q %q", m.pick["ns"], m.res.Panes[0].Title)
	}
	if !strings.Contains(kql(m), "ns in ('web','api','jobs')") {
		t.Errorf("All is every choice: %q", kql(m))
	}
}

// TestMultiNoAll (#249): without all: true, unticking everything keeps the
// selection and says so.
func TestMultiNoAll(t *testing.T) {
	m := New(Options{Dashboard: parse(t, strings.Replace(multiDash, "    all: true\n    default: [web, api]", "    default: [web, api]", 1))})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	m.pickParam(0)
	if m.filtered(m.params[0])[0].Value == config.AllToken {
		t.Fatal("no All row without all: true")
	}
	m.pp.cur = 0
	space(m)
	m.pp.cur = 1
	space(m)
	keyMsg(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.pp.err != "pick at least one" || m.pick["ns"] != "" && m.pick["ns"] != "web,api" {
		t.Errorf("%q %q", m.pp.err, m.pick["ns"])
	}
}

// TestMultiListedAll (#249): a query parameter set to All stands for its
// listed values once listed; until then its panes wait. A re-list drops
// the carried values it no longer has.
func TestMultiListedAll(t *testing.T) {
	m := New(Options{Dashboard: parse(t, multiDash)})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	if !strings.Contains(kql(m), "<pod>") {
		t.Errorf("waits for the list: %q", kql(m))
	}
	key := "k"
	m.choices = map[string]choiceList{"pod": {key: key, loading: true}}
	m.onChoices(choicesMsg{name: "pod", key: key, items: []connect.Choice{{Value: "p1"}, {Value: "p2"}}})
	if !strings.Contains(kql(m), "pod in ('p1','p2')") {
		t.Errorf("All listed: %q", kql(m))
	}
	m.setParam("pod", "p1,p2")
	m.choices["pod"] = choiceList{key: "k2", loading: true, relisted: true}
	m.onChoices(choicesMsg{name: "pod", key: "k2", items: []connect.Choice{{Value: "p2"}, {Value: "p3"}}})
	if m.pick["pod"] != "p2" {
		t.Errorf("drops what the re-list lacks: %q", m.pick["pod"])
	}
	m.choices["pod"] = choiceList{key: "k3", loading: true, relisted: true}
	m.onChoices(choicesMsg{name: "pod", key: "k3", items: []connect.Choice{{Value: "p4"}}})
	if m.pick["pod"] != config.AllToken {
		t.Errorf("none left: All: %q", m.pick["pod"])
	}
	if !strings.Contains(kql(m), "pod in ('p4')") {
		t.Errorf("All is the new list: %q", kql(m))
	}
}
