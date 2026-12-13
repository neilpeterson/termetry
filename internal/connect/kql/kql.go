// Package kql is what every connector that speaks KQL shares: the window
// contract's lets put in front of a query, the row caps, the test for a
// time series (_grain), which queries a live refresh may fetch in part,
// and turning a result table into a frame. The azure connector (Log
// Analytics) and the adx connector (Azure Data Explorer) use it, so a
// query moves between them unchanged.
package kql

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// RowCap is appended to every query that doesn't use _grain.
const RowCap = 200

// GrainRowCap is appended instead to a query that uses _grain (a time
// series: up to 240 buckets times its splits).
const GrainRowCap = 10000

// grainRE finds _grain used as a name in KQL.
var grainRE = regexp.MustCompile(`(^|[^A-Za-z0-9_])_grain($|[^A-Za-z0-9_])`)

// startRE finds _start used as a name in KQL.
var startRE = regexp.MustCompile(`(^|[^A-Za-z0-9_])_start($|[^A-Za-z0-9_])`)

// UsesGrain reports whether kql uses _grain (bins time by the window's
// grain), which makes its result a time series.
func UsesGrain(kql string) bool { return grainRE.MatchString(kql) }

// UsesStart reports whether kql uses _start (limits itself to the
// window).
func UsesStart(kql string) bool { return startRE.MatchString(kql) }

// Timespan is a grain as a KQL timespan literal: 1m, 5m, 1h, 1d.
func Timespan(g time.Duration) string {
	switch {
	case g <= 0:
		return "1m"
	case g%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", g/(24*time.Hour))
	case g%time.Hour == 0:
		return fmt.Sprintf("%dh", g/time.Hour)
	case g%time.Minute == 0:
		return fmt.Sprintf("%dm", g/time.Minute)
	case g%time.Second == 0:
		return fmt.Sprintf("%ds", g/time.Second)
	}
	return fmt.Sprintf("%dms", g/time.Millisecond)
}

// Windowed is the KQL termetry sends for kql over window w: the window
// contract's lets in front (`let _start = datetime(…); let _end =
// datetime(…); let _grain = <g>;`; a user's own let of the same name comes
// after, so theirs wins), then the query, then a row cap: capDefault, or
// GrainRowCap when the query uses _grain. It returns the KQL and the cap.
func Windowed(kql string, w data.Window, capDefault int) (string, int) {
	kql = strings.TrimRight(strings.TrimSpace(kql), ";")
	limit := capDefault
	if UsesGrain(kql) {
		limit = GrainRowCap
	}
	return fmt.Sprintf("let _start = %s;\nlet _end = %s;\nlet _grain = %s;\n%s\n| take %d",
		Time(w.Start), Time(w.End), Timespan(w.Grain), kql, limit), limit
}

// Time is t as a KQL datetime literal, in UTC.
func Time(t time.Time) string {
	return "datetime(" + t.UTC().Format(time.RFC3339) + ")"
}

// spansBuckets matches KQL whose result for one bucket can depend on
// other buckets' rows (#112): ranking, row limits, series built in one
// go, row order and neighbors, running sums, joins and unions. Matched as
// words, case ignored.
var spansBuckets = regexp.MustCompile(`(?i)(^|[^\w-])(top-nested|top-hitters|top|take|limit|make-series|serialize|row_cumsum|join|union)([^\w-]|$)|(^|[^\w])(prev|next)\s*\(`)

// SpansBuckets reports whether one bucket's value in kql's result can
// depend on other buckets' rows, so a live refresh can't fetch only the
// newest buckets.
func SpansBuckets(kql string) bool { return spansBuckets.MatchString(kql) }

// Types maps KQL column types to field types; the rest (guid, dynamic,
// timespan, string…) are text.
var Types = map[string]frame.FieldType{
	"datetime": frame.Time, "date": frame.Time,
	"int": frame.Number, "long": frame.Number, "real": frame.Number, "double": frame.Number, "decimal": frame.Number,
	"bool": frame.Bool, "boolean": frame.Bool,
}

// Column is a result column: its name and KQL type.
type Column struct{ Name, Type string }

// Frame is a result table as a table frame, one field per column; a
// dynamic column is marked nested.
func Frame(cols []Column, rows [][]any, now time.Time) frame.Frame {
	f := frame.Frame{Meta: frame.Meta{Type: frame.Table, Fetched: now}}
	for i, c := range cols {
		t, ok := Types[strings.ToLower(c.Type)]
		if !ok {
			t = frame.String
		}
		vals := make([]any, len(rows))
		for r, row := range rows {
			if i >= len(row) {
				continue
			}
			v := row[i]
			if _, ok := v.(string); t == frame.String && v != nil && !ok {
				// a dynamic value as JSON text, as KQL writes it
				if b, err := json.Marshal(v); err == nil {
					v = string(b)
				}
			}
			vals[r] = frame.Value(t, v)
		}
		fl := frame.Field{Name: c.Name, Type: t, Values: vals}
		fl.Config.Nested = strings.EqualFold(c.Type, "dynamic")
		f.Fields = append(f.Fields, fl)
	}
	return f
}
