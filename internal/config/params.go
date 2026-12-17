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
	// Default is its starting value: one value, or for a multi parameter a
	// list of them, or All (#249).
	Default Default `yaml:"default,omitempty" json:"default,omitempty"`
	// Multi lets it hold several values; All adds an All choice, which
	// stands for every listed value, or AllValue when set (#249).
	Multi    bool   `yaml:"multi,omitempty" json:"multi,omitempty"`
	All      bool   `yaml:"all,omitempty" json:"all,omitempty"`
	AllValue string `yaml:"all-value,omitempty" json:"all-value,omitempty"`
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
// at the ends; quote ${name} where a value may have one (Unquoted). A :
// only joins two names inside a word (#385: Prometheus instances such as
// node1:9100), so it never starts or ends a word and never meets a /.
var valueRE = regexp.MustCompile(`^` + valueWord + `( ` + valueWord + `)*(/` + valueWord + `( ` + valueWord + `)*)*$`)

// valueWord is one word of a value: names joined by single colons.
const valueWord = `[A-Za-z0-9._()\-]+(:[A-Za-z0-9._()\-]+)*`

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
		return fmt.Errorf("value %q: use 1 to 90 letters, digits, . _ ( ) -, single spaces between words, or : and / between names", v)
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

// substitute replaces each ${name} in s with vals[name], formatted (#249):
// by the reference's own :format, else, for a multi parameter, def (the
// connector's default; "" when it has none). $${ writes a literal ${. An
// unknown name, or a ${ with no name, is an error.
func substitute(s string, vals Vals, def string) (string, error) {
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
			name, f := parseRef(s[i+2 : i+2+end])
			v, ok := vals[name]
			if !ok {
				if !nameRE.MatchString(name) {
					return "", fmt.Errorf("${%s} isn't a parameter name; write $${ for a literal ${", name)
				}
				return "", fmt.Errorf("${%s}: no parameter named %s", name, name)
			}
			out, err := v.write(name, f, def)
			if err != nil {
				return "", err
			}
			b.WriteString(out)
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
			name, _ := parseRef(s[i+2 : i+2+end])
			out = append(out, name)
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
// included), returning a new value. A list element that is exactly ${name}
// of a multi parameter becomes one element per value (#249).
func substituteAny(v any, vals Vals, def string) (any, error) {
	switch x := v.(type) {
	case string:
		return substitute(x, vals, def)
	case []any:
		out := make([]any, 0, len(x))
		for _, e := range x {
			if es, ok := expand(e, vals); ok {
				out = append(out, es...)
				continue
			}
			s, err := substituteAny(e, vals, def)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			s, err := substituteAny(e, vals, def)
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
// A reference whose format quotes each value counts as quoted (#249); so
// does a multi parameter's ${n} with no format, where the connector's
// default quotes. Each reference is judged on its own format (#390).
func spacedUnquoted(q Query, vals Vals, def string) error {
	spaced, bare := map[string]bool{}, map[string]bool{}
	for n, v := range vals {
		spaced[n] = slices.ContainsFunc(v.Values, func(s string) bool { return strings.Contains(s, " ") })
		bare[n] = v.Multi && quoting(def) // ${n} gets the connector's quotes
	}
	if names := unquoted(q, spaced, bare); len(names) > 0 {
		n := names[0]
		return fmt.Errorf("${%s} is %q, which has a space: put ${%s} in quotes in the query", n, strings.Join(vals[n].Values, ","), n)
	}
	return nil
}

// substituteQuery returns a copy of q with vals substituted into its
// connection and fields; def is its connector's default format for a multi
// parameter (#249), given the substituted connection's name.
func substituteQuery(q Query, vals Vals, def func(conn string, q Query) string) (Query, error) {
	c := q.Clone()
	v, err := substitute(c.Connection, vals, "")
	if err != nil {
		return c, fmt.Errorf("connection: %w", err)
	}
	c.Connection = v
	f := def(v, c)
	if err := spacedUnquoted(q, vals, f); err != nil {
		return q, err
	}
	for k := range c.Params {
		v, err := substituteAny(c.Params[k].Value, vals, f)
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
	// Value is its value: one, or (multi) several joined by commas, or
	// AllToken (#249), or a <placeholder> still to be chosen or listed.
	Value string
	// Listed are the values All stands for: a choice's choices, or a query
	// parameter's listed values once listed (#249).
	Listed []string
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
				if n, _ := parseRef(x[i+2 : i+2+end]); !seen[n] {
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
	vals := Vals{}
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
			out, err := substitute(s, vals, formatJoin)
			if err != nil {
				pe("%s: %v", key, err)
				return ""
			}
			return out
		}
		if p.Type == ParamText && p.Multi {
			pe("multi is only for type choice and query")
		}
		if p.Type == ParamText && p.All {
			pe("all is only for type choice and query")
		}
		if p.AllValue != "" && !p.All {
			pe("all-value is only with all: true")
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
		var val Val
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
			val = one(cs[0])
			switch {
			case p.Default != "":
				d := sub("default", string(p.Default))
				if v, ok := checkDefaults(p, d, pe); ok {
					for _, x := range v.Values {
						if !seen[x] {
							pe("default %q is not one of the choices", x)
						}
					}
					val = v
					val.Values = cs
					if !v.All {
						val.Values = v.Values
					}
				}
			case p.All:
				val = Val{Multi: p.Multi, All: true, AllValue: p.AllValue, Values: cs}
			}
			val.Multi = p.Multi
		case ParamText, ParamQuery:
			if p.Default == "" && p.Type == ParamQuery {
				val = Val{Pending: "<" + p.Name + ">", Multi: p.Multi} // its first listed value (#241), or All
				break
			}
			if p.Default == "" {
				pe("default is required for type %s", p.Type)
				break
			}
			d := sub("default", string(p.Default))
			if v, ok := checkDefaults(p, d, pe); ok {
				val = v
				if v.All && p.AllValue == "" {
					val = Val{Pending: "<" + p.Name + ">", Multi: p.Multi} // All of a list not listed yet
				}
			}
		}
		if p.Label != "" {
			sub("label", p.Label)
		}
		val.Multi = p.Multi
		if p.Name != "" {
			if _, dup := vals[p.Name]; !dup {
				vals[p.Name] = val
			}
		}
	}
	return errs
}

// checkDefaults checks a default d (substituted): All needs all: true,
// several values need multi: true, and each value passes the value rule
// (a whole <placeholder> may stand for one).
func checkDefaults(p Parameter, d string, pe func(string, ...any)) (Val, bool) {
	if d == "" {
		return Val{}, false
	}
	if d == AllName && p.All || d == AllToken {
		if !p.All {
			pe("default: All needs all: true")
			return Val{}, false
		}
		return Val{Multi: p.Multi, All: true, AllValue: p.AllValue}, true
	}
	vs := splitValues(d)
	if len(vs) > 1 && !p.Multi {
		pe("default: several values need multi: true")
		return Val{}, false
	}
	ok := true
	for i, x := range vs {
		if err := checkDefault(x); err != nil {
			pe("default: %v", err)
			ok = false
		} else if slices.Contains(vs[:i], x) {
			pe("default: %q is listed twice", x)
			ok = false
		}
	}
	if len(vs) == 1 && wholePlaceholderRE.MatchString(vs[0]) {
		return Val{Pending: vs[0], Multi: p.Multi}, ok
	}
	return Val{Values: vs, Multi: p.Multi}, ok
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
	vals := Vals{}
	out := make([]Resolved, 0, len(d.Parameters))
	for _, p := range d.Parameters {
		var err error
		r := Resolved{Parameter: p}
		r.Choices = nil
		for _, c := range p.Choices {
			c, err = substitute(c, vals, formatJoin)
			if err != nil {
				return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
			}
			r.Choices = append(r.Choices, c)
		}
		def, err := substitute(string(r.Default), vals, formatJoin)
		if err != nil {
			return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
		}
		r.Default = Default(def)
		if r.Label, err = substitute(r.Label, vals, formatDisplay); err != nil {
			return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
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
			q, err := substituteQuery(*p.Query, vals, d.valueFormat)
			if err != nil {
				return nil, fmt.Errorf("parameter %s: query %w", p.Name, err)
			}
			r.Query = &q
		}
		if r.All && (r.Default == AllName || r.Default == "") {
			r.Default = AllToken // with all: true and no default, All (#249)
		}
		if r.Default == "" && len(r.Choices) > 0 {
			r.Default = Default(r.Choices[0])
		}
		if r.Default == "" && p.Type == ParamQuery { // the first listed value, once listed
			r.Default, r.FirstListed = Default("<"+p.Name+">"), true
		}
		r.Listed = r.Choices
		if p.Type == ParamQuery {
			r.Listed = splitValues(sel[ListedKey(p.Name)])
		}
		r.Value = string(r.Default)
		if v, ok := sel[p.Name]; ok {
			if v == AllName && r.All {
				v = AllToken
			}
			if err := r.Check(v); err != nil {
				return nil, err
			}
			r.Value = v
		} else if !wholePlaceholderRE.MatchString(r.Value) {
			if err := r.Check(r.Value); err != nil {
				return nil, err
			}
		}
		vals[p.Name] = r.Val()
		out = append(out, r)
	}
	return out, nil
}

// WaitingOn is the parameter, of earlier, that refs names and whose value
// is still a <placeholder> (#241): a list waits for it to be chosen.
func WaitingOn(earlier []Resolved, refs []string) (Resolved, bool) {
	for _, r := range earlier {
		if slices.Contains(refs, r.Name) && r.Pending() {
			return r, true
		}
	}
	return Resolved{}, false
}

// ErrNoValidValue is a listing whose values all fail the value rule
// (#241): it failed, though the query worked.
var ErrNoValidValue = errors.New("no value it listed passes the value rule (letters, digits, . _ ( ) -, single spaces between words, and : and / between names)")

// Unquoted is the ${name}s, of those in names, that q uses outside quotes
// in its own text (not its connection): a value with a space there could
// add words to the query, as in WHERE id = ${v} (#241). Quoted is ' or "
// right before and the same right after.
func Unquoted(q Query, names map[string]bool) []string {
	return unquoted(q, names, nil)
}

// unquoted is Unquoted where a ${name} with no format counts as quoted for
// the names in bare.
func unquoted(q Query, names, bare map[string]bool) []string {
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
				name, f := parseRef(x[i+2 : i+2+end])
				after := i + 2 + end + 1
				quoted := quoting(f) || (f == "" && bare[name]) || (i > 0 && after < len(x) && (x[i-1] == '\'' || x[i-1] == '"') && x[after] == x[i-1])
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
	if r.Multi || v == AllToken || strings.Contains(v, ",") {
		return r.checkMulti(v)
	}
	if err := CheckValue(v); err != nil {
		return fmt.Errorf("parameter %s: %w", r.Name, err)
	}
	if r.Type == ParamChoice && !oneOf(v, r.Choices) {
		return fmt.Errorf("parameter %s: %q is not one of %s", r.Name, v, strings.Join(r.Choices, ", "))
	}
	return nil
}

// vals are the resolved parameters' values as references see them.
func vals(rs []Resolved) Vals {
	m := make(Vals, len(rs))
	for _, r := range rs {
		m[r.Name] = r.Val()
	}
	return m
}

// valueFormat is the default format for a multi parameter in q on the
// connection named conn (#249): its connector's, "" when it has none.
func (d *Dashboard) valueFormat(conn string, q Query) string {
	c, ok := d.Connection(conn)
	if !ok || d.cat == nil {
		return ""
	}
	return d.cat.ValueFormat(c, q)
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
	return d.resolveWith(vals(rs))
}

func (d *Dashboard) resolveWith(vals Vals) (*Dashboard, error) {
	c := d.Clone()
	var errs []error
	for name, conn := range c.Connections {
		if conn.Settings == nil {
			continue
		}
		s, err := substituteAny(conn.Settings, vals, d.valueFormat(name, Query{}))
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
		t, err := substitute(p.Title, vals, formatDisplay)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: title: %w", w, err))
		}
		p.Title = t
		// field display names: ${value} is the split value, kept for the
		// widget to fill in (#209)
		if p.Fields != nil {
			fv := Vals{splitValue: {Pending: "${" + splitValue + "}"}}
			for k, v := range vals {
				if k != splitValue {
					fv[k] = v
				}
			}
			sub := func(at string, n *string) {
				if n == nil {
					return
				}
				v, err := substitute(*n, fv, formatDisplay)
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
			q, err := substituteQuery(qs[j], vals, d.valueFormat)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: query %w", w, err))
				continue
			}
			qs[j] = q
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
				if prm.Type == ParamChoice && (prm.Multi || prm.All) {
					qe("connection: ${%s} can hold several values; only one can pick a connection", prm.Name)
					ok = false
					break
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
		for _, s := range append([]string{string(p.Default), p.Label}, p.Choices...) {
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
