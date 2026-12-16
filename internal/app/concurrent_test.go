package app

import (
	"sync"
	"testing"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
)

// TestConcurrentDashboards (#359): two dashboards on different backgrounds
// draw at once in one process, text and images, and each keeps its own
// palette. Run with -race: the UI colors are a value carried on the
// canvas, never shared state.
func TestConcurrentDashboards(t *testing.T) {
	src := func(th string) string {
		return "name: x\ntheme: " + th + "\npanes:\n" +
			"  - {title: l, type: line, width: 1/2, query: {kind: metrics, resource: " + res + ", metric: Requests}}\n" +
			"  - {title: s, type: stat, width: 1/2, query: {kind: metrics, resource: " + res + ", metric: Requests}, options: {color: background}}\n" +
			"  - {title: t, type: table, query: {kind: logs, resource: " + res + ", kql: T}}\n"
	}
	names := []string{"ember", "tide"}
	ms := make([]*Model, len(names))
	for i, n := range names {
		ms[i] = open(t, Options{Dashboard: parse(t, src(n)), Connections: conns(conn(5)), Pixels: pixels.New(i == 0, 8, 16)})
	}
	var wg sync.WaitGroup
	for _, m := range ms {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				m.View()
			}
		}()
	}
	wg.Wait()
	for i, m := range ms {
		want := render.NewUI(theme.ByName(names[i]).Bg)
		if m.canvas.UI != want {
			t.Errorf("%s: palette %v, want %v", names[i], m.canvas.UI, want)
		}
		if bg := m.canvas.At(0, m.canvas.H-1).BG; bg != want.Bg {
			t.Errorf("%s: background %v, want %v", names[i], bg, want.Bg)
		}
	}
	if ms[0].canvas.UI.Bg == ms[1].canvas.UI.Bg {
		t.Fatal("the two themes should have different backgrounds")
	}
}
