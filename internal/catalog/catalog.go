// Package catalog lists the types of widget and the connectors termetry knows: a
// new widget or connector is its package plus one line here. It also turns
// those lists into what the rest of termetry needs: validation for config
// and the dashboard file's JSON Schema. (The lists can't live in widgets or connect, because the
// packages they list import those.)
package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	connadx "github.com/neilpeterson/termetry/internal/connect/adx"
	connazure "github.com/neilpeterson/termetry/internal/connect/azure"
	conndemo "github.com/neilpeterson/termetry/internal/connect/demo"
	conngithub "github.com/neilpeterson/termetry/internal/connect/github"
	connprom "github.com/neilpeterson/termetry/internal/connect/prometheus"
	connsql "github.com/neilpeterson/termetry/internal/connect/sqlserver"
	"github.com/neilpeterson/termetry/internal/widgets"
	"github.com/neilpeterson/termetry/internal/widgets/bar"
	"github.com/neilpeterson/termetry/internal/widgets/gauge"
	"github.com/neilpeterson/termetry/internal/widgets/heatmap"
	"github.com/neilpeterson/termetry/internal/widgets/line"
	"github.com/neilpeterson/termetry/internal/widgets/pie"
	"github.com/neilpeterson/termetry/internal/widgets/stat"
	"github.com/neilpeterson/termetry/internal/widgets/table"
	"github.com/neilpeterson/termetry/internal/widgets/text"
)

// Types are the types of widget, in the order errors list them.
func Types() []widgets.Type {
	return []widgets.Type{line.Type, table.Type, stat.Type, gauge.Type, bar.Type, pie.Type, heatmap.Type, text.Type}
}

// Connectors are the kinds of data source: the sources, then demo.
func Connectors() []connect.Connector {
	return append(sources(), conndemo.Connector{Sources: Demoers(), Accepts: []connect.Demoer{&connazure.Connector{}, connprom.New()}})
}

// sources are the connectors that read a real source. azure comes first:
// the demo connection gives it what no Demoer accepts.
func sources() []connect.Connector {
	return []connect.Connector{&connazure.Connector{}, conngithub.New(), connsql.New(), connprom.New(), connadx.New()}
}

// Demoers are the sources that make up demo data (connect.Demoer), in the
// order the demo connection asks them (#358).
func Demoers() []connect.Demoer {
	var out []connect.Demoer
	for _, c := range sources() {
		if d, ok := c.(connect.Demoer); ok {
			out = append(out, d)
		}
	}
	return out
}

// Demo is the demo connection `termetry demo`, `termetry export -demo` and
// the docs' pictures draw from.
func Demo() *conndemo.Connection { return conndemo.New(Demoers()...) }

// Type finds a widget type by name.
func Type(typ string) (widgets.Type, bool) {
	for _, k := range Types() {
		if k.Name == typ {
			return k, true
		}
	}
	return widgets.Type{}, false
}

// Catalog checks panes, connections and queries against the lists, for
// config validation: pass Catalog{} to config.Parse, Load, Validate,
// LoadSettings and Watch.
type Catalog struct{}

func (Catalog) connector(typ string) connect.Connector {
	for _, k := range Connectors() {
		if k.Type() == typ {
			return k
		}
	}
	return nil
}

func (Catalog) PaneTypes() []string {
	var out []string
	for _, k := range Types() {
		out = append(out, k.Name)
	}
	return out
}

func (Catalog) ConnectionTypes() []string {
	var out []string
	for _, k := range Connectors() {
		out = append(out, k.Type())
	}
	return out
}

// ValueFormat is c's connector's default format for a multi parameter in
// q (#249): "" when it has none.
func (k Catalog) ValueFormat(c config.Connection, q config.Query) string {
	if f, ok := k.connector(c.Type).(connect.ValueFormatter); ok {
		return f.ValueFormat(q.Kind)
	}
	return ""
}

// MinHeight is a widget type's fewest rows (0 when there's no such type).
func (Catalog) MinHeight(typ string) int {
	k, _ := Type(typ)
	return k.MinHeight
}

// CheckPane checks a pane has a query when its widget reads one (and none
// when it doesn't), and that its options decode, strictly, into its type's
// options (and pass the options' own Check, when they have one).
func (Catalog) CheckPane(p config.Pane) error {
	k, ok := Type(p.Type)
	if !ok {
		return fmt.Errorf("type %q: no such widget", p.Type)
	}
	switch n := len(p.AllQueries()); {
	case k.Data && n == 0:
		return errors.New("query is required")
	case !k.Data && n > 0:
		return fmt.Errorf("a %s pane has no query", k.Name)
	}
	opts := k.Options()
	if len(p.Options) > 0 {
		b, err := json.Marshal(p.Options)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(opts); err != nil {
			return fmt.Errorf("options: %s", strings.TrimPrefix(err.Error(), "json: "))
		}
	}
	// An options struct may check its values (ranges, choices, required
	// keys), even when options: is left out.
	if c, ok := opts.(interface{ Check() error }); ok {
		if err := c.Check(); err != nil {
			return fmt.Errorf("options: %w", err)
		}
	}
	return nil
}

