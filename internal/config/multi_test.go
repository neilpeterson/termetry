package config_test

import (
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
)

// multiFile is a dashboard with a multi parameter on Prometheus, Log
// Analytics and SQL queries (#249).
const multiFile = `name: m
parameters:
  - name: ns
    type: choice
    choices: [kube-system, default, app.v2]
    multi: true
    all: true
    default: [kube-system, default]
  - name: one
    type: choice
    choices: [a, b]
connections:
  prom: {type: prometheus, url: https://prom.example.com}
  la: {type: azure, workspace: 00000000-0000-0000-0000-000000000001}
  db: {type: sqlserver, server: s.database.windows.net, database: d}
panes:
  - title: pods in ${ns}
    type: line
    query: {connection: prom, kind: range, promql: 'sum(up{namespace=~"${ns}"})'}
  - title: logs
    type: table
    query: {connection: la, kind: logs, kql: 'KubePodInventory | where Namespace in (${ns}) | where x == "${ns:csv}"'}
  - title: rows
    type: table
    query: {connection: db, kind: sql, sql: 'SELECT 1 WHERE ns IN (${ns}) AND p = ''${one}'''}
`

func TestMultiFormats(t *testing.T) {
	d, err := config.Parse([]byte(multiFile), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		sel                     map[string]string
		title, prom, kql, sqlIn string
	}{
		{nil, "pods in kube-system, default", `namespace=~"kube-system|default"`, `in ('kube-system','default') | where x == "kube-system,default"`, `IN ('kube-system','default')`},
		{map[string]string{"ns": "app.v2"}, "pods in app.v2", `namespace=~"app\\.v2"`, `in ('app.v2')`, `IN ('app.v2')`},
		{map[string]string{"ns": "All"}, "pods in All", `namespace=~"kube-system|default|app\\.v2"`, `in ('kube-system','default','app.v2')`, `IN ('kube-system','default','app.v2')`},
		{map[string]string{"ns": config.AllToken}, "pods in All", `kube-system|default|app\\.v2`, `'app.v2')`, `'app.v2')`},
	} {
		r, err := d.Resolve(c.sel)
		if err != nil {
			t.Fatalf("%v: %v", c.sel, err)
		}
		str := func(i int, key string) string {
			for _, p := range r.Panes[i].Query.Params {
				if p.Key == key {
					return p.Value.(string)
				}
			}
			return ""
		}
		if r.Panes[0].Title != c.title {
			t.Errorf("%v: title %q", c.sel, r.Panes[0].Title)
		}
		if !strings.Contains(str(0, "promql"), c.prom) {
			t.Errorf("%v: promql %q", c.sel, str(0, "promql"))
		}
		if !strings.Contains(str(1, "kql"), c.kql) {
			t.Errorf("%v: kql %q", c.sel, str(1, "kql"))
		}
		if !strings.Contains(str(2, "sql"), c.sqlIn) || !strings.Contains(str(2, "sql"), "p = 'a'") {
			t.Errorf("%v: sql %q", c.sel, str(2, "sql"))
		}
	}
	// a value with a comma, a value not in the choices, one picked twice,
	// several on a parameter that takes one, none at all
	for sel, want := range map[string]map[string]string{
		"not one of":     {"ns": "kube-system,nope"},
		"picked twice":   {"ns": "default,default"},
		"takes one":      {"one": "a,b"},
		"at least one":   {"ns": ""},
		"isn't one of":   {"one": config.AllToken},
		"value \"a b;\"": {"ns": "a b;"},
	} {
		if _, err := d.Resolve(want); err == nil || !strings.Contains(err.Error(), sel) {
			t.Errorf("%v: want %q, got %v", want, sel, err)
		}
	}
}

