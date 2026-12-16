package render

import (
	"fmt"
	"math"
	"strings"
	"unicode"
)

// Rect is a cell rectangle.
type Rect struct{ X, Y, W, H int }

// Contains reports whether (x, y) is inside r.
func (r Rect) Contains(x, y int) bool { return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H }

// Empty reports whether r has no area.
func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Intersect returns the overlap of a and b.
func (r Rect) Intersect(b Rect) Rect {
	x0, y0 := max(r.X, b.X), max(r.Y, b.Y)
	x1, y1 := min(r.X+r.W, b.X+b.W), min(r.Y+r.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return Rect{}
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Subtract returns the parts of r not covered by hole (up to four pieces).
func (r Rect) Subtract(hole Rect) []Rect {
	h := r.Intersect(hole)
	if h.Empty() {
		return []Rect{r}
	}
	var out []Rect
	if h.Y > r.Y {
		out = append(out, Rect{r.X, r.Y, r.W, h.Y - r.Y})
	}
	if b := r.Y + r.H - (h.Y + h.H); b > 0 {
		out = append(out, Rect{r.X, h.Y + h.H, r.W, b})
	}
	if h.X > r.X {
		out = append(out, Rect{r.X, h.Y, h.X - r.X, h.H})
	}
	if rr := r.X + r.W - (h.X + h.W); rr > 0 {
		out = append(out, Rect{h.X + h.W, h.Y, rr, h.H})
	}
	return out
}

// Cell is one terminal cell.
type Cell struct {
	Ch     rune
	FG, BG RGB
	Bold   bool
	// Link is an https URL the cell links to (an OSC 8 hyperlink); set
	// with Canvas.Link, cleared whenever the glyph is redrawn.
	Link string
}

// Canvas is a grid of cells. Escapes can be injected before a cell (Kitty
// images ride along this way).
type Canvas struct {
	W, H  int
	Cells []Cell
	// UI is the palette the canvas is drawn in (#359): its background and
	// the colors near it. Everything that draws on the canvas reads it here.
	UI  UI
	pre map[int]string
}

// MaxSide bounds a canvas's width and height (cells), so a size from the
// command line can't make an enormous or overflowing allocation.
const MaxSide = 4096

// side clamps a canvas side to 0..MaxSide.
func side(v int) int {
	if v < 0 {
		return 0
	}
	if v > MaxSide {
		return MaxSide
	}
	return v
}

// NewCanvas returns a canvas filled with ui's background color; a side
// below 0 is 0 and one above MaxSide is MaxSide.
func NewCanvas(w, h int, ui UI) *Canvas {
	w, h = side(w), side(h)
	n := 0
	if w > 0 && h > 0 && w <= MaxSide && h <= MaxSide {
		n = w * h
	}
	c := &Canvas{W: w, H: h, Cells: make([]Cell, n), UI: ui}
	for i := range c.Cells {
		c.Cells[i] = Cell{Ch: ' ', FG: Text, BG: ui.Bg}
	}
	return c
}

// At returns the cell at (x, y), or nil outside the canvas.
func (c *Canvas) At(x, y int) *Cell {
	if x < 0 || y < 0 || x >= c.W || y >= c.H {
		return nil
	}
	return &c.Cells[y*c.W+x]
}

// Set changes the glyph and foreground, keeping the background. A control
// character is drawn as Safe draws it, so text from data or a file can never
// write an escape sequence to the terminal (#259).
func (c *Canvas) Set(x, y int, ch rune, fg RGB, bold bool) {
	if p := c.At(x, y); p != nil {
		p.Ch, p.FG, p.Bold, p.Link = SafeRune(ch), fg, bold, ""
	}
}

// SafeRune is r, or for a control character (C0, DEL, C1: ESC included) a
// space for whitespace and � for the rest (#259).
func SafeRune(r rune) rune {
	switch {
	case !unicode.IsControl(r):
		return r
	case r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f':
		return ' '
	}
	return '\uFFFD'
}

// Safe is s with every control character but newlines replaced as SafeRune
// replaces it: for text written to a terminal outside the canvas, such as
// termetry check's report (#259).
func Safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		return SafeRune(r)
	}, s)
}

