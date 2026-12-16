package config

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Several values and All (#249). A multi parameter's value is its values
// joined by commas (a comma can't be in a value, so the join is safe), or
// AllToken for All. References format them: ${ns} by the connector's
// default for the query's language, ${ns:<format>} as asked.

// AllToken is the value of a parameter set to All. The value rule refuses
// $, so no listed value can be it.
const AllToken = "$__all"

// AllName is how All is written in a file's default and in -param, and
// how the app shows it.
const AllName = "All"

// ListedKey is the key, in a selection map, under which the app (or check)
// puts a query parameter's listed values, comma-joined, so All can stand
// for every one of them. A parameter name can't start with @.
func ListedKey(name string) string { return "@" + name }

// Value formats (${name:<format>}).
const (
	FormatCSV          = "csv"
	FormatPipe         = "pipe"
	FormatRegex        = "regex"
	FormatQuoted       = "quoted"
	FormatDoubleQuoted = "doublequoted"
	FormatRaw          = "raw"
)

// Formats are the value formats a reference may ask for.
var Formats = []string{FormatCSV, FormatPipe, FormatRegex, FormatQuoted, FormatDoubleQuoted, FormatRaw}

// formatDisplay is how a pane title, a label or a display name shows a
// value: a, b; or All.
const formatDisplay = "display"

// formatJoin joins values with commas, as a later parameter's default or
// choices see an earlier multi parameter: its own value encoding.
const formatJoin = "join"

// quoting reports whether a format puts each value in quotes.
func quoting(f string) bool { return f == FormatQuoted || f == FormatDoubleQuoted }

// Default is a parameter's default: one value, or (multi) a list of them,
// or All. In memory it's the value itself: values joined by commas.
type Default string

// UnmarshalYAML takes a scalar or a list of scalars.
func (d *Default) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*d = Default(n.Value)
		return nil
	case yaml.SequenceNode:
		var vs []string
		for _, e := range n.Content {
			if e.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: default: a list of values", e.Line)
			}
			if strings.Contains(e.Value, ",") {
				return fmt.Errorf("line %d: default: value %q has a comma", e.Line, e.Value)
			}
			vs = append(vs, e.Value)
		}
		*d = Default(strings.Join(vs, ","))
		return nil
	}
	return fmt.Errorf("line %d: default: a value or a list of values", n.Line)
}

// MarshalYAML writes several values as a list.
func (d Default) MarshalYAML() (any, error) {
	if strings.Contains(string(d), ",") {
		return strings.Split(string(d), ","), nil
	}
	return string(d), nil
}

// Val is one parameter's value as references see it.
type Val struct {
	Values   []string // its values; for All, every listed one (none if not listed)
	Multi    bool     // the parameter takes several values: the connector's default format applies
	All      bool     // set to All
	AllValue string   // all-value, written in for All as is
	Pending  string   // a <placeholder> still to be chosen or listed, written as is
}

// Vals are the values references see, by parameter name.
type Vals map[string]Val

// one is a single plain value.
func one(v string) Val {
	if wholePlaceholderRE.MatchString(v) {
		return Val{Pending: v}
	}
	return Val{Values: []string{v}}
}

// plain makes Vals of single values.
func plain(m map[string]string) Vals {
	out := make(Vals, len(m))
	for k, v := range m {
		out[k] = one(v)
	}
	return out
}

// parseRef splits a reference's inside, name[:format].
func parseRef(in string) (name, format string) {
	name, format, _ = strings.Cut(in, ":")
	return name, format
}

