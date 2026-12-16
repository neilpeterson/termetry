package widgets_test

import (
	"math"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
	"github.com/neilpeterson/termetry/internal/widgets/line"
)

// TestGoldenThresholds: two labeled resources' latency on one chart with an
// SLO: warn draws as a dotted rule with a gutter tag, critical sits above
// the axis (tagged ↑ at the top, the axis not stretched), and the series
// whose last value is at warn takes the warn color in the legend and its
// tag. Every style, pixels included (the rule is text over the image).
func TestGoldenThresholds(t *testing.T) {
	w := data.PresetWindow("4h", now)
	lat := func(base, amp float64) []frame.Frame {
		fs := series(w, "", map[string]func(int) float64{
			"x": func(i int) float64 { return base + amp*math.Sin(float64(i)/5) + float64(i)*4 },
		}, []string{"x"})
		fs[0].Fields[1].Name = "Latency"
		fs[0].Fields[1].Config = frame.FieldConfig{Unit: "MilliSeconds", Aggregation: "avg"}
		return fs
	}
	q := func(r, l string) config.Query {
		return config.Query{Kind: "metrics", Params: []config.Param{{Key: "resource", Value: r}, {Key: config.LabelKey, Value: l}}}
	}
	warn, crit := 400.0, 2000.0
	spec := config.Pane{Title: "latency", Type: "line", Queries: []config.Query{q("<east>", "East"), q("<west>", "West")},
		Fields: &config.Fields{Defaults: config.FieldConfig{Thresholds: &config.Thresholds{Warn: &warn, Critical: &crit}}}}
	for _, st := range []string{"pixels", "blocks"} {
		p, err := line.Type.New(spec)
		if err != nil {
			t.Fatal(err)
		}
		p.SetData(w, append(lat(250, 60), lat(120, 30)...), nil)
		ctx := widgets.DrawContext{Window: w, Theme: theme.ByName("tide"), Hover: -1, Now: now.Add(time.Hour),
			Desc: []connect.Description{{Name: "east", Caption: "Latency (avg)"}, {Name: "west", Caption: "Latency (avg)"}}}
		if st == "pixels" {
			ctx.Pixels, ctx.OnScreen = pixels.New(true, 8, 16), true
		}
		c := render.NewCanvas(100, 22, render.DefaultUI)
		p.Draw(c, render.Rect{W: 100, H: 22}, ctx)
		golden(t, "line-thresholds-"+st, c.String())
	}
}
