package main

import (
	"bytes"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/examples"
	"github.com/neilpeterson/termetry/internal/app"
	"github.com/neilpeterson/termetry/internal/config"
	connazure "github.com/neilpeterson/termetry/internal/connect/azure"
)

// parameterized turns a sample's <subscription-id> and <resource-group>
// into subscription and resource-group parameters.
func parameterized(t *testing.T, raw []byte) []byte {
	t.Helper()
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	raw = bytes.ReplaceAll(raw, []byte("<subscription-id>"), []byte("${sub}"))
	raw = bytes.ReplaceAll(raw, []byte("<resource-group>"), []byte("${rg}"))
	i := bytes.Index(raw, []byte("\nname: "))
	if i < 0 {
		i = -1 // name on the first line
	}
	j := i + 1 + bytes.IndexByte(raw[i+1:], '\n') + 1
	params := "parameters:\n" +
		"  - {name: sub, type: subscription, default: " + connazure.DemoSubscriptions[0].Value + "}\n" +
		"  - {name: rg, type: resource-group, subscription: \"${sub}\", default: " + connazure.DemoResourceGroups[0] + "}\n"
	return append(append(append([]byte{}, raw[:j]...), params...), raw[j:]...)
}

// feed runs cmd and hands every message back to m (no timers are started
// on this path).
func feed(m *app.Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			feed(m, c)
		}
	case nil:
	default:
		_, next := m.Update(msg)
		feed(m, next)
	}
}

func keyIn(m *app.Model, k tea.KeyMsg) { _, cmd := m.Update(k); feed(m, cmd) }

// TestParamsInDemo (#39): every sample, with its subscription and resource
// group made parameters, opens in demo mode; the demo connection lists the
// choices for p; picking one reloads the panes with data; -param works on
// samples.
func TestParamsInDemo(t *testing.T) {
	isolate(t)
	for _, s := range examples.Samples {
		t.Run(s.Name, func(t *testing.T) {
			raw := parameterized(t, s.YAML)
			dm, m := sampleModel(t, s.Name, raw)
			if len(dm.dash.Parameters) != 2 {
				t.Fatalf("parameters %+v", dm.dash.Parameters)
			}
			checkSampleScreen(t, s.Name, dm, screen(m))
			// p lists the subscriptions from the demo connection
			keyIn(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("p")})
			keyIn(m, tea.KeyMsg{Type: tea.KeyEnter})
			out := screen(m)
			if !strings.Contains(out, connazure.DemoSubscriptions[1].Label) {
				t.Fatalf("the demo subscriptions aren't listed:\n%s", out)
			}
			keyIn(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("staging")})
			keyIn(m, tea.KeyMsg{Type: tea.KeyEnter})
			// then the resource groups, for the chosen subscription
			keyIn(m, tea.KeyMsg{Type: tea.KeyDown})
			keyIn(m, tea.KeyMsg{Type: tea.KeyEnter})
			keyIn(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("data")})
			keyIn(m, tea.KeyMsg{Type: tea.KeyEnter})
			keyIn(m, tea.KeyMsg{Type: tea.KeyEsc})
			v := config.Values(m.Params())
			if v["sub"] != connazure.DemoSubscriptions[1].Value || v["rg"] != "rg-data" {
				t.Fatalf("picked %v", v)
			}
			out = screen(m)
			sub := connazure.DemoSubscriptions[1]
			if sub.Label != "" {
				sub.Value = sub.Label // the row shows a listed value's label
			}
			if row := strings.Split(out, "\n")[2]; !strings.Contains(row, "sub: "+sub.Value) || !(strings.Contains(row, "rg: rg-data") || strings.Contains(row, "+")) {
				t.Errorf("parameter row:\n%s", row)
			}
			checkSampleScreen(t, s.Name, dm, out)

			// -param on a sample
			got, err := startParams(dm.dash, paramFlag{"rg=rg-web"})
			if err != nil || got["rg"] != "rg-web" {
				t.Errorf("-param: %v %v", got, err)
			}
			if _, err := startParams(dm.dash, paramFlag{"rg=a/../b"}); err == nil {
				t.Error("-param with a path accepted")
			}
		})
	}
}
