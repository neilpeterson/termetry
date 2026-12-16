package line

import (
	"math"
	"os"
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

// now is a fixed clock, and TestMain fixes the time zone, so the axis labels
// are the same on every run (the 4h window ends at 3 PM UTC: 12 PM to 2 PM).
var now = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func fake(split bool, agg string) (*Pane, data.Window) {
	splitBy := ""
	if split {
		splitBy = "GatewayResponseCodeCategory"
	}
	p := New(config.Pane{Title: "apim", Type: "line"})
	w := data.PresetWindow("4h", now)
	v, e := make([]float64, 48), make([]float64, 48)
	for i := range v {
		v[i] = 150000 + 30000*math.Sin(float64(i)/4)
		e[i] = 9000 + 6000*math.Sin(float64(i)/2)
	}
	dims := map[string][]float64{"total": v}
	if split {
		dims = map[string][]float64{"2xx": v, "4xx": e}
	}
	fs := frames(w, dims, splitBy)
	for i := range fs[0].Fields {
		if agg != "" {
			fs[0].Fields[i].Config.Aggregation = agg
		}
	}
	p.SetData(w, fs, nil)
	return p, w
}

// frames is a metrics connection's answer: a time field and one number
// field per key, labeled with the split's value.
func frames(w data.Window, dims map[string][]float64, split string) []frame.Frame {
	f := frame.Frame{Meta: frame.Meta{Type: frame.Series, Fetched: now, Grain: w.Grain}}
	n := 0
	for _, v := range dims {
		n = len(v)
	}
	times := make([]any, n)
	for i := range times {
		times[i] = w.Start.Add(time.Duration(i) * w.Grain)
	}
	f.Fields = append(f.Fields, frame.Field{Name: "time", Type: frame.Time, Values: times})
	for k, v := range dims {
		vals := make([]any, len(v))
		for i, x := range v {
			vals[i] = x
		}
		fl := frame.Field{Name: "Requests", Type: frame.Number, Values: vals, Config: frame.FieldConfig{Unit: "Count", Aggregation: "sum"}}
		if split != "" {
			fl.Labels = map[string]string{split: k}
		}
		f.Fields = append(f.Fields, fl)
	}
	return []frame.Frame{f}
}

func draw(p *Pane, ctx widgets.DrawContext) string {
	c := render.NewCanvas(90, 20, render.DefaultUI)
	if ctx.Theme.Name == "" {
		ctx.Theme = theme.Default
	}
	if ctx.Now.IsZero() {
		ctx.Now = now.Add(time.Hour)
	}
	if ctx.Desc == nil {
		ctx.Desc = []connect.Description{{Name: "apim", Caption: "Requests (sum) by GatewayResponseCodeCategory", From: "Azure Monitor"}}
	}
	p.Draw(c, render.Rect{W: 90, H: 20}, ctx)
	return c.Plain()
}

// TestTitle: the title names the pane and source, not a chart style (#154).
func TestTitle(t *testing.T) {
	p, w := fake(true, "")
	out := draw(p, widgets.DrawContext{Window: w, Hover: -1})
	for _, s := range []string{"╭─ apim · apim ", "Requests (sum) by GatewayResponseCodeCategory", "2xx", "4xx", "peak", "12 PM", "2 PM", "UTC+00:00"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q\n%s", s, out)
		}
	}
	for _, s := range []string{"blocks", "pixels"} {
		if strings.Contains(out, s) {
			t.Errorf("the title names a style %q\n%s", s, out)
		}
	}
}

