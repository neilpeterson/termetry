package table

import (
	"flag"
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
)

var update = flag.Bool("update", false, "rewrite testdata/golden")

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

// gnow is a fixed clock; TestMain fixes the time zone.
var gnow = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

// golden compares out, colors included, with testdata/golden/<name>.ansi
// (go test ./internal/widgets/table -update rewrites it).
func golden(t *testing.T, name, out string) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "golden", name+".ansi")
	if *update {
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if out != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s: the render changed (go test ./internal/widgets/table -update rewrites it)\n%s", name, ansi.ReplaceAllString(out, ""))
	}
}

// TestGoldenNoFields: a table with no field settings renders byte for byte
// as it did before #38 (testdata/golden/table-plain.ansi was written before
// columns formatted through the field settings). It covers every column
// kind: time, text, status, duration and plain numbers, including large,
// fractional and numeric-string values.
func TestGoldenNoFields(t *testing.T) {
	w := data.PresetWindow("4h", gnow)
	codes := []float64{200, 200, 201, 404, 200, 500, 200, 304, 429, 200}
	paths := []string{"/orders/v1/orders?page=2", "/catalog/items/8812", "/auth/token", "/health"}
	var ts, urls, cs, ds, bs, rs, ns []any
	for i := range 30 {
		ts = append(ts, gnow.Add(-time.Duration(i*7)*time.Second))
		urls = append(urls, "https://example.azure-api.net"+paths[i%len(paths)])
		cs = append(cs, codes[i%len(codes)])
		var d any = float64(20 + (i*137)%900)
		if i%7 == 3 {
			d = nil
		}
		ds = append(ds, d)
		bs = append(bs, float64(i)*1234.5)
		rs = append(rs, float64(i%5)/7)
		ns = append(ns, []string{"12", "n/a", "3.25", ""}[i%4])
	}
	f := []frame.Frame{{Meta: frame.Meta{Fetched: gnow}, Fields: []frame.Field{
		{Name: "TimeGenerated", Type: frame.Time, Values: ts},
		{Name: "url_s", Type: frame.String, Values: urls},
		{Name: "responseCode_d", Type: frame.Number, Values: cs},
		{Name: "DurationMs", Type: frame.Number, Values: ds},
		{Name: "bytes", Type: frame.Number, Values: bs},
		{Name: "ratio", Type: frame.Number, Values: rs},
		{Name: "note_s", Type: frame.String, Values: ns},
	}}}
	p := New(config.Pane{Title: "requests", Type: "table"})
	p.SetData(w, f, nil)
	c := render.NewCanvas(140, 20, render.DefaultUI)
	p.Draw(c, render.Rect{W: 140, H: 20}, widgets.DrawContext{Window: w, Theme: theme.ByName("ember"), Hover: -1, Now: gnow.Add(time.Hour),
		Desc: []connect.Description{{Name: "apim", Caption: "logs · AzureDiagnostics", From: "Log Analytics"}}})
	golden(t, "table-plain", c.String())
}
