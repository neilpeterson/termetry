package config_test

import (
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// TestConnectionParam (#237): a choice parameter picks a query's connection;
// every choice must name one the query suits, and the error says which.
func TestConnectionParam(t *testing.T) {
	const base = `name: p
parameters:
  - %s
connections:
  preprod: {type: azure, workspace: 00000000-0000-0000-0000-000000000001}
  prod: {type: azure, workspace: 00000000-0000-0000-0000-000000000002}
  db: {type: sqlserver, server: s.database.windows.net, database: d}
  here: {type: azure}
panes:
  - title: errors
    type: table
    query:
      connection: %s
      kind: logs
      kql: AppRequests
`
	file := func(param, conn string) string {
		return strings.Replace(strings.Replace(base, "%s", param, 1), "%s", conn, 1)
	}
	env := "{name: env, type: choice, choices: [preprod, prod]}"
	d, err := config.Parse([]byte(file(env, "${env}")), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	for sel, want := range map[string]string{"": "preprod", "prod": "prod"} {
		m := map[string]string{}
		if sel != "" {
			m["env"] = sel
		}
		r, err := d.Resolve(m)
		if err != nil || r.Panes[0].Query.ConnectionName() != want {
			t.Errorf("env %q: %v %v", sel, r, err)
		}
	}
	if d.Panes[0].Query.Connection != "${env}" {
		t.Error("the file's own form changed")
	}
	if out, _ := config.Marshal(d); !strings.Contains(string(out), "connection: ${env}") {
		t.Errorf("marshal lost it:\n%s", out)
	}
	if !d.Uses("env") {
		t.Error("a connection is a use")
	}
	for _, c := range []struct{ param, conn, want string }{
		{"{name: env, type: choice, choices: [preprod, qa]}", "${env}", `with env=qa: no connection named "qa"`},
		{"{name: env, type: choice, choices: [preprod, db]}", "${env}", "with env=db: "},     // the wrong type
		{"{name: env, type: choice, choices: [preprod, here]}", "${env}", "with env=here: "}, // no workspace
		{"{name: env, type: text, default: prod}", "${env}", "only a choice can pick"},
		{env, "${nope}", "no parameter named nope"},
	} {
		if _, err := config.Parse([]byte(file(c.param, c.conn)), catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.param, err, c.want)
		}
	}
	// two parameters in one name: every combination is checked
	two := "{name: a, type: choice, choices: [pre, x]}\n  - {name: b, type: choice, choices: [prod, y]}"
	if _, err := config.Parse([]byte(file(two, "${a}${b}")), catalog.Catalog{}); err == nil || !strings.Contains(err.Error(), "with a=x b=y: ") {
		t.Errorf("combinations: %v", err)
	}
}
