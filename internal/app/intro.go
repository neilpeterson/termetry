package app

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/render"
)

// The demo's welcome card (Options.Intro): what the demo is, then things to
// try with their keys. Any key or click closes it (q quits); closing it
// starts the demo connection's incident introIncident later.

const introIncident = 15 * time.Second

var introParas = []string{
	"This is the whole of termetry, not a recording: every key, click and panel works. Nothing touches your cloud, and nothing is saved.",
	"The data is simulated: a made-up Kubernetes cluster behind a mock Prometheus, streaming a new point every 5 seconds.",
	"Watch for trouble: a few seconds after you close this, a bad checkout deploy goes out. Gauges turn red, 500s surge and latency climbs.",
	"Built in Go on Charm's Bubble Tea and Lip Gloss. Charts are drawn as real images through the Kitty graphics protocol, and as text blocks where a terminal can't show images.",
	"For the best experience, use a terminal with Kitty graphics and the mouse, such as Ghostty, Kitty, WezTerm or Rex. Inside tmux, charts fall back to text.",
}

var introTries = [][2]string{
	{"mouse", "click a pane to select it, double-click for full screen, scroll the page"},
	{"hover", "a chart: one crosshair across every chart"},
	{"drag", "across a chart to zoom in; esc zooms out"},
	{"click", "a table header to sort, a legend entry to isolate it"},
	{"1-6  ← →", "change the range, or step through time"},
	{"[ ]  enter", "pick a pane, open it full screen"},
	{"e", "edit the selected pane's query, live"},
	{"x", "export a pane or the dashboard as a picture"},
	{"t", "the next theme"},
	{"?", "every key"},
}

// introKey closes the card on any key; q still quits.
func (m *Model) introKey(k string) tea.Cmd {
	m.closeIntro()
	if k == "q" {
		return tea.Quit
	}
	return nil
}

func (m *Model) closeIntro() {
	m.intro = false
	if s, ok := m.o.Demo.(interface{ StartIncident(time.Time) }); ok {
		s.StartIncident(m.o.Now().Add(introIncident))
	}
}

// drawIntro renders the card at the center of view.
func (m *Model) drawIntro(c *render.Canvas, view render.Rect) render.Rect {
	if !m.intro {
		return render.Rect{}
	}
	if r, ok := m.drawIntroCard(c, view); ok {
		return r
	}
	w := min(view.W-4, 84)
	tw := w - 6 // text width inside
	var lines []string
	for i, p := range introParas {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, wrap(p, tw)...)
	}
	h := len(lines) + len(introTries) + 7
	r := render.Rect{X: view.X + (view.W-w)/2, Y: view.Y + max(1, (view.H-h)/2), W: w, H: min(h, view.H-1)}
	c.Fill(r, render.TipBg)
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
		}
	}
	g := m.baseTheme().G
	c.Frame(r, render.Lerp(render.Border, g[1], 0.7))
	c.Text(r.X+2, r.Y, " welcome to the termetry demo ", render.Title, true)
	c.Text(r.X+2, r.Y+r.H-1, render.Clip(" any key or click to start · q quit ", r.W-4), render.Dim, false)
	y, bottom := r.Y+2, r.Y+r.H-2
	for _, l := range lines {
		if y >= bottom {
			return r
		}
		c.Text(r.X+3, y, l, render.Text, false)
		y++
	}
	y++
	if y < bottom {
		c.Text(r.X+3, y, "things to try", g[1], true)
	}
	y += 2
	kw := 0
	for _, t := range introTries {
		kw = max(kw, render.Width(t[0]))
	}
	for _, t := range introTries {
		if y >= bottom {
			break
		}
		c.Text(r.X+3, y, t[0], render.Accent, true)
		c.Text(r.X+3+kw+3, y, render.Clip(t[1], tw-kw-3), render.Dim, false)
		y++
	}
	return r
}
