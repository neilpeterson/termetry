package app

import "github.com/neilpeterson/termetry/internal/render"

// Text panels over the dashboard (the ? fly-out, history, export, the
// dashboard picker, the welcome and install questions) are cards in the
// panel color with their rounded frame inset from the card's edges: two
// cells from the sides and a row from the top and bottom, about the same
// space on every side, since a row is about twice as tall as a cell is
// wide (#241, #382). A card is wider and taller than its frame by the
// inset, so its contents keep their width.
const panelPadX, panelPadY = 2, 1

// panelInset is the frame inside the card r.
func panelInset(r render.Rect) render.Rect {
	return render.Rect{X: r.X + panelPadX, Y: r.Y + panelPadY, W: r.W - 2*panelPadX, H: r.H - 2*panelPadY}
}

// panelCard fills the card r in the panel color, draws its inset frame and
// returns the frame's rect, from which the caller lays out its contents.
func (m *Model) panelCard(c *render.Canvas, r render.Rect) render.Rect {
	c.Fill(r, c.UI.TipBg)
	f := panelInset(r)
	c.Frame(f, render.Lerp(c.UI.Border, m.baseTheme().G[1], 0.7))
	return f
}
