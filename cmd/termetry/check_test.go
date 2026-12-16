package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/check"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

const checkRes = "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.Cdn/profiles/edge"

func checkPane(title, metric string) string {
	return "  - {title: " + title + ", type: line, query: {kind: metrics, resource: " + checkRes + ", metric: \"" + metric + "\", aggregation: sum}}\n"
}

// TestCheck (#167): exit codes, -json, -strict, -range, -param and flags
// written after the name.
func TestCheck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("APPDATA", filepath.Join(dir, "cfg"))
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(dir)
	fake := &connect.Fake{Fn: func(q connect.Query, w data.Window) ([]frame.Frame, error) {
		var v struct{ Metric string }
		json.Unmarshal(q.Fields, &v)
		switch v.Metric {
		case "Nope":
			return nil, errors.New(`metric "Nope" isn't defined`)
		case "Empty":
			return []frame.Frame{}, nil
		}
		return []frame.Frame{{Meta: frame.Meta{Type: frame.Series, Grain: w.Grain}, Fields: []frame.Field{
			{Name: "time", Type: frame.Time, Values: []any{w.Start}},
			{Name: v.Metric, Type: frame.Number, Values: []any{1.0}},
		}}}, nil
	}}
	defer func(f func([]connect.Connector) map[string]connect.Connection, n func() time.Time) {
		checkConns, checkNow = f, n
	}(checkConns, checkNow)
	checkConns = func([]connect.Connector) map[string]connect.Connection {
		return map[string]connect.Connection{"azure": fake}
	}
	checkNow = func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) }

	os.WriteFile("good.yaml", []byte("name: good\nrange: 1h\npanes:\n"+checkPane("requests", "RequestCount")), 0o644)
	os.WriteFile("quiet.yaml", []byte("name: quiet\npanes:\n"+checkPane("requests", "RequestCount")+checkPane("quiet", "Empty")), 0o644)
	os.WriteFile("bad.yaml", []byte("name: bad\npanes:\n"+checkPane("broken", "Nope")), 0o644)
	os.WriteFile("sample.yaml", []byte("name: sample\nconnections:\n  sample: {type: demo}\npanes:\n  - {title: t, type: table, query: {connection: sample, kind: logs, kql: T}}\n"), 0o644)
	os.WriteFile("spaced.yaml", []byte("name: spaced\nparameters:\n  - {name: team, type: choice, choices: [web, SC Platform]}\nconnections:\n  sample: {type: demo}\npanes:\n  - {title: bare, type: table, query: {connection: sample, kind: logs, kql: \"T | where team == ${team}\"}}\n  - {title: quoted, type: table, query: {connection: sample, kind: logs, kql: \"T | where team == '${team}'\"}}\n"), 0o644)
	os.WriteFile("first.yaml", []byte("name: first\nparameters:\n  - {name: sub, type: query, query: {connection: sample, kind: subscriptions}}\nconnections:\n  sample: {type: demo}\npanes:\n  - {title: \"in ${sub}\", type: table, query: {connection: sample, kind: resource-graph, subscriptions: [\"${sub}\"], kql: Resources}}\n"), 0o644)
	os.WriteFile("param.yaml", []byte("name: param\nparameters:\n  - {name: metric, type: text, default: RequestCount}\npanes:\n"+checkPane("chosen", "${metric}")), 0o644)

	for _, c := range []struct {
		args []string
		code int
		out  string
	}{
		{[]string{"check", "good"}, 0, "ok     1 requests"},
		{[]string{"check", "spaced"}, 0, "${team} can have spaces: put it in quotes"},
		{[]string{"check", "first"}, 0, "ok     1 in 00000000-0000"},
		{[]string{"check", "spaced"}, 0, "ok     2 quoted"},
		{[]string{"check", "good"}, 0, "1 ok, 0 warnings, 0 errors"},
		{[]string{"check", "quiet"}, 0, "no data"},
		{[]string{"check", "-strict", "quiet"}, 1, "1 warning"},
		{[]string{"check", "quiet", "-strict"}, 1, "1 warning"}, // a flag after the name
		{[]string{"check", "bad"}, 1, `metric "Nope" isn't defined`},
		{[]string{"check", "-param", "metric=Empty", "param"}, 0, "no data"},
		{[]string{"check", "-range", "7d", "good"}, 0, "good.yaml · 7d"},
		{[]string{"check", "good"}, 0, "good.yaml · 1h"}, // the file's range
		{[]string{"check", "sample"}, 0, "connections: sample (demo: no network)"},
		{[]string{"check", "-range", "2h", "good"}, 2, ""},
		{[]string{"check"}, 2, ""},
		{[]string{"check", "missing"}, 1, ""},
	} {
		var out, errb bytes.Buffer
		code := run(c.args, &out, &errb)
		if code != c.code || !strings.Contains(out.String(), c.out) {
			t.Errorf("%v: %d, want %d with %q\n%s%s", c.args, code, c.code, c.out, out.String(), errb.String())
		}
	}

	var out, errb bytes.Buffer
	if code := run([]string{"check", "quiet", "-json"}, &out, &errb); code != 0 {
		t.Fatalf("-json: %d %s", code, errb.String())
	}
	var rep check.Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("-json isn't JSON: %v\n%s", err, out.String())
	}
	if rep.Status != check.Warn || len(rep.Panes) != 2 || rep.Panes[1].Status != check.Warn || rep.Panes[0].Rows != 1 || rep.Range != "4h" {
		t.Errorf("-json report: %+v", rep)
	}
	if files, _ := os.ReadDir(filepath.Join(dir, "cfg")); len(files) > 0 {
		t.Errorf("check wrote to the config folder: %v", files)
	}
}

