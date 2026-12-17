package widgets_test

import (
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
	"github.com/neilpeterson/termetry/internal/widgets/bar"
	"github.com/neilpeterson/termetry/internal/widgets/line"
	"github.com/neilpeterson/termetry/internal/widgets/table"
)

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

var update = flag.Bool("update", false, "rewrite testdata/golden")

// now is a fixed clock; TestMain fixes the time zone.
var now = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

// golden compares out, colors included, with testdata/golden/<name>.ansi
// (go test ./internal/widgets -update rewrites it).
func golden(t *testing.T, name, out string) {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "golden", name+".ansi")
	if *update {
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := out; got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s: the render changed (go test ./internal/widgets -update rewrites it)\n%s", name, ansi.ReplaceAllString(got, ""))
	}
}

// series is a metrics answer: a time field, then one number field per
// split value (or one total).
func series(w data.Window, split string, vals map[string]func(i int) float64, keys []string) []frame.Frame {
	f := frame.Frame{Meta: frame.Meta{Type: frame.Series, Fetched: now, Grain: w.Grain}}
	n := int(w.End.Sub(w.Start) / w.Grain)
	times := make([]any, n)
	for i := range times {
		times[i] = w.Start.Add(time.Duration(i) * w.Grain)
	}
	f.Fields = append(f.Fields, frame.Field{Name: "time", Type: frame.Time, Values: times})
	for _, k := range keys {
		vs := make([]any, n)
		for i := range vs {
			vs[i] = vals[k](i)
		}
		fl := frame.Field{Name: "Requests", Type: frame.Number, Values: vs, Config: frame.FieldConfig{Unit: "Count", Aggregation: "sum"}}
		if split != "" {
			fl.Labels = map[string]string{split: k}
		}
		f.Fields = append(f.Fields, fl)
	}
	return []frame.Frame{f}
}

