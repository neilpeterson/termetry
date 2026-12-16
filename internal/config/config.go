// Package config defines the dashboard file format and loads, validates and
// finds dashboard files.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Dashboard is one dashboard file.
type Dashboard struct {
	// cat is the catalog it was loaded with: Resolve asks it each
	// connector's default value format (#249). Nil: none.
	cat Catalog
	// Version is the file format's version (see Version): written on
	// every save, optional when read.
	Version int    `yaml:"version,omitempty" json:"version,omitempty"`
	Name    string `yaml:"name" json:"name"`
	Range   string `yaml:"range,omitempty" json:"range,omitempty"`
	Theme   string `yaml:"theme,omitempty" json:"theme,omitempty"`
	// Parameters are the dashboard's parameters, in order (#39).
	Parameters  []Parameter           `yaml:"parameters,omitempty" json:"parameters,omitempty"`
	Connections map[string]Connection `yaml:"connections,omitempty" json:"connections,omitempty"`
	Panes       []Pane                `yaml:"panes" json:"panes"`
}

// Connection is a named data source: a connector type and its settings.
type Connection struct {
	Type string `yaml:"type" json:"type"`
	// Cache false keeps the connection's results off disk (#225); nil is
	// true. It's termetry's own key, so connectors never see it.
	Cache    *bool          `yaml:"cache,omitempty" json:"cache,omitempty"`
	Settings map[string]any `yaml:",inline" json:"settings,omitempty"`
}

// MemoryOnly reports whether the connection's results stay off disk
// (cache: false).
func (c Connection) MemoryOnly() bool { return c.Cache != nil && !*c.Cache }

// UnmarshalYAML reads a connection, refusing a cache that isn't a boolean:
// left empty, it would otherwise read as unset, and cache.
func (c *Connection) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if v.Kind == yaml.AliasNode {
				v = v.Alias
			}
			if k.Value == "cache" && v.ShortTag() != "!!bool" {
				return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: a connection's cache: use true or false", k.Line)}}
			}
		}
	}
	type plain Connection
	return n.Decode((*plain)(c))
}

// Connection returns the connection called name: the file's, else one
// shared in settings.yaml (see SetShared). The file wins on a name clash.
// Every connection is declared; none is built in (#240).
func (d *Dashboard) Connection(name string) (Connection, bool) {
	if name == "" {
		return Connection{}, false
	}
	if c, ok := d.Connections[name]; ok {
		return c, true
	}
	if c, ok := shared[name]; ok {
		return c, true
	}
	return Connection{}, false
}

// Pane is one pane in a dashboard.
type Pane struct {
	Title  string `yaml:"title" json:"title"`
	Type   string `yaml:"type" json:"type"`
	Width  string `yaml:"width,omitempty" json:"width,omitempty"`
	Height int    `yaml:"height,omitempty" json:"height,omitempty"`
	Theme  string `yaml:"theme,omitempty" json:"theme,omitempty"`
	// Subtitle and Caption override the border text the connection gives
	// (#143): the source name after the title, and the bottom caption.
	// Unset keeps the connection's; "" hides it.
	Subtitle *string `yaml:"subtitle,omitempty" json:"subtitle,omitempty"`
	Caption  *string `yaml:"caption,omitempty" json:"caption,omitempty"`
	// Query is a pane's one query; Queries is the list form. A pane has
	// one or the other.
	Query   *Query         `yaml:"query,omitempty" json:"query,omitempty"`
	Queries []Query        `yaml:"queries,omitempty" json:"queries,omitempty"`
	Options map[string]any `yaml:"options,omitempty" json:"options,omitempty"`
	Fields  *Fields        `yaml:"fields,omitempty" json:"fields,omitempty"`
}

// AllQueries returns the pane's queries, whichever form they're written in.
func (p Pane) AllQueries() []Query {
	if p.Query != nil {
		return []Query{*p.Query}
	}
	return p.Queries
}

// Fields are a pane's field settings: defaults, and overrides for fields
// whose name matches exactly.
type Fields struct {
	Defaults  FieldConfig     `yaml:"defaults,omitempty" json:"defaults,omitzero"`
	Overrides []FieldOverride `yaml:"overrides,omitempty" json:"overrides,omitempty"`
}

