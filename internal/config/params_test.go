package config

import (
	"strings"
	"testing"
)

const paramsDash = `name: p
parameters:
  - name: env
    type: choice
    label: environment
    choices: [prod, staging]
  - name: sub
    type: subscription
    default: <subscription-id>
  - name: rg
    type: resource-group
    subscription: ${sub}
    default: app-${env}
  - name: region
    type: text
    default: westus2
connections:
  ops:
    type: azure
    workspace: /subscriptions/${sub}/resourceGroups/${rg}/providers/Microsoft.OperationalInsights/workspaces/ws-${env}
panes:
  - title: ${env} requests
    type: line
    query:
      kind: metrics
      resource: /subscriptions/${sub}/resourceGroups/${rg}/providers/Microsoft.Web/sites/web-${env}
      metric: Requests
  - title: errors
    type: table
    query:
      connection: ops
      kind: logs
      kql: AppRequests | where Region == '${region}' | extend note = "$${literal}"
`

func TestParametersParse(t *testing.T) {
	d, err := parse([]byte(paramsDash), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Parameters) != 4 || d.Parameters[2].Query == nil || d.Parameters[2].Query.String("subscription") != "${sub}" {
		t.Fatalf("parameters %+v", d.Parameters)
	}
	// the file form is kept: ${…} is still there to save
	if d.Panes[0].Title != "${env} requests" {
		t.Errorf("title %q changed by loading", d.Panes[0].Title)
	}
	out, _ := Marshal(d)
	if !strings.Contains(string(out), "parameters:") || !strings.Contains(string(out), "${env} requests") {
		t.Errorf("marshal lost the parameters:\n%s", out)
	}
}