func TestHoverAndZoomPreview(t *testing.T) {
	p, w := fake(false, "")
	out := draw(p, widgets.DrawContext{Window: w, Hover: 0.5, Inspect: true})
	if !strings.Contains(out, "per 5m") {
		t.Errorf("tooltip missing\n%s", out)
	}
	if p.Graph().Empty() {
		t.Error("graph rect not recorded")
	}
	tm, ok := p.TimeAt(0.5)
	z := data.ZoomWindow(tm, tm.Add(time.Hour))
	out = draw(p, widgets.DrawContext{Window: z, Parent: &w, Hover: -1})
	if !ok || strings.Contains(out, "loading") || !strings.Contains(out, "Requests") {
		t.Errorf("zoom preview should slice the parent's data\n%s", out)
	}
}

func TestStates(t *testing.T) {
	p := New(config.Pane{Title: "fd", Type: "line"})
	w := data.PresetWindow("1h", now)
	if out := draw(p, widgets.DrawContext{Window: w, Hover: -1}); !strings.Contains(out, "loading 1h from Azure Monitor") {
		t.Error(out)
	}
	p.SetData(w, nil, errString("no read access to apim"))
	if out := draw(p, widgets.DrawContext{Window: w, Hover: -1}); !strings.Contains(out, "error: no read access to apim") {
		t.Error(out)
	}
	if out := draw(p, widgets.DrawContext{Window: w, Hover: -1, Placeholder: "<subscription-id>"}); !strings.Contains(out, "fill in this pane's <subscription-id> in the dashboard file") {
		t.Error(out)
	}
	rej := errString("this line pane can't show this data: it isn't a time series")
	if out := draw(p, widgets.DrawContext{Window: w, Hover: -1, Rejected: rej}); !strings.Contains(out, string(rej)) || strings.Contains(out, "error:") {
		t.Error(out)
	}
	q, w2 := fake(false, "")
	q.SetData(w2, nil, &data.Delayed{Wait: time.Minute})
	if out := draw(q, widgets.DrawContext{Window: w2, Hover: -1}); !strings.Contains(out, "refresh delayed") || strings.Contains(out, "loading") {
		t.Errorf("throttle should keep data\n%s", out)
	}
}

func TestScale(t *testing.T) {
	if s := scale("sum", render.UnitCount, 100, 950); s.Lo != 0 || s.Top < 950 {
		t.Errorf("sum: %+v", s)
	}
	if s := scale("avg", render.UnitMs, 180, 220); s.Lo == 0 || s.Lo > 180 || s.Top < 220 {
		t.Errorf("avg ms should fit the data: %+v", s)
	}
	if s := scale("avg", render.UnitPercent, 97, 99.9); s.Top > 100 || s.Lo < 0 {
		t.Errorf("percent bounds: %+v", s)
	}
}

