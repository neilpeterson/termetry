package main

import (
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// TestMultiParam (#249): -param takes several values split on commas, and
// All; a parameter that takes one refuses several.
func TestMultiParam(t *testing.T) {
	d, err := config.Parse([]byte(`name: m
parameters:
  - {name: ns, type: choice, choices: [web, api], multi: true, all: true}
  - {name: env, type: choice, choices: [prod, dev]}
connections:
  prom: {type: prometheus, url: https://prom.example.com}
panes:
  - title: t
    type: table
    query: {connection: prom, kind: instant, promql: 'up{ns=~"${ns}",env="${env}"}'}
`), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ flag, want string }{
		{"ns=web,api", ""},
		{"ns=All", ""},
		{"ns=web,nope", `"nope" is not one of web, api`},
		{"env=prod,dev", "takes one value"},
	} {
		_, err := startParams(d, paramFlag{c.flag})
		if (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.flag, c.want, err)
		}
	}
	sel, _ := startParams(d, paramFlag{"ns=All"})
	r, err := d.Resolve(sel)
	if err != nil || !strings.Contains(r.Panes[0].Query.Params[0].Value.(string), `ns=~"web|api"`) {
		t.Errorf("All: %v %v", r.Panes[0].Query.Params, err)
	}
}