func (c Catalog) CheckConnection(conn config.Connection) error {
	k := c.connector(conn.Type)
	if k == nil {
		return fmt.Errorf("type %q: no such connector", conn.Type)
	}
	b, err := json.Marshal(conn.Settings)
	if err != nil {
		return err
	}
	return k.CheckConfig(b)
}

func (c Catalog) CheckQuery(conn config.Connection, q config.Query) error {
	k := c.connector(conn.Type)
	if k == nil {
		return fmt.Errorf("connection type %q: no such connector", conn.Type)
	}
	if on, ok := k.(connect.ConnectionQueryChecker); ok {
		b, err := json.Marshal(conn.Settings)
		if err != nil {
			return err
		}
		return on.CheckQueryOn(b, q.Fields())
	}
	return k.CheckQuery(q.Fields())
}

// ---------- schemas ----------

type obj = map[string]any

func raw(b json.RawMessage) any {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		panic(err) // a declared schema that isn't JSON is a programming error
	}
	return v
}

func enum(vs []string) obj { return obj{"enum": vs} }

// querySchema is one query on any connection: each connector's query
// schema with the connection and label keys added to every object it allows.
func querySchema() any {
	var alts []any
	for _, c := range Connectors() {
		alts = append(alts, withConnection(raw(c.QuerySchema())))
	}
	if len(alts) == 1 {
		return alts[0]
	}
	return obj{"anyOf": alts}
}

// withDescription adds a description to a schema object.
func withDescription(v any, d string) any {
	if m, ok := v.(obj); ok {
		m["description"] = d
	}
	return v
}

func withConnection(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	for _, k := range []string{"oneOf", "anyOf"} {
		if alts, ok := m[k].([]any); ok {
			for i := range alts {
				alts[i] = withConnection(alts[i])
			}
		}
	}
	if props, ok := m["properties"].(map[string]any); ok {
		props["connection"] = obj{"type": "string", "description": "the connection it runs on: one the dashboard or settings.yaml declares (none is built in). ${name} lets a choice parameter pick it"}
		req, _ := m["required"].([]any)
		m["required"] = append([]any{"connection"}, req...)
		props[config.LabelKey] = obj{"type": "string", "description": "names this query's series in a chart (a split adds ' · <value>'); not sent to the connection"}
		props[config.IncrementalKey] = obj{"type": "boolean", "description": "false: always refetch the whole range on refresh, instead of only the newest buckets (default true); not sent to the connection"}
	}
	return m
}

func fieldConfig(withMatch bool) obj {
	props := obj{
		"unit":        enum(config.Units),
		"display":     enum(config.Displays),
		"mapping":     enum(config.Mappings),
		"displayName": obj{"type": "string", "description": "Replaces the name shown for the field; \"\" hides it. ${value} is a split value; ${param} parameters work. A stat tile's label and a gauge's name read it."},
		"color":       obj{"enum": config.Colors, "description": "A fixed color: a palette color (blue, teal, violet, pink, lime, sky, purple, sand) or a status color (ok, info, warn, error). A stat pane's filled tiles (options.color: background) and a gauge's arc use it."},
		"decimals":    obj{"type": "integer", "minimum": 0, "maximum": config.MaxDecimals, "description": "Decimals to show; automatic when omitted."},
		"min":         obj{"type": "number", "description": "Fixes the low end of a scale (a meter, a bar, a heatmap's colors); less than max."},
		"max":         obj{"type": "number", "description": "Fixes the high end of a scale; automatic when omitted."},
		"thresholds": obj{
			"type": "object", "additionalProperties": false,
			"description": "Levels: at or past warn is warn, at or past critical is critical, colored by the theme. An override replaces them whole.",
			"anyOf":       []any{obj{"required": []string{"warn"}}, obj{"required": []string{"critical"}}},
			"properties": obj{
				"good":     obj{"enum": config.Goods, "description": "low (the default: higher is worse) or high (lower is worse)."},
				"warn":     obj{"type": "number"},
				"critical": obj{"type": "number"},
			},
		},
	}
	o := obj{"type": "object", "additionalProperties": false, "properties": props}
	if withMatch {
		props["match"] = obj{"type": "string", "minLength": 1, "description": "the field's exact name"}
		o["required"] = []string{"match"}
	}
	return o
}

