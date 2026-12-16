package render

import "math"

const discoSpin = 1.6 // radians a second

// DiscoBall draws a pixelated mirror ball hanging from the top of area (a
// pane's box), spinning with t (seconds); hue tints its flashes (degrees).
// It returns the rect the ball and its cord cover, so images can be cut
// around it and the light can skip it. DiscoLight throws its reflections.
func DiscoBall(c *Canvas, area Rect, t, hue float64) Rect {
	inner := Rect{X: area.X + 1, Y: area.Y + 1, W: area.W - 2, H: area.H - 2}
	if inner.W < 20 || inner.H < 8 {
		return Rect{}
	}
	// Half-block pixels: one cell is one pixel wide and two tall, so pixels
	// are roughly square and the ball is D cells wide and D/2 rows tall:
	// 3/20 of the pane's width, 6 to 14 cells.
	d := min(14, max(6, min(inner.W*3/20, (inner.H-3)*3/2)))
	d -= d % 2
	rows := d / 2
	cx := inner.X + inner.W*2/3 // right of center, clear of the legend
	x0 := cx - d/2
	y0 := inner.Y + 1 // one row of cord above the ball
	spin := t * discoSpin

	// The cord, from the top border to the ball.
	for y := area.Y; y < y0; y++ {
		c.Set(cx, y, '│', Hex("#8a94ad"), false)
	}
	c.Set(cx, area.Y, '┬', Hex("#8a94ad"), false)

	r := float64(d) / 2
	px := func(x, y int) (RGB, bool) { // pixel (x, y) of the ball, y in half rows
		fx := (float64(x)+0.5)/r - 1
		fy := (float64(y)+0.5)/r - 1
		q := fx*fx + fy*fy
		if q > 1 {
			return RGB{}, false
		}
		nz := math.Sqrt(1 - q)
		lon := math.Atan2(fx, nz) + spin // the ball turns about its vertical axis
		lat := math.Asin(-fy)
		// fewer, larger tiles on a small ball, so it still reads as tiled
		bands := min(7, max(4, d/2))
		slices := 2 * bands
		fi := int(math.Floor(lon / (2 * math.Pi / float64(slices))))
		fj := int(math.Floor((lat + math.Pi/2) / (math.Pi / float64(bands))))
		h := hash(fi, fj)
		// silver tiles: a base shade per tile, a checker, light from the upper left
		base := 0.35 + 0.35*h
		if (fi+fj)%2 == 0 {
			base += 0.08
		}
		lambert := math.Max(0, -0.45*fx-0.55*fy+0.7*nz)
		v := base * (0.35 + 0.75*lambert)
		col := Lerp(Hex("#1a1f2e"), Hex("#dfe6f5"), v)
		// tiles flash as they turn into the light
		flash := math.Sin(t*5 + h*40)
		switch {
		case flash > 0.93 && lambert > 0.45:
			col = Hex("#ffffff")
		case flash > 0.75:
			col = Lerp(col, hsl(hue+h*300, 1, 0.65), 0.7)
		}
		// soft rim so the sphere reads as round
		if nz < 0.25 {
			col = Lerp(col, c.UI.Bg, 0.5)
		}
		return col, true
	}
	for row := 0; row < rows; row++ {
		for x := 0; x < d; x++ {
			top, okT := px(x, row*2)
			bot, okB := px(x, row*2+1)
			cell := c.At(x0+x, y0+row)
			if cell == nil {
				continue
			}
			switch {
			case okT && okB:
				cell.Ch, cell.FG, cell.BG = '▀', top, bot
			case okT:
				cell.Ch, cell.FG = '▀', top
			case okB:
				cell.Ch, cell.FG = '▄', bot
			}
		}
	}
	return Rect{X: x0, Y: area.Y, W: d, H: y0 - area.Y + rows}
}

// DiscoLight throws the ball's reflections over area (the whole dashboard):
// faint beams turning with the ball from its center, and sparkles drifting
// across every pane. Nothing is drawn inside ball.
// A ball with no area (W and H zero) is a bare origin: the light is thrown
// from that point with nothing skipped, for a dashboard with no ball.
func DiscoLight(c *Canvas, area, ball Rect, t, hue float64) {
	if area.Empty() {
		return
	}
	spin := t * discoSpin
	o := [2]float64{float64(ball.X) + float64(ball.W)/2, float64(ball.Y+ball.H) - float64(ball.W)/4}
	beams(c, area, ball, o, spin, hue)
	sparkles(c, area, ball, t, spin, hue)
}

// beams tint the background along a few rays turning with the ball.
func beams(c *Canvas, in, skip Rect, o [2]float64, spin, hue float64) {
	reach := math.Hypot(float64(in.W), float64(in.H)*2)
	const n = 6
	for k := range n {
		a := spin*0.6 + float64(k)*2*math.Pi/n
		dx, dy := math.Cos(a), math.Sin(a)*0.5 // cells are twice as tall as wide
		if dy < -0.05 {
			continue // no beams into the ceiling
		}
		col := hsl(hue+float64(k)*60, 1, 0.6)
		for s := 3.0; s < 400; s += 0.5 {
			x, y := int(o[0]+dx*s), int(o[1]+dy*s)
			if !in.Contains(x, y) {
				break
			}
			if skip.Contains(x, y) {
				continue
			}
			if p := c.At(x, y); p != nil {
				p.BG = Lerp(p.BG, col, 0.12*math.Max(0.2, 1-s/reach))
			}
		}
	}
}

// sparkles are the ball's reflections drifting across the area. They draw
// only on empty cells and chart gridlines (not box borders), so data stays
// readable.
func sparkles(c *Canvas, in, skip Rect, t, spin, hue float64) {
	n := max(20, in.W*in.H/70)
	for k := range n {
		h1, h2 := hash(k, 1), hash(k, 2)
		fx := math.Mod(h1+spin/(2*math.Pi)*0.2, 1)
		x := in.X + int(fx*float64(in.W))
		y := in.Y + 1 + int(h2*float64(in.H-2))
		if skip.Contains(x, y) {
			continue
		}
		p := c.At(x, y)
		if p == nil || !(p.Ch == ' ' || p.Ch == '─' && p.FG == c.UI.Grid) {
			continue
		}
		tw := 0.5 + 0.5*math.Sin(t*4+float64(k)*1.7)
		col := hsl(hue+h1*360, 1, 0.55+0.3*tw)
		ch := '·'
		switch {
		case tw > 0.85:
			ch = '✦'
		case tw > 0.55:
			ch = '+'
		}
		p.Ch, p.FG, p.Bold = ch, col, tw > 0.85
		p.BG = Lerp(p.BG, col, 0.18*tw)
	}
}

// hash is a small deterministic noise in [0, 1).
func hash(a, b int) float64 {
	h := uint32(a)*374761393 + uint32(b)*668265263
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h%10000) / 10000
}
