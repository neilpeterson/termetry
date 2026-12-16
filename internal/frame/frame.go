// Package frame is the one data shape between connections and panes: a
// frame is a set of named, typed columns (fields) of equal length. A time
// series is a frame with a time field and one number field per series (a
// split's value in the field's labels); a table is a frame with one field
// per column. It knows nothing about where data comes from or how it's drawn.
package frame

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// FieldType is what a field's values are.
type FieldType string

const (
	Time   FieldType = "time"   // time.Time
	Number FieldType = "number" // float64
	String FieldType = "string" // string
	Bool   FieldType = "bool"   // bool
)

// Frame is one result: fields of equal length.
type Frame struct {
	Name   string  `json:"name,omitempty"`
	Fields []Field `json:"fields"`
	Meta   Meta    `json:"meta"`
}

// Meta is what a connection says about a frame beyond its values.
type Meta struct {
	// Type is the frame's kind, declared by the connection that made it
	// (never guessed from its columns): see Kind.
	Type    Kind      `json:"type"`
	Fetched time.Time `json:"fetched"`
	// Grain is a time series' bucket size, the one the source actually
	// used (0 for a table).
	Grain time.Duration `json:"grain,omitempty"`
	// Capped is the row cap a query hit (0 = all rows came back).
	Capped int `json:"capped,omitempty"`
	// CappedOf is what Capped counts, plural, when it isn't the frame's
	// rows: a source that reads records and makes rows from them ("events",
	// "items") says so, so a warning names the right thing (#379).
	CappedOf string `json:"cappedOf,omitempty"`
	// From is where a capped read's data starts, when it didn't reach back
	// to the window's start: a time series' grid starts here, so the time
	// it didn't read is left out rather than drawn as 0 (zero = the
	// window's start) (#352).
	From time.Time `json:"from,omitzero"`
}

// Field is one column. Values hold one entry per row, of the field's type,
// or nil for a missing value.
type Field struct {
	Name   string            `json:"name"`
	Type   FieldType         `json:"type"`
	Values []any             `json:"values"`
	Labels map[string]string `json:"labels,omitempty"` // a split: {"Location": "East US"}
	Config FieldConfig       `json:"config,omitzero"`
}

// FieldConfig is how a field's values read; the unit for now, the shared
// field settings (decimals, display name, color, thresholds, mappings) later.
type FieldConfig struct {
	Unit string `json:"unit,omitempty"` // as the source reports it
	// Aggregation is how each value was made from raw data (sum, avg, min,
	// max, count), when the source says: widgets total sums and counts over
	// a range and show the last value of the others.
	Aggregation string `json:"aggregation,omitempty"`
	// Nested: the values are arrays or objects (a KQL dynamic column), shown
	// as text; they can't be charted.
	Nested bool `json:"nested,omitempty"`
}

// Len is the number of rows.
func (f Frame) Len() int {
	if len(f.Fields) == 0 {
		return 0
	}
	return len(f.Fields[0].Values)
}

// Field returns the first field of type t.
func (f Frame) Field(t FieldType) (Field, bool) {
	for _, fl := range f.Fields {
		if fl.Type == t {
			return fl, true
		}
	}
	return Field{}, false
}

// Float returns row i as a number.
func (f Field) Float(i int) (float64, bool) {
	if i < 0 || i >= len(f.Values) {
		return 0, false
	}
	v, ok := f.Values[i].(float64)
	return v, ok
}

// Time returns row i as a time.
func (f Field) Time(i int) (time.Time, bool) {
	if i < 0 || i >= len(f.Values) {
		return time.Time{}, false
	}
	v, ok := f.Values[i].(time.Time)
	return v, ok
}

// Fetched is when frames were fetched (the latest of them).
func Fetched(fs []Frame) time.Time {
	var t time.Time
	for _, f := range fs {
		if f.Meta.Fetched.After(t) {
			t = f.Meta.Fetched
		}
	}
	return t
}

// Value converts a raw value to a field type's Go type: numbers from any
// numeric type or numeric text, times from RFC 3339 text, anything to text.
// A value that doesn't convert is nil (missing).
func Value(t FieldType, v any) any {
	if v == nil {
		return nil
	}
	switch t {
	case Number:
		switch x := v.(type) {
		case float64:
			return x
		case float32:
			return float64(x)
		case int:
			return float64(x)
		case int64:
			return float64(x)
		case json.Number:
			if f, err := x.Float64(); err == nil {
				return f
			}
		case string:
			if f, err := strconv.ParseFloat(x, 64); err == nil {
				return f
			}
		}
		return nil
	case Time:
		switch x := v.(type) {
		case time.Time:
			return x
		case string:
			if tm, err := time.Parse(time.RFC3339Nano, x); err == nil {
				return tm
			}
		}
		return nil
	case Bool:
		switch x := v.(type) {
		case bool:
			return x
		case string:
			if b, err := strconv.ParseBool(x); err == nil {
				return b
			}
		}
		return nil
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// ---------- disk cache encoding ----------

// version is the encoding's version; a cache in any other is ignored.
const version = 2 // 2: frames declare their kind (Meta.Type)

type encoded struct {
	Version int     `json:"frames_version"`
	Frames  []Frame `json:"frames"`
}

// Encode writes frames for the disk cache.
func Encode(fs []Frame) ([]byte, error) {
	return json.Marshal(encoded{Version: version, Frames: fs})
}

// Decode reads frames written by Encode. Anything else (an older cache,
// a torn write) is an error, so the caller fetches afresh.
func Decode(b []byte) ([]Frame, error) {
	var e encoded
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, err
	}
	if e.Version != version || e.Frames == nil {
		return nil, fmt.Errorf("not a frames cache (version %d)", e.Version)
	}
	for i := range e.Frames {
		for j := range e.Frames[i].Fields {
			fl := &e.Frames[i].Fields[j]
			for k, v := range fl.Values { // JSON gives times back as text
				fl.Values[k] = Value(fl.Type, v)
			}
		}
	}
	return e.Frames, nil
}