// FieldConfig is how a field reads. Unset keys are empty or nil: a nil
// Decimals is automatic, and Decimals 0 is a real value.
type FieldConfig struct {
	Unit    string `yaml:"unit,omitempty" json:"unit,omitempty"`
	Display string `yaml:"display,omitempty" json:"display,omitempty"`
	Mapping string `yaml:"mapping,omitempty" json:"mapping,omitempty"`
	// Decimals is how many decimals values show (0–6); nil = automatic.
	Decimals *int `yaml:"decimals,omitempty" json:"decimals,omitempty"`
	// Min and Max fix a scale (a meter, a bar, a heatmap's colors); nil =
	// automatic.
	Min *float64 `yaml:"min,omitempty" json:"min,omitempty"`
	Max *float64 `yaml:"max,omitempty" json:"max,omitempty"`
	// Thresholds give values a level: ok, warn or critical.
	Thresholds *Thresholds `yaml:"thresholds,omitempty" json:"thresholds,omitempty"`
	// Color names a fixed color for the field (#205): a categorical
	// palette color or a status color (Colors). Today a stat pane's filled
	// tiles use it.
	Color string `yaml:"color,omitempty" json:"color,omitempty"`
	// DisplayName replaces the name a widget shows for the field (#209):
	// "" hides it, nil keeps the widget's own. ${value} stands for a split
	// value; ${param} parameters are filled in when the file resolves.
	// Today a stat tile's label reads it.
	DisplayName *string `yaml:"displayName,omitempty" json:"displayName,omitempty"`
}

// Thresholds are the values where a field turns warn and critical. Good is
// "low" (the default: higher is worse) or "high" (lower is worse).
type Thresholds struct {
	Good     string   `yaml:"good,omitempty" json:"good,omitempty"`
	Warn     *float64 `yaml:"warn,omitempty" json:"warn,omitempty"`
	Critical *float64 `yaml:"critical,omitempty" json:"critical,omitempty"`
}

// GoodHigh reports whether lower values are worse (good: high).
func (t Thresholds) GoodHigh() bool { return t.Good == "high" }

// clone deep-copies the pointer keys.
func (c FieldConfig) clone() FieldConfig {
	if c.DisplayName != nil {
		n := *c.DisplayName
		c.DisplayName = &n
	}
	if c.Decimals != nil {
		d := *c.Decimals
		c.Decimals = &d
	}
	if c.Min != nil {
		v := *c.Min
		c.Min = &v
	}
	if c.Max != nil {
		v := *c.Max
		c.Max = &v
	}
	if c.Thresholds != nil {
		t := *c.Thresholds
		if t.Warn != nil {
			v := *t.Warn
			t.Warn = &v
		}
		if t.Critical != nil {
			v := *t.Critical
			t.Critical = &v
		}
		c.Thresholds = &t
	}
	return c
}

// over is c with o's set keys on top; thresholds are replaced whole.
func (c FieldConfig) over(o FieldConfig) FieldConfig {
	if o.Unit != "" {
		c.Unit = o.Unit
	}
	if o.Display != "" {
		c.Display = o.Display
	}
	if o.Mapping != "" {
		c.Mapping = o.Mapping
	}
	if o.Decimals != nil {
		c.Decimals = o.Decimals
	}
	if o.Min != nil {
		c.Min = o.Min
	}
	if o.Max != nil {
		c.Max = o.Max
	}
	if o.Thresholds != nil {
		c.Thresholds = o.Thresholds
	}
	if o.Color != "" {
		c.Color = o.Color
	}
	if o.DisplayName != nil {
		c.DisplayName = o.DisplayName
	}
	return c
}

// FieldOverride applies to the field called Match.
type FieldOverride struct {
	Match       string `yaml:"match" json:"match"`
	FieldConfig `yaml:",inline"`
}

// For is the settings for the field called name: the defaults, with each
// matching override's keys on top, one by one, except thresholds, which an
// override replaces whole.
func (f *Fields) For(name string) FieldConfig {
	if f == nil {
		return FieldConfig{}
	}
	c := f.Defaults
	for _, o := range f.Overrides {
		if o.Match == name {
			c = c.over(o.FieldConfig)
		}
	}
	return c.clone()
}