func TestMultiLoadErrors(t *testing.T) {
	base := `name: m
parameters:
  - %s
connections:
  gh: {type: github}
  prom: {type: prometheus, url: https://prom.example.com}
panes:
  - title: t
    type: table
    query: %s
`
	file := func(param, q string) string {
		return strings.Replace(strings.Replace(base, "%s", param, 1), "%s", q, 1)
	}
	ns := "{name: ns, type: choice, choices: [a, b], multi: true}"
	prom := `{connection: prom, kind: instant, promql: 'up{namespace=~"${ns}"}'}`
	for _, c := range []struct{ param, q, want string }{
		{ns, `{connection: gh, kind: issues, repo: "o/${ns}"}`, "${ns} can hold several values, which this query can't take; add a format"},
		{ns, `{connection: prom, kind: instant, promql: 'up{namespace=~"${ns:bogus}"}'}`, `no format "bogus"`},
		{"{name: ns, type: text, default: a, multi: true}", prom, "multi is only for type choice and query"},
		{"{name: ns, type: choice, choices: [a, b], all-value: '.*'}", prom, "all-value is only with all: true"},
		{"{name: ns, type: choice, choices: [a, b], default: [a, b]}", prom, "several values need multi: true"},
		{"{name: ns, type: choice, choices: [a, b], default: All}", prom, `default "All" is not one of the choices`}, // without all: true, All is a value like any
		{"{name: ns, type: choice, choices: [a, b], multi: true, default: [a, c]}", prom, `default "c" is not one of the choices`},
	} {
		_, err := config.Parse([]byte(file(c.param, c.q)), catalog.Catalog{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: want %q, got %v", c.param, c.q, c.want, err)
		}
	}
	// a format makes it fine; a whole list element expands without one
	for _, q := range []string{
		`{connection: gh, kind: issues, repo: "o/${ns:csv}"}`,
		prom,
	} {
		if _, err := config.Parse([]byte(file(ns, q)), catalog.Catalog{}); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func TestMultiAllValueAndLists(t *testing.T) {
	src := `name: m
parameters:
  - name: sub
    type: query
    query: {connection: az, kind: subscriptions}
    multi: true
    all: true
  - name: ns
    type: choice
    choices: [a, b]
    multi: true
    all: true
    all-value: '.*'
connections:
  az: {type: azure}
  prom: {type: prometheus, url: https://prom.example.com}
panes:
  - title: t
    type: table
    query: {connection: prom, kind: instant, promql: 'up{namespace=~"${ns}"}'}
  - title: r
    type: table
    query: {connection: az, kind: resource-graph, subscriptions: ["${sub}"], kql: 'Resources | where subscriptionId in (${sub})'}
`
	d, err := config.Parse([]byte(src), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	// All of a list not listed yet waits; ns's all-value goes in as written
	r, err := d.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Panes[0].Query.Params; !strings.Contains(got[0].Value.(string)+got[len(got)-1].Value.(string), `=~".*"`) {
		t.Errorf("all-value: %v", got)
	}
	rg := func(r *config.Dashboard) (subs any, kql string) {
		for _, p := range r.Panes[1].Query.Params {
			switch p.Key {
			case "subscriptions":
				subs = p.Value
			case "kql":
				kql = p.Value.(string)
			}
		}
		return
	}
	if subs, kql := rg(r); !strings.Contains(kql, "<sub>") || len(subs.([]any)) != 1 {
		t.Errorf("unlisted All: %v %q", subs, kql)
	}
	// listed: All is every listed value, and a whole list element expands
	sel := map[string]string{config.ListedKey("sub"): "s1,s2,s3"}
	r, err = d.Resolve(sel)
	if err != nil {
		t.Fatal(err)
	}
	if subs, kql := rg(r); len(subs.([]any)) != 3 || !strings.Contains(kql, "in ('s1','s2','s3')") {
		t.Errorf("listed All: %v %q", subs, kql)
	}
	sel["sub"] = "s2,s3"
	r, _ = d.Resolve(sel)
	if subs, _ := rg(r); len(subs.([]any)) != 2 || subs.([]any)[0] != "s2" {
		t.Errorf("two picked: %v", subs)
	}
	rs, _ := d.ResolveParams(sel)
	if rs[0].Display() != "s2, s3" || rs[1].Display() != "All" {
		t.Errorf("display %q %q", rs[0].Display(), rs[1].Display())
	}
	// the file keeps its own form, and a list default writes back as one
	out, _ := config.Marshal(d)
	if !strings.Contains(string(out), `- ${sub}`) && !strings.Contains(string(out), `["${sub}"]`) {
		t.Errorf("marshal:\n%s", out)
	}
	d2, err := config.Parse([]byte(multiFile), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	out, _ = config.Marshal(d2)
	if !strings.Contains(string(out), "- kube-system\n") {
		t.Errorf("list default:\n%s", out)
	}
}

// A spaced value in a quoting format is quoted; a plain multi ref in SQL
// gets the connector's quotes, so it's allowed too (#249).
func TestMultiSpaces(t *testing.T) {
	src := `name: m
parameters:
  - name: t
    type: choice
    choices: [SC Platform, Other]
    multi: true
connections:
  db: {type: sqlserver, server: s.database.windows.net, database: d}
  prom: {type: prometheus, url: https://prom.example.com}
panes:
  - title: rows
    type: table
    query: {connection: db, kind: sql, sql: 'SELECT 1 WHERE t IN (${t})'}
  - title: p
    type: table
    query: {connection: prom, kind: instant, promql: 'up{t=~"${t}"} and up{u=${t:pipe}}'}
`
	d, err := config.Parse([]byte(src), catalog.Catalog{})
	if err == nil || !strings.Contains(err.Error(), "${t} is \"SC Platform\", which has a space") {
		t.Fatalf("unquoted pipe: %v", err)
	}
	_ = d
	src = strings.Replace(src, " and up{u=${t:pipe}}", "", 1)
	d, err = config.Parse([]byte(src), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := d.Resolve(map[string]string{"t": "SC Platform,Other"})
	if err != nil {
		t.Fatal(err)
	}
	if v := r.Panes[0].Query.Params[0].Value; !strings.Contains(v.(string), "IN ('SC Platform','Other')") {
		t.Errorf("sql %v", r.Panes[0].Query.Params)
	}
}

// TestMultiSpacedExplicitFormat (#390): a connector that quotes multi values
// by default doesn't cover a reference that picks an unquoted format; that
// reference is checked for spaces like any other.
func TestMultiSpacedExplicitFormat(t *testing.T) {
	src := `name: m
parameters:
  - name: t
    type: choice
    choices: [One, SC Platform, Other]
    multi: true
connections:
  db: {type: sqlserver, server: s.database.windows.net, database: d}
panes:
  - title: rows
    type: table
    query: {connection: db, kind: sql, sql: 'SELECT 1 WHERE t IN (${t}) OR u IN (${t:FORMAT})'}
`
	for _, f := range []string{"csv", "pipe", "raw"} {
		d, err := config.Parse([]byte(strings.Replace(src, "FORMAT", f, 1)), catalog.Catalog{})
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if _, err := d.Resolve(map[string]string{"t": "SC Platform"}); err == nil || !strings.Contains(err.Error(), "which has a space") {
			t.Errorf("${t:%s} with a spaced value: %v, want refused", f, err)
		}
		if _, err := d.Resolve(map[string]string{"t": "One"}); err != nil {
			t.Errorf("${t:%s} without a space: %v", f, err)
		}
	}
	d, err := config.Parse([]byte(strings.Replace(src, " OR u IN (${t:FORMAT})", " OR u IN (${t:quoted})", 1)), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(map[string]string{"t": "SC Platform,Other"}); err != nil {
		t.Errorf("quoted references: %v", err)
	}
}

// TestColonValues: a Prometheus instance (host:port) is a value (#385); it
// resolves as written into a label match, a regex, a list and a URL.
func TestColonValues(t *testing.T) {
	const file = `name: c
parameters:
  - name: inst
    type: choice
    choices: [node1:9100, 10.0.0.2:9100]
    multi: true
  - name: prom
    type: choice
    choices: [prom.example.com:9443]
connections:
  p: {type: prometheus, url: 'https://${prom}'}
  la: {type: azure, workspace: 00000000-0000-0000-0000-000000000001}
panes:
  - title: up on ${inst}
    type: line
    query: {connection: p, kind: range, promql: 'up{instance=~"${inst}"}'}
  - title: logs
    type: table
    query: {connection: la, kind: logs, kql: 'T | where Instance in (${inst})'}
`
	d, err := config.Parse([]byte(file), catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := d.Resolve(map[string]string{"inst": "node1:9100,10.0.0.2:9100"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Panes[0].Title; got != "up on node1:9100, 10.0.0.2:9100" {
		t.Errorf("title %q", got)
	}
	if got := r.Panes[0].Query.Params[0].Value.(string); !strings.Contains(got, `instance=~"node1:9100|10\\.0\\.0\\.2:9100"`) {
		t.Errorf("promql %q", got)
	}
	if got := r.Panes[1].Query.Params[0].Value.(string); !strings.Contains(got, `in ('node1:9100','10.0.0.2:9100')`) {
		t.Errorf("kql %q", got)
	}
	if got := r.Connections["p"].Settings["url"]; got != "https://prom.example.com:9443" {
		t.Errorf("url %v", got)
	}
	if _, err := d.Resolve(map[string]string{"inst": "node1::9100"}); err == nil || !strings.Contains(err.Error(), ": and / between names") {
		t.Errorf("a doubled colon: %v", err)
	}
}
