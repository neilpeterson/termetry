// Package pixels draws chart bodies as real images through the Kitty
// graphics protocol (Ghostty, Rex, Kitty, WezTerm).
//
// The chart body (grid, gradient fill, glow, anti-aliased line) is
// rasterized at the terminal's real cell size and placed under the text
// layer (z=-1), so axes, labels, tags, the crosshair and the tooltip stay as
// text on top. Bubble Tea only rewrites lines that changed, so every escape
// rides on the header row: each image is transmitted when it changes, and
// every placement is positioned absolutely (cropped when partly scrolled
// away, cut around text panels drawn over it) right after. Images render in
// the background and only when their data, size or colors change.
package pixels

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"math"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/chart"
)

// Detect guesses Kitty graphics support from the environment.
func Detect(getenv func(string) string) bool {
	switch {
	case getenv("KITTY_WINDOW_ID") != "", getenv("TERM") == "xterm-kitty",
		getenv("TERM_PROGRAM") == "ghostty", getenv("TERM") == "xterm-ghostty",
		getenv("TERM_PROGRAM") == "WezTerm", getenv("TERM_PROGRAM") == "rex":
		return true
	}
	return false
}

// Cleanup deletes every image; write it when the program exits.
const Cleanup = "\x1b_Ga=d,d=A,q=2\x1b\\"

const idBase = 4200 // Kitty image ids: idBase + pane id

// ReadyMsg delivers a rendered image back to the UI loop.
type ReadyMsg struct {
	ID  int
	img *picture
}

type picture struct {
	key  uint64
	w, h int    // pixels
	tx   string // transmit escapes
	at   time.Time
}

type request struct {
	id   int
	gr   render.Rect // graph rect in the canvas the pane was drawn on
	w, h int
	// overlay: gr is a screen rect, and the image sits over everything
	// (a card): no scroll offset, and occluders don't cut it
	overlay bool
}

// Compositor owns the images for one program.
type Compositor struct {
	Enabled      bool
	CellW, CellH int
	// Send delivers background renders to the UI loop; nil renders inline
	// (tests).
	Send func(tea.Msg)
	// Resend sends every shown image's data in every frame, not only for
	// 250ms after it was drawn: for a picture (#292), which is read from
	// one frame and has no terminal keeping earlier ones.
	Resend bool

	pics    map[int]*picture
	pending map[int]uint64
	known   map[int]bool
	reqs    []request
}

// New returns a compositor; it is disabled when the cell size is unknown.
func New(enabled bool, cellW, cellH int) *Compositor {
	return &Compositor{Enabled: enabled && cellW > 0 && cellH > 0, CellW: cellW, CellH: cellH,
		pics: map[int]*picture{}, pending: map[int]uint64{}, known: map[int]bool{}}
}

// Resize updates the cell size after a window change.
func (c *Compositor) Resize(cellW, cellH int) {
	if cellW > 0 && cellH > 0 {
		c.CellW, c.CellH = cellW, cellH
	}
}

// BeginFrame forgets the previous frame's placements.
func (c *Compositor) BeginFrame() { c.reqs = c.reqs[:0] }

// Draw blanks the graph cells and queues the line chart's image for pane
// id. It returns line tops for overlays, and false when images are off
// (the caller draws the text style). Until the first image is ready the
// area is left blank (#347). onScreen false
// skips all image work for panes scrolled out of view.
func (c *Compositor) Draw(cv *render.Canvas, id int, gr render.Rect, lines []chart.Line, sc chart.Scale, onScreen bool) ([][]int, bool) {
	tops := chart.LineTops(gr, lines, sc)
	h := fnv.New64a()
	fmt.Fprint(h, gr.H, sc.Lo, sc.Top)
	for _, l := range lines {
		fmt.Fprint(h, l.Key, l.Fill, l.G)
		for _, v := range l.Vals {
			fmt.Fprint(h, math.Float64bits(v))
		}
	}
	ls := append([]chart.Line(nil), lines...)
	rows := gr.H
	ui := render.CurrentUI()
	drawn := c.Image(cv, id, gr, h.Sum64(), func(W, H int, s float64) image.Image {
		return Rasterize(ls, sc, W, H, rows, s, ui)
	}, onScreen)
	return tops, drawn
}