// Link makes the w cells from (x, y) an OSC 8 hyperlink to url, after their
// text is drawn. The caller vets url (internal/widgets/text allows only
// https); escapes and control characters are refused here too.
func (c *Canvas) Link(x, y, w int, url string) {
	if !safeLink(url) {
		return
	}
	for i := 0; i < w; i++ {
		if p := c.At(x+i, y); p != nil {
			p.Link = url
		}
	}
}

// safeLink reports whether url can go in an OSC 8 escape: an https URL of
// printable ASCII with no spaces, so it can't end the escape early.
func safeLink(url string) bool {
	if !strings.HasPrefix(url, "https://") || len(url) > 2048 {
		return false
	}
	for i := 0; i < len(url); i++ {
		if url[i] <= ' ' || url[i] >= 0x7f {
			return false
		}
	}
	return true
}

const linkEnd = "\x1b]8;;\x1b\\"

// Paint changes only the background.
func (c *Canvas) Paint(x, y int, bg RGB) {
	if p := c.At(x, y); p != nil {
		p.BG = bg
	}
}

// Fill paints a rectangle's background and clears its glyphs.
func (c *Canvas) Fill(r Rect, bg RGB) {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', Text, false)
			c.Paint(x, y, bg)
		}
	}
}

// Text writes s from x and returns the x after it.
func (c *Canvas) Text(x, y int, s string, fg RGB, bold bool) int {
	for _, r := range s {
		c.Set(x, y, r, fg, bold)
		x++
	}
	return x
}

// RightText writes s so it ends just before xEnd.
func (c *Canvas) RightText(xEnd, y int, s string, fg RGB, bold bool) {
	c.Text(xEnd-Width(s), y, s, fg, bold)
}

// Inject queues an escape sequence to be written just before cell (x, y).
func (c *Canvas) Inject(x, y int, s string) {
	if s == "" || x < 0 || y < 0 || x >= c.W || y >= c.H {
		return
	}
	if c.pre == nil {
		c.pre = map[int]string{}
	}
	c.pre[y*c.W+x] += s
}

// Blit copies src's cells into c with src's (0, srcY) at (x, y), rows rows.
func (c *Canvas) Blit(src *Canvas, x, y, srcY, rows int) {
	for i := 0; i < rows; i++ {
		sy, dy := srcY+i, y+i
		if sy < 0 || sy >= src.H || dy < 0 || dy >= c.H {
			continue
		}
		n := min(src.W, c.W-x)
		copy(c.Cells[dy*c.W+x:dy*c.W+x+n], src.Cells[sy*src.W:sy*src.W+n])
	}
}

// String serializes the canvas as truecolor ANSI, one line per row.
func (c *Canvas) String() string {
	var b strings.Builder
	var cur Cell
	first := true
	for y := 0; y < c.H; y++ {
		link := ""
		for x := 0; x < c.W; x++ {
			cl := c.Cells[y*c.W+x]
			if cl.Link != link {
				if link != "" {
					b.WriteString(linkEnd)
				}
				if cl.Link != "" {
					b.WriteString("\x1b]8;;" + cl.Link + "\x1b\\")
				}
				link = cl.Link
			}
			if first || cl.FG != cur.FG || cl.BG != cur.BG || cl.Bold != cur.Bold {
				bold := 22
				if cl.Bold {
					bold = 1
				}
				fmt.Fprintf(&b, "\x1b[%d;38;2;%d;%d;%d;48;2;%d;%d;%dm", bold,
					cl.FG.R, cl.FG.G, cl.FG.B, cl.BG.R, cl.BG.G, cl.BG.B)
				cur, first = cl, false
			}
			if p, ok := c.pre[y*c.W+x]; ok {
				b.WriteString(p)
			}
			b.WriteRune(cl.Ch)
		}
		if link != "" {
			b.WriteString(linkEnd)
		}
		if y < c.H-1 {
			b.WriteString("\x1b[0m\n")
			first = true
		}
	}
	b.WriteString("\x1b[0m")
	return b.String()
}

