package line

import (
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

func fp(v float64) *float64 { return &v }

// query is a metrics query with an optional label.
func query(resource, label string) config.Query {
	q := config.Query{Kind: "metrics", Params: []config.Param{{Key: "resource", Value: resource}}}
	if label != "" {
		q.Params = append(q.Params, config.Param{Key: config.LabelKey, Value: label})
	}
	return q
}

func agg(fs []frame.Frame, a, unit string) []frame.Frame {
	for i := range fs[0].Fields {
		if fs[0].Fields[i].Type == frame.Number {
			fs[0].Fields[i].Config.Aggregation, fs[0].Fields[i].Config.Unit = a, unit
		}
	}
	return fs
}

// shift moves a frame's time field later by n buckets.
func shift(fs []frame.Frame, n int, g time.Duration) []frame.Frame {
	for i, v := range fs[0].Fields[0].Values {
		fs[0].Fields[0].Values[i] = v.(time.Time).Add(time.Duration(n) * g)
	}
	return fs
}

// TestCombineGrid: series share one grid from the earliest start to the
// latest end; uncovered buckets are 0 for sum and count and carry the
// nearest value otherwise; each keeps its own aggregation.
func TestCombineGrid(t *testing.T) {
	w := data.PresetWindow("1h", now)
	a := agg(frames(w, map[string][]float64{"x": {1, 2, 3}}, ""), "sum", "Count")
	b := shift(agg(frames(w, map[string][]float64{"x": {10, 20, 30}}, ""), "avg", "ms"), 2, w.Grain)
	p := New(config.Pane{Type: "line", Queries: []config.Query{query("a", "A"), query("b", "B")}})
	p.SetData(w, append(a, b...), nil)
	s, _, _ := p.series(widgets.DrawContext{Window: w})
	if s.N() != 5 || !s.Start.Equal(w.Start) {
		t.Fatalf("grid %d from %v", s.N(), s.Start)
	}
	if got := s.Dims["1:total"]; got[3] != 0 || got[4] != 0 || got[2] != 3 {
		t.Errorf("sum pads with 0: %v", got)
	}
	if got := s.Dims["2:total"]; got[0] != 10 || got[1] != 10 || got[4] != 30 {
		t.Errorf("avg carries its nearest value: %v", got)
	}
	if s.AggOf("1:total") != "sum" || s.AggOf("2:total") != "avg" || s.Labels["1:total"] != "A" || s.Labels["2:total"] != "B" {
		t.Errorf("own aggregation and label: %+v", s)
	}
	// mixed units: one axis, labeled with the first series' unit
	if s.Unit != "Count" {
		t.Errorf("unit %q", s.Unit)
	}
	p = New(config.Pane{Type: "line", Queries: []config.Query{query("b", ""), query("a", "")}})
	p.SetData(w, append(b, a...), nil)
	if s, _, _ := p.series(widgets.DrawContext{Window: w}); s.Unit != "ms" {
		t.Errorf("first series' unit: %q", s.Unit)
	}
	out := draw(p, widgets.DrawContext{Window: w, Hover: -1})
	if !strings.Contains(out, " ms") {
		t.Errorf("axis labeled in ms:\n%s", out)
	}
}

// TestCollisions: without a label, colliding names get the query's short
// name, then #2; labels name series, with a split "<label> · <value>".
func TestCollisions(t *testing.T) {
	w := data.PresetWindow("1h", now)
	one := func() []frame.Frame { return frames(w, map[string][]float64{"x": {1, 2}}, "") }
	p := New(config.Pane{Type: "line", Queries: []config.Query{query("a", ""), query("b", ""), query("c", "")}})
	p.SetData(w, append(append(one(), one()...), one()...), nil)
	s, _, _ := p.series(widgets.DrawContext{Window: w, Desc: []connect.Description{{Name: "apim-east"}, {Name: "apim-west"}, {Name: "apim-west"}}})
	if s.Labels["1:total"] != "Requests · apim-east" || s.Labels["2:total"] != "Requests · apim-west" || s.Labels["3:total"] != "Requests · apim-west #2" {
		t.Errorf("collisions: %v", s.Labels)
	}

	split := frames(w, map[string][]float64{"eastus": {5, 6}, "westus": {1, 2}}, "Location")
	p = New(config.Pane{Type: "line", Queries: []config.Query{query("a", "Prod"), query("b", "")}})
	p.SetData(w, append(split, one()...), nil)
	s, _, _ = p.series(widgets.DrawContext{Window: w, Desc: []connect.Description{{Name: "a"}, {Name: "b"}}})
	if s.Labels["1:eastus"] != "Prod · eastus" || s.Labels["1:westus"] != "Prod · westus" || s.Labels["2:total"] != "Requests" {
		t.Errorf("labels: %v", s.Labels)
	}

	// one query with a label
	p = New(config.Pane{Type: "line", Query: ptr(query("a", "Gateway"))})
	p.SetData(w, one(), nil)
	out := draw(p, widgets.DrawContext{Window: w, Hover: -1})
	if !strings.Contains(out, "━━ Gateway") {
		t.Errorf("a single labeled query:\n%s", out)
	}
}

func ptr[T any](v T) *T { return &v }

// TestOtherPerQuery: "other" merges only within one query's split; a
// status split keeps its colors when it is the only split.
func TestOtherPerQuery(t *testing.T) {
	w := data.PresetWindow("1h", now)
	regions := func() []frame.Frame {
		dims := map[string][]float64{}
		for i, r := range []string{"a", "b", "c", "d", "e", "f", "g"} {
			dims[r] = []float64{float64(10 - i), 1}
		}
		return frames(w, dims, "Location")
	}
	p := New(config.Pane{Type: "line", Queries: []config.Query{query("x", "X"), query("y", "Y")}})
	p.SetData(w, append(regions(), regions()...), nil)
	s, _, _ := p.series(widgets.DrawContext{Window: w})
	if len(s.Dims) != 2*(MaxValues+1) || !s.Others["1:"+OtherKey] || !s.Others["2:"+OtherKey] || s.Labels["2:"+OtherKey] != "Y · other" {
		t.Fatalf("each query merges its own rest: %v", s.Labels)
	}
	if got := s.Dims["1:"+OtherKey][0]; got != 5+4 {
		t.Errorf("other sums f and g: %v", got)
	}
	ls := combinedLines(s, theme.Default, &widgets.Colors{})
	if len(ls) != len(s.Dims) || !ls[0].Fill || !s.Others[ls[len(ls)-1].Key] {
		t.Errorf("value lines then others: %+v", ls)
	}

	status := frames(w, map[string][]float64{"2xx": {5, 6}, "5xx": {1, 2}}, "code")
	p = New(config.Pane{Type: "line", Queries: []config.Query{query("x", ""), query("y", "")}})
	p.SetData(w, append(status, agg(frames(w, map[string][]float64{"x": {1, 2}}, ""), "avg", "ms")...), nil)
	s, _, _ = p.series(widgets.DrawContext{Window: w})
	ls = combinedLines(s, theme.Default, &widgets.Colors{})
	if ls[0].Key != "1:2xx" || ls[0].G != render.Flat(render.StatusOK) || !ls[0].Fill || ls[1].G != render.Flat(render.StatusError) || !ls[1].Error || ls[2].G != render.Flat(widgets.Palette[0]) {
		t.Errorf("a lone status split keeps its colors: %+v", ls)
	}
	p.SetData(w, append(frames(w, map[string][]float64{"2xx": {5, 6}}, "code"), regions()...), nil)
	if s, _, _ = p.series(widgets.DrawContext{Window: w}); len(s.Status) != 0 {
		t.Errorf("two splits: palette colors for all: %v", s.Status)
	}
}

// thresholdPane is a latency chart (avg ms, about 300–700) with warn at
// 500 and critical at crit.
func thresholdPane(crit float64) (*Pane, data.Window) {
	w := data.PresetWindow("4h", now)
	v := make([]float64, 48)
	for i := range v {
		v[i] = 300 + float64(i)*9
	}
	fs := agg(frames(w, map[string][]float64{"x": v}, ""), "avg", "ms")
	p := New(config.Pane{Title: "latency", Type: "line", Fields: &config.Fields{
		Defaults: config.FieldConfig{Thresholds: &config.Thresholds{Warn: fp(500), Critical: fp(crit)}}}})
	p.SetData(w, fs, nil)
	return p, w
}

// TestThresholds: warn and critical draw as dotted rules with gutter tags;
// they never stretch the axis; one above it is tagged at the top with ↑;
// the last value at a level takes its color in the legend and its tag.
func TestThresholds(t *testing.T) {
	plain := func(p *Pane, w data.Window, style string) (*render.Canvas, string) {
		c := render.NewCanvas(90, 20, render.DefaultUI)
		p.Draw(c, render.Rect{W: 90, H: 20}, widgets.DrawContext{Window: w, Theme: theme.Default, Hover: -1, Now: now.Add(time.Hour),
			Desc: []connect.Description{{Name: "apim", Caption: "Latency (avg)"}}})
		return c, c.Plain()
	}
	p, w := thresholdPane(5000)
	np := New(config.Pane{Title: "latency", Type: "line"})
	np.SetData(w, p.results[w.Key].Frames, nil)
	for _, st := range []string{"blocks"} {
		c, out := plain(p, w, st)
		_, base := plain(np, w, st)
		if axis(out) != axis(base) {
			t.Errorf("%s: thresholds stretched the axis:\n%s\n%s", st, axis(out), axis(base))
		}
		if !strings.Contains(out, "↑5 s") || !strings.Contains(out, "500 ms") {
			t.Errorf("%s: tags:\n%s", st, out)
		}
		// the rule: a row of single left braille dots in the dimmed warn color
		dim := render.Lerp(render.DefaultUI.Bg, render.StatusWarn, 0.5)
		n := 0
		for y := 0; y < c.H; y++ {
			for x := 0; x < c.W; x++ {
				if cl := c.At(x, y); cl.FG == dim && cl.Ch >= 0x2800 && cl.Ch <= 0x28ff {
					n++
				}
			}
		}
		if n < 20 {
			t.Errorf("%s: %d rule cells", st, n)
		}
		// the last value (723 ms) is at warn: the legend value and tag
		if !hasColor(c, "723 ms", render.StatusWarn) {
			t.Errorf("%s: the last value takes the warn color", st)
		}
	}
	p, w = thresholdPane(600)
	c, _ := plain(p, w, "braille")
	if !hasColor(c, "723 ms", render.StatusError) {
		t.Error("critical wins")
	}
	if rs := thresholdRules(Series{Conf: map[string]config.FieldConfig{"a": {Thresholds: &config.Thresholds{Warn: fp(5), Critical: fp(9)}},
		"b": {Thresholds: &config.Thresholds{Warn: fp(9)}}}}, []chart.Line{{Key: "a"}, {Key: "b"}}, "", -1, render.DefaultUI); len(rs) != 2 ||
		rs[1].Color != render.Lerp(render.DefaultUI.Bg, render.StatusError, 0.5) {
		t.Errorf("deduplicated by value, critical wins: %+v", rs)
	}
}

// axis is the y-axis label column of a drawing.
func axis(out string) string {
	var b strings.Builder
	for _, l := range strings.Split(out, "\n") {
		r := []rune(l)
		b.WriteString(string(r[:min(len(r), 10)]) + "\n")
	}
	return b.String()
}

// hasColor reports whether text s is drawn somewhere in color col.
func hasColor(c *render.Canvas, s string, col render.RGB) bool {
	rs := []rune(s)
	for y := 0; y < c.H; y++ {
		for x := 0; x+len(rs) <= c.W; x++ {
			ok := true
			for i, r := range rs {
				if cl := c.At(x+i, y); cl.Ch != r || cl.FG != col {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}