func TestParametersSubstitute(t *testing.T) {
	d, err := parse([]byte(paramsDash), nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := d.Resolve(map[string]string{"env": "staging", "sub": "sub-1"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Panes[0].Title != "staging requests" {
		t.Errorf("title %q", r.Panes[0].Title)
	}
	if got := r.Panes[0].Query.String("resource"); got != "/subscriptions/sub-1/resourceGroups/app-staging/providers/Microsoft.Web/sites/web-staging" {
		t.Errorf("resource %q", got)
	}
	if got := r.Panes[1].Query.String("kql"); got != `AppRequests | where Region == 'westus2' | extend note = "${literal}"` {
		t.Errorf("kql %q", got)
	}
	if got := r.Connections["ops"].Settings["workspace"]; got != "/subscriptions/sub-1/resourceGroups/app-staging/providers/Microsoft.OperationalInsights/workspaces/ws-staging" {
		t.Errorf("workspace %q", got)
	}
	// d itself is unchanged
	if d.Panes[0].Title != "${env} requests" || d.Panes[0].Query.String("resource") == r.Panes[0].Query.String("resource") {
		t.Error("Resolve changed the dashboard")
	}
	// defaults: env is the first choice; rg's default uses it
	rs, err := d.ResolveParams(nil)
	if err != nil {
		t.Fatal(err)
	}
	vals := Values(rs)
	if vals["env"] != "prod" || vals["rg"] != "app-prod" || vals["sub"] != "<subscription-id>" || rs[2].Query.String("subscription") != "<subscription-id>" {
		t.Errorf("defaults %v", vals)
	}
}

// TestParametersPlaceholder: a default of <subscription-id> is filled in
// like any placeholder: the panes that use it wait for it.
func TestParametersPlaceholder(t *testing.T) {
	d, err := parse([]byte(paramsDash), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ph := Placeholders(d); len(ph) != 2 || ph[0] != "prod requests" {
		t.Errorf("placeholders %v", ph)
	}
	r, _ := d.Resolve(map[string]string{"sub": "sub-1"})
	if ph := Placeholders(r); len(ph) != 0 {
		t.Errorf("with a subscription chosen, placeholders %v", ph)
	}
	// but a chosen value may not be a placeholder
	if _, err := d.Resolve(map[string]string{"sub": "<x>"}); err == nil {
		t.Error("a selected <placeholder> passed the value rule")
	}
}

func TestParametersValueRule(t *testing.T) {
	d, _ := parse([]byte(paramsDash), nil)
	rs, _ := d.ResolveParams(nil)
	for _, bad := range []string{"", "a'b", " x", "x ", "x  y", "a / b", "x\ty", "a|b", `a"`, "/a", "a/", "a//b", "a/../b", "../x", "a/.", "..", ".", "a;b", "${x}", "a\nb", strings.Repeat("a", 91), "<x>",
		// #385: a : only joins two names inside a word
		":9100", "node1:", "a::b", "a: b", "a :b", "a:/b", "a/:b", "C:/x", "https:/x", ":", "a:b:"} {
		if err := rs[3].Check(bad); err == nil {
			t.Errorf("%q passed the value rule", bad)
		}
	}
	for _, good := range []string{"westus2", "00000000-0000-0000-0000-000000000000", "rg.name_(1)", strings.Repeat("a", 90), "cli/cli", "Microsoft.Web/sites", "a..b", "SC Platform", "x y z", "SC Platform/web app",
		"node1:9100", "10.0.0.1:9100", "job:http_requests:rate5m", "a:b c:d", "ns/pod:8080"} {
		if err := rs[3].Check(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	if err := rs[0].Check("dev"); err == nil || !strings.Contains(err.Error(), "not one of prod, staging") {
		t.Errorf("a value outside the choices: %v", err)
	}
	if _, err := d.Resolve(map[string]string{"region": "x' or 1==1 //"}); err == nil {
		t.Error("an injected value resolved")
	}
}

func TestParametersErrors(t *testing.T) {
	base := "name: p\npanes:\n  - title: a\n    type: line\n    query: {kind: metrics, resource: /subscriptions/s/resourceGroups/g/providers/A.B/c/d, metric: m}\n"
	cases := []struct{ params, want string }{
		{"  - {name: a, type: choice}", "choices is required"},
		{"  - {name: a, type: text}", "default is required for type text"},
		{"  - {name: a, type: text}", "default is required for type text"},
		{"  - {name: a, type: nope, default: x}", `type "nope"`},
		{"  - {type: text, default: x}", "name is required"},
		{"  - {name: 1a, type: text, default: x}", `name "1a"`},
		{"  - {name: a, type: text, default: x}\n  - {name: a, type: text, default: y}", "used twice"},
		{"  - {name: a, type: text, default: \"x'y\"}", "value \"x'y\""},
		{"  - {name: a, type: choice, choices: [x, \"a  b\"]}", `value "a  b"`},
		{"  - {name: a, type: choice, choices: [x, y], default: z}", "not one of the choices"},
		{"  - {name: a, type: choice, choices: [x, x]}", "listed twice"},
		{"  - {name: a, type: text, default: x, choices: [y]}", "choices is only for type choice"},
		{"  - {name: a, type: text, default: x, query: {connection: azure, kind: subscriptions}}", "query is only for type query"},
		{"  - {name: a, type: text, default: x, value-column: node}", "value-column is only for type query"},
		{"  - {name: a, type: choice, choices: [x], label-column: ip}", "label-column is only for type query"},
		{"  - {name: a, type: query, default: x}", "query is required for type query"},
		{"  - {name: a, type: query, default: x, query: {kind: subscriptions}}", "query: connection is required"},
		{"  - {name: a, type: query, default: x, query: {connection: azure}}", "query: kind is required"},
		{"  - {name: a, type: query, default: x, query: {connection: azure, kind: resource-groups, subscription: \"${b}\"}}\n  - {name: b, type: text, default: x}", "query: subscription: ${b} refers to a later parameter"},
		{"  - {name: a, type: text, default: x, connection: azure}", "field connection not found"},
		{"  - {name: a, type: text, default: \"${b}\"}\n  - {name: b, type: text, default: x}", "refers to a later parameter"},
		{"  - {name: a, type: text, default: \"${zz}\"}", "no parameter named zz"},
		{"  - {name: a, type: text, default: x, colour: red}", "colour"},
	}
	for _, c := range cases {
		_, err := parse([]byte(base+"parameters:\n"+c.params+"\n"), nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s:\n  got %v, want %q", c.params, err, c.want)
		}
	}
	// an unknown reference in a pane, a title or a connection
	for _, s := range []string{
		"name: p\npanes:\n  - title: ${nope}\n    type: line\n",
		"name: p\npanes:\n  - title: a\n    type: table\n    query: {kind: logs, resource: /subscriptions/s/resourceGroups/g/providers/A.B/c/d, kql: \"T | where x == '${nope}'\"}\n",
		"name: p\nconnections:\n  w: {type: azure, workspace: \"${nope}\"}\npanes:\n  - title: a\n    type: line\n",
	} {
		if _, err := parse([]byte(s), nil); err == nil || !strings.Contains(err.Error(), "no parameter named nope") {
			t.Errorf("%s: %v", s, err)
		}
	}
	// $${ is a literal and needs no parameter; an unclosed ${ is an error
	if _, err := parse([]byte(base[:strings.Index(base, "title: a")]+"title: cost $${x}"+base[strings.Index(base, "title: a")+len("title: a"):]), nil); err != nil {
		t.Errorf("$${ escape: %v", err)
	}
	if _, err := parse([]byte("name: p\npanes:\n  - title: cost ${x\n    type: line\n"), nil); err == nil || !strings.Contains(err.Error(), "no closing") {
		t.Errorf("unclosed: %v", err)
	}
}

func TestParametersUses(t *testing.T) {
	d, _ := parse([]byte(paramsDash), nil)
	for _, n := range []string{"env", "sub", "rg", "region"} {
		if !d.Uses(n) {
			t.Errorf("%s is used", n)
		}
	}
	d.Parameters = append(d.Parameters, Parameter{Name: "spare", Type: ParamText, Default: "x"})
	if d.Uses("spare") {
		t.Error("spare is used by nothing")
	}
	c := d.Clone()
	c.Parameters[0].Choices[0] = "changed"
	if d.Parameters[0].Choices[0] != "prod" {
		t.Error("Clone shares choices")
	}
}

// TestDisplayNameParams (#209): a field's displayName takes ${param}
// values when the file resolves, keeps ${value} (the split value) for the
// widget, keeps "" (hidden), and an unknown ${x} is an error.
func TestDisplayNameParams(t *testing.T) {
	src := `name: x
parameters:
  - {name: env, type: choice, choices: [prod, staging]}
panes:
  - title: t
    type: stat
    fields:
      defaults: {displayName: "${value} in ${env}"}
      overrides:
        - {match: a, displayName: ""}
        - {match: b, displayName: "cost $${x}"}
    query: {kind: metrics, resource: /subscriptions/s/resourceGroups/g/providers/P/x/y, metric: M}
`
	d, err := parse([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := d.Resolve(map[string]string{"env": "staging"})
	if err != nil {
		t.Fatal(err)
	}
	f := r.Panes[0].Fields
	if got := *f.Defaults.DisplayName; got != "${value} in staging" {
		t.Errorf("defaults: %q", got)
	}
	if got := *f.Overrides[0].DisplayName; got != "" {
		t.Errorf("hidden: %q", got)
	}
	if got := *f.Overrides[1].DisplayName; got != "cost ${x}" {
		t.Errorf("escape: %q", got)
	}
	if got := *d.Panes[0].Fields.Defaults.DisplayName; got != "${value} in ${env}" {
		t.Errorf("the original changed: %q", got)
	}
	if !d.Uses("env") {
		t.Error("env is used by a displayName")
	}
	bad, err := parse([]byte(strings.Replace(src, "${env}", "${nope}", 1)), nil)
	if err == nil {
		_, err = bad.Resolve(nil)
	}
	if err == nil || !strings.Contains(err.Error(), "displayName") || !strings.Contains(err.Error(), "nope") {
		t.Errorf("unknown parameter: %v", err)
	}
}

func TestUnpicked(t *testing.T) {
	rs := []Resolved{{Parameter: Parameter{Name: "env"}, Value: "prod"}, {Parameter: Parameter{Name: "sub"}, Value: "<subscription-id>"}}
	if r, ok := Unpicked(rs, "<subscription-id>"); !ok || r.Name != "sub" {
		t.Errorf("sub's placeholder: %v %v", r.Name, ok)
	}
	if _, ok := Unpicked(rs, "<workspace>"); ok {
		t.Error("the file's own placeholder is no parameter's")
	}
	if _, ok := Unpicked(rs, ""); ok {
		t.Error("no placeholder")
	}
}

// TestUnquoted (#241): a ${name} that may have a space is flagged unless
// quotes are right around it; its connection doesn't count.
func TestUnquoted(t *testing.T) {
	q := Query{Connection: "${env}", Params: []Param{
		{"sql", "WHERE a = '${team}' AND b = ${svc} AND c = \"${kpi}\" AND d = '${svc}' AND e = $${svc}"},
		{"tags", []any{"${zone}", map[string]any{"k": "'${team}'"}}},
	}}
	names := map[string]bool{"env": true, "team": true, "svc": true, "kpi": true, "zone": true}
	got := strings.Join(Unquoted(q, names), ",")
	if got != "svc,zone" {
		t.Errorf("unquoted: %s, want svc,zone", got)
	}
	if got := Unquoted(q, map[string]bool{"team": true}); len(got) != 0 {
		t.Errorf("only spaced names count: %v", got)
	}
}

// TestRefsAndFirstListed (#241): a query parameter's list follows the
// ${name}s it uses (connection included, $${ not), and one with no default
// is <name> until listed.
func TestRefsAndFirstListed(t *testing.T) {
	q := Query{Connection: "${env}", Params: []Param{{"kql", "T | where a == '${region}' and b == '$${x}' | ${region}"}}}
	if got := strings.Join(Refs(q), ","); got != "env,region" {
		t.Errorf("refs: %s", got)
	}
	d, err := parse([]byte("name: x\nparameters:\n  - {name: env, type: query, query: {connection: azure, kind: subscriptions}}\nconnections: {azure: {type: azure}}\npanes:\n  - {title: t, type: text, options: {content: hi}}\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := d.ResolveParams(nil)
	if err != nil || rs[0].Value != "<env>" || !rs[0].FirstListed {
		t.Errorf("no default: %+v %v", rs, err)
	}
}

// TestUnquotedSpaceRefused (#241, review): a value with a space is refused
// where its ${name} isn't in quotes, and allowed where it is.
func TestUnquotedSpaceRefused(t *testing.T) {
	d, err := parse([]byte("name: x\nparameters:\n  - {name: team, type: text, default: web}\nconnections: {azure: {type: azure}}\npanes:\n  - {title: q, type: table, query: {connection: azure, kind: logs, workspace: 00000000-0000-0000-0000-000000000000, kql: \"T | where a == '${team}'\"}}\n  - {title: u, type: table, query: {connection: azure, kind: logs, workspace: 00000000-0000-0000-0000-000000000000, kql: \"T | where a == ${team}\"}}\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(map[string]string{"team": "web"}); err != nil {
		t.Errorf("no space: fine unquoted: %v", err)
	}
	if _, err := d.Resolve(map[string]string{"team": "SC Core"}); err == nil || !strings.Contains(err.Error(), "put ${team} in quotes") {
		t.Errorf("a space where it isn't quoted: %v", err)
	}
}
