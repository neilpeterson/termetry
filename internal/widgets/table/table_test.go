package table

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// desc is what the azure connection says about the pane's logs query.
var desc = []connect.Description{{Name: "apim", Caption: "logs · AzureDiagnostics", From: "Log Analytics", Empty: "no rows for this range; is diagnostic logging on for apim?"}}

func fake(rows int) (*Pane, data.Window) {
	p := New(config.Pane{Title: "apim requests", Type: "table"})
	now := time.Now().UTC().Truncate(time.Minute)
	w := data.PresetWindow("4h", now)
	t := Table{Cols: []Column{{Name: "TimeGenerated", Type: frame.Time}, {Name: "url_s", Type: frame.String}, {Name: "responseCode_d", Type: frame.Number}, {Name: "DurationMs", Type: frame.Number}}}
	paths := []string{"/orders/v1/orders?page=2", "/catalog/items/8812", "/auth/token", "/orders/v1/orders/77/lines", "/health"}
	codes := []float64{200, 200, 201, 404, 200, 500, 200, 304, 429, 200}
	for i := range rows {
		var d any = float64(20 + (i*137)%900)
		if i%7 == 3 {
			d = nil
		}
		t.Rows = append(t.Rows, []any{now.Add(-time.Duration(i*7) * time.Second).Format(time.RFC3339Nano),
			"https://example.azure-api.net" + paths[i%len(paths)], codes[i%len(codes)], d})
	}
	p.SetData(w, frames(t), nil)
	return p, w
}

// frames is a logs connection's answer for t.
func frames(t Table) []frame.Frame {
	f := frame.Frame{Meta: frame.Meta{Fetched: time.Now(), Capped: t.Capped}}
	for i, c := range t.Cols {
		vals := make([]any, len(t.Rows))
		for r, row := range t.Rows {
			vals[r] = frame.Value(c.Type, row[i])
		}
		f.Fields = append(f.Fields, frame.Field{Name: c.Name, Type: c.Type, Values: vals})
	}
	return []frame.Frame{f}
}

func draw(p *Pane, w data.Window, W, H int) string {
	return drawCtx(p, widgets.DrawContext{Window: w}, W, H)
}

func drawCtx(p *Pane, ctx widgets.DrawContext, W, H int) string {
	c := render.NewCanvas(W, H, render.DefaultUI)
	ctx.Theme, ctx.Hover = theme.Default, -1
	if ctx.Desc == nil {
		ctx.Desc = desc
	}
	p.Draw(c, render.Rect{W: W, H: H}, ctx)
	return c.Plain()
}

func TestTable(t *testing.T) {
	p, w := fake(40)
	out := draw(p, w, 160, 20)
	for _, want := range []string{"apim requests · apim", "TimeGenerated", "url", "responseCode", "DurationMs",
		"/orders/v1/orders?page=2", "404", "40 rows · query order", "logs · AzureDiagnostics"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "example.azure-api.net") {
		t.Error("urls should show the path, not the host")
	}
}

func TestNav(t *testing.T) {
	p, w := fake(120)
	draw(p, w, 160, 20)
	if p.maxRows == 0 {
		t.Fatal("120 rows should not fit")
	}
	p.Key("down")
	p.Key("down")
	if p.scroll != 2 {
		t.Errorf("down twice: %d", p.scroll)
	}
	out := draw(p, w, 160, 20)
	if !strings.Contains(out, "3–") || !strings.Contains(out, "of 120") {
		t.Error("missing row position on the border")
	}
	p.Key("G")
	if p.scroll != p.maxRows {
		t.Error("G")
	}
	p.Key("g")
	if p.scroll != 0 {
		t.Error("g")
	}
	// wheel scrolls rows and passes to the page at the top
	if p.Mouse(tea.MouseMsg{X: 5, Y: p.body.Y + 1, Button: tea.MouseButtonWheelUp}) {
		t.Error("wheel up at the top should pass to the page")
	}
	if !p.Mouse(tea.MouseMsg{X: 5, Y: p.body.Y + 1, Button: tea.MouseButtonWheelDown}) || p.scroll != 3 {
		t.Errorf("wheel down: %d", p.scroll)
	}
	// the offset survives a refresh, clamped
	p.Key("G")
	short, _ := fake(30)
	p.SetData(w, short.results[w.Key].Frames, nil)
	draw(p, w, 160, 20)
	if p.scroll != p.maxRows {
		t.Errorf("clamp after refresh: %d of %d", p.scroll, p.maxRows)
	}
}