// TestGoldenNoNewKeys: panes whose files have none of the #65 field keys
// (decimals, min, max, ratio, thresholds) render byte for byte as they did
// before those keys existed: a status split, a value split past the
// palette's five lines, and a table, in every text style. (The table's
// bytes column sets unit: bytes, which tables honor since #38.)
func TestGoldenNoNewKeys(t *testing.T) {
	w := data.PresetWindow("4h", now)
	status := series(w, "GatewayResponseCodeCategory", map[string]func(int) float64{
		"2xx": func(i int) float64 { return 150000 + 30000*math.Sin(float64(i)/4) },
		"4xx": func(i int) float64 { return 9000 + 6000*math.Sin(float64(i)/2) },
		"5xx": func(i int) float64 { return 2000 + 1500*math.Cos(float64(i)/3) },
	}, []string{"2xx", "4xx", "5xx"})
	regions := map[string]func(int) float64{}
	var keys []string
	for j, r := range []string{"East US", "West US", "North Europe", "West Europe", "Japan East", "Brazil South", "Australia East"} {
		regions[r] = func(i int) float64 { return float64(7-j)*1000 + 400*math.Sin(float64(i+j)/3) }
		keys = append(keys, r)
	}
	value := series(w, "Location", regions, keys)
	ctx := func(style string, th theme.Theme, caption string) widgets.DrawContext {
		return widgets.DrawContext{Window: w, Theme: th, Hover: -1, Now: now.Add(time.Hour),
			Desc: []connect.Description{{Name: "apim", Caption: caption, From: "Azure Monitor"}}}
	}
	for _, st := range []string{"blocks"} { // pixels needs a compositor; its goldens are below
		for _, tc := range []struct {
			name string
			fs   []frame.Frame
			th   theme.Theme
		}{{"status", status, theme.ByName("ember")}, {"value", value, theme.ByName("copper")}} {
			p, err := line.Type.New(config.Pane{Title: tc.name, Type: "line"})
			if err != nil {
				t.Fatal(err)
			}
			p.SetData(w, tc.fs, nil)
			c := render.NewCanvas(100, 22, render.DefaultUI)
			p.Draw(c, render.Rect{W: 100, H: 22}, ctx(st, tc.th, "Requests (sum)"))
			golden(t, fmt.Sprintf("line-%s-%s", tc.name, st), c.String())
		}
	}

	codes := []float64{200, 200, 201, 404, 200, 500, 200, 304, 429, 200}
	paths := []string{"/orders/v1/orders?page=2", "/catalog/items/8812", "/auth/token", "/health"}
	var ts, urls, cs, ds, bs []any
	for i := range 30 {
		ts = append(ts, now.Add(-time.Duration(i*7)*time.Second))
		urls = append(urls, "https://example.azure-api.net"+paths[i%len(paths)])
		cs = append(cs, codes[i%len(codes)])
		var d any = float64(20 + (i*137)%900)
		if i%7 == 3 {
			d = nil
		}
		ds = append(ds, d)
		bs = append(bs, float64(i)*1234.5)
	}
	tf := []frame.Frame{{Meta: frame.Meta{Type: frame.Table, Fetched: now}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time, Values: ts},
		{Name: "url_s", Type: frame.String, Values: urls},
		{Name: "responseCode_d", Type: frame.Number, Values: cs},
		{Name: "DurationMs", Type: frame.Number, Values: ds},
		{Name: "bytes", Type: frame.Number, Values: bs},
	}}}
	p, err := table.Type.New(config.Pane{Title: "requests", Type: "table", Fields: &config.Fields{
		Overrides: []config.FieldOverride{{Match: "bytes", FieldConfig: config.FieldConfig{Unit: "bytes", Display: "meter"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	p.SetData(w, tf, nil)
	c := render.NewCanvas(120, 20, render.DefaultUI)
	tctx := ctx("", theme.ByName("tide"), "logs · AzureDiagnostics")
	p.Draw(c, render.Rect{W: 120, H: 20}, tctx)
	golden(t, "table", c.String())
}

// TestGoldenStackedBar (#386): a stacked bar in text, by status class
// (class colors, class order), segment values inside the segments that fit,
// totals on the right and the legend under the bars.
func TestGoldenStackedBar(t *testing.T) {
	w := data.PresetWindow("4h", now)
	u := frame.Field{Name: "Url", Type: frame.String}
	s := frame.Field{Name: "ResultCodeCategory", Type: frame.String}
	n := frame.Field{Name: "count_", Type: frame.Number}
	for _, r := range []struct {
		u, s string
		v    float64
	}{
		{"/api/orders", "2xx", 12040}, {"/api/orders", "4xx", 1210}, {"/api/orders", "5xx", 380},
		{"/api/products", "2xx", 17300}, {"/api/products", "3xx", 820}, {"/api/products", "4xx", 430},
		{"/api/users", "2xx", 8600}, {"/api/users", "4xx", 2100},
		{"/health", "2xx", 5000},
	} {
		u.Values, s.Values, n.Values = append(u.Values, r.u), append(s.Values, r.s), append(n.Values, r.v)
	}
	fs := []frame.Frame{{Meta: frame.Meta{Type: frame.Table, Fetched: now}, Fields: []frame.Field{u, s, n}}}
	for _, mode := range []string{"normal", "percent"} {
		p, err := bar.Type.New(config.Pane{Title: "requests by url", Type: "bar", Options: map[string]any{"stack": mode}})
		if err != nil {
			t.Fatal(err)
		}
		p.SetData(w, fs, nil)
		c := render.NewCanvas(80, 14, render.DefaultUI)
		p.Draw(c, render.Rect{W: 80, H: 14}, widgets.DrawContext{Window: w, Theme: theme.Default, Hover: -1, Now: now.Add(time.Hour),
			Desc: []connect.Description{{Name: "app-insights", Caption: "logs · AppRequests"}}})
		golden(t, "bar-stacked-"+mode, c.String())
	}
}