// Allowed values.
var (
	Ranges = []string{"15m", "1h", "4h", "1d", "7d", "30d"}
	Units  = []string{"count", "ms", "seconds", "percent", "ratio", "bytes", "bytes/s", "count/s"}
	// Widths are a pane's widths as a fraction of a row; no width is 1/2.
	Widths = []string{"1/4", "1/3", "1/2", "2/3", "3/4", "full"}
	// Displays are a field's display settings; auto infers from the data.
	Displays = []string{"auto", "text", "number", "time", "status", "meter"}
	// Mappings are the built-in value mappings.
	Mappings = []string{"http-status"}
	// Colors are the names a field's color may take (#205): the categorical
	// palette, in its order, then the status colors. They're the same in
	// every theme.
	Colors = []string{"blue", "teal", "violet", "pink", "lime", "sky", "purple", "sand", "ok", "info", "warn", "error"}
	// Goods are thresholds' good directions; low is the default.
	Goods = []string{"low", "high"}
	// Themes is set by the theme package's names at init (see SetThemes) so
	// config doesn't import rendering.
	Themes = []string{"ember", "tide", "lagoon", "dusk", "cinder"}
)

// MinHeight is the smallest fixed pane height, in rows, for line and table
// panes; validation asks the catalog for each widget's own (Catalog.MinHeight)
// and uses this only without one.
const MinHeight = 16

// MaxDecimals is the most decimals a field may show.
const MaxDecimals = 6

// ---------- the catalog ----------

// Catalog is what validation learns from the widget and connector lists
// (internal/catalog builds it; config can't import them): which pane and
// connection types exist, and what their options, settings and queries may
// hold. Every function that validates takes one (#356).
type Catalog interface {
	PaneTypes() []string
	ConnectionTypes() []string
	// CheckPane checks a pane's options and number of queries for its type.
	CheckPane(p Pane) error
	// CheckConnection checks a connection's settings for its type.
	CheckConnection(c Connection) error
	// CheckQuery checks a query for the connection it runs on (its type,
	// and settings a query may lean on, such as a default workspace).
	CheckQuery(c Connection, q Query) error
	// MinHeight is the fewest rows a pane type draws in (0 = unknown).
	MinHeight(paneType string) int
	// ValueFormat is how ${name} of a multi parameter is written into q on
	// c by default (#249): one of Formats, or "" when c's connector can't
	// take several values in q.
	ValueFormat(c Connection, q Query) string
}

// mustCatalog panics when an entry point that validates is given no
// catalog: validation without one would skip the type, option and query
// checks without a sign (#356). Callers pass catalog.Catalog{}.
func mustCatalog(cat Catalog, fn string) {
	if cat == nil {
		panic("config." + fn + ": nil Catalog; pass catalog.Catalog{} (validation needs the widget and connector lists)")
	}
}

// ---------- reading and writing ----------

// Parse reads a dashboard from YAML, migrates an older file format to the
// current one (in memory: the file is only rewritten by the next save) and
// validates it against cat, the widget and connector lists (pass
// catalog.Catalog{}; nil panics). Errors carry line numbers where the YAML
// parser knows them.
func Parse(data []byte, cat Catalog) (*Dashboard, error) {
	mustCatalog(cat, "Parse")
	return parse(data, cat)
}

// parse is Parse; a nil cat skips the type, option and query checks, which
// only config's own tests do.
func parse(data []byte, cat Catalog) (*Dashboard, error) {
	if len(data) > MaxFileSize {
		return nil, errTooBig(int64(len(data)))
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if err := checkExpansion(&root); err != nil {
		return nil, err
	}
	top := &root
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		top = root.Content[0]
	}
	v, err := fileVersion(top)
	if err != nil {
		return nil, err
	}
	changed, merr := migrate(top, v)
	if changed {
		// Decode the migrated tree: line numbers in later errors then
		// refer to it, not the file (only for files being migrated).
		if data, err = yaml.Marshal(&root); err != nil {
			return nil, err
		}
	}
	var d Dashboard
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	d.Version = Version // migrated: in memory it's always the current format
	var errs []error
	if merr != nil {
		errs = append(errs, merr)
	}
	errs = append(errs, validateAll(&d, cat)...)
	if len(errs) > 0 {
		return &d, errors.Join(errs...)
	}
	return &d, nil
}

// IsOld reports whether data is a dashboard in an older file format, which
// Parse migrates in memory. A file that doesn't parse is not old.
func IsOld(data []byte) bool {
	var root yaml.Node
	if yaml.Unmarshal(data, &root) != nil || len(root.Content) == 0 {
		return false
	}
	v, err := fileVersion(root.Content[0])
	return err == nil && v < Version
}