// Raster draws a widget's image at W×H pixels; s scales strokes and radii
// (1 at 16px-tall cells).
type Raster func(W, H int, s float64) image.Image

// Image blanks the cells of gr and queues an image for pane id that any
// widget draws: raster is run in the background at gr's real pixel size
// whenever key (a hash of everything the image shows) or the size changes,
// and the image is placed under the text layer. It reports false when images
// are off (the caller draws text); until the first image is ready the area
// is left blank and it reports true (#347). onScreen false
// skips all image work for panes scrolled out of view.
func (c *Compositor) Image(cv *render.Canvas, id int, gr render.Rect, key uint64, raster Raster, onScreen bool) bool {
	return c.image(cv, idBase+id, gr, key, raster, onScreen, true, false)
}

// Overlay is Image for a card drawn on the screen canvas over the panes
// (the welcome card, the help): r is a screen rect. Its id must not be a
// pane's.
func (c *Compositor) Overlay(cv *render.Canvas, id int, r render.Rect, key uint64, raster Raster) bool {
	return c.image(cv, idBase+id, r, key, raster, true, true, true)
}

// image is Image for Kitty image iid; blank false leaves gr's cells as
// they are (an image under text drawn around it).
func (c *Compositor) image(cv *render.Canvas, iid int, gr render.Rect, key uint64, raster Raster, onScreen, blank, overlay bool) bool {
	if !c.Enabled || gr.W <= 0 || gr.H <= 0 {
		return false
	}
	if !onScreen {
		return true
	}
	W, H := gr.W*c.CellW, gr.H*c.CellH
	h := fnv.New64a()
	// the palette is part of every image: a new theme redraws it (#266)
	fmt.Fprint(h, W, H, key, render.CurrentUI())
	key = h.Sum64()
	c.known[iid] = true
	p := c.pics[iid]
	if (p == nil || p.key != key) && c.pending[iid] != key {
		c.pending[iid] = key
		scale := float64(c.CellH) / 16
		job := func() ReadyMsg {
			img := raster(W, H, scale)
			return ReadyMsg{ID: iid, img: &picture{key: key, w: W, h: H, tx: transmit(iid, img)}}
		}
		if c.Send == nil {
			c.OnReady(job())
			p = c.pics[iid]
		} else {
			go func() { c.Send(job()) }()
		}
	}
	if p == nil {
		if overlay {
			return false // a card draws its text form until its image lands
		}
		// The first image is still rasterizing (tens to hundreds of ms):
		// leave the area blank rather than flash the text look first (#347).
		if blank {
			cv.Fill(gr, render.Bg)
		}
		return true
	}
	if blank {
		cv.Fill(gr, render.Bg)
	}
	if p.w != W || p.h != H {
		// The last image is another size (full screen, resize): placing
		// it would stretch it, so the area stays blank until the new one
		// lands. A same-size image with older data or colors is still shown.
		return true
	}
	c.reqs = append(c.reqs, request{id: iid, gr: gr, w: p.w, h: p.h, overlay: overlay})
	return true
}

// OnReady stores a finished render unless a newer one superseded it.
func (c *Compositor) OnReady(msg ReadyMsg) {
	if msg.img == nil || c.pending[msg.ID] != msg.img.key {
		return
	}
	delete(c.pending, msg.ID)
	msg.img.at = time.Now()
	c.pics[msg.ID] = msg.img
}

