package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Version is the dashboard file format this build reads and writes. Raise
// it only for a breaking change (a key renamed or removed, or its meaning
// changed), and add the migration from the previous version to migrations.
// New optional keys don't raise it.
const Version = 5

// migrations[n] turns a version n file into version n+1, on the raw YAML
// before it's decoded, so a step can read keys the current Go types no
// longer have. len(migrations) is always Version (a test checks).
var migrations = []func(root *yaml.Node) error{
	migrate0to1,
	migrate1to2,
	migrate2to3,
	migrate3to4,
	migrate4to5,
}

// fileVersion reads a file's version: its version key, or for a file
// without one, detected by shape: 0 in the first format, 1 when it still
// has a style key, else the current version.
func fileVersion(root *yaml.Node) (int, error) {
	if root == nil || root.Kind != yaml.MappingNode {
		return Version, nil // not a mapping: decoding reports it
	}
	if v := get(root, "version"); v != nil {
		n, err := strconv.Atoi(v.Value)
		if v.Kind != yaml.ScalarNode || err != nil || n < 0 {
			return 0, fmt.Errorf("line %d: version: use a whole number (this termetry writes %d)", v.Line, Version)
		}
		if n > Version {
			return 0, fmt.Errorf("this file is version %d; this termetry reads up to version %d: upgrade termetry", n, Version)
		}
		if n == 0 {
			return 0, fmt.Errorf("line %d: version: 0 isn't a version: remove the key, or use %d", v.Line, Version)
		}
		return n, nil
	}
	if isFirstFormat(root) {
		return 0, nil
	}
	if hasStyle(root) {
		return 1, nil
	}
	if hasDroppedTheme(root) {
		return 2, nil
	}
	if len(implicitAzure(root)) > 0 {
		return 3, nil
	}
	if len(azureParams(root)) > 0 {
		return 4, nil
	}
	return Version, nil
}

// migrate runs every migration from version v up to Version and sets the
// version key. It reports whether anything changed.
func migrate(root *yaml.Node, v int) (bool, error) {
	if v >= Version {
		return false, nil
	}
	var errs []error
	for ; v < Version; v++ {
		if err := migrations[v](root); err != nil {
			errs = append(errs, err)
		}
	}
	set(root, "version", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(Version)})
	return true, errors.Join(errs...)
}

// ---------- 4 → 5 (#241) ----------

// azureParams are version 4's subscription and resource-group parameters,
// which version 5 writes as query parameters. Frozen here.
func azureParams(root *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	if ps := get(root, "parameters"); ps != nil && ps.Kind == yaml.SequenceNode {
		for _, p := range ps.Content {
			if t := get(p, "type"); p.Kind == yaml.MappingNode && t != nil && (t.Value == "subscription" || t.Value == "resource-group") {
				out = append(out, p)
			}
		}
	}
	return out
}

// migrate4to5 turns each subscription and resource-group parameter into a
// query parameter (#241): its connection and subscription move into a
// query of kind subscriptions or resource-groups, in the type's place.
//
//	type: resource-group          type: query
//	connection: azure       →     query:
//	subscription: ${sub}            connection: azure
//	                                kind: resource-groups
//	                                subscription: ${sub}
func migrate4to5(root *yaml.Node) error {
	for _, p := range azureParams(root) {
		t := get(p, "type")
		kind := map[string]string{"subscription": "subscriptions", "resource-group": "resource-groups"}[t.Value]
		q := &yaml.Node{Kind: yaml.MappingNode}
		if c := get(p, "connection"); c != nil {
			q.Content = append(q.Content, scalar("connection"), c)
		}
		q.Content = append(q.Content, scalar("kind"), scalar(kind))
		if s := get(p, "subscription"); s != nil {
			q.Content = append(q.Content, scalar("subscription"), s)
		}
		var kept []*yaml.Node
		for i := 0; i+1 < len(p.Content); i += 2 {
			switch p.Content[i].Value {
			case "connection", "subscription":
				continue
			case "type":
				t.Value = "query"
			}
			kept = append(kept, p.Content[i], p.Content[i+1])
		}
		p.Content = append(kept, scalar("query"), q)
	}
	return nil
}

