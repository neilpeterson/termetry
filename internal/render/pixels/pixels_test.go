package pixels

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
)

// TestNoStretch: after a size change the old image is never placed over the
// new area; the plot stays blank until the right-size image is ready.
func TestNoStretch(t *testing.T) {
	sent := make(chan ReadyMsg, 4)
	c := New(true, 8, 16)
	c.Send = func(m tea.Msg) { sent <- m.(ReadyMsg) }
	lines := []chart.Line{{Key: "total", Vals: []float64{1, 3, 2, 5}, G: render.Flat(render.Accent), Fill: true}}
	sc := chart.Scale{Lo: 0, Top: 5}
	frame := func(gr render.Rect) []request {
		c.BeginFrame()
		cv := render.NewCanvas(200, 60)
		if _, ok := c.Draw(cv, 0, gr, lines, sc, true); !ok && c.pics[idBase] != nil {
			t.Fatal("with an image on hand, Draw reports drawn")
		}
		return c.reqs
	}

	small := render.Rect{X: 2, Y: 2, W: 40, H: 10}
	frame(small)
	c.OnReady(<-sent)
	if r := frame(small); len(r) != 1 || r[0].w != 40*8 || r[0].h != 10*16 {
		t.Fatalf("small image placed: %+v", r)
	}

	big := render.Rect{X: 2, Y: 2, W: 150, H: 40}
	if r := frame(big); len(r) != 0 {
		t.Fatalf("old image placed over the new size (stretched): %+v", r)
	}
	c.OnReady(<-sent)
	if r := frame(big); len(r) != 1 || r[0].w != 150*8 || r[0].h != 40*16 {
		t.Fatalf("big image placed once ready: %+v", r)
	}

	// same size, new data: the old image stays up while the new one renders
	lines[0].Vals = []float64{5, 1, 4, 2}
	if r := frame(big); len(r) != 1 {
		t.Fatalf("same-size image kept during a data refresh: %+v", r)
	}
}

// TestResend (#292): an image's data rides along only for 250ms after it's
// drawn, unless Resend is set, as for a picture read from one frame.
func TestResend(t *testing.T) {
	lines := []chart.Line{{Key: "total", Vals: []float64{1, 3, 2, 5}, G: render.Flat(render.Accent), Fill: true}}
	sc := chart.Scale{Lo: 0, Top: 5}
	gr := render.Rect{X: 2, Y: 2, W: 40, H: 10}
	for _, resend := range []bool{false, true} {
		c := New(true, 8, 16) // no Send: drawn inline
		c.Resend = resend
		c.BeginFrame()
		c.Draw(render.NewCanvas(60, 20), 0, gr, lines, sc, true)
		c.pics[idBase].at = time.Now().Add(-time.Second) // drawn a while ago
		c.BeginFrame()
		cv := render.NewCanvas(60, 20)
		c.Draw(cv, 0, gr, lines, sc, true)
		c.Place(cv, 0, render.Rect{W: 60, H: 20}, nil)
		if sent := strings.Contains(cv.String(), "a=t,"); sent != resend {
			t.Errorf("resend %v: data sent %v", resend, sent)
		}
	}
}
