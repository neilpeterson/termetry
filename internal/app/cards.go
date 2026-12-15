package app

import (
	"fmt"
	"hash/fnv"
	"image"
	"math"

	"github.com/neilpeterson/termetry/internal/infocard"
	"github.com/neilpeterson/termetry/internal/render"
)

// Information cards drawn as images: with Kitty graphics, the welcome card
// and the ? help are drawn by infocard. Without graphics, or when a card
// wouldn't fit at a readable size, the text cards draw as before.

const (
	cardWelcomeID = 900 // compositor ids; pane ids are far below
	cardHelpID    = 901
	cardAskID     = 902
)

type cardState struct {
	lay  map[string]infocard.Layout
	help bool // the help is up as an image this frame
	// shown: the help was last drawn as an image, so closing it skips the
	// text fly-out's slide out
	shown bool
}

var welcomeCard = infocard.Welcome{
	Eyebrow: "termetry · demo",
	Title:   "Everything here is live.",
	Lede:    "This is the whole of termetry, not a recording: every key, click and pane works. Nothing touches your cloud, and nothing is saved.",
	Tiles: []infocard.Tile{
		{Status: "info", Title: "Simulated data", Text: "A made-up Kubernetes cluster behind a mock Prometheus, with a new point every 5 seconds."},
		{Status: "error", Title: "Trouble ahead", Text: "5 seconds after you close this, a bad checkout deploy goes out. Gauges turn red, 500s surge."},
		{Title: "Real graphics", Text: "Charts are images drawn through the Kitty graphics protocol, in Go on Bubble Tea."},
	},
	Tries: [][2]string{
		{"hover", "one crosshair across every chart"},
		{"drag", "across a chart to zoom in"},
		{"double-click", "a pane for full screen"},
		{"click", "a header to sort, a legend to isolate"},
		{"scroll", "the page, or a table"},
		{"1-6", "change the time range"},
		{"[ ]", "pick a pane, enter for full screen"},
		{"e", "edit the selected query, live"},
		{"x", "export a pane as a picture"},
		{"?", "every key and gesture"},
	},
	Note: "Best in Ghostty, Kitty, WezTerm or Rex.",
}

func helpCard() []infocard.Section {
	secs := make([]infocard.Section, len(helpSections))
	for i, s := range helpSections {
		secs[i] = infocard.Section{Title: s.title, Keys: s.keys}
	}
	return secs
}

// drawCard places a card image centered in view and reports its rect, or
// false when there are no graphics or it wouldn't fit at a readable size.
// natural is the card's preferred logical width.
func (m *Model) drawCard(c *render.Canvas, view render.Rect, id int, name string, natural float64, lay func(w float64) infocard.Layout) (render.Rect, bool) {
	px := m.o.Pixels
	if px == nil || !px.Enabled {
		return render.Rect{}, false
	}
	cw, ch := float64(px.CellW), float64(px.CellH)
	availW, availH := float64(view.W-4)*cw, float64(view.H-2)*ch
	k0 := ch / 14 // text clearly larger than the terminal's: rows ~1.2×, the lede ~1.4×
	w := math.Floor(math.Min(natural, availW/k0))
	if m.cards.lay == nil {
		m.cards.lay = map[string]infocard.Layout{}
	}
	key := fmt.Sprint(name, w)
	L, ok := m.cards.lay[key]
	if !ok {
		L = lay(w)
		m.cards.lay[key] = L
	}
	k := math.Min(k0, math.Min(availW/L.W, availH/L.H))
	if k < ch/24 {
		return render.Rect{}, false
	}
	wc, hc := int(math.Ceil(L.W*k/cw)), int(math.Ceil(L.H*k/ch))
	r := render.Rect{X: view.X + (view.W-wc)/2, Y: view.Y + max(0, (view.H-hc)/2), W: wc, H: hc}
	h := fnv.New64a()
	fmt.Fprint(h, L.Key(), k)
	if !px.Overlay(c, id, r, h.Sum64(), func(W, H int, _ float64) image.Image {
		return L.Draw(infocard.Cinder, W, H, k)
	}) {
		// not rendered yet: the card's own background holds its place, so
		// the text card never flashes first
		bg := infocard.Cinder.Card
		c.Fill(r, render.RGB{R: bg.R, G: bg.G, B: bg.B})
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				c.Set(x, y, ' ', render.Text, false)
			}
		}
	}
	return r, true
}

func (m *Model) drawIntroCard(c *render.Canvas, view render.Rect) (render.Rect, bool) {
	return m.drawCard(c, view, cardWelcomeID, "welcome", 840, func(w float64) infocard.Layout {
		return infocard.LayoutWelcome(welcomeCard, w)
	})
}

func (m *Model) drawAskCard(c *render.Canvas, view render.Rect) (render.Rect, bool) {
	agent := m.ask.req.Agent.Display
	card := infocard.Ask{
		Eyebrow: "termetry · " + agent,
		Title:   "Install the termetry skill?",
		Lede:    agent + " doesn't have the termetry skill yet. It teaches the agent termetry's dashboard format, which pane suits which question, how to write each source's queries, and to check its work with termetry check.",
		Detail:  "It goes in " + m.ask.dir + ", and is updated whenever you upgrade termetry.",
		Choices: [][2]string{{"y enter", "Install it and open " + agent}, {"n", "Open " + agent + " without it"}, {"esc", "Cancel and go back to the dashboard"}},
		Note:    "Asked once a session.",
	}
	return m.drawCard(c, view, cardAskID, "ask:"+agent+m.ask.dir, 640, func(w float64) infocard.Layout {
		return infocard.LayoutAsk(card, w)
	})
}

func (m *Model) drawHelpCard(c *render.Canvas, view render.Rect) (render.Rect, bool) {
	return m.drawCard(c, view, cardHelpID, "help", 1020, func(w float64) infocard.Layout {
		return infocard.LayoutHelp(helpCard(), w)
	})
}