// ---------- 3 → 4 (#240) ----------

// implicitAzure are the queries and parameters that used version 3's
// built-in azure connection by naming none: queries of the azure kinds
// (metrics, logs) and subscription and resource-group parameters. Frozen
// here: the migration must not change if connectors do.
func implicitAzure(root *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	add := func(m *yaml.Node, ok bool) {
		if ok && m != nil && m.Kind == yaml.MappingNode && get(m, "connection") == nil {
			out = append(out, m)
		}
	}
	azureKind := func(q *yaml.Node) bool {
		k := get(q, "kind")
		return k != nil && (k.Value == "metrics" || k.Value == "logs")
	}
	for _, p := range panes(root) {
		if q := get(p, "query"); q != nil {
			add(q, azureKind(q))
		}
		if qs := get(p, "queries"); qs != nil && qs.Kind == yaml.SequenceNode {
			for _, q := range qs.Content {
				add(q, azureKind(q))
			}
		}
	}
	if ps := get(root, "parameters"); ps != nil && ps.Kind == yaml.SequenceNode {
		for _, p := range ps.Content {
			t := get(p, "type")
			add(p, t != nil && (t.Value == "subscription" || t.Value == "resource-group"))
		}
	}
	return out
}

// migrate3to4 names the connection version 3 left implicit (#240): each
// query and parameter that used the built-in azure connection gets
// `connection: azure`, and the file declares azure unless it or
// settings.yaml already does.
func migrate3to4(root *yaml.Node) error {
	ms := implicitAzure(root)
	if len(ms) == 0 {
		return nil
	}
	for _, m := range ms {
		at := 0
		if t := get(m, "name"); t != nil { // a parameter: after its name
			at = 2
		}
		m.Content = append(m.Content[:at], append([]*yaml.Node{scalar("connection"), scalar("azure")}, m.Content[at:]...)...)
	}
	if _, ok := shared["azure"]; ok {
		return nil
	}
	cs := get(root, "connections")
	if cs == nil || cs.Kind != yaml.MappingNode {
		cs = &yaml.Node{Kind: yaml.MappingNode}
		if !setValue(root, "connections", cs) { // `connections:` left empty is null: fill it, never add a second key (#266)
			insertBefore(root, "panes", "connections", cs)
		}
	}
	if get(cs, "azure") == nil {
		az := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("type"), scalar("azure")}}
		cs.Content = append(cs.Content, scalar("azure"), az)
	}
	return nil
}

// setValue replaces key's value in mapping m, reporting whether m has key.
func setValue(m *yaml.Node, key string, v *yaml.Node) bool {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return true
		}
	}
	return false
}

// insertBefore adds key: v in front of key before, or at the end.
func insertBefore(m *yaml.Node, before, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == before {
			m.Content = append(m.Content[:i], append([]*yaml.Node{scalar(key), v}, m.Content[i:]...)...)
			return
		}
	}
	m.Content = append(m.Content, scalar(key), v)
}

// ---------- 1 → 2 (#154) ----------

// hasStyle reports whether a file sets a chart style, on the dashboard or a
// pane: version 1's style key, removed in version 2.
func hasStyle(root *yaml.Node) bool {
	if get(root, "style") != nil {
		return true
	}
	for _, p := range panes(root) {
		if get(p, "style") != nil {
			return true
		}
	}
	return false
}

// droppedThemes are the themes removed in #111, each with the nearest one
// kept. Frozen here: the migration must not change if themes change again.
var droppedThemes = map[string]string{
	"neon": "lagoon", "steel": "tide", "azure": "tide", "copper": "dusk", "orchid": "dusk",
}

// themeNodes are the dashboard's theme value and every pane's.
func themeNodes(root *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	if t := get(root, "theme"); t != nil {
		out = append(out, t)
	}
	for _, p := range panes(root) {
		if t := get(p, "theme"); t != nil {
			out = append(out, t)
		}
	}
	return out
}

func hasDroppedTheme(root *yaml.Node) bool {
	for _, t := range themeNodes(root) {
		if _, ok := droppedThemes[strings.ToLower(t.Value)]; ok {
			return true
		}
	}
	return false
}

