// Package infocard draws information cards (the demo's welcome card, the ?
// help) as images for terminals with Kitty graphics: a proportional font at
// real sizes, keys drawn as keycaps, mouse gestures as outlined pills.
//
// A card is laid out once in logical units (Welcome, Help) with every line
// break decided there, then drawn at any scale and in any palette (Draw), so
// the same layout is the same card at every cell size.
package infocard

import (
	"math"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// role names a palette color; a layout holds roles, not colors.
type role int

const (
	rCard role = iota
	rTile
	rLine
	rBright
	rBody
	rDim
	rAccent
	rCapBg
	rCapEdge
	rCapText
	rCapLow
	rPill
	rInfo
	rError
)

type fontID int

const (
	fReg fontID = iota
	fMed
	fBold
	fMono
)

var fonts = func() [4]*sfnt.Font {
	var fs [4]*sfnt.Font
	for i, b := range [][]byte{goregular.TTF, gomedium.TTF, gobold.TTF, gomono.TTF} {
		f, err := opentype.Parse(b)
		if err != nil {
			panic(err)
		}
		fs[i] = f
	}
	return fs
}()

// faces makes font faces at pixel sizes; one per goroutine (faces aren't
// safe for concurrent use).
type faces map[[2]int]font.Face

func (fs faces) get(f fontID, px float64) font.Face {
	k := [2]int{int(f), int(math.Round(px * 64))}
	if fc, ok := fs[k]; ok {
		return fc
	}
	fc, err := opentype.NewFace(fonts[f], &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	fs[k] = fc
	return fc
}

func (fs faces) width(s string, f fontID, size, track float64) float64 {
	w := float64(font.MeasureString(fs.get(f, size), s)) / 64
	return w + track*size*float64(max(0, utf8.RuneCountInString(s)-1))
}

type opKind int

const (
	oRect opKind = iota
	oText
)

type op struct {
	kind       opKind
	x, y, w, h float64 // rect; text: x and the baseline y
	r          float64 // corner radius
	edge       role    // rect: a 1px border in this role when set
	hasEdge    bool
	fill       role
	s          string
	font       fontID
	size       float64
	track      float64 // letter spacing, in ems
}

// Layout is a card laid out in logical units.
type Layout struct {
	W, H float64
	ops  []op
}

type builder struct {
	Layout
	fs faces
}

func newBuilder(w float64) *builder { return &builder{Layout: Layout{W: w}, fs: faces{}} }

func (b *builder) rect(x, y, w, h, r float64, fill role) {
	b.ops = append(b.ops, op{kind: oRect, x: x, y: y, w: w, h: h, r: r, fill: fill})
}

func (b *builder) box(x, y, w, h, r float64, edge, fill role) {
	b.ops = append(b.ops, op{kind: oRect, x: x, y: y, w: w, h: h, r: r, edge: edge, hasEdge: true, fill: fill})
}

func (b *builder) text(x, y float64, s string, f fontID, size float64, col role) float64 {
	return b.textT(x, y, s, f, size, 0, col)
}

func (b *builder) textT(x, y float64, s string, f fontID, size, track float64, col role) float64 {
	b.ops = append(b.ops, op{kind: oText, x: x, y: y, s: s, font: f, size: size, track: track, fill: col})
	return x + b.fs.width(s, f, size, track)
}

// wrap breaks s into lines no wider than w and draws them from baseline y;
// it returns the baseline after the last line.
func (b *builder) wrap(x, y, w float64, s string, f fontID, size, lh float64, col role) float64 {
	for _, l := range b.lines(s, w, f, size) {
		b.text(x, y, l, f, size, col)
		y += lh
	}
	return y
}

func (b *builder) lines(s string, w float64, f fontID, size float64) []string {
	var out []string
	cur := ""
	for _, word := range strings.Fields(s) {
		try := word
		if cur != "" {
			try = cur + " " + word
		}
		if cur != "" && b.fs.width(try, f, size, 0) > w {
			out = append(out, cur)
			cur = word
		} else {
			cur = try
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

var gestures = map[string]bool{"click": true, "drag": true, "hover": true, "double-click": true, "scroll": true, "mouse": true}

const capH = 22.0

// keycap draws one key at baseline y: a raised cap, or an outlined pill for
// a mouse gesture. It returns the x after it.
func (b *builder) keycap(x, y float64, k string) float64 {
	top := y - 15.5
	if gestures[k] {
		w := b.fs.width(k, fMed, 12.5, 0) + 18
		b.box(x, top, w, capH, capH/2, rPill, rCard)
		b.text(x+9, y, k, fMed, 12.5, rBody)
		return x + w
	}
	w := math.Max(b.fs.width(k, fMono, 12.5, 0)+14, 24)
	b.rect(x, top+2, w, capH, 5, rCapLow) // the key's lip
	b.box(x, top, w, capH, 5, rCapEdge, rCapBg)
	tw := b.fs.width(k, fMono, 12.5, 0)
	b.text(x+(w-tw)/2, y, k, fMono, 12.5, rCapText)
	return x + w
}

// keys draws a key spec: words split by spaces, each a cap; "a-b" (as in
// 1-6) is two caps joined by a dash, and "+" joins a modifier.
func (b *builder) keys(x, y float64, spec string) float64 {
	for i, k := range strings.Fields(spec) {
		if i > 0 {
			x += 5
		}
		if k == "+" || k == "/" {
			x = b.text(x, y, k, fReg, 13, rDim) + 0
			continue
		}
		if a, c, ok := strings.Cut(k, "-"); ok && a != "" && c != "" && !gestures[k] {
			x = b.keycap(x, y, a)
			x = b.text(x+5, y, "–", fReg, 13, rDim)
			x = b.keycap(x+5, y, c)
			continue
		}
		x = b.keycap(x, y, strings.ReplaceAll(k, "~", " "))
	}
	return x
}

func (b *builder) keysWidth(spec string) float64 {
	t := newBuilder(0)
	t.fs = b.fs
	return t.keys(0, 0, spec)
}

func (b *builder) hline(x, y, w float64) { b.rect(x, y, w, 1, 0, rLine) }

// Tile is one of the welcome card's three facts.
type Tile struct {
	Status string // "info", "error", or "" for the palette's accent
	Title  string
	Text   string
}

// Welcome is the demo's welcome card's content.
type Welcome struct {
	Eyebrow string
	Title   string
	Lede    string
	Tiles   []Tile
	Tries   [][2]string // a key spec, then what it does
	Note    string      // the footer's left side
}

const pad = 36.0

// LayoutWelcome lays the card out at logical width w (at least 700).
func LayoutWelcome(c Welcome, w float64) Layout {
	w = math.Max(700, w)
	b := newBuilder(w)
	x, y := pad, pad+10
	b.textT(x, y, strings.ToUpper(c.Eyebrow), fBold, 11.5, 0.12, rAccent)
	y += 40
	b.text(x, y, c.Title, fBold, 30, rBright)
	y += 34
	y = b.wrap(x, y, w-2*pad, c.Lede, fReg, 16.5, 25, rBody)
	y += 14

	if n := len(c.Tiles); n > 0 {
		gap := 14.0
		tw := (w - 2*pad - float64(n-1)*gap) / float64(n)
		th := 0.0
		for _, t := range c.Tiles {
			th = math.Max(th, 52+float64(len(b.lines(t.Text, tw-32, fReg, 13.5)))*20+8)
		}
		for i, t := range c.Tiles {
			tx := x + float64(i)*(tw+gap)
			b.box(tx, y, tw, th, 10, rLine, rTile)
			dot := map[string]role{"info": rInfo, "error": rError}[t.Status]
			if t.Status == "" {
				dot = rAccent
			}
			b.rect(tx+16, y+18, 8, 8, 4, dot)
			b.text(tx+32, y+26.5, t.Title, fBold, 13.5, rBright)
			b.wrap(tx+16, y+52, tw-32, t.Text, fReg, 13.5, 20, rBody)
		}
		y += th + 36
	}

	if len(c.Tries) > 0 {
		b.textT(x, y, "THINGS TO TRY", fBold, 11.5, 0.12, rDim)
		y += 30
		colW := (w - 2*pad) / 2
		rows := (len(c.Tries) + 1) / 2
		kws := [2]float64{}
		for i, t := range c.Tries {
			kws[i/rows] = math.Max(kws[i/rows], b.keysWidth(t[0])+22)
		}
		for i, t := range c.Tries {
			col, row := float64(i/rows), float64(i%rows)
			kw := kws[i/rows]
			rx, ry := x+col*colW, y+row*36
			b.keys(rx, ry, t[0])
			l := b.lines(t[1], colW-kw-12, fReg, 14.5)
			if len(l) > 0 {
				s := l[0]
				if len(l) > 1 {
					s += "…"
				}
				b.text(rx+kw, ry, s, fReg, 14.5, rBody)
			}
		}
		y += float64(rows-1)*36 + 30
	}

	b.hline(x, y, w-2*pad)
	y += 36
	b.text(x, y, c.Note, fReg, 13.5, rDim)
	b.footKeys(w-pad, y, [][2]string{{"any~key", "start"}, {"q", "quit"}})
	b.H = y + 26
	return b.Layout
}

// footKeys draws key → label pairs right-aligned to x.
func (b *builder) footKeys(right, y float64, pairs [][2]string) {
	w := 0.0
	for i, p := range pairs {
		if i > 0 {
			w += 22
		}
		w += b.keysWidth(p[0]) + 8 + b.fs.width(p[1], fReg, 13.5, 0)
	}
	x := right - w
	for i, p := range pairs {
		if i > 0 {
			x += 22
		}
		x = b.keys(x, y, p[0])
		x = b.text(x+8, y, p[1], fReg, 13.5, rDim)
	}
}

// Section is one group of the help: a title and its key → what rows.
type Section struct {
	Title string
	Keys  [][2]string
}

// LayoutHelp lays the help out at logical width w: three columns from 900,
// two from 600, else one; sections flow down the columns in order.
func LayoutHelp(secs []Section, w float64) Layout {
	b := newBuilder(w)
	cols := 1
	switch {
	case w >= 900:
		cols = 3
	case w >= 600:
		cols = 2
	}
	x, y := pad, pad+18
	b.text(x, y, "Keyboard and mouse", fBold, 22, rBright)
	y += 26
	b.hline(x, y, w-2*pad)
	y += 40

	const row, head, after = 32.0, 28.0, 22.0
	hs := make([]float64, len(secs))
	total := 0.0
	for i, s := range secs {
		hs[i] = head + float64(len(s.Keys))*row + after
		total += hs[i]
	}
	// flow in order: a column ends once adding the next section would take
	// it past an even share
	target := total / float64(cols)
	var split [][]int
	cur, curH := []int{}, 0.0
	for i := range secs {
		if len(cur) > 0 && curH+hs[i]/2 > target && len(split) < cols-1 {
			split = append(split, cur)
			cur, curH = nil, 0
		}
		cur = append(cur, i)
		curH += hs[i]
	}
	split = append(split, cur)

	colW := (w - 2*pad) / float64(cols)
	maxY := y
	for ci, col := range split {
		kw := 0.0
		for _, si := range col {
			for _, k := range secs[si].Keys {
				kw = math.Max(kw, b.keysWidth(k[0]))
			}
		}
		kw += 20
		yy := y
		cx := x + float64(ci)*colW
		for _, si := range col {
			s := secs[si]
			b.textT(cx, yy, strings.ToUpper(s.Title), fBold, 11.5, 0.12, rAccent)
			yy += head
			for _, k := range s.Keys {
				b.keys(cx, yy, k[0])
				l := b.lines(k[1], colW-kw-16, fReg, 14)
				if len(l) > 0 {
					b.text(cx+kw, yy, l[0], fReg, 14, rBody)
				}
				yy += row
			}
			yy += after
		}
		maxY = math.Max(maxY, yy)
	}
	y = maxY - after + 4
	b.hline(x, y, w-2*pad)
	y += 36
	b.footKeys(w-pad, y, [][2]string{{"? esc", "close"}})
	b.H = y + 26
	return b.Layout
}

// Ask is a yes/no question: an eyebrow, a title, the explanation, then the
// choices, each a key spec and what it does.
type Ask struct {
	Eyebrow string
	Title   string
	Lede    string
	Detail  string // a second, dimmer paragraph ("" = none)
	Choices [][2]string
	Note    string      // the footer's left side
	Foot    [][2]string // the footer's keys, right-aligned (none when the choices already say how to leave)
}

// LayoutAsk lays the question out at logical width w (at least 560).
func LayoutAsk(c Ask, w float64) Layout {
	w = math.Max(560, w)
	b := newBuilder(w)
	x, y := pad, pad+10
	b.textT(x, y, strings.ToUpper(c.Eyebrow), fBold, 11.5, 0.12, rAccent)
	y += 40
	b.text(x, y, c.Title, fBold, 26, rBright)
	y += 32
	y = b.wrap(x, y, w-2*pad, c.Lede, fReg, 16, 24, rBody)
	if c.Detail != "" {
		y += 8
		y = b.wrap(x, y, w-2*pad, c.Detail, fReg, 14.5, 22, rDim)
	}
	y += 22
	kw := 0.0
	for _, ch := range c.Choices {
		kw = math.Max(kw, b.keysWidth(ch[0]))
	}
	kw += 18
	for _, ch := range c.Choices {
		b.keys(x, y, ch[0])
		b.text(x+kw, y, ch[1], fReg, 15, rBright)
		y += 36
	}
	y += -6
	b.hline(x, y, w-2*pad)
	y += 36
	b.text(x, y, c.Note, fReg, 13.5, rDim)
	b.footKeys(w-pad, y, c.Foot)
	b.H = y + 26
	return b.Layout
}