// Load reads a dashboard file and validates it against cat, as Parse does.
func Load(path string, cat Catalog) (*Dashboard, error) {
	mustCatalog(cat, "Load")
	data, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	d, err := parse(data, cat)
	if err != nil {
		return d, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return d, nil
}

// Marshal writes a dashboard as YAML in the current format, with its
// version first.
func Marshal(d *Dashboard) ([]byte, error) {
	c := *d
	c.Version = Version
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&c); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Clone deep-copies a dashboard.
func (d *Dashboard) Clone() *Dashboard {
	c := *d
	if d.Parameters != nil {
		c.Parameters = make([]Parameter, len(d.Parameters))
		for i, p := range d.Parameters {
			p.Choices = append([]string(nil), p.Choices...)
			if p.Query != nil {
				q := p.Query.Clone()
				p.Query = &q
			}
			c.Parameters[i] = p
		}
	}
	if d.Connections != nil {
		c.Connections = make(map[string]Connection, len(d.Connections))
		for k, v := range d.Connections {
			if v.Cache != nil {
				b := *v.Cache
				v.Cache = &b
			}
			if v.Settings != nil {
				v.Settings = deepCopy(v.Settings).(map[string]any)
			}
			c.Connections[k] = v
		}
	}
	c.Panes = make([]Pane, len(d.Panes))
	for i, p := range d.Panes {
		c.Panes[i] = p.Clone()
	}
	return &c
}

// Clone deep-copies a pane.
func (p Pane) Clone() Pane {
	c := p
	if p.Query != nil {
		q := p.Query.Clone()
		c.Query = &q
	}
	if p.Queries != nil {
		c.Queries = make([]Query, len(p.Queries))
		for i, q := range p.Queries {
			c.Queries[i] = q.Clone()
		}
	}
	for _, sp := range []**string{&c.Subtitle, &c.Caption} {
		if *sp != nil {
			v := **sp
			*sp = &v
		}
	}
	if p.Options != nil {
		c.Options = deepCopy(p.Options).(map[string]any)
	}
	if p.Fields != nil {
		f := Fields{Defaults: p.Fields.Defaults.clone()}
		if p.Fields.Overrides != nil {
			f.Overrides = make([]FieldOverride, len(p.Fields.Overrides))
			for i, o := range p.Fields.Overrides {
				f.Overrides[i] = FieldOverride{Match: o.Match, FieldConfig: o.FieldConfig.clone()}
			}
		}
		c.Fields = &f
	}
	return c
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

func where(i int, p Pane) string {
	w := fmt.Sprintf("pane %d", i+1)
	if p.Title != "" {
		w += fmt.Sprintf(" (%s)", p.Title)
	}
	return w
}

// Validate checks values the YAML decoder can't: required keys, allowed
// values, the parameters, and (through the catalog) pane types, options,
// connections and query fields (cat: pass catalog.Catalog{}; nil panics).
// Errors name the pane by position and title. Panes and connections are
// checked with the parameters' defaults substituted (an unknown ${name} is
// an error), and a query whose connection a parameter picks with every
// choice.
func Validate(d *Dashboard, cat Catalog) []error {
	mustCatalog(cat, "Validate")
	return validateAll(d, cat)
}

// validateAll is Validate; a nil cat skips the catalog's checks (config's
// own tests).
func validateAll(d *Dashboard, cat Catalog) []error {
	if cat != nil {
		d.cat = cat
	}
	if errs := checkParameters(d.Parameters); len(errs) > 0 {
		return errs
	}
	if errs := d.formatErrors(); len(errs) > 0 {
		return errs
	}
	r, err := d.Resolve(nil)
	if err != nil {
		if j, ok := err.(interface{ Unwrap() []error }); ok {
			return j.Unwrap()
		}
		return []error{err}
	}
	if errs := validate(r, cat); len(errs) > 0 {
		return errs
	}
	if errs := d.queryParamErrors(cat); len(errs) > 0 {
		return errs
	}
	return checkConnectionChoices(d, cat)
}

// validate checks a dashboard whose parameters are substituted.
func validate(d *Dashboard, cat Catalog) []error {
	var errs []error
	add := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	if strings.TrimSpace(d.Name) == "" {
		add("name is required")
	}
	if d.Range != "" && !oneOf(d.Range, Ranges) {
		add("range %q: use one of %s", d.Range, strings.Join(Ranges, ", "))
	}
	if d.Theme != "" && !oneOf(strings.ToLower(d.Theme), Themes) {
		add("theme %q: use one of %s", d.Theme, strings.Join(Themes, ", "))
	}
	errs = append(errs, checkConnections(d.Connections, cat)...)
	if len(d.Panes) == 0 {
		add("panes: add at least one pane")
	}
	for i, p := range d.Panes {
		validatePane(d, cat, p, func(f string, a ...any) { add(where(i, p)+": "+f, a...) })
	}
	return errs
}

// ConnectionNames are the connections d can use, its own and settings.yaml's,
// sorted.
func (d *Dashboard) ConnectionNames() []string {
	var out []string
	for n := range d.Connections {
		out = append(out, n)
	}
	for n := range shared {
		if _, ok := d.Connections[n]; !ok {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// connectionHint says which connections a query or parameter may name.
func (d *Dashboard) connectionHint() string {
	ns := d.ConnectionNames()
	if len(ns) == 0 {
		return "declare one under connections, and name it here"
	}
	return "use " + strings.Join(ns, ", ")
}

// report adds a validation error, prefixed with where it is.
type report func(f string, a ...any)

// validatePane checks one pane: its keys, type, height, queries and fields.
func validatePane(d *Dashboard, cat Catalog, p Pane, pe report) {
	if strings.TrimSpace(p.Title) == "" {
		pe("title is required")
	}
	if p.Width != "" && !oneOf(p.Width, Widths) {
		pe("width %q: use one of %s", p.Width, strings.Join(Widths, ", "))
	}
	if p.Theme != "" && !oneOf(strings.ToLower(p.Theme), Themes) {
		pe("theme %q: use one of %s", p.Theme, strings.Join(Themes, ", "))
	}
	typeOK := true
	switch {
	case p.Type == "":
		typeOK = false
		if cat != nil {
			pe("type is required: use one of %s", strings.Join(cat.PaneTypes(), ", "))
		} else {
			pe("type is required")
		}
	case cat != nil && !oneOf(p.Type, cat.PaneTypes()):
		typeOK = false
		pe("type %q: use one of %s", p.Type, strings.Join(cat.PaneTypes(), ", "))
	}
	if p.Height != 0 {
		minH := MinHeight
		if typeOK && cat != nil && cat.MinHeight(p.Type) > 0 {
			minH = cat.MinHeight(p.Type)
		}
		switch {
		case p.Height >= minH:
		case typeOK && p.Type != "":
			pe("height %d: a %s pane needs at least %d rows; use %d or more, or leave it out", p.Height, p.Type, minH, minH)
		default:
			pe("height %d: use at least %d rows, or leave it out", p.Height, minH)
		}
	}
	if p.Query != nil && len(p.Queries) > 0 {
		pe("use query or queries, not both")
	}
	if typeOK && cat != nil {
		if err := cat.CheckPane(p); err != nil {
			pe("%v", err)
		}
	}
	for j, q := range p.AllQueries() {
		label := "query"
		if p.Query == nil {
			label = fmt.Sprintf("queries[%d]", j+1)
		}
		qe := func(f string, a ...any) { pe(label+": "+f, a...) }
		c, ok := d.Connection(q.Connection)
		switch {
		case q.Connection == "":
			qe("connection is required: %s", d.connectionHint())
		case !ok:
			qe("no connection named %q (declare it under connections)", q.Connection)
		case q.Kind == "":
			qe("kind is required")
		case cat != nil:
			if err := cat.CheckQuery(c, q); err != nil {
				qe("%v", err)
			}
		}
	}
	if p.Fields != nil {
		checkFields(*p.Fields, pe)
	}
}

// checkFields checks a pane's field settings: the defaults, then each
// override.
func checkFields(f Fields, pe report) {
	checkField("fields.defaults", f.Defaults, pe)
	for j, o := range f.Overrides {
		at := fmt.Sprintf("fields.overrides[%d]", j+1)
		if strings.TrimSpace(o.Match) == "" {
			pe("%s.match is required (a field name)", at)
		}
		checkField(at, o.FieldConfig, pe)
		// min and max may come one from defaults, one from the override
		if m := f.Defaults.over(o.FieldConfig); (o.Min == nil) != (o.Max == nil) && m.Min != nil && m.Max != nil && *m.Min >= *m.Max {
			pe("%s: min (%s) must be less than max (%s), with fields.defaults", at, num(*m.Min), num(*m.Max))
		}
	}
}

// checkField checks one set of field settings; at says where
// ("fields.defaults", "fields.overrides[2]").
func checkField(at string, c FieldConfig, pe report) {
	if c.Unit != "" && !oneOf(c.Unit, Units) {
		pe("%s.unit %q: use one of %s", at, c.Unit, strings.Join(Units, ", "))
	}
	if c.Display != "" && !oneOf(c.Display, Displays) {
		pe("%s.display %q: use one of %s", at, c.Display, strings.Join(Displays, ", "))
	}
	if c.Mapping != "" && !oneOf(c.Mapping, Mappings) {
		pe("%s.mapping %q: use one of %s", at, c.Mapping, strings.Join(Mappings, ", "))
	}
	if c.Color != "" && !oneOf(c.Color, Colors) {
		pe("%s.color %q: use one of %s", at, c.Color, strings.Join(Colors, ", "))
	}
	if c.Decimals != nil && (*c.Decimals < 0 || *c.Decimals > MaxDecimals) {
		pe("%s.decimals %d: use 0 to %d", at, *c.Decimals, MaxDecimals)
	}
	if c.Min != nil && c.Max != nil && *c.Min >= *c.Max {
		pe("%s: min (%s) must be less than max (%s)", at, num(*c.Min), num(*c.Max))
	}
	if t := c.Thresholds; t != nil {
		at := at + ".thresholds"
		switch {
		case t.Good != "" && !oneOf(t.Good, Goods):
			pe("%s.good %q: use one of %s", at, t.Good, strings.Join(Goods, ", "))
		case t.Warn == nil && t.Critical == nil:
			pe("%s: set warn, critical or both", at)
		case t.Warn != nil && t.Critical != nil && !t.GoodHigh() && *t.Warn >= *t.Critical:
			pe("%s: with good: low, warn (%s) must be less than critical (%s)", at, num(*t.Warn), num(*t.Critical))
		case t.Warn != nil && t.Critical != nil && t.GoodHigh() && *t.Warn <= *t.Critical:
			pe("%s: with good: high, warn (%s) must be greater than critical (%s)", at, num(*t.Warn), num(*t.Critical))
		}
	}
}

// num formats a number for an error message (5, 0.25, 1e+06).
func num(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// checkConnections checks a connections: map (a dashboard's or
// settings.yaml's), in name order.
func checkConnections(conns map[string]Connection, cat Catalog) []error {
	var errs []error
	add := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	names := make([]string, 0, len(conns))
	for n := range conns {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := conns[n]
		ce := func(f string, a ...any) { add("connection %s: "+f, append([]any{n}, a...)...) }
		switch {
		case strings.TrimSpace(n) == "":
			add("connections: a connection needs a name")
		case c.Type == "":
			ce("type is required")
		case cat != nil && !oneOf(c.Type, cat.ConnectionTypes()):
			ce("type %q: use one of %s", c.Type, strings.Join(cat.ConnectionTypes(), ", "))
		case cat != nil:
			if err := cat.CheckConnection(c); err != nil {
				ce("%v", err)
			}
		}
	}
	return errs
}

// placeholderRE matches a <placeholder> such as <subscription-id>: a name
// in angle brackets, so KQL comparisons (a < b and c > d) don't count.
var placeholderRE = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9_-]*>`)

// Placeholder returns the first <placeholder> left in a pane's queries or
// in the settings of the connections they use ("" when there is none).
func (d *Dashboard) Placeholder(p Pane) string {
	for _, q := range p.AllQueries() {
		for _, prm := range q.Params {
			if Own(prm.Key) {
				continue // termetry's own keys are never sent anywhere
			}
			if s := firstPlaceholder(prm.Value); s != "" {
				return s
			}
		}
		if c, ok := d.Connection(q.Connection); ok {
			if s := firstPlaceholder(c.Settings); s != "" {
				return s
			}
		}
	}
	return ""
}

func firstPlaceholder(v any) string {
	switch x := v.(type) {
	case string:
		return placeholderRE.FindString(x)
	case []any:
		for _, e := range x {
			if s := firstPlaceholder(e); s != "" {
				return s
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s := firstPlaceholder(x[k]); s != "" {
				return s
			}
		}
	}
	return ""
}

// Placeholders lists the panes that still have <placeholders> (as in the
// sample), so the UI can say what to fill in.
func Placeholders(d *Dashboard) []string {
	if r, err := d.Resolve(nil); err == nil {
		d = r // a parameter's default may be a <placeholder>
	}
	var out []string
	for _, p := range d.Panes {
		if d.Placeholder(p) != "" {
			out = append(out, p.Title)
		}
	}
	return out
}

// ToChoose splits the panes Placeholders names (#241): those whose
// <placeholder> is a parameter's value still to be chosen or listed, as the
// parameters they wait on, and those whose placeholder is the file's own,
// as their titles.
func ToChoose(d *Dashboard) (params, panes []string) {
	rs, _ := d.ResolveParams(nil)
	if r, err := d.Resolve(nil); err == nil {
		d = r
	}
	seen := map[string]bool{}
	for _, p := range d.Panes {
		ph := d.Placeholder(p)
		if ph == "" {
			continue
		}
		if r, ok := Unpicked(rs, ph); ok {
			if !seen[r.Name] {
				seen[r.Name] = true
				params = append(params, r.Name)
			}
			continue
		}
		panes = append(panes, p.Title)
	}
	return params, panes
}

// ---------- where files live ----------

// Name is the product's name: the binary, and the folder name under the
// user's config, state and cache directories.
const Name = "termetry"

// ConfigDir is the product's folder in the user config directory
// (~/.config/<Name>, or %APPDATA%\<Name> on Windows).
func ConfigDir() string { return configDir(Name) }

func configDir(name string) string {
	if runtime.GOOS == "windows" {
		if d, err := os.UserConfigDir(); err == nil {
			return filepath.Join(d, name)
		}
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, name)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", name)
}

// StateDir holds the product's own state: dashboard history and the audit
// log (~/.local/state/<Name>, or
// %LOCALAPPDATA%\<Name>\state on Windows).
func StateDir() string { return stateDir(Name) }

func stateDir(name string) string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, name, "state")
		}
	}
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, name)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", name)
}

// CacheDir holds cached data, never tokens (~/.cache/<Name> on Linux,
// ~/Library/Caches/<Name> on macOS, %LOCALAPPDATA%\<Name>\cache on Windows).
func CacheDir() string { return cacheDir(Name) }

func cacheDir(name string) string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, name, "cache")
		}
	}
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, name)
	}
	d, err := os.UserCacheDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		d = filepath.Join(home, ".cache")
	}
	return filepath.Join(d, name)
}

// MaxFileSize is the largest dashboard file termetry reads (#392): far
// beyond any real dashboard, and small enough that a file can't exhaust
// memory being read.
const MaxFileSize = 1 << 20

// maxValues is the most YAML values a dashboard may expand to, counting
// each alias as a copy of what it names (#392). Values are decoded one at a
// time, so the YAML library's own alias limit doesn't cover the whole file.
const maxValues = 100_000

func errTooBig(n int64) error {
	return fmt.Errorf("the file is %.1f MiB: a dashboard can be at most %d MiB", float64(n)/(1<<20), MaxFileSize>>20)
}

// ReadFile reads a dashboard file, refusing one over MaxFileSize before
// reading it all.
func ReadFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		size := int64(len(data))
		if fi, err := f.Stat(); err == nil {
			size = fi.Size()
		}
		return nil, errTooBig(size)
	}
	return data, nil
}

// checkExpansion refuses a document that expands, aliases included, to
// more than maxValues values.
func checkExpansion(root *yaml.Node) error {
	memo := map[*yaml.Node]int{}
	var count func(n *yaml.Node, depth int) int
	count = func(n *yaml.Node, depth int) int {
		if n == nil || depth > 1000 {
			return maxValues + 1 // nested past reason (or a loop)
		}
		if n.Kind == yaml.AliasNode {
			n = n.Alias
		}
		if c, ok := memo[n]; ok {
			return c
		}
		c := 1
		for _, k := range n.Content {
			c += count(k, depth+1)
			if c > maxValues {
				c = maxValues + 1
				break
			}
		}
		memo[n] = c
		return c
	}
	if count(root, 0) > maxValues {
		return fmt.Errorf("the file expands to more than %d values (anchors and aliases counted as copies)", maxValues)
	}
	return nil
}