// migrate2to3 renames the themes dropped in #111 (nine became four) to the
// nearest one kept: neon → lagoon, steel and azure → tide, copper and
// orchid → dusk.
func migrate2to3(root *yaml.Node) error {
	for _, t := range themeNodes(root) {
		if to, ok := droppedThemes[strings.ToLower(t.Value)]; ok {
			t.Value = to
		}
	}
	return nil
}

// migrate1to2 drops the style key from the dashboard and every pane: charts
// draw as pixels where the terminal supports it, else blocks, with no
// choice (#154).
func migrate1to2(root *yaml.Node) error {
	del(root, "style")
	for _, p := range panes(root) {
		del(p, "style")
	}
	return nil
}

// ---------- 0 → 1 ----------

// isFirstFormat reports whether a file is in the first format: a pane with
// a `metric:` block, or a `query:` with kql but no kind or connection.
func isFirstFormat(root *yaml.Node) bool {
	for _, p := range panes(root) {
		if get(p, "metric") != nil {
			return true
		}
		if q := get(p, "query"); isLogsWithoutKind(q) {
			return true
		}
	}
	return false
}

func isLogsWithoutKind(q *yaml.Node) bool {
	return q != nil && q.Kind == yaml.MappingNode && get(q, "kind") == nil && get(q, "connection") == nil && get(q, "kql") != nil
}

// migrate0to1: a pane's `metric:` block becomes a metrics query (`name`
// becomes `metric`, its `unit` becomes fields.defaults.unit), and a
// `query:` with kql but no kind becomes a logs query.
func migrate0to1(root *yaml.Node) error {
	var errs []error
	for i, p := range panes(root) {
		if m := get(p, "metric"); m != nil {
			if get(p, "query") != nil || get(p, "queries") != nil {
				errs = append(errs, fmt.Errorf("line %d: pane %d: use query, not both metric and query", m.Line, i+1))
				del(p, "metric")
				continue
			}
			if m.Kind != yaml.MappingNode {
				errs = append(errs, fmt.Errorf("line %d: pane %d: metric: use a block with resource and name", m.Line, i+1))
				del(p, "metric")
				continue
			}
			q := &yaml.Node{Kind: yaml.MappingNode}
			set(q, "kind", scalar("metrics"))
			for _, k := range [][2]string{{"resource", "resource"}, {"name", "metric"}, {"aggregation", "aggregation"}, {"split", "split"}} {
				if v := get(m, k[0]); v != nil {
					set(q, k[1], v)
				}
			}
			if u := get(m, "unit"); u != nil {
				f := get(p, "fields")
				if f == nil {
					f = &yaml.Node{Kind: yaml.MappingNode}
					set(p, "fields", f)
				}
				d := get(f, "defaults")
				if d == nil {
					d = &yaml.Node{Kind: yaml.MappingNode}
					set(f, "defaults", d)
				}
				if get(d, "unit") == nil {
					set(d, "unit", u)
				}
			}
			replace(p, "metric", "query", q)
		}
		if q := get(p, "query"); isLogsWithoutKind(q) {
			q.Content = append([]*yaml.Node{scalar("kind"), scalar("logs")}, q.Content...)
		}
	}
	return errors.Join(errs...)
}

// ---------- YAML node helpers ----------

func panes(root *yaml.Node) []*yaml.Node {
	ps := get(root, "panes")
	if ps == nil || ps.Kind != yaml.SequenceNode {
		return nil
	}
	var out []*yaml.Node
	for _, p := range ps.Content {
		if p.Kind == yaml.MappingNode {
			out = append(out, p)
		}
	}
	return out
}

func get(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// set replaces key's value, or adds the key: at the front for "version",
// at the end otherwise.
func set(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	if key == "version" {
		m.Content = append([]*yaml.Node{scalar(key), v}, m.Content...)
		return
	}
	m.Content = append(m.Content, scalar(key), v)
}

// replace swaps key old for key new with value v, in the same place.
func replace(m *yaml.Node, old, new string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == old {
			m.Content[i] = scalar(new)
			m.Content[i+1] = v
			return
		}
	}
}

func del(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func scalar(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