// Plain returns the canvas text without colors (for tests and golden files).
func (c *Canvas) Plain() string {
	var b strings.Builder
	for y := 0; y < c.H; y++ {
		line := make([]rune, c.W)
		for x := 0; x < c.W; x++ {
			line[x] = c.Cells[y*c.W+x].Ch
		}
		b.WriteString(strings.TrimRight(string(line), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// Frame draws a rounded border.
func (c *Canvas) Frame(r Rect, col RGB) {
	if r.W < 2 || r.H < 2 {
		return
	}
	x1, y1 := r.X+r.W-1, r.Y+r.H-1
	for x := r.X; x <= x1; x++ {
		c.Set(x, r.Y, '─', col, false)
		c.Set(x, y1, '─', col, false)
	}
	for y := r.Y; y <= y1; y++ {
		c.Set(r.X, y, '│', col, false)
		c.Set(x1, y, '│', col, false)
	}
	c.Set(r.X, r.Y, '╭', col, false)
	c.Set(x1, r.Y, '╮', col, false)
	c.Set(r.X, y1, '╰', col, false)
	c.Set(x1, y1, '╯', col, false)
}

// BoxPad is the blank rows a Box keeps between its borders and what's
// inside: under the title and above the caption (#144). Fixed, not a
// setting. Compact panes grow by it (see the app's layout).
const BoxPad = 1

// Box draws a rounded frame with the title inset in the top border, and a
// dim caption in the bottom border. It returns the inside rectangle.
func (c *Canvas) Box(r Rect, title, footer string) Rect {
	c.Frame(r, c.UI.Border)
	y1 := r.Y + r.H - 1
	c.Set(r.X+2, r.Y, ' ', c.UI.Border, false)
	nx := r.X + 3
	tx := c.Text(nx, r.Y, Clip(title, r.W-(nx-r.X)-3), Title, true)
	c.Set(tx, r.Y, ' ', c.UI.Border, false)
	if footer != "" {
		c.Set(r.X+2, y1, ' ', c.UI.Border, false)
		fx := c.Text(r.X+3, y1, Clip(footer, r.W-6), Dim, false)
		c.Set(fx, y1, ' ', c.UI.Border, false)
	}
	return Inner(r)
}

// Inner is the rectangle inside a Box drawn at r: inside the borders, and
// BoxPad rows in from the top and bottom when at least two rows are left
// (a short pane keeps its rows for content).
func Inner(r Rect) Rect {
	in := Rect{r.X + 1, r.Y + 1, r.W - 2, r.H - 2}
	if in.H-2*BoxPad >= 2 {
		in.Y += BoxPad
		in.H -= 2 * BoxPad
	}
	return in
}

// Recolor changes the color of a box's border glyphs (selection, flash).
func (c *Canvas) Recolor(r Rect, col RGB) {
	if r.W < 2 || r.H < 2 {
		return
	}
	edge := func(x, y int) {
		if p := c.At(x, y); p != nil && strings.ContainsRune("─│╭╮╰╯", p.Ch) {
			p.FG = col
		}
	}
	for x := r.X; x < r.X+r.W; x++ {
		edge(x, r.Y)
		edge(x, r.Y+r.H-1)
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		edge(r.X, y)
		edge(r.X+r.W-1, y)
	}
}

var eighthsH = []rune(" ▏▎▍▌▋▊▉")

// Meter draws a gradient bar: filled cells take their color from their
// position along the gradient, with an eighth-block partial cell and a dim
// dotted track for the rest.
func (c *Canvas) Meter(x, y, w int, frac float64, g Gradient) {
	frac = math.Max(0, math.Min(1, frac))
	full := frac * float64(w)
	for i := 0; i < w; i++ {
		col := g.At(float64(i) / float64(max(1, w-1)))
		switch {
		case float64(i+1) <= full:
			c.Set(x+i, y, '█', col, false)
		case float64(i) < full:
			c.Set(x+i, y, eighthsH[int((full-float64(i))*8)], col, false)
		default:
			c.Set(x+i, y, '·', c.UI.Border, false)
		}
	}
}

// CenterText writes s centered in r's middle row.
func (c *Canvas) CenterText(r Rect, s string, fg RGB) {
	c.Text(r.X+max(1, (r.W-Width(s))/2), r.Y+r.H/2, Clip(s, r.W-2), fg, false)
}