func TestSort(t *testing.T) {
	p, w := fake(40)
	draw(p, w, 160, 20)
	kinds := []ColKind{Time, Text, Status, Duration}
	col := func(c int) []any {
		var v []any
		for _, r := range p.sorted(toTable(p.results[w.Key].Frames, nil).Rows, kinds) {
			v = append(v, r[c])
		}
		return v
	}
	for range 4 {
		p.Key("o")
	}
	d := col(3)
	if p.sortCol != 4 || !p.sortDesc || d[0].(float64) < d[1].(float64) || d[len(d)-1] != nil {
		t.Fatalf("o x4: col=%d desc=%v first=%v last=%v", p.sortCol, p.sortDesc, d[:2], d[len(d)-1])
	}
	out := draw(p, w, 160, 20)
	if !strings.Contains(out, "DurationMs ▼") || !strings.Contains(out, "sorted by DurationMs") {
		t.Errorf("missing sort arrow or caption\n%s", out)
	}
	p.Key("O")
	if d = col(3); d[0].(float64) > d[1].(float64) || d[len(d)-1] != nil {
		t.Error("O should flip to ascending, missing values still last")
	}
	p.Key("o")
	if p.sortCol != 0 {
		t.Error("o past the last column should return to query order")
	}
	draw(p, w, 160, 20)
	h := p.heads[2]
	p.Mouse(tea.MouseMsg{X: h.X + 1, Y: h.Y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if c := col(2); p.sortCol != 3 || c[0].(float64) != 500 {
		t.Errorf("header click: col=%d first=%v", p.sortCol, c[0])
	}
	tick(time.Second) // a click, not a double-click
	p.Mouse(tea.MouseMsg{X: h.X + 1, Y: h.Y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if p.sortCol != 3 || p.sortDesc {
		t.Errorf("second header click should reverse: col=%d desc=%v", p.sortCol, p.sortDesc)
	}
}

func TestStates(t *testing.T) {
	p := New(config.Pane{Title: "t", Type: "table"})
	w := data.PresetWindow("1h", time.Now())
	if out := draw(p, w, 100, 16); !strings.Contains(out, "loading 1h from Log Analytics") {
		t.Error(out)
	}
	if out := drawCtx(p, widgets.DrawContext{Window: w, Placeholder: "<apim-service>"}, 100, 16); !strings.Contains(out, "fill in this pane's <apim-service> in the dashboard file") {
		t.Error(out)
	}
	p.SetData(w, frames(Table{Cols: []Column{{Name: "a", Type: frame.String}}}), nil)
	if out := draw(p, w, 100, 16); !strings.Contains(out, "is diagnostic logging on for apim?") {
		t.Error(out)
	}
	if out := drawCtx(p, widgets.DrawContext{Window: w, Desc: []connect.Description{{}}}, 100, 16); !strings.Contains(out, "no rows for this range") {
		t.Error(out)
	}
	rej := errString("this table pane can't show this data: 2 queries; a table shows one")
	if out := drawCtx(p, widgets.DrawContext{Window: w, Rejected: rej}, 100, 16); !strings.Contains(out, string(rej)) || strings.Contains(out, "rows ·") {
		t.Error(out)
	}
	p2, w2 := fake(5)
	p2.SetData(w2, nil, errString("boom"))
	if out := draw(p2, w2, 120, 16); !strings.Contains(out, "refresh failed: boom") || !strings.Contains(out, "/health") {
		t.Errorf("failed refresh should keep rows\n%s", out)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// TestKindOf: display picks a column's kind; auto infers from type and
// name; mapping http-status shows numbers as status.
func TestKindOf(t *testing.T) {
	cases := []struct {
		c    Column
		want ColKind
	}{
		{Column{Name: "responseCode_d", Type: frame.Number}, Status},
		{Column{Name: "DurationMs", Type: frame.Number}, Duration},
		{Column{Name: "TimeGenerated", Type: frame.Time}, Time},
		{Column{Name: "count_", Type: frame.Number}, Number},
		{Column{Name: "url_s", Type: frame.String}, Text},
		{Column{Name: "responseCode_d", Type: frame.Number, Settings: config.FieldConfig{Display: "number"}}, Number},
		{Column{Name: "DurationMs", Type: frame.Number, Settings: config.FieldConfig{Display: "text"}}, Text},
		{Column{Name: "elapsed", Type: frame.Number, Settings: config.FieldConfig{Display: "meter"}}, Duration},
		{Column{Name: "code", Type: frame.Number, Settings: config.FieldConfig{Mapping: "http-status"}}, Status},
		{Column{Name: "code", Type: frame.Number, Settings: config.FieldConfig{Display: "auto"}}, Number},
	}
	for _, c := range cases {
		if got := KindOf(c.c); got != c.want {
			t.Errorf("%s %+v: %v, want %v", c.c.Name, c.c.Settings, got, c.want)
		}
	}
	p := New(config.Pane{Fields: &config.Fields{Overrides: []config.FieldOverride{{Match: "DurationMs", FieldConfig: config.FieldConfig{Display: "number"}}}}})
	tb := toTable(frames(Table{Cols: []Column{{Name: "DurationMs", Type: frame.Number}}}), p.spec.Fields)
	if KindOf(tb.Cols[0]) != Number {
		t.Error("field overrides reach the columns")
	}
}

func fp(v float64) *float64 { return &v }
func ip(v int) *int         { return &v }

// TestCellUnits: number and meter cells format by unit and decimals
// (ratio included); numeric strings are formatted, others shown as is; a
// unit on a text or status column is ignored.
func TestCellUnits(t *testing.T) {
	col := func(fc config.FieldConfig) Column { return Column{Name: "v", Type: frame.Number, Settings: fc} }
	cases := []struct {
		v    any
		fc   config.FieldConfig
		k    ColKind
		want string
	}{
		{3.4 * 1024 * 1024, config.FieldConfig{Unit: "bytes"}, Number, "3.4 MB"},
		{99.52, config.FieldConfig{Unit: "percent", Decimals: ip(2)}, Number, "99.52%"},
		{0.9952, config.FieldConfig{Unit: "ratio", Decimals: ip(2)}, Number, "99.52%"},
		{0.25, config.FieldConfig{Unit: "ratio"}, Duration, "25%"},
		{1200.0, config.FieldConfig{Unit: "ms"}, Duration, "1.2 s"},
		{182.0, config.FieldConfig{Unit: "ms"}, Number, "182 ms"},
		{1.5, config.FieldConfig{Unit: "seconds"}, Number, "1.5 s"},
		{2048.0, config.FieldConfig{Unit: "bytes/s"}, Number, "2 KB/s"},
		{12.0, config.FieldConfig{Unit: "count/s"}, Number, "12/s"},
		{12345.0, config.FieldConfig{Unit: "count"}, Number, "12.3k"},
		{7.0, config.FieldConfig{Decimals: ip(2)}, Number, "7.00"},
		{7.25, config.FieldConfig{Decimals: ip(0)}, Number, "7"},
		{"2048", config.FieldConfig{Unit: "bytes"}, Number, "2 KB"},
		{" 0.5 ", config.FieldConfig{Unit: "ratio"}, Number, "50%"},
		{"n/a", config.FieldConfig{Unit: "bytes"}, Number, "n/a"},
		{nil, config.FieldConfig{Unit: "bytes"}, Number, ""},
		{"2048", config.FieldConfig{Unit: "bytes"}, Text, "2048"},
		{404.0, config.FieldConfig{Unit: "bytes"}, Status, "404"},
		// no unit or decimals: as before
		{12345.0, config.FieldConfig{}, Number, "12345"},
		{2.25, config.FieldConfig{Thresholds: &config.Thresholds{Warn: fp(1)}}, Number, "2.2"},
	}
	for _, c := range cases {
		if got := CellFor(c.v, col(c.fc), c.k, false); got != c.want {
			t.Errorf("%v %+v kind %d: %q, want %q", c.v, c.fc, c.k, got, c.want)
		}
	}
}

// rowCells finds the row whose text contains key and returns its cells.
func rowCells(t *testing.T, c *render.Canvas, key string) []render.Cell {
	t.Helper()
	lines := strings.Split(c.Plain(), "\n")
	for y, l := range lines {
		if strings.Contains(l, key) {
			return c.Cells[y*c.W : (y+1)*c.W]
		}
	}
	t.Fatalf("no row with %q\n%s", key, c.Plain())
	return nil
}

// colorOf is the color of the first rune of s in row (cells are runes).
func colorOf(t *testing.T, row []render.Cell, s string) render.RGB {
	t.Helper()
	rs := []rune(s)
	for i := range row {
		if i+len(rs) <= len(row) {
			ok := true
			for j, r := range rs {
				if row[i+j].Ch != r {
					ok = false
					break
				}
			}
			if ok {
				return row[i].FG
			}
		}
	}
	t.Fatalf("%q not in row", s)
	return render.RGB{}
}

// meterCells are the meter cells after the value s in row: up to the next
// blank cell past the meter's end (a meter widens to fill its column).
func meterCells(t *testing.T, row []render.Cell, s string) []render.Cell {
	t.Helper()
	rs := []rune(s)
	for i := range row {
		if i+len(rs) <= len(row) && string(runesOf(row[i:i+len(rs)])) == s {
			st, end := i+len(rs)+1, i+len(rs)+1
			for end < len(row) && row[end].Ch != ' ' {
				end++
			}
			return row[st:end]
		}
	}
	t.Fatalf("%q not in row", s)
	return nil
}

func runesOf(cs []render.Cell) []rune {
	var r []rune
	for _, c := range cs {
		r = append(r, c.Ch)
	}
	return r
}

// thresholdTable is a table of a name, a load number and a latency meter,
// with thresholds on both.
func thresholdTable(fields *config.Fields) (*render.Canvas, theme.Theme) {
	p := New(config.Pane{Title: "t", Type: "table", Fields: fields})
	w := data.PresetWindow("1h", time.Now())
	tb := Table{Cols: []Column{{Name: "host_s", Type: frame.String}, {Name: "load", Type: frame.Number}, {Name: "latency", Type: frame.Number}}}
	for i, v := range []float64{10, 75, 95} {
		tb.Rows = append(tb.Rows, []any{[]string{"alpha", "bravo", "charlie"}[i], v, v * 10})
	}
	p.SetData(w, frames(tb), nil)
	c := render.NewCanvas(100, 16, render.DefaultUI)
	th := theme.Default
	p.Draw(c, render.Rect{W: 100, H: 16}, widgets.DrawContext{Window: w, Theme: th, Hover: -1, Desc: desc})
	return c, th
}

// TestThresholds: values and meters at warn or critical take the theme's
// Warn and Crit colors; ok keeps the normal color and the gradient; the row
// itself is never tinted.
func TestThresholds(t *testing.T) {
	th := &config.Thresholds{Warn: fp(70), Critical: fp(90)}
	lat := &config.Thresholds{Warn: fp(700), Critical: fp(900)}
	c, tm := thresholdTable(&config.Fields{Overrides: []config.FieldOverride{
		{Match: "load", FieldConfig: config.FieldConfig{Thresholds: th}},
		{Match: "latency", FieldConfig: config.FieldConfig{Display: "meter", Unit: "ms", Thresholds: lat}},
	}})
	for _, tc := range []struct {
		host, load, lat string
		want            render.RGB
		level           bool
	}{
		{"alpha", "10", "100 ms", render.Title, false},
		{"bravo", "75", "750 ms", render.StatusWarn, true},
		{"charlie", "95", "950 ms", render.StatusError, true},
	} {
		row := rowCells(t, c, tc.host)
		if got := colorOf(t, row, tc.load); got != tc.want {
			t.Errorf("%s load %s: %v, want %v", tc.host, tc.load, got, tc.want)
		}
		if got := colorOf(t, row, tc.lat); got != tc.want {
			t.Errorf("%s latency %s: %v, want %v", tc.host, tc.lat, got, tc.want)
		}
		if got := colorOf(t, row, tc.host); got != render.Text {
			t.Errorf("%s: the row's text is tinted %v", tc.host, got)
		}
		m := meterCells(t, row, tc.lat)
		if tc.level {
			for _, mc := range m {
				if mc.Ch != '·' && mc.FG != tc.want {
					t.Errorf("%s: meter cell %q is %v, want flat %v", tc.host, mc.Ch, mc.FG, tc.want)
				}
			}
		} else if m[0].FG != tm.G.At(0) {
			t.Errorf("%s: an ok meter keeps its gradient: %v", tc.host, m[0].FG)
		}
	}
	// good: high reverses: low values are the bad ones
	c, tm = thresholdTable(&config.Fields{Overrides: []config.FieldOverride{
		{Match: "load", FieldConfig: config.FieldConfig{Thresholds: &config.Thresholds{Good: "high", Warn: fp(80), Critical: fp(20)}}}}})
	if got := colorOf(t, rowCells(t, c, "alpha"), "10"); got != render.StatusError {
		t.Errorf("good high, 10 under critical 20: %v", got)
	}
	if got := colorOf(t, rowCells(t, c, "bravo"), "75"); got != render.StatusWarn {
		t.Errorf("good high, 75 under warn 80: %v", got)
	}
	if got := colorOf(t, rowCells(t, c, "charlie"), "95"); got != render.Title {
		t.Errorf("good high, 95 is ok: %v", got)
	}
	// thresholds on a time or text column are ignored
	c, _ = thresholdTable(&config.Fields{Overrides: []config.FieldOverride{
		{Match: "host_s", FieldConfig: config.FieldConfig{Unit: "bytes", Thresholds: th}}}})
	if got := colorOf(t, rowCells(t, c, "charlie"), "charlie"); got != render.Text {
		t.Errorf("text column: %v", got)
	}
}

// TestMeterScale: a meter scales from min (default 0) to max (default the
// largest value loaded); values at or below min draw an empty track; each
// meter column scales on its own.
func TestMeterScale(t *testing.T) {
	fill := func(m []render.Cell) int {
		n := 0
		for _, c := range m {
			if c.Ch == '█' {
				n++
			}
		}
		return n
	}
	n := 0 // the meter's width: it widens to fill its column
	meter := func(fc config.FieldConfig) map[string]int {
		c, _ := thresholdTable(&config.Fields{Overrides: []config.FieldOverride{
			{Match: "load", FieldConfig: fc},
			{Match: "latency", FieldConfig: config.FieldConfig{Display: "meter"}},
		}})
		out := map[string]int{}
		for _, h := range []struct{ host, v string }{{"alpha", "10"}, {"bravo", "75"}, {"charlie", "95"}} {
			m := meterCells(t, rowCells(t, c, h.host), h.v)
			out[h.host], n = fill(m), len(m)
		}
		if m := meterCells(t, rowCells(t, c, "charlie"), "950"); fill(m) != len(m) || len(m) < meterW {
			t.Errorf("latency scales on its own: %d of %d", fill(m), len(m))
		}
		return out
	}
	// default: 0 to the largest value loaded (95)
	if m := meter(config.FieldConfig{Display: "meter"}); m["charlie"] != n || m["alpha"] > n/8 || n < meterW {
		t.Errorf("default scale: %v of %d", m, n)
	}
	// max 190: the largest fills half
	if m := meter(config.FieldConfig{Display: "meter", Max: fp(190)}); m["charlie"] < n/2-1 || m["charlie"] > n/2+1 {
		t.Errorf("max 190: %v of %d", m, n)
	}
	// min 75 to the largest: 10 and 75 are empty tracks
	if m := meter(config.FieldConfig{Display: "meter", Min: fp(75)}); m["alpha"] != 0 || m["bravo"] != 0 || m["charlie"] != n {
		t.Errorf("min 75: %v of %d", m, n)
	}
}

// TestNarrow: columns that don't fit are left out, and a text column is cut
// to the room left, so no cell draws past the right border.
func TestNarrow(t *testing.T) {
	p, w := fake(10)
	p.spec.Fields = &config.Fields{Overrides: []config.FieldOverride{{Match: "DurationMs", FieldConfig: config.FieldConfig{Unit: "ms"}}}}
	for _, W := range []int{48, 60, 70, 90} {
		out := draw(p, w, W, 16)
		for i, l := range strings.Split(out, "\n") {
			if r := []rune(l); len(r) > 0 && i > 0 && i < 15 && r[len(r)-1] != '│' && r[len(r)-1] != '┃' {
				t.Errorf("width %d, line %d runs past the border: %q", W, i, l)
			}
			if rs := []rune(l); len(rs) > 2 && strings.ContainsAny(string(rs[len(rs)-2]), "0123456789abcdefghijklmnopqrstuvwxyz/█·") {
				t.Errorf("width %d, line %d touches the border: %q", W, i, l)
			}
		}
	}
}

// clock is the tests' double-click clock; tick moves it on.
var clock = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func init() { now = func() time.Time { return clock } }

func tick(d time.Duration) { clock = clock.Add(d) }

func press(p *Pane, x, y int) {
	p.Mouse(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
}

// TestColumnWidths (#123): dragging the gap after a header resizes its
// column (at least 4 wide; the columns to its right give up room); a
// double-click on a header expands that column to its longest value and
// back, without changing the sort. Widths last through refreshes and range
// changes, and reset when the columns change.
func TestColumnWidths(t *testing.T) {
	p, w := fake(40)
	draw(p, w, 90, 20)
	url := slices.Index(p.names, "url_s")
	before := slices.Clone(p.shownW)
	if url < 0 {
		t.Fatalf("no url column: %v", p.names)
	}

	// double-click the url header: it expands, the sort stays as it was
	tick(time.Second)
	h := p.heads[url]
	press(p, h.X+1, h.Y)
	press(p, h.X+1, h.Y)
	out := draw(p, w, 90, 20)
	if p.sortCol != 0 || p.expanded != "url_s" {
		t.Fatalf("double-click: sort %d expanded %q", p.sortCol, p.expanded)
	}
	if !strings.Contains(out, "/orders/v1/orders/77/lines") {
		t.Errorf("expanded column shows its longest value:\n%s", out)
	}
	for i, v := range p.shownW {
		if i != url && v > minCol {
			t.Errorf("column %s not squeezed: %d", p.names[i], v)
		}
	}
	if !p.Hit(h.X+1, h.Y) {
		t.Error("a header is a control (no pane double-click)")
	}
	// and again: back to the layout's widths
	tick(time.Second)
	h = p.heads[url]
	press(p, h.X+1, h.Y)
	press(p, h.X+1, h.Y)
	draw(p, w, 90, 20)
	if p.expanded != "" || p.sortCol != 0 || !slices.Equal(p.shownW, before) {
		t.Fatalf("second double-click restores: expanded %q widths %v want %v", p.expanded, p.shownW, before)
	}

	// drag the edge after the time column 6 to the right
	tick(time.Second)
	e := p.edges[0]
	if !p.Hit(e.X, e.Y) {
		t.Error("the edge after a header is a control")
	}
	if out := draw(p, w, 90, 20); !strings.Contains(out, "│") || !strings.Contains(out, "┴") {
		t.Errorf("the edges show a hairline:\n%s", out)
	}
	p.Mouse(tea.MouseMsg{X: e.X + 1, Y: e.Y, Action: tea.MouseActionMotion})
	if p.hoverE != 0 {
		t.Errorf("hovering an edge lights it: %d", p.hoverE)
	}
	p.Mouse(tea.MouseMsg{X: 0, Y: e.Y + 5, Action: tea.MouseActionMotion})
	if p.hoverE != -1 {
		t.Error("moving off the edge dims it")
	}
	press(p, e.X, e.Y)
	p.Mouse(tea.MouseMsg{X: e.X + 6, Y: e.Y, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	p.Mouse(tea.MouseMsg{X: e.X + 6, Y: e.Y, Action: tea.MouseActionRelease})
	draw(p, w, 90, 20)
	if p.shownW[0] != before[0]+6 || p.sortCol != 0 {
		t.Fatalf("drag right 6: widths %v (was %v), sort %d", p.shownW, before, p.sortCol)
	}
	total := func() int {
		n := -gap
		for _, v := range p.shownW {
			n += v + gap
		}
		return n
	}
	if total() > 90-6 {
		t.Errorf("columns overflow the pane: %d", total())
	}
	// far to the left: no narrower than 4
	tick(time.Second) // a new drag, not a double-click
	e = p.edges[0]
	press(p, e.X, e.Y)
	p.Mouse(tea.MouseMsg{X: e.X - 80, Y: e.Y, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	p.Mouse(tea.MouseMsg{X: e.X - 80, Y: e.Y, Action: tea.MouseActionRelease})
	draw(p, w, 90, 20)
	if p.shownW[0] != minCol {
		t.Errorf("minimum width: %d", p.shownW[0])
	}
	// double-click the line after the url column: it fits its longest value
	tick(time.Second)
	e = p.edges[url]
	press(p, e.X+1, e.Y)
	p.Mouse(tea.MouseMsg{X: e.X + 1, Y: e.Y, Action: tea.MouseActionRelease})
	press(p, e.X+1, e.Y)
	p.Mouse(tea.MouseMsg{X: e.X + 1, Y: e.Y, Action: tea.MouseActionRelease})
	out = draw(p, w, 90, 20)
	if p.drag.on || p.shownW[url] != p.fullW[url] || !strings.Contains(out, "/orders/v1/orders/77/lines") {
		t.Errorf("double-click on the line fits the column: %d want %d\n%s", p.shownW[url], p.fullW[url], out)
	}
	if p.shownW[0] != minCol || p.expanded != "" {
		t.Errorf("fitting one column leaves the others: %v %q", p.shownW, p.expanded)
	}
	// a motion without a drag changes nothing
	p.Mouse(tea.MouseMsg{X: 5, Y: e.Y, Action: tea.MouseActionMotion})
	if draw(p, w, 90, 20); p.shownW[0] != minCol {
		t.Errorf("motion without a drag resized: %v %v", p.shownW, p.names)
	}

	// refreshes and other ranges keep the widths
	p.SetData(w, frames(toTable(p.results[w.Key].Frames, nil)), nil)
	w2 := data.PresetWindow("1d", w.End)
	p.SetData(w2, frames(toTable(p.results[w.Key].Frames, nil)), nil)
	if draw(p, w2, 90, 20); p.shownW[0] != minCol {
		t.Error("a refresh or range change reset the widths")
	}
	// new columns: back to the layout
	other := Table{Cols: []Column{{Name: "TimeGenerated", Type: frame.Time}, {Name: "message", Type: frame.String}}, Rows: [][]any{{w.End.Format(time.RFC3339Nano), "hello"}}}
	p.SetData(w2, frames(other), nil)
	if draw(p, w2, 90, 20); p.userW != nil || p.shownW[0] == minCol {
		t.Errorf("changed columns keep old widths: %v %v", p.userW, p.shownW)
	}
}

// wide is a table of n number columns c00, c01, …, each 7 wide, so a
// 60-wide pane (54 inside) shows five of them.
func wide(n int, w data.Window) []frame.Frame {
	var t Table
	for i := range n {
		t.Cols = append(t.Cols, Column{Name: fmt.Sprintf("c%02d", i), Type: frame.Number})
	}
	for r := range 5 {
		row := make([]any, n)
		for i := range row {
			row[i] = float64(1000000 + r*10 + i)
		}
		t.Rows = append(t.Rows, row)
	}
	return frames(t)
}

// footer is the bottom border's text.
func footer(out string) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return lines[len(lines)-1]
}

// TestScrollColumns (#183): a table scrolls sideways one column at a time
// (shift+arrows, a sideways wheel, shift+wheel), with no pinned column; the
// bottom border counts the hidden columns on each side, even before any
// scroll; sorting to or expanding a hidden column scrolls it into view; the
// scroll lasts like the widths.
func TestScrollColumns(t *testing.T) {
	p, w := fake(0)
	p.SetData(w, wide(12, w), nil)
	out := draw(p, w, 60, 20)
	if f := footer(out); !strings.Contains(f, "query order · 7 ›") || strings.Contains(f, "‹") {
		t.Fatalf("before any scroll, 7 hidden on the right:\n%s", out)
	}
	if !slices.Equal(p.names, []string{"c00", "c01", "c02", "c03", "c04"}) {
		t.Fatalf("shown %v", p.names)
	}
	if !slices.ContainsFunc(p.Hints(), func(h widgets.Hint) bool { return h.Key == "shift+←→" }) {
		t.Error("the hints name the sideways keys while columns are hidden")
	}

	if !p.Key("shift+right") {
		t.Fatal("shift+right is the table's")
	}
	out = draw(p, w, 60, 20)
	if f := footer(out); !strings.Contains(f, "‹ 1 · 6 ›") || p.names[0] != "c01" {
		t.Fatalf("one column right: %v\n%s", p.names, out)
	}
	if p.Key("left") || p.Key("right") {
		t.Error("plain ← → stay the time range's")
	}

	for range 20 {
		p.Key("shift+right")
		draw(p, w, 60, 20)
	}
	out = draw(p, w, 60, 20)
	if f := footer(out); !strings.Contains(f, "‹ 7") || strings.Contains(f, "›") || p.names[len(p.names)-1] != "c11" {
		t.Fatalf("stops once the last column is fully shown: %v\n%s", p.names, out)
	}
	for range 20 {
		p.Key("shift+left")
		draw(p, w, 60, 20)
	}
	if l, hl, hr := p.Left(); l != 0 || hl != 0 || hr != 7 {
		t.Fatalf("back at the start: left %d hidden %d %d", l, hl, hr)
	}

	// the mouse: a sideways wheel and shift+wheel over the table; not outside it
	in := p.area
	wheel := func(b tea.MouseButton, shift bool, x, y int) bool {
		return p.Mouse(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: b, Shift: shift})
	}
	if !wheel(tea.MouseButtonWheelRight, false, in.X+2, in.Y+3) || p.left != 1 {
		t.Fatalf("wheel right: left %d", p.left)
	}
	draw(p, w, 60, 20)
	wheel(tea.MouseButtonWheelDown, true, in.X+2, in.Y+3)
	draw(p, w, 60, 20)
	if p.left != 2 || p.scroll != 0 {
		t.Fatalf("shift+wheel down scrolls right, not rows: left %d rows %d", p.left, p.scroll)
	}
	wheel(tea.MouseButtonWheelLeft, false, in.X+2, in.Y+3)
	wheel(tea.MouseButtonWheelUp, true, in.X+2, in.Y+3)
	if p.left != 0 {
		t.Fatalf("wheel left and shift+wheel up: left %d", p.left)
	}
	if wheel(tea.MouseButtonWheelRight, false, 200, 200) || p.left != 0 {
		t.Error("a sideways wheel outside the table isn't the table's")
	}

	// o to a hidden column scrolls it into view
	for range 10 {
		p.Key("o")
	}
	out = draw(p, w, 60, 20)
	if !slices.Contains(p.names, "c09") || p.sortCol != 10 || !strings.Contains(footer(out), "‹ 5 · 2 ›") {
		t.Fatalf("o to c09 scrolls it into view: %v\n%s", p.names, out)
	}
	p.Key("o")
	draw(p, w, 60, 20)
	if !slices.Contains(p.names, "c10") {
		t.Fatalf("o to c10: %v", p.names)
	}

	// a header click sorts the column clicked, wherever the scroll is
	p.Key("shift+left")
	draw(p, w, 60, 20)
	left := p.left
	tick(time.Second)
	press(p, p.heads[1].X+1, p.heads[1].Y)
	if p.sortCol != left+2 {
		t.Fatalf("click the second shown header at left %d: sort %d", left, p.sortCol)
	}
	// a double-click on a column that shows its longest value has nothing
	// to expand: it's a second sort
	desc := p.sortDesc
	press(p, p.heads[1].X+1, p.heads[1].Y)
	draw(p, w, 60, 20)
	if p.expanded != "" || p.sortCol != left+2 || p.sortDesc == desc {
		t.Fatalf("double-click on a column that fits: expanded %q sort %d desc %v", p.expanded, p.sortCol, p.sortDesc)
	}
	press(p, p.heads[0].X+1, p.heads[0].Y) // undo: not a double-click on the same column
	tick(time.Second)
	p.expanded = ""

	// it lasts through a refresh, a range change and an editor rerun
	p.Key("shift+left")
	draw(p, w, 60, 20)
	left = p.left
	p.SetData(w, wide(12, w), nil)
	draw(p, w, 60, 20)
	w2 := data.PresetWindow("1d", w.End)
	p.SetData(w2, wide(12, w2), nil)
	draw(p, w2, 60, 20)
	if p.left != left {
		t.Fatalf("refresh and range change: left %d want %d", p.left, left)
	}
	q := New(p.spec)
	q.CarryFrom(p)
	q.SetData(w2, wide(12, w2), nil)
	draw(q, w2, 60, 20)
	if q.left != left || q.names[0] != fmt.Sprintf("c%02d", left) {
		t.Fatalf("editor rerun: left %d want %d (%v)", q.left, left, q.names)
	}
	// it resets when the columns change
	q.SetData(w2, wide(11, w2), nil)
	draw(q, w2, 60, 20)
	if q.left != 0 {
		t.Fatalf("new columns: left %d", q.left)
	}
}

// TestScrollFits (#183): a table whose columns all fit has nothing to
// scroll: no counts, and shift+wheel scrolls rows as the wheel does.
func TestScrollFits(t *testing.T) {
	p, w := fake(40)
	out := draw(p, w, 160, 20)
	if f := footer(out); strings.Contains(f, "‹") || strings.Contains(f, "›") {
		t.Fatalf("no hidden columns:\n%s", out)
	}
	p.Key("shift+right")
	if p.left != 0 {
		t.Fatal("nothing to scroll to")
	}
	b := p.body
	p.Mouse(tea.MouseMsg{X: b.X + 2, Y: b.Y + 1, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown, Shift: true})
	if p.scroll != 3 {
		t.Fatalf("shift+wheel with every column shown scrolls rows: %d", p.scroll)
	}
}

// TestDisplayName (#212): a column's header is its field's displayName
// when set; "" blanks it and keeps the column; ${value} is empty in a
// table; widths and the sort caption use the shown header.
func TestDisplayName(t *testing.T) {
	str := func(s string) *string { return &s }
	src := Table{Cols: []Column{{Name: "host_s", Type: frame.String}, {Name: "code", Type: frame.Number}}, Rows: [][]any{{"alpha", 200.0}, {"bravo", 404.0}}}
	pane := func(f *config.Fields) (*Pane, data.Window, string) {
		p := New(config.Pane{Title: "t", Type: "table", Fields: f})
		w := data.PresetWindow("4h", time.Now().UTC())
		p.SetData(w, frames(src), nil)
		out := draw(p, w, 100, 12)
		return p, w, out
	}
	head := func(out string) string { // the header row: the line above the rule
		lines := strings.Split(out, "\n")
		for i, l := range lines {
			if i > 0 && strings.Contains(l, "───") && !strings.Contains(l, "╭") {
				return lines[i-1]
			}
		}
		t.Fatalf("no header row:\n%s", out)
		return ""
	}

	// an override renames its column; the others keep their names
	p, w, out := pane(&config.Fields{Overrides: []config.FieldOverride{{Match: "code", FieldConfig: config.FieldConfig{DisplayName: str("HTTP status (last ${value})")}}}})
	if h := head(out); !strings.Contains(h, "HTTP status (last )") || !strings.Contains(h, "host") || strings.Contains(h, "code") {
		t.Errorf("override header: %q", h)
	}
	if got, want := p.shownW[1], render.Width("HTTP status (last )")+2; got < want {
		t.Errorf("the renamed column is sized by its header: %d < %d", got, want)
	}
	p.Key("o")
	p.Key("o")
	if out = draw(p, w, 100, 12); !strings.Contains(out, "sorted by HTTP status (last )") || !strings.Contains(head(out), "HTTP status (last ) ▼") {
		t.Errorf("the sort shows the shown header:\n%s", out)
	}

	// defaults rename every column
	_, _, out = pane(&config.Fields{Defaults: config.FieldConfig{DisplayName: str("col")}})
	if h := head(out); strings.Count(h, "col") != 2 || strings.Contains(h, "host") {
		t.Errorf("defaults header: %q", h)
	}

	// "" blanks the header; the column and its values stay
	p, w, out = pane(&config.Fields{Overrides: []config.FieldOverride{{Match: "host_s", FieldConfig: config.FieldConfig{DisplayName: str("")}}}})
	if h := head(out); strings.Contains(h, "host") || !strings.Contains(h, "code") {
		t.Errorf("blank header: %q", h)
	}
	if !strings.Contains(out, "alpha") || !slices.Contains(p.names, "host_s") {
		t.Errorf("a blank header keeps its column:\n%s", out)
	}
	p.Key("o")
	if out = draw(p, w, 100, 12); !strings.Contains(out, "sorted by host") {
		t.Errorf("a blank header's sort caption names the column:\n%s", out)
	}
}

// TestPixels (#295): in pixels the meters are one image over the meter
// columns, the values stay text, and a scroll redraws it for the new rows.
func TestPixels(t *testing.T) {
	p, w := fake(40)
	comp := pixels.New(true, 8, 16)
	ctx := widgets.DrawContext{Window: w, Pixels: comp, OnScreen: true, ID: 2}
	out := drawCtx(p, ctx, 120, 20)
	if strings.ContainsAny(out, "█▏▎▍▌▋▊▉") || strings.Contains(out, "··") {
		t.Errorf("pixels draws no text meters:\n%s", out)
	}
	if !strings.Contains(out, "DurationMs") || !strings.Contains(out, "157") {
		t.Errorf("values stay text:\n%s", out)
	}
	p.Key("down")
	if out2 := drawCtx(p, ctx, 120, 20); strings.Contains(out2, "█") || out2 == out {
		t.Errorf("a scroll moves the rows, meters still an image:\n%s", out2)
	}
	// a column resized too narrow for a meter: the value alone, as in blocks
	p.userW = map[string]int{"DurationMs": 8}
	if out := drawCtx(p, ctx, 120, 20); strings.ContainsAny(out, "█▏▎▍▌▋▊▉") || strings.Contains(out, "··") || !strings.Contains(out, "294") {
		t.Errorf("squeezed:\n%s", out)
	}
}

// TestRaster (#295): the image paints the zebra rows (by the first shown
// row's parity), a bar in the gradient from its start, a flat warn bar,
// and a blank row where a row has no value.
func TestRaster(t *testing.T) {
	th := theme.Default
	gr := render.Rect{W: 20, H: 3}
	cells := []meterCell{
		{row: 0, x: 0, w: 20, frac: 0.5, g: th.G},
		{row: 1, x: 0, w: 20, frac: 0.3, g: render.Gradient{render.StatusWarn, render.StatusWarn, render.StatusWarn}},
	}
	at := func(img image.Image, x, y int) render.RGB {
		r, g, b, _ := img.At(x, y).RGBA()
		return render.RGB{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8)}
	}
	zebra := render.Lerp(render.DefaultUI.Bg, render.DefaultUI.Grid, 0.55)
	near := func(a, b render.RGB) bool {
		d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
		return d(a.R, b.R) < 40 && d(a.G, b.G) < 40 && d(a.B, b.B) < 40
	}
	for _, odd := range []bool{false, true} {
		img := raster(render.DefaultUI, gr, cells, odd)(160, 48, 1)
		if b := img.Bounds(); b.Dx() != 160 || b.Dy() != 48 {
			t.Fatalf("size %v", b)
		}
		bg0, bg1 := render.DefaultUI.Bg, zebra
		if odd {
			bg0, bg1 = zebra, render.DefaultUI.Bg
		}
		if got := at(img, 150, 1); got != bg0 {
			t.Errorf("odd %v: row 0 background %v, want %v", odd, got, bg0)
		}
		if got := at(img, 150, 17); got != bg1 {
			t.Errorf("odd %v: row 1 background %v, want %v", odd, got, bg1)
		}
		if got := at(img, 8, 8); !near(got, th.G[0]) {
			t.Errorf("bar start %v, want near %v", got, th.G[0])
		}
		if got := at(img, 140, 8); near(got, th.G[2]) {
			t.Errorf("past a half bar's end: %v", got)
		}
		if got := at(img, 20, 24); !near(got, render.StatusWarn) {
			t.Errorf("a warn bar is flat warn: %v", got)
		}
		if got := at(img, 80, 40); got != bg0 {
			t.Errorf("a row with no value is blank: %v", got)
		}
	}
}
