package bar

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// tenants is summarize count() by Tenant, Environment.
func tenants() []frame.Frame {
	rows := []struct {
		t, e string
		v    float64
	}{
		{"contoso", "Production", 60}, {"contoso", "Non-prod", 30},
		{"fabrikam", "Production", 20}, {"fabrikam", "Non-prod", 25},
		{"tailspin", "Production", 8},
	}
	t := frame.Field{Name: "Tenant", Type: frame.String}
	e := frame.Field{Name: "Environment", Type: frame.String}
	n := frame.Field{Name: "count_", Type: frame.Number}
	for _, r := range rows {
		t.Values, e.Values, n.Values = append(t.Values, r.t), append(e.Values, r.e), append(n.Values, r.v)
	}
	return []frame.Frame{{Meta: frame.Meta{Type: frame.Table, Fetched: now}, Fields: []frame.Field{t, e, n}}}
}

func stacked(t *testing.T, mode string) *Pane {
	return newPane(t, config.Pane{Title: "resources", Options: map[string]any{"stack": mode}})
}

func TestStackOption(t *testing.T) {
	if (&Options{Stack: "grouped"}).Check() == nil {
		t.Error("stack grouped accepted")
	}
	for _, s := range []string{"", "none", "normal", "percent"} {
		if err := (&Options{Stack: s}).Check(); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
}

// TestStackedDraw: one bar per tenant, largest total first, the total on
// the right, segments in palette colors by series (largest series first),
// the segment values inside the segments that fit, and the legend under
// the bars.
func TestStackedDraw(t *testing.T) {
	p := stacked(t, "normal")
	cv := draw(p, tenants(), 70, 14, ctx(theme.Default))
	text := cv.Plain()
	ic, ifa, it := strings.Index(text, "contoso"), strings.Index(text, "fabrikam"), strings.Index(text, "tailspin")
	if ic < 0 || ic > ifa || ifa > it {
		t.Fatalf("order by total:\n%s", text)
	}
	y := rowOf(t, cv, "contoso")
	l := lines(cv)[y]
	if !strings.Contains(l, "90") || !strings.Contains(l, "60") || !strings.Contains(l, "30") {
		t.Errorf("total and segment values: %q", l)
	}
	// segment colors: Production (88) then Non-prod (55), palette order
	var cols []render.RGB
	for x := 0; x < cv.W; x++ {
		if c := cv.At(x, y); c.Ch == '█' && (len(cols) == 0 || cols[len(cols)-1] != c.FG) {
			cols = append(cols, c.FG)
		}
	}
	if len(cols) != 2 || cols[0] != widgets.Palette[0] || cols[1] != widgets.Palette[1] {
		t.Errorf("segment colors %v", cols)
	}
	// a segment value is dark on its segment's color
	x := len([]rune(l[:strings.Index(l, "60")]))
	if c := cv.At(x, y); c.FG != render.DefaultUI.Bg || c.BG != widgets.Palette[0] {
		t.Errorf("segment value cell %+v", c)
	}
	ly := rowOf(t, cv, "Production")
	if ly <= rowOf(t, cv, "tailspin") || !strings.Contains(lines(cv)[ly], "■ Non-prod") {
		t.Errorf("legend under the bars: %q", lines(cv)[ly])
	}
}

// TestStackedPercent: every bar fills the track and segments show shares;
// the total stays on the right.
func TestStackedPercent(t *testing.T) {
	p := stacked(t, "percent")
	cv := draw(p, tenants(), 70, 14, ctx(theme.Default))
	fl, tl := lines(cv)[rowOf(t, cv, "fabrikam")], lines(cv)[rowOf(t, cv, "tailspin")]
	if !strings.Contains(fl, "44%") || !strings.Contains(fl, "56%") || !strings.Contains(fl, "45") {
		t.Errorf("shares and total: %q", fl)
	}
	if strings.Count(fl, "·") != 0 || strings.Count(tl, "·") != 0 {
		t.Errorf("percent bars fill the track:\n%s", cv.Plain())
	}
}

// TestStackedSplitCell: a cell shared by two segments is an eighth block in
// the first's color over the second's.
func TestStackedSplitCell(t *testing.T) {
	cv := render.NewCanvas(10, 1, render.DefaultUI)
	looks := []render.Gradient{render.Flat(widgets.Palette[0]), render.Flat(widgets.Palette[1])}
	stackMeter(cv, 0, 0, 10, []float64{0, 0.25, 0.8}, looks)
	if c := cv.At(2, 0); c.Ch != '▌' || c.FG != widgets.Palette[0] || c.BG != widgets.Palette[1] {
		t.Errorf("split cell %+v", c)
	}
	if c := cv.At(8, 0); c.Ch != '·' {
		t.Errorf("past the end: %+v", c)
	}
}

// TestStackedNegative: a negative value is refused in the pane.
func TestStackedNegative(t *testing.T) {
	p := stacked(t, "normal")
	cv := draw(p, table([]string{"a"}, []float64{-3}), 60, 14, ctx(theme.Default))
	if !strings.Contains(cv.Plain(), "a stacked bar can't show negative values") {
		t.Errorf("negative:\n%s", cv.Plain())
	}
}

// TestStackedHover: the tooltip lists each segment and the total.
func TestStackedHover(t *testing.T) {
	p := stacked(t, "normal")
	c := ctx(theme.Default)
	cv := draw(p, tenants(), 70, 18, c)
	y := rowOf(t, cv, "fabrikam")
	p.Mouse(tea.MouseMsg{X: 30, Y: y, Action: tea.MouseActionMotion})
	cv = render.NewCanvas(70, 18, render.DefaultUI)
	p.Draw(cv, render.Rect{W: 70, H: 18}, c)
	text := cv.Plain()
	for _, want := range []string{"Production", "Non-prod", "44%", "56%", "total"} {
		if !strings.Contains(text, want) {
			t.Errorf("tooltip lacks %q:\n%s", want, text)
		}
	}
}

// TestStackedPixels: an image over the track, legend and values as text,
// and the raster colors segments by series.
func TestStackedPixels(t *testing.T) {
	p := stacked(t, "normal")
	c := ctx(theme.Default)
	c.OnScreen = true
	c.Pixels = pixels.New(true, 8, 16)
	cv := draw(p, tenants(), 70, 14, c)
	text := cv.Plain()
	if strings.Contains(text, "█") || !strings.Contains(text, "contoso") || !strings.Contains(text, "Non-prod") {
		t.Errorf("pixels:\n%s", text)
	}
	looks := []render.Gradient{render.Flat(widgets.Palette[0]), render.Flat(widgets.Palette[1])}
	pic := StackRaster(render.DefaultUI, render.Rect{W: 40, H: 1}, [][]float64{{0, 0.5, 0.9}}, looks, 1)(320, 16, 1)
	near := func(x int, want render.RGB) bool {
		r, g, b, _ := pic.At(x, 8).RGBA()
		d := func(a uint32, b uint8) int { return max(int(a>>8)-int(b), int(b)-int(a>>8)) }
		return d(r, want.R) < 30 && d(g, want.G) < 30 && d(b, want.B) < 30
	}
	if !near(60, widgets.Palette[0]) || !near(230, widgets.Palette[1]) || near(310, widgets.Palette[1]) {
		t.Error("raster segment colors")
	}
}