// paneSchema is what a file's pane may hold.
func paneSchema() obj {
	var types []string
	var options []any
	minH := 0
	for _, k := range Types() {
		types = append(types, k.Name)
		if minH == 0 || k.MinHeight < minH {
			minH = k.MinHeight
		}
		options = append(options, obj{
			"if": obj{"properties": obj{"type": obj{"const": k.Name}}},
			"then": obj{"properties": obj{
				"options": raw(k.Schema),
				"height":  obj{"minimum": k.MinHeight},
			}},
		})
	}
	props := obj{
		"title":    obj{"type": "string", "minLength": 1},
		"type":     enum(types),
		"width":    obj{"enum": config.Widths, "description": "The pane's share of a row; default 1/2. Panes pack left to right in file order: a row closes when the next pane would overflow it, and a row that isn't full stretches its panes to fill it. full is a row of its own. Three in a row is three consecutive 1/3 panes; narrow screens widen panes that would be too small."},
		"height":   obj{"type": "integer", "minimum": minH, "description": "Fixed height in rows, at least the widget's minimum (line and table 16); omit to share the screen."},
		"theme":    enum(config.Themes),
		"subtitle": obj{"type": "string", "description": "Replaces the source name after the title (for azure, the resource name); \"\" hides it."},
		"caption":  obj{"type": "string", "description": "Replaces the caption in the bottom border; \"\" hides it. Warnings such as (truncated) and slow (Ns) still show."},
		"query":    querySchema(),
		"queries":  obj{"type": "array", "minItems": 1, "items": querySchema()},
		"options":  obj{"type": "object", "description": "the widget's own settings"},
		"fields": obj{"type": "object", "additionalProperties": false, "properties": obj{
			"defaults":  fieldConfig(false),
			"overrides": obj{"type": "array", "items": fieldConfig(true)},
		}},
	}
	return obj{"type": "object", "additionalProperties": false, "required": []string{"title", "type"}, "properties": props, "allOf": options}
}

// Schema is the dashboard file's JSON Schema (schema/dashboard.schema.json;
// a test keeps the file in step).
func Schema() []byte {
	var conns []any
	for _, c := range Connectors() {
		cfg := raw(c.ConfigSchema()).(map[string]any)
		props, _ := cfg["properties"].(map[string]any)
		if props == nil {
			props = obj{}
			cfg["properties"] = props
		}
		props["type"] = obj{"const": c.Type()}
		props["cache"] = obj{"type": "boolean", "description": "false: keep this connection's results in memory only, never in the disk cache (default true)"}
		cfg["required"] = []string{"type"}
		conns = append(conns, cfg)
	}
	var conn any = obj{"oneOf": conns}
	if len(conns) == 1 {
		conn = conns[0]
	}
	s := obj{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"$id":                  fmt.Sprintf("https://github.com/neilpeterson/termetry/schema/v%d/dashboard.schema.json", config.Version),
		"title":                "termetry dashboard",
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"name", "panes"},
		"properties": obj{
			"version": obj{"const": config.Version, "description": "The file format's version. Optional: a file without it is read by its shape, and an older format is migrated in memory; termetry always writes it. A file newer than termetry reads is refused."},
			"name":    obj{"type": "string", "minLength": 1, "description": "Shown in the header breadcrumb."},
			"range":   obj{"enum": config.Ranges, "description": "Default time range (4h when omitted)."},
			"theme":   enum(config.Themes),
			"parameters": obj{"type": "array", "description": "Values chosen at run time with p or -param, used as ${name} in queries, connection settings and pane titles ($${ is a literal ${). A parameter may use only earlier ones.", "items": obj{
				"type": "object", "additionalProperties": false, "required": []string{"name", "type"},
				"properties": obj{
					"name":         obj{"type": "string", "pattern": "^[A-Za-z_][A-Za-z0-9_]*$"},
					"type":         enum(config.ParamTypes),
					"label":        obj{"type": "string", "description": "Shown in the p panel; default the name."},
					"choices":      obj{"type": "array", "minItems": 1, "items": obj{"type": "string"}, "description": "A choice parameter's values; the first is the default."},
					"default":      obj{"type": []string{"string", "array"}, "items": obj{"type": "string"}, "description": "Required for text. A query parameter without one takes its first listed value, or All with all: true. A multi parameter may give a list, and an all one All. Values are 1-90 letters, digits, . _ ( ) or -, single spaces between words, and : and / between names (node1:9100, owner/repo)."},
					"multi":        obj{"type": "boolean", "description": "A choice or query parameter that can hold several values (#249). ${name} writes them as its query's connector does (Prometheus a|b, KQL and SQL 'a','b'); ${name:csv}, :pipe, :regex, :quoted, :doublequoted or :raw asks for a format. A list element that is exactly ${name} becomes one element per value."},
					"all":          obj{"type": "boolean", "description": "Adds an All choice to a choice or query parameter: every listed value, or all-value (#249)."},
					"all-value":    obj{"type": "string", "description": "What All writes in place of every listed value, as written (such as .* for a PromQL =~). Needs all: true."},
					"query":        withDescription(querySchema(), "A query parameter's query (#241): any query a pane could run, on any connection. The first text column of its answer is the choices, and a second their labels. It may use earlier parameters, and is listed again when they change."),
					"value-column": obj{"type": "string", "minLength": 1, "description": "A query parameter's column of values, when it isn't the first text column (#241)."},
					"label-column": obj{"type": "string", "minLength": 1, "description": "A query parameter's column of labels for the values, when it isn't the second text column (#241)."},
				},
			}},
			"connections": obj{"type": "object", "description": "Named data sources. Every query names one, and none is built in: declare each here or in settings.yaml.", "additionalProperties": conn},
			"panes":       obj{"type": "array", "minItems": 1, "items": paneSchema()},
		},
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(s)
	return buf.Bytes()
}