// Place writes transmits, placements and deletes into the screen canvas's
// first cell. dy converts the drawing canvas's rows to screen rows; view is
// the screen area images may appear in; occluders are screen rects of text
// panels drawn over charts (help, tooltips).
func (c *Compositor) Place(screen *render.Canvas, dy int, view render.Rect, occluders []render.Rect) {
	if !c.Enabled {
		return
	}
	shown := map[int]bool{}
	var tx, place strings.Builder
	for _, r := range c.reqs {
		p := c.pics[r.id]
		if p == nil {
			continue
		}
		origin := render.Rect{X: r.gr.X, Y: r.gr.Y + dy, W: r.gr.W, H: r.gr.H}
		pieces := []render.Rect{origin.Intersect(view)}
		cut := occluders
		if r.overlay {
			origin, pieces, cut = r.gr, []render.Rect{r.gr}, nil
		}
		for _, o := range cut {
			var next []render.Rect
			for _, pc := range pieces {
				if !pc.Empty() {
					next = append(next, pc.Subtract(o)...)
				}
			}
			pieces = next
		}
		var keep []render.Rect
		for _, pc := range pieces {
			if !pc.Empty() {
				keep = append(keep, pc)
			}
		}
		if len(keep) == 0 {
			continue
		}
		shown[r.id] = true
		if c.Resend || time.Since(p.at) < 250*time.Millisecond {
			// Image data rides on the header row, which hover and scrolling don't
			// repaint; it stays 250ms in case a frame is dropped before it flushes.
			tx.WriteString(p.tx)
		}
		// Replacing an image's data drops its placements, so placements sit
		// right after the transmits; old pieces are cleared first.
		cw, ch := float64(r.w)/float64(r.gr.W), float64(r.h)/float64(r.gr.H)
		fmt.Fprintf(&place, "\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", r.id)
		for k, pc := range keep {
			fmt.Fprintf(&place, "\x1b7\x1b[%d;%dH\x1b_Ga=p,i=%d,p=%d,q=2,C=1,z=-1,c=%d,r=%d,x=%d,y=%d,w=%d,h=%d\x1b\\\x1b8",
				pc.Y+1, pc.X+1, r.id, k+1, pc.W, pc.H,
				int(float64(pc.X-origin.X)*cw), int(float64(pc.Y-origin.Y)*ch), int(float64(pc.W)*cw), int(float64(pc.H)*ch))
		}
	}
	var del strings.Builder
	ids := make([]int, 0, len(c.known))
	for id := range c.known {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		if !shown[id] {
			fmt.Fprintf(&del, "\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", id)
		}
	}
	screen.Inject(0, 0, tx.String()+place.String()+del.String())
}

