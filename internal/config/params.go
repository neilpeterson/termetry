package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Parameter is one dashboard parameter (spec component 9, #39): a named
// value substituted as ${name} into queries, connection settings and pane
// titles. The selection lasts for the session and is never written to the
// file; the file holds only the default.
type Parameter struct {
	Name  string `yaml:"name" json:"name"`
	Type  string `yaml:"type" json:"type"`
	Label string `yaml:"label,omitempty" json:"label,omitempty"`
	// Choices are a choice parameter's values; the first is its default.
	Choices []string `yaml:"choices,omitempty" json:"choices,omitempty"`
	Default string   `yaml:"default,omitempty" json:"default,omitempty"`
	// Query lists a query parameter's choices (#241): an ordinary query on
	// any connection, whose first text column is the values and second, if
	// any, their labels. It may use earlier parameters.
	Query *Query `yaml:"query,omitempty" json:"query,omitempty"`
	// ValueColumn and LabelColumn name the query's columns for the values
	// and their labels (#241), when the first and second text columns
	// aren't them (Prometheus sorts its labels, so the query can't order
	// them).
	ValueColumn string `yaml:"value-column,omitempty" json:"value-column,omitempty"`
	LabelColumn string `yaml:"label-column,omitempty" json:"label-column,omitempty"`
}

// Parameter types.
const (
	ParamChoice = "choice"
	ParamText   = "text"
	ParamQuery  = "query"
)

// ParamTypes are the parameter types.
var ParamTypes = []string{ParamChoice, ParamText, ParamQuery}

// Discovered reports whether the parameter's choices are listed by a
// query.
func (p Parameter) Discovered() bool { return p.Type == ParamQuery }

// Title is what the header and the p panel call the parameter: its label,
// else its name.
func (p Parameter) Title() string {
	if p.Label != "" {
		return p.Label
	}
	return p.Name
}

// valueRE is the value rule: names, IDs, and paths of them (owner/repo,
// Microsoft.Web/sites), so no value can close a quoted string. A / only
// joins two parts; no part is . or .. (#241). Words in a part may be
// separated by single spaces (#241: SQL names such as "SC Platform"), never
// at the ends; quote ${name} where a value may have one (Unquoted).
var valueRE = regexp.MustCompile(`^[A-Za-z0-9._()\-]+( [A-Za-z0-9._()\-]+)*(/[A-Za-z0-9._()\-]+( [A-Za-z0-9._()\-]+)*)*$`)

// wholePlaceholderRE is a value that is all <placeholder>: a default still
// to be filled in, which keeps the panes that use it from fetching.
var wholePlaceholderRE = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9_-]*>$`)

// nameRE is a parameter's name: an identifier.
var nameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CheckValue checks a parameter value against the value rule.
func CheckValue(v string) error {
	bad := len(v) > 90 || !valueRE.MatchString(v)
	if !bad { // no part (or the whole value) is . or .., so none climbs a path
		for _, part := range strings.Split(v, "/") {
			bad = bad || part == "." || part == ".."
		}
	}
	if bad {
		return fmt.Errorf("value %q: use 1 to 90 letters, digits, . _ ( ) -, single spaces between words, or / (between names)", v)
	}
	return nil
}

// checkDefault is CheckValue, except that a whole <placeholder> is allowed
// (it asks to be filled in, as everywhere else in the file).
func checkDefault(v string) error {
	if wholePlaceholderRE.MatchString(v) {
		return nil
	}
	return CheckValue(v)
}

// substitute replaces each ${name} in s with vals[name]; $${ writes a
// literal ${. An unknown name, or a ${ with no name, is an error.
func substitute(s string, vals map[string]string) (string, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "$${"):
			b.WriteString("${")
			i += 3
		case strings.HasPrefix(s[i:], "${"):
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return "", fmt.Errorf("%q: ${ with no closing }; write $${ for a literal ${", s)
			}
			name := s[i+2 : i+2+end]
			v, ok := vals[name]
			if !ok {
				if !nameRE.MatchString(name) {
					return "", fmt.Errorf("${%s} isn't a parameter name; write $${ for a literal ${", name)
				}
				return "", fmt.Errorf("${%s}: no parameter named %s", name, name)
			}
			b.WriteString(v)
			i += 2 + end + 1
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String(), nil
}

// refs lists the parameter names s refers to (skipping $${ escapes).
func refs(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "$${"):
			i += 3
		case strings.HasPrefix(s[i:], "${"):
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return out
			}
			out = append(out, s[i+2:i+2+end])
			i += 2 + end + 1
		default:
			i++
		}
	}
	return out
}

// splitValue is the name that stands for a split value in a field's
// displayName (${value}, #209); a parameter of that name can't be used there.
const splitValue = "value"

func overrideNames(f *Fields) []*string {
	var out []*string
	for _, o := range f.Overrides {
		out = append(out, o.DisplayName)
	}
	return out
}

// substituteAny substitutes into every string inside v (maps and lists
// included), returning a new value.
func substituteAny(v any, vals map[string]string) (any, error) {
	switch x := v.(type) {
	case string:
		return substitute(x, vals)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			s, err := substituteAny(e, vals)
			if err != nil {
				return nil, err
			}
			out[i] = s
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			s, err := substituteAny(e, vals)
			if err != nil {
				return nil, err
			}
			out[k] = s
		}
		return out, nil
	}
	return v, nil
}

// anyRefs lists the parameter names every string inside v refers to.
func anyRefs(v any) []string {
	switch x := v.(type) {
	case string:
		return refs(x)
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, anyRefs(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, e := range x {
			out = append(out, anyRefs(e)...)
		}
		return out
	}
	return nil
}

// anyStrings lists every string inside v.
func anyStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, anyStrings(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, e := range x {
			out = append(out, anyStrings(e)...)
		}
		return out
	}
	return nil
}

// spacedUnquoted refuses a value with a space where q uses its ${name}
// outside quotes: there its words would become part of the query (#241).
func spacedUnquoted(q Query, vals map[string]string) error {
	spaced := map[string]bool{}
	for n, v := range vals {
		spaced[n] = strings.Contains(v, " ")
	}
	if names := Unquoted(q, spaced); len(names) > 0 {
		n := names[0]
		return fmt.Errorf("${%s} is %q, which has a space: put ${%s} in quotes in the query", n, vals[n], n)
	}
	return nil
}

// substituteQuery returns a copy of q with vals substituted into its
// connection and fields.
func substituteQuery(q Query, vals map[string]string) (Query, error) {
	if err := spacedUnquoted(q, vals); err != nil {
		return q, err
	}
	c := q.Clone()
	v, err := substitute(c.Connection, vals)
	if err != nil {
		return c, fmt.Errorf("connection: %w", err)
	}
	c.Connection = v
	for k := range c.Params {
		v, err := substituteAny(c.Params[k].Value, vals)
		if err != nil {
			return c, fmt.Errorf("%s: %w", c.Params[k].Key, err)
		}
		c.Params[k].Value = v
	}
	return c, nil
}

// queryParamErrors checks each query parameter's query (with the defaults
// substituted): its connection is declared and the query is valid on it.
func (d *Dashboard) queryParamErrors(cat Catalog) []error {
	rs, err := d.ResolveParams(nil)
	if err != nil {
		return []error{err}
	}
	var errs []error
	for i, r := range rs {
		if r.Query == nil {
			continue
		}
		at := fmt.Sprintf("parameters[%d] (%s): query: ", i+1, r.Name)
		if wholePlaceholderRE.MatchString(r.Query.Connection) {
			continue // its connection is an earlier parameter still to be chosen or listed: it waits (#241)
		}
		c, ok := d.Connection(r.Query.Connection)
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf(at+"no connection named %q (declare it under connections)", r.Query.Connection))
		case cat != nil:
			if err := cat.CheckQuery(c, *r.Query); err != nil {
				errs = append(errs, fmt.Errorf(at+"%v", err))
			}
		}
	}
	return errs
}

// Resolved is a parameter with ${…} in its own keys filled in from the
// parameters before it, and its current value.
type Resolved struct {
	Parameter
	Value string
	// Refs are the parameters a query parameter's query uses by ${name},
	// in its connection or its fields (#241): its list waits on them.
	Refs []string
	// FirstListed is a query parameter with no default: it takes its
	// first listed value, and until then its value is <name> (#241).
	FirstListed bool
}

// Refs is the ${name}s q uses, in its connection and its fields, in order
// of first use; $${ is a literal and doesn't count.
func Refs(q Query) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			for i := 0; i+1 < len(x); i++ {
				if !strings.HasPrefix(x[i:], "${") || (i > 0 && x[i-1] == '$') {
					continue
				}
				end := strings.IndexByte(x[i+2:], '}')
				if end < 0 {
					return
				}
				if n := x[i+2 : i+2+end]; !seen[n] {
					seen[n] = true
					out = append(out, n)
				}
				i += 2 + end
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(x[k])
			}
		}
	}
	walk(q.Connection)
	for _, p := range q.Params {
		walk(p.Value)
	}
	return out
}

// Param returns the parameter called name.
func (d *Dashboard) Param(name string) (Parameter, bool) {
	for _, p := range d.Parameters {
		if p.Name == name {
			return p, true
		}
	}
	return Parameter{}, false
}

// checkParameters checks the parameters list itself: names, types, the
// keys each type takes, references only to earlier parameters, and the
// value rule for choices and defaults (after substitution).
func checkParameters(ps []Parameter) []error {
	var errs []error
	vals := map[string]string{}
	for i, p := range ps {
		at := fmt.Sprintf("parameters[%d]", i+1)
		if p.Name != "" {
			at += fmt.Sprintf(" (%s)", p.Name)
		}
		pe := func(f string, a ...any) { errs = append(errs, fmt.Errorf(at+": "+f, a...)) }
		switch {
		case p.Name == "":
			pe("name is required")
		case !nameRE.MatchString(p.Name):
			pe("name %q: use letters, digits and _ (not starting with a digit)", p.Name)
		case containsName(ps[:i], p.Name):
			pe("name %q is used twice", p.Name)
		}
		if !oneOf(p.Type, ParamTypes) {
			if p.Type == "" {
				pe("type is required: use one of %s", strings.Join(ParamTypes, ", "))
			} else {
				pe("type %q: use one of %s", p.Type, strings.Join(ParamTypes, ", "))
			}
		}
		// references: only earlier parameters
		sub := func(key, s string) string {
			for _, r := range refs(s) {
				if _, ok := vals[r]; !ok {
					if containsName(ps[i:], r) {
						pe("%s: ${%s} refers to a later parameter; a parameter may use only earlier ones", key, r)
					} else {
						pe("%s: ${%s}: no parameter named %s", key, r, r)
					}
					return ""
				}
			}
			out, err := substitute(s, vals)
			if err != nil {
				pe("%s: %v", key, err)
				return ""
			}
			return out
		}
		if p.Type != ParamChoice && len(p.Choices) > 0 {
			pe("choices is only for type choice")
		}
		if p.Type != ParamQuery && p.Query != nil {
			pe("query is only for type query")
		}
		if p.Type != ParamQuery && p.ValueColumn != "" {
			pe("value-column is only for type query")
		}
		if p.Type != ParamQuery && p.LabelColumn != "" {
			pe("label-column is only for type query")
		}
		if p.Type == ParamQuery {
			switch {
			case p.Query == nil:
				pe("query is required for type query: a query whose first text column lists the choices")
			case p.Query.Connection == "":
				pe("query: connection is required: the connection that lists the choices")
			case p.Query.Kind == "":
				pe("query: kind is required")
			default:
				sub("query: connection", p.Query.Connection)
				for _, prm := range p.Query.Params {
					for _, s := range anyStrings(prm.Value) {
						sub("query: "+prm.Key, s)
					}
				}
			}
		}
		val := ""
		switch p.Type {
		case ParamChoice:
			if len(p.Choices) == 0 {
				pe("choices is required for type choice")
				break
			}
			seen := map[string]bool{}
			var cs []string
			for _, c := range p.Choices {
				c = sub("choices", c)
				if err := CheckValue(c); err != nil && c != "" {
					pe("choices: %v", err)
				}
				if seen[c] {
					pe("choices: %q is listed twice", c)
				}
				seen[c] = true
				cs = append(cs, c)
			}
			val = cs[0]
			if p.Default != "" {
				d := sub("default", p.Default)
				if !seen[d] {
					pe("default %q is not one of the choices", d)
				}
				val = d
			}
		case ParamText, ParamQuery:
			if p.Default == "" && p.Type == ParamQuery {
				val = "<" + p.Name + ">" // its first listed value (#241)
				break
			}
			if p.Default == "" {
				pe("default is required for type %s", p.Type)
				break
			}
			val = sub("default", p.Default)
			if err := checkDefault(val); err != nil && val != "" {
				pe("default: %v", err)
			}
		}
		if p.Label != "" {
			sub("label", p.Label)
		}
		if p.Name != "" {
			if _, dup := vals[p.Name]; !dup {
				vals[p.Name] = val
			}
		}
	}
	return errs
}

func containsName(ps []Parameter, name string) bool {
	for _, p := range ps {
		if p.Name == name {
			return true
		}
	}
	return false
}

// ResolveParams resolves the parameters in order: each one's keys are
// filled in from the ones before it, and its value is sel's when set,
// else its default. A value must pass the value rule (a default may be a
// whole <placeholder>), and a choice parameter's value must be one of its
// choices.
func (d *Dashboard) ResolveParams(sel map[string]string) ([]Resolved, error) {
	vals := map[string]string{}
	out := make([]Resolved, 0, len(d.Parameters))
	for _, p := range d.Parameters {
		var err error
		r := Resolved{Parameter: p}
		r.Choices = nil
		for _, c := range p.Choices {
			c, err = substitute(c, vals)
			if err != nil {
				return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
			}
			r.Choices = append(r.Choices, c)
		}
		for _, f := range []*string{&r.Default, &r.Label} {
			if *f, err = substitute(*f, vals); err != nil {
				return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
			}
		}
		if p.Query != nil {
			r.Refs = Refs(*p.Query)
			if c, ok := d.Connection(p.Query.Connection); ok { // its connection's settings may use one too
				for _, n := range Refs(Query{Params: []Param{{"settings", map[string]any(c.Settings)}}}) {
					if !slices.Contains(r.Refs, n) {
						r.Refs = append(r.Refs, n)
					}
				}
			}
			q, err := substituteQuery(*p.Query, vals)
			if err != nil {
				return nil, fmt.Errorf("parameter %s: query %w", p.Name, err)
			}
			r.Query = &q
		}
		if r.Default == "" && len(r.Choices) > 0 {
			r.Default = r.Choices[0]
		}
		if r.Default == "" && p.Type == ParamQuery { // the first listed value, once listed
			r.Default, r.FirstListed = "<"+p.Name+">", true
		}
		r.Value = r.Default
		if v, ok := sel[p.Name]; ok {
			if err := r.Check(v); err != nil {
				return nil, err
			}
			r.Value = v
		} else if err := checkDefault(r.Value); err != nil {
			return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
		}
		vals[p.Name] = r.Value
		out = append(out, r)
	}
	return out, nil
}

// WaitingOn is the parameter, of earlier, that refs names and whose value
// is still a <placeholder> (#241): a list waits for it to be chosen.
func WaitingOn(earlier []Resolved, refs []string) (Resolved, bool) {
	for _, r := range earlier {
		if slices.Contains(refs, r.Name) && CheckValue(r.Value) != nil {
			return r, true
		}
	}
	return Resolved{}, false
}

// ErrNoValidValue is a listing whose values all fail the value rule
// (#241): it failed, though the query worked.
var ErrNoValidValue = errors.New("no value it listed passes the value rule (letters, digits, . _ ( ) -, single spaces between words, and / between names)")

// Unquoted is the ${name}s, of those in names, that q uses outside quotes
// in its own text (not its connection): a value with a space there could
// add words to the query, as in WHERE id = ${v} (#241). Quoted is ' or "
// right before and the same right after.
func Unquoted(q Query, names map[string]bool) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			for i := 0; i < len(x); i++ {
				if !strings.HasPrefix(x[i:], "${") || (i > 0 && x[i-1] == '$') {
					continue
				}
				end := strings.IndexByte(x[i+2:], '}')
				if end < 0 {
					return
				}
				name := x[i+2 : i+2+end]
				after := i + 2 + end + 1
				quoted := i > 0 && after < len(x) && (x[i-1] == '\'' || x[i-1] == '"') && x[after] == x[i-1]
				if names[name] && !quoted && !seen[name] {
					seen[name] = true
					out = append(out, name)
				}
				i = after - 1
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	for _, p := range q.Params {
		walk(p.Value)
	}
	sort.Strings(out)
	return out
}

// Unpicked is the parameter whose value is still the <placeholder> ph,
// when a pane waits on ph: it waits on a choice, not on the file (#241).
// False when ph is the file's own.
func Unpicked(rs []Resolved, ph string) (Resolved, bool) {
	for _, r := range rs {
		if ph != "" && strings.Contains(r.Value, ph) {
			return r, true
		}
	}
	return Resolved{}, false
}

// Check checks a value chosen for the parameter (from -param, the p panel
// or a choice list): the value rule, and for a choice parameter, that it's
// one of the choices.
func (r Resolved) Check(v string) error {
	if err := CheckValue(v); err != nil {
		return fmt.Errorf("parameter %s: %w", r.Name, err)
	}
	if r.Type == ParamChoice && !oneOf(v, r.Choices) {
		return fmt.Errorf("parameter %s: %q is not one of %s", r.Name, v, strings.Join(r.Choices, ", "))
	}
	return nil
}

// Values maps each resolved parameter's name to its value.
func Values(rs []Resolved) map[string]string {
	m := make(map[string]string, len(rs))
	for _, r := range rs {
		m[r.Name] = r.Value
	}
	return m
}

// Resolve returns a copy of d with the parameters' values (sel's, else the
// defaults) substituted into every query (its connection included), every
// connection's settings and every pane title. $${ becomes a literal ${. The parameters list itself is
// kept as written. d is unchanged.
func (d *Dashboard) Resolve(sel map[string]string) (*Dashboard, error) {
	rs, err := d.ResolveParams(sel)
	if err != nil {
		return nil, err
	}
	return d.resolveWith(Values(rs))
}

func (d *Dashboard) resolveWith(vals map[string]string) (*Dashboard, error) {
	c := d.Clone()
	var errs []error
	for name, conn := range c.Connections {
		if conn.Settings == nil {
			continue
		}
		s, err := substituteAny(conn.Settings, vals)
		if err != nil {
			errs = append(errs, fmt.Errorf("connection %s: %w", name, err))
			continue
		}
		conn.Settings = s.(map[string]any)
		c.Connections[name] = conn
	}
	for i := range c.Panes {
		p := &c.Panes[i]
		w := where(i, d.Panes[i])
		t, err := substitute(p.Title, vals)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: title: %w", w, err))
		}
		p.Title = t
		// field display names: ${value} is the split value, kept for the
		// widget to fill in (#209)
		if p.Fields != nil {
			fv := map[string]string{splitValue: "${" + splitValue + "}"}
			for k, v := range vals {
				if k != splitValue {
					fv[k] = v
				}
			}
			sub := func(at string, n *string) {
				if n == nil {
					return
				}
				v, err := substitute(*n, fv)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %s.displayName: %w", w, at, err))
				}
				*n = v
			}
			sub("fields.defaults", p.Fields.Defaults.DisplayName)
			for j := range p.Fields.Overrides {
				sub(fmt.Sprintf("fields.overrides[%d]", j+1), p.Fields.Overrides[j].DisplayName)
			}
		}
		qs := p.Queries
		if p.Query != nil {
			qs = []Query{*p.Query}
		}
		for j := range qs {
			if err := spacedUnquoted(qs[j], vals); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", w, err))
				continue
			}
			v, err := substitute(qs[j].Connection, vals)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: query connection: %w", w, err))
			}
			qs[j].Connection = v
			for k := range qs[j].Params {
				v, err := substituteAny(qs[j].Params[k].Value, vals)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: query %s: %w", w, qs[j].Params[k].Key, err))
					continue
				}
				qs[j].Params[k].Value = v
			}
		}
		if p.Query != nil {
			*p.Query = qs[0]
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// checkConnectionChoices checks the queries whose connection a parameter
// picks (connection: ${env}, #237). The parameter must be a choice, so every
// value is known: each must name a connection, and the query must be valid
// on it.
func checkConnectionChoices(d *Dashboard, cat Catalog) []error {
	var errs []error
	for i, p := range d.Panes {
		for j, q := range p.AllQueries() {
			used := refs(q.Connection)
			if len(used) == 0 {
				continue
			}
			label := "query"
			if p.Query == nil {
				label = fmt.Sprintf("queries[%d]", j+1)
			}
			qe := func(f string, a ...any) {
				errs = append(errs, fmt.Errorf(where(i, p)+": "+label+": "+f, a...))
			}
			// every combination of the choices of the parameters it uses, in
			// the list's order: one's choices may depend on an earlier one
			sels, at, ok := []map[string]string{{}}, []string{""}, true
			for _, prm := range d.Parameters {
				if !oneOf(prm.Name, used) {
					continue
				}
				if prm.Type != ParamChoice {
					qe("connection: ${%s} is a %s parameter; only a choice can pick a connection", prm.Name, prm.Type)
					ok = false
					break
				}
				var nextSels []map[string]string
				var nextAt []string
				for k, sel := range sels {
					rs, err := d.ResolveParams(sel)
					if err != nil {
						qe("%v", err)
						ok = false
						break
					}
					for _, r := range rs {
						if r.Name != prm.Name {
							continue
						}
						for _, c := range r.Choices {
							s := maps.Clone(sel)
							s[prm.Name] = c
							nextSels = append(nextSels, s)
							nextAt = append(nextAt, strings.TrimSpace(at[k]+" "+prm.Name+"="+c))
						}
					}
				}
				sels, at = nextSels, nextAt
			}
			if !ok {
				continue
			}
			for k, sel := range sels {
				r, err := d.Resolve(sel)
				if err != nil {
					qe("with %s: %v", at[k], err)
					continue
				}
				rq := r.Panes[i].AllQueries()[j]
				c, found := r.Connection(rq.Connection)
				if !found {
					qe("with %s: no connection named %q (declare it under connections)", at[k], rq.Connection)
				} else if cat != nil {
					if err := cat.CheckQuery(c, rq); err != nil {
						qe("with %s: %v", at[k], err)
					}
				}
			}
		}
	}
	return errs
}

// Uses reports whether anything in the file (a query, a connection's
// settings, a pane title or another parameter) refers to parameter name.
func (d *Dashboard) Uses(name string) bool {
	has := func(ns []string) bool { return oneOf(name, ns) }
	for _, p := range d.Parameters {
		if p.Name == name {
			continue
		}
		for _, s := range append([]string{p.Default, p.Label}, p.Choices...) {
			if has(refs(s)) {
				return true
			}
		}
		if q := p.Query; q != nil {
			if has(refs(q.Connection)) {
				return true
			}
			for _, prm := range q.Params {
				if has(anyRefs(prm.Value)) {
					return true
				}
			}
		}
	}
	for _, c := range d.Connections {
		if has(anyRefs(c.Settings)) {
			return true
		}
	}
	for _, p := range d.Panes {
		if has(refs(p.Title)) {
			return true
		}
		if f := p.Fields; f != nil && name != splitValue {
			for _, n := range append([]*string{f.Defaults.DisplayName}, overrideNames(f)...) {
				if n != nil && has(refs(*n)) {
					return true
				}
			}
		}
		for _, q := range p.AllQueries() {
			if has(refs(q.Connection)) {
				return true
			}
			for _, prm := range q.Params {
				if has(anyRefs(prm.Value)) {
					return true
				}
			}
		}
	}
	return false
}