// regexEscape escapes the value rule's regex characters (. ( )) with an
// escaped backslash, as a double-quoted PromQL or KQL string needs to pass
// one \ to the regex.
func regexEscape(v string) string {
	var b strings.Builder
	for _, r := range v {
		if r == '.' || r == '(' || r == ')' {
			b.WriteString(`\\`)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// write formats v for a reference: f is the reference's own format, else
// def, the context's default (for a multi parameter only). One value and
// no format writes the value.
func (v Val) write(name, f, def string) (string, error) {
	if v.Pending != "" {
		return v.Pending, nil
	}
	if f == "" && v.Multi {
		f = def
	}
	if f == formatDisplay || (f == "" && def == formatDisplay) {
		if v.All {
			return AllName, nil
		}
		return strings.Join(v.Values, ", "), nil
	}
	if f == formatJoin || (f == "" && def == formatJoin) {
		if v.All {
			return AllToken, nil
		}
		return strings.Join(v.Values, ","), nil
	}
	if v.All && v.AllValue != "" {
		return v.AllValue, nil
	}
	if v.All && len(v.Values) == 0 {
		return "<" + name + ">", nil // All of a list not listed yet: it waits
	}
	vs := v.Values
	switch f {
	case "", FormatRaw:
		if len(vs) == 1 {
			return vs[0], nil
		}
		return "", fmt.Errorf("${%s} holds several values, which this query can't take; add a format, such as ${%s:csv}", name, name)
	case FormatCSV:
		return strings.Join(vs, ","), nil
	case FormatPipe:
		return strings.Join(vs, "|"), nil
	case FormatRegex:
		out := make([]string, len(vs))
		for i, s := range vs {
			out[i] = regexEscape(s)
		}
		return strings.Join(out, "|"), nil
	case FormatQuoted, FormatDoubleQuoted:
		q := "'"
		if f == FormatDoubleQuoted {
			q = `"`
		}
		out := make([]string, len(vs))
		for i, s := range vs {
			out[i] = q + s + q
		}
		return strings.Join(out, ","), nil
	}
	return "", fmt.Errorf("${%s:%s}: no format %q; use one of %s", name, f, f, strings.Join(Formats, ", "))
}

// expand is a list element that is exactly ${name}: one element per value
// (#249). ok is false when e isn't one, or the value is a single one.
func expand(e any, vals Vals) ([]any, bool) {
	s, isStr := e.(string)
	if !isStr || !strings.HasPrefix(s, "${") || !strings.HasSuffix(s, "}") || strings.Count(s, "${") != 1 {
		return nil, false
	}
	name, f := parseRef(s[2 : len(s)-1])
	v, ok := vals[name]
	if !ok || f != "" || !v.Multi || v.Pending != "" || (v.All && v.AllValue != "") || (v.All && len(v.Values) == 0) {
		return nil, false
	}
	out := make([]any, len(v.Values))
	for i, x := range v.Values {
		out[i] = x
	}
	return out, true
}

// splitValues splits a multi value into its values (none for empty).
func splitValues(v string) []string {
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// Picked is the values a multi value holds, in order; nil for All.
func Picked(v string) []string {
	if v == AllToken {
		return nil
	}
	return splitValues(v)
}

// Join is the value that holds vs (AllToken for All).
func Join(vs []string) string { return strings.Join(vs, ",") }

// checkMulti checks a multi parameter's value: each value passes the rule
// and, for a choice, is one of the choices; none twice.
func (r Resolved) checkMulti(v string) error {
	if v == AllToken {
		if !r.All {
			return fmt.Errorf("parameter %s: All isn't one of its choices (add all: true)", r.Name)
		}
		return nil
	}
	vs := splitValues(v)
	if len(vs) == 0 {
		return fmt.Errorf("parameter %s: pick at least one value", r.Name)
	}
	if len(vs) > 1 && !r.Multi {
		return fmt.Errorf("parameter %s: takes one value (add multi: true for several)", r.Name)
	}
	for i, x := range vs {
		if err := CheckValue(x); err != nil {
			return fmt.Errorf("parameter %s: %w", r.Name, err)
		}
		if r.Type == ParamChoice && !oneOf(x, r.Choices) {
			return fmt.Errorf("parameter %s: %q is not one of %s", r.Name, x, strings.Join(r.Choices, ", "))
		}
		if slices.Contains(vs[:i], x) {
			return fmt.Errorf("parameter %s: %q is picked twice", r.Name, x)
		}
	}
	return nil
}

// Val is r's value as references see it. For All, Values is the choices
// (choice) or the listed values (query, when listed).
func (r Resolved) Val() Val {
	if wholePlaceholderRE.MatchString(r.Value) {
		return Val{Pending: r.Value}
	}
	v := Val{Multi: r.Multi, AllValue: r.AllValue}
	if r.Value == AllToken {
		v.All = true
		v.Values = r.Listed
		return v
	}
	v.Values = splitValues(r.Value)
	return v
}

// Display is how the parameter row and a title show r's value: the value;
// a, b; or All.
func (r Resolved) Display() string {
	s, _ := r.Val().write(r.Name, formatDisplay, "")
	return s
}

// formatErrors checks every ${name:format} names a format, and that a
// multi parameter's plain ${name} in a query has a format to take: its
// connector's default, else a load error (#249). A list element that is
// exactly ${name} needs none: it becomes one element per value.
func (d *Dashboard) formatErrors() []error {
	multi := map[string]bool{}
	for _, p := range d.Parameters {
		multi[p.Name] = p.Multi
	}
	var errs []error
	check := func(at, s, def string, inQuery bool) {
		for i := 0; i+1 < len(s); i++ {
			if !strings.HasPrefix(s[i:], "${") || (i > 0 && s[i-1] == '$') {
				continue
			}
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return
			}
			name, f := parseRef(s[i+2 : i+2+end])
			switch {
			case f != "" && !slices.Contains(Formats, f):
				errs = append(errs, fmt.Errorf("%s: ${%s:%s}: no format %q; use one of %s", at, name, f, f, strings.Join(Formats, ", ")))
			case inQuery && f == "" && multi[name] && def == "":
				errs = append(errs, fmt.Errorf("%s: ${%s} can hold several values, which this query can't take; add a format, such as ${%s:csv}", at, name, name))
			}
			i += 2 + end
		}
	}
	var walk func(at string, v any, def string, inQuery bool)
	walk = func(at string, v any, def string, inQuery bool) {
		switch x := v.(type) {
		case string:
			check(at, x, def, inQuery)
		case []any:
			for _, e := range x {
				if s, ok := e.(string); ok && strings.HasPrefix(s, "${") && strings.HasSuffix(s, "}") && strings.Count(s, "${") == 1 && !strings.Contains(s, ":") {
					continue // expands to one element per value
				}
				walk(at, e, def, inQuery)
			}
		case map[string]any:
			for _, e := range x {
				walk(at, e, def, inQuery)
			}
		}
	}
	query := func(at string, q Query) {
		check(at+": connection", q.Connection, "", false)
		def := ""
		if !strings.Contains(q.Connection, "${") {
			def = d.valueFormat(q.Connection, q)
		} else {
			def = FormatRaw // picked per choice: checked there
		}
		for _, prm := range q.Params {
			walk(at+": "+prm.Key, prm.Value, def, true)
		}
	}
	for i, p := range d.Parameters {
		at := fmt.Sprintf("parameters[%d] (%s)", i+1, p.Name)
		for _, s := range append([]string{string(p.Default), p.Label}, p.Choices...) {
			check(at, s, "", false)
		}
		if p.Query != nil {
			query(at+": query", *p.Query)
		}
	}
	for name, c := range d.Connections {
		walk("connection "+name, c.Settings, d.valueFormat(name, Query{}), true)
	}
	for i, p := range d.Panes {
		w := where(i, p)
		check(w+": title", p.Title, "", false)
		for _, q := range p.AllQueries() {
			query(w+": query", q)
		}
	}
	return errs
}

// Pending reports whether r has no usable value yet: a <placeholder> still
// to be chosen or listed, or All of a list not listed yet (#249). A list
// or pane that uses it waits.
func (r Resolved) Pending() bool {
	v := r.Val()
	return v.Pending != "" || v.All && v.AllValue == "" && len(v.Values) == 0
}

// NeedsListing reports whether All stands for r's listed values and they
// aren't known yet (#249).
func (r Resolved) NeedsListing() bool {
	return r.Discovered() && r.Value == AllToken && r.AllValue == "" && len(r.Listed) == 0
}