// TestReachLine (#365): a connection's line says its type, hosts and
// sign-in.
func TestReachLine(t *testing.T) {
	for _, c := range []struct {
		c    check.Connection
		want string
	}{
		{check.Connection{Type: "azure", Hosts: []string{"management.azure.com", "api.loganalytics.io"}, SignIn: "az login"}, "azure: management.azure.com, api.loganalytics.io · az login"},
		{check.Connection{Type: "prometheus", Hosts: []string{"prom.example.com"}}, "prometheus: prom.example.com · no sign-in"},
		{check.Connection{Type: "demo", Hosts: []string{}}, "demo: no network"},
		{check.Connection{Type: "other"}, "other: hosts not known"},
		{check.Connection{Type: "prometheus", Hosts: []string{"a\x1b]52;c;x\x07"}}, "prometheus: a\ufffd]52;c;x\ufffd · no sign-in"},
	} {
		if got := reach(c.c); got != c.want {
			t.Errorf("%+v: %q, want %q", c.c, got, c.want)
		}
	}
	var out bytes.Buffer
	printReport(&out, check.Report{File: "f.yaml", Connections: []check.Connection{
		{Name: "az", Type: "azure", Hosts: []string{"management.azure.com"}, SignIn: "az login"},
		{Name: "prom", Type: "prometheus", Hosts: []string{"prom.example.com"}},
	}})
	if !strings.Contains(out.String(), "connections: az (azure: management.azure.com · az login)\n             prom (prometheus: prom.example.com · no sign-in)\n") {
		t.Errorf("connections lines:\n%s", out.String())
	}
}

// TestCheckSafe (#259): check's report for people replaces control
// characters in what it prints, such as a server's error message.
func TestCheckSafe(t *testing.T) {
	var b strings.Builder
	printReport(&b, check.Report{File: "a\x1b]0;x\x07.yaml", Panes: []check.Pane{{
		Title: "t\x1b[2J", Status: check.Error, Problems: []string{"error: \x1b]52;c;eA==\x07 bad"},
		Queries: []check.Query{{Connection: "c", Error: "e\x1b[0m"}, {Connection: "d\x1b[1m"}},
	}}})
	if strings.ContainsRune(b.String(), '\x1b') || !strings.Contains(b.String(), "bad\n") {
		t.Errorf("%q", b.String())
	}
}