// transmit encodes img as PNG in Kitty's 4096-byte base64 chunks.
func transmit(id int, img image.Image) string {
	var buf bytes.Buffer
	(&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img)
	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	var b strings.Builder
	for i := 0; i < len(data); i += 4096 {
		chunk := data[i:min(len(data), i+4096)]
		more := 0
		if i+4096 < len(data) {
			more = 1
		}
		if i == 0 {
			fmt.Fprintf(&b, "\x1b_Ga=t,i=%d,f=100,q=2,m=%d;%s\x1b\\", id, more, chunk)
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
	return b.String()
}

// Rasterize draws the chart body at W×H pixels. rows is the graph height in
// cells: values map to pixel centers of cell rows, so the grid lines up with
// the text axis labels. s scales strokes (1 at 16px-tall cells). ui is the
// palette when the image was asked for (render.CurrentUI).
func Rasterize(lines []chart.Line, sc chart.Scale, W, H, rows int, s float64, ui render.UI) image.Image {
	cellH := float32(H) / float32(rows)
	yOf := func(v float64) float32 {
		return (0.5 + float32(math.Max(0, sc.Frac(v)))*float32(rows-1)) * cellH
	}
	bg := ui.Bg
	buf := make([]float32, W*H*3)
	for i := 0; i < W*H; i++ {
		buf[i*3], buf[i*3+1], buf[i*3+2] = float32(bg.R), float32(bg.G), float32(bg.B)
	}
	blend := func(i int, c render.RGB, a float32) {
		if a <= 0 {
			return
		}
		a = min(a, 1)
		i *= 3
		buf[i] += (float32(c.R) - buf[i]) * a
		buf[i+1] += (float32(c.G) - buf[i+1]) * a
		buf[i+2] += (float32(c.B) - buf[i+2]) * a
	}
	rowCol := func(g render.Gradient) []render.RGB {
		out := make([]render.RGB, H)
		for y := range out {
			out[y] = g.At(float64(H-1-y) / float64(H))
		}
		return out
	}

	for k := 0; k <= 4; k++ { // hairlines at the text labels' levels
		yc := float32(H) - (0.5+float32(math.Round(float64(k)/4*float64(rows-1))))*cellH
		col, a, gw := ui.Grid, float32(0.9), float32(math.Max(1, math.Round(0.75*s)))
		if k == 0 {
			col, a, gw = render.Lerp(ui.Grid, ui.Border, 0.7), 1, float32(math.Max(1, math.Round(1.25*s)))
		}
		for y := max(0, int(yc-gw/2)); y < min(H, int(yc+gw/2+0.5)); y++ {
			for x := 0; x < W; x++ {
				blend(y*W+x, col, a)
			}
		}
	}

	cov := make([]float32, W*H)
	glow := make([]float32, W*H)
	hw := float32(0.95 * s) // half stroke width
	gr := float32(5 * s)    // glow radius
	for _, l := range lines {
		ys := chart.Monotone(l.Vals, W)
		if len(l.Vals) > W {
			ys, _, _ = chart.ToDots(l.Vals, W)
		}
		py := make([]float32, W)
		for x := range ys {
			py[x] = yOf(ys[x])
		}
		cols := rowCol(l.G)
		if l.Fill { // gradient area, brighter toward the line, soft top edge
			for x := 0; x < W; x++ {
				top := py[x]
				for yb := 0; float32(yb) < top+1 && yb < H; yb++ {
					edge := min(top-float32(yb), 1)
					if edge <= 0 {
						continue
					}
					near := float32(yb) / max(1, top)
					y := H - 1 - yb
					blend(y*W+x, cols[y], edge*(0.03+0.32*near*near*near))
				}
			}
		}
		clear(cov)
		clear(glow)
		gr2, core2 := gr*gr, (hw+0.5)*(hw+0.5)
		for x := 0; x < W; x++ {
			ax, ay := float32(x)+0.5, float32(H)-py[x]
			bx, by := ax, ay
			if x+1 < W {
				bx, by = float32(x+1)+0.5, float32(H)-py[x+1]
			}
			x0, x1 := int(min(ax, bx)-gr), int(max(ax, bx)+gr)+1
			y0, y1 := int(min(ay, by)-gr), int(max(ay, by)+gr)+1
			dx, dy := bx-ax, by-ay
			ll := dx*dx + dy*dy
			for yy := max(0, y0); yy < min(H, y1); yy++ {
				qy := float32(yy) + 0.5
				for xx := max(0, x0); xx < min(W, x1); xx++ {
					qx := float32(xx) + 0.5
					var t float32
					if ll > 0 {
						t = max(0, min(1, ((qx-ax)*dx+(qy-ay)*dy)/ll))
					}
					ex, ey := qx-(ax+t*dx), qy-(ay+t*dy)
					d2 := ex*ex + ey*ey
					if d2 >= gr2 {
						continue
					}
					i := yy*W + xx
					if f := 1 - d2/gr2; f*f > glow[i] {
						glow[i] = f * f
					}
					if d2 < core2 {
						if cv := hw + 0.5 - float32(math.Sqrt(float64(d2))); cv > cov[i] {
							cov[i] = min(1, cv)
						}
					}
				}
			}
		}
		strength := float32(0.16)
		if !l.Fill {
			strength = 0.10
		}
		for i := range cov {
			if glow[i] > 0 {
				blend(i, cols[i/W], glow[i]*strength)
			}
			if cov[i] > 0 {
				blend(i, render.Lerp(cols[i/W], ui.Title, 0.12), cov[i])
			}
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, W, H))
	for i := 0; i < W*H; i++ {
		img.Pix[i*4] = uint8(buf[i*3] + 0.5)
		img.Pix[i*4+1] = uint8(buf[i*3+1] + 0.5)
		img.Pix[i*4+2] = uint8(buf[i*3+2] + 0.5)
		img.Pix[i*4+3] = 255
	}
	return img
}
