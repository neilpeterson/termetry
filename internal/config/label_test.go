package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestQueryLabel: label is an termetry key: kept where it was written, never
// in the connector's fields (so not in the cache key), text only, and not
// a placeholder.
func TestQueryLabel(t *testing.T) {
	src := `name: x
panes:
  - title: a
    type: line
    queries:
      - kind: metrics
        resource: /subscriptions/<sub>/resourceGroups/<rg>/providers/Microsoft.Web/sites/<east>
        label: <not a placeholder>
        metric: Requests
`
	d, err := parse([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	q := d.Panes[0].AllQueries()[0]
	if q.Label() != "<not a placeholder>" {
		t.Errorf("label %q", q.Label())
	}
	if got := string(q.Fields()); strings.Contains(got, "label") || !strings.HasPrefix(got, `{"kind":"metrics","resource":`) || !strings.HasSuffix(got, `,"metric":"Requests"}`) {
		t.Errorf("fields %s", got)
	}
	unlabeled := q.Clone()
	unlabeled.Delete(LabelKey)
	if string(unlabeled.Fields()) != string(q.Fields()) {
		t.Error("the label changes the connector's fields")
	}
	if p := d.Placeholder(d.Panes[0]); p != "<sub>" {
		t.Errorf("placeholder %q", p)
	}
	out, err := Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "resource: /subscriptions/<sub>/resourceGroups/<rg>/providers/Microsoft.Web/sites/<east>\n        label: <not a placeholder>\n        metric: Requests") {
		t.Errorf("label keeps its place:\n%s", out)
	}
	b, _ := json.Marshal(q)
	var back Query
	if err := json.Unmarshal(b, &back); err != nil || back.Label() != q.Label() || back.Params[1].Key != LabelKey {
		t.Errorf("json round trip %s: %+v %v", b, back, err)
	}
	if _, err := parse([]byte(strings.Replace(src, "label: <not a placeholder>", "label: 3", 1)), nil); err == nil || !strings.Contains(err.Error(), "label must be text") {
		t.Errorf("a non-text label: %v", err)
	}
}

// TestQueryIncremental: incremental is termetry's own key: a bool, true by
// default, left out of the connector's fields.
func TestQueryIncremental(t *testing.T) {
	base := "name: x\npanes:\n  - title: a\n    type: line\n    query: {kind: metrics, resource: /subscriptions/<s>/resourceGroups/<g>/providers/Microsoft.Web/sites/<a>, metric: R%s}\n"
	d, err := parse([]byte(fmt.Sprintf(base, "")), nil)
	if err != nil || !d.Panes[0].AllQueries()[0].Incremental() {
		t.Fatalf("default: %v", err)
	}
	d, err = parse([]byte(fmt.Sprintf(base, ", incremental: false")), nil)
	if err != nil {
		t.Fatal(err)
	}
	q := d.Panes[0].AllQueries()[0]
	if q.Incremental() || strings.Contains(string(q.Fields()), "incremental") {
		t.Errorf("incremental: false read as %v, fields %s", q.Incremental(), q.Fields())
	}
	if _, err := parse([]byte(fmt.Sprintf(base, ", incremental: nope")), nil); err == nil || !strings.Contains(err.Error(), "incremental must be true or false") {
		t.Errorf("bad value: %v", err)
	}
}
