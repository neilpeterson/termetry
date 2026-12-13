package infocard

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

var testWelcome = Welcome{
	Eyebrow: "termetry · demo",
	Title:   "Everything here is live.",
	Lede:    "This is the whole of termetry, not a recording: every key, click and pane works. Nothing touches your cloud, and nothing is saved.",
	Tiles: []Tile{
		{Status: "info", Title: "Simulated data", Text: "A made-up Kubernetes cluster behind a mock Prometheus, with a new point every 5 seconds."},
		{Status: "error", Title: "Trouble ahead", Text: "15 seconds after you close this, a bad checkout deploy goes out. Gauges turn red, 500s surge."},
		{Title: "Real graphics", Text: "Charts are images drawn through the Kitty graphics protocol, in Go on Bubble Tea."},
	},
	Tries: [][2]string{
		{"hover", "one crosshair across every chart"}, {"drag", "across a chart to zoom in"},
		{"double-click", "a pane for full screen"}, {"click", "a header to sort, a legend to isolate"},
		{"scroll", "the page, or a table"}, {"1-6", "change the time range"},
		{"[ ]", "pick a pane, enter for full screen"}, {"e", "edit the selected query, live"},
		{"x", "export a pane as a picture"}, {"?", "every key and gesture"},
	},
	Note: "Best in Ghostty, Kitty, WezTerm or Rex.",
}

var testHelp = []Section{
	{"time", [][2]string{{"1-6", "15m 1h 4h 1d 7d 30d"}, {"← →", "previous / next range"}, {"drag", "zoom in"}, {"esc", "zoom out"}, {"r", "refresh"}}},
	{"panes", [][2]string{{"[ ]", "previous / next pane"}, {"enter", "full screen"}, {"e", "edit pane, or file"}, {"x", "export pane, or all"}, {"esc", "back"}, {"↑ ↓ j k", "scroll"}, {"pgup pgdn", "page"}, {"g G", "top / bottom"}}},
	{"line", [][2]string{{"click", "legend: one series"}, {"f", "next series"}}},
	{"table", [][2]string{{"o O", "sort / reverse"}, {"click", "sort by column"}, {"shift + ← →", "scroll columns"}}},
	{"history", [][2]string{{"u U", "undo / redo"}, {"h", "versions"}}},
	{"view", [][2]string{{"t", "theme"}, {"i", "inspect on / off"}, {".", "key hints"}}},
	{"app", [][2]string{{"l", "dashboards"}, {"p", "parameters"}, {"?", "this panel"}, {"q", "quit"}}},
}

func TestDraw(t *testing.T) {
	out := os.Getenv("INFOCARD_OUT") // set to write the cards as PNGs
	for _, l := range []struct {
		name string
		L    Layout
	}{{"welcome", LayoutWelcome(testWelcome, 840)}, {"help", LayoutHelp(testHelp, 1020)}, {"help-narrow", LayoutHelp(testHelp, 700)}} {
		if l.L.H <= 0 || len(l.L.ops) == 0 {
			t.Fatalf("%s: empty layout", l.name)
		}
		const k = 2.0
		img := l.L.Draw(Cinder, int(l.L.W*k), int(l.L.H*k), k)
		if img.Bounds().Empty() {
			t.Fatal("no image")
		}
		if out == "" {
			continue
		}
		f, err := os.Create(filepath.Join(out, l.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, img)
		f.Close()
	}
}