// TestValueLines: a value split draws one line per value in the pane's
// theme, largest first and filled, with values past MaxValues summed into
// "other".
func TestValueLines(t *testing.T) {
	dims := map[string][]float64{}
	for i, k := range []string{"eastus", "westus", "northeurope", "japaneast", "brazilsouth", "uksouth", "none"} {
		dims[k] = []float64{float64(100 - i*10), float64(100 - i*10)}
	}
	s := Series{Grain: time.Minute, Dims: dims, ByValue: true}
	ls := valueLines(s, theme.Default, &widgets.Colors{})
	if len(ls) != MaxValues+1 || ls[0].Key != "eastus" || !ls[0].Fill || ls[1].Fill || ls[MaxValues].Key != OtherKey {
		t.Fatalf("lines: %+v", ls)
	}
	if got := ls[MaxValues].Vals[0]; got != 50+40 {
		t.Errorf("other sums the rest: %v", got)
	}
	if ls[0].G != render.Flat(widgets.Palette[0]) || ls[1].G != render.Flat(widgets.Palette[1]) {
		t.Error("colors come from the shared palette, largest first (#111)")
	}
	other := theme.Named[1]
	if valueLines(s, other, &widgets.Colors{})[2].G != ls[2].G {
		t.Error("the palette is the same in every theme")
	}
	seen := map[render.RGB]bool{}
	for _, l := range ls[:MaxValues] {
		if seen[l.G.At(0.15)] {
			t.Errorf("two series share a color: %v", l.G.At(0.15))
		}
		seen[l.G.At(0.15)] = true
	}
	if len(valueLines(Series{Dims: map[string][]float64{"Pass": {1}}, ByValue: true}, theme.Default, &widgets.Colors{})) != 1 {
		t.Error("a single value is one line")
	}

	p, w := fake(false, "sum")
	p.SetData(w, frames(w, map[string][]float64{"eastus": {5, 6, 7}, "westus": {1, 2, 3}}, "Location"), nil)
	out := draw(p, widgets.DrawContext{Window: w})
	if !strings.Contains(out, "eastus") || !strings.Contains(out, "westus") || strings.Contains(out, "None") {
		t.Errorf("legend names the values:\n%s", out)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// TestFieldSettings: fields set the unit and how a split is keyed, over
// what the data suggests.
func TestFieldSettings(t *testing.T) {
	w := data.PresetWindow("1h", now)
	status := frames(w, map[string][]float64{"2xx": {5, 6}, "4xx": {1, 2}}, "code")
	values := frames(w, map[string][]float64{"200": {5, 6}, "404": {1, 2}}, "code")
	cases := []struct {
		f       *config.Fields
		fs      []frame.Frame
		byValue bool
		unit    string
	}{
		{nil, status, false, "Count"},
		{nil, values, true, "Count"},
		{&config.Fields{Defaults: config.FieldConfig{Unit: "ms"}}, status, false, "ms"},
		{&config.Fields{Overrides: []config.FieldOverride{{Match: "Requests", FieldConfig: config.FieldConfig{Display: "text"}}}}, status, true, "Count"},
		{&config.Fields{Overrides: []config.FieldOverride{{Match: "Requests", FieldConfig: config.FieldConfig{Mapping: "http-status"}}}}, values, false, "Count"},
		{&config.Fields{Overrides: []config.FieldOverride{{Match: "Other", FieldConfig: config.FieldConfig{Display: "text"}}}}, status, false, "Count"},
	}
	for i, c := range cases {
		s := toSeries(c.fs[0], c.f)
		if s.ByValue != c.byValue || s.Unit != c.unit || !s.Split {
			t.Errorf("%d: by value %v unit %q, want %v %q", i, s.ByValue, s.Unit, c.byValue, c.unit)
		}
	}
	if s := toSeries(values[0], cases[4].f); s.Dims["2xx"] == nil || s.Dims["4xx"] == nil {
		t.Errorf("http-status keys codes by class: %v", s.Dims)
	}
}

// TestSeveralQueries: every series from every query is drawn, labeled
// with its field name, padded onto one grid (not cut to the shortest).
func TestSeveralQueries(t *testing.T) {
	w := data.PresetWindow("1h", now)
	a := frames(w, map[string][]float64{"x": {5, 6, 7}}, "")
	b := frames(w, map[string][]float64{"x": {1, 2}}, "")
	b[0].Fields[1].Name = "Errors"
	p := New(config.Pane{Title: "both", Type: "line"})
	p.SetData(w, append(a, b...), nil)
	s, _, _ := p.series(widgets.DrawContext{Window: w})
	if s.N() != 3 || len(s.Dims) != 2 || s.Labels["1:total"] != "Requests" || s.Labels["2:total"] != "Errors" || s.Dims["2:total"][2] != 0 {
		t.Fatalf("%+v", s)
	}
	out := draw(p, widgets.DrawContext{Window: w, Hover: -1, Desc: []connect.Description{{Name: "apim", Caption: "Requests (sum)"}, {Name: "apim", Caption: "Errors (sum)"}}})
	if !strings.Contains(out, "Requests") || !strings.Contains(out, "Errors") || !strings.Contains(out, "Requests (sum) · Errors (sum)") {
		t.Errorf("legend and caption name both:\n%s", out)
	}
}
