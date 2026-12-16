// Package text is the text widget: Markdown notes (section headers,
// runbook notes, links). It has no query: it never fetches, waits or shows
// a placeholder message.
package text

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/theme"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// pad is the blank columns between the side borders and the text, as in a
// line pane.
const pad = 3

// Options are the text widget's settings.
type Options struct {
	// Content is the Markdown to show.
	Content string `json:"content"`
}

// Check reports options that decode but can't be used.
func (o *Options) Check() error {
	if strings.TrimSpace(o.Content) == "" {
		return errors.New("content is required: the Markdown to show")
	}
	return nil
}

// Type declares the text widget.
var Type = widgets.Type{
	Name:    "text",
	Options: func() any { return &Options{} },
	Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["content"],"properties":{` +
		`"content":{"type":"string","minLength":1,"description":"Markdown: #, ##, ### headings; paragraphs; **bold**, *italic*, ` + "`code`" + `; -, * and 1. lists (one level of nesting); > quotes; --- rules; [text](https://…) links. Anything else shows as written."}}}`),
	Accepts:   Accepts,
	New:       func(spec config.Pane) (widgets.Widget, error) { return New(spec) },
	MinHeight: 3,
	MinWidth:  20,
	Data:      false,
	Fit:       Fit,
}

// Accepts: a text pane reads no data, so any frames are a mistake.
func Accepts(fs []frame.Frame) error {
	if len(fs) > 0 {
		return errors.New("a text pane has no query")
	}
	return nil
}

// Pane is a text pane.
type Pane struct {
	spec   config.Pane
	blocks []block

	width  int    // content width of the last layout
	lines  []line // laid out at width
	scroll int
	max    int // max scroll
	page   int
	body   render.Rect
}

// New builds a text widget from the pane's options.
func New(spec config.Pane) (*Pane, error) {
	o, err := options(spec)
	if err != nil {
		return nil, err
	}
	return &Pane{spec: spec, blocks: parse(o.Content)}, nil
}

func options(spec config.Pane) (*Options, error) {
	o := &Options{}
	if len(spec.Options) > 0 {
		b, err := json.Marshal(spec.Options)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, o); err != nil {
			return nil, fmt.Errorf("options: %w", err)
		}
	}
	return o, o.Check()
}

// contentW is the text width inside a pane of width w.
func contentW(w int) int { return w - 2 - 2*pad }

// Fit is the height the content needs in a pane of width w, borders and
// the box's padding included: one row of text fits in 3 rows (too short to
// pad); more get the padding above and below.
func Fit(spec config.Pane, w int) int {
	o, err := options(spec)
	if err != nil {
		return 3 // MinHeight
	}
	n := len(layout(parse(o.Content), contentW(w)))
	if n <= 1 {
		return 3
	}
	return n + 2 + 2*render.BoxPad
}

// SetData: a text pane has no data.
func (p *Pane) SetData(data.Window, []frame.Frame, error) {}

// Hints while selected and the content overflows.
func (p *Pane) Hints() []widgets.Hint {
	if p.max > 0 {
		return []widgets.Hint{{Key: "↑↓", Desc: "scroll"}}
	}
	return nil
}

// Scroll is the first line shown.
func (p *Pane) Scroll() int { return p.scroll }

// Key scrolls overflowing content while selected.
func (p *Pane) Key(k string) bool {
	switch k {
	case "up", "k":
		p.scrollBy(-1)
	case "down", "j":
		p.scrollBy(1)
	case "pgup":
		p.scrollBy(-p.page)
	case "pgdown", " ":
		p.scrollBy(p.page)
	case "g", "home":
		p.scroll = 0
	case "G", "end":
		p.scroll = p.max
	default:
		return false
	}
	return true
}

// Mouse: the wheel scrolls the text (passing to the page at the ends).
func (p *Pane) Mouse(m tea.MouseMsg) bool {
	switch {
	case m.Button == tea.MouseButtonWheelUp && p.body.Contains(m.X, m.Y):
		return p.scrollBy(-3)
	case m.Button == tea.MouseButtonWheelDown && p.body.Contains(m.X, m.Y):
		return p.scrollBy(3)
	}
	return false
}

func (p *Pane) scrollBy(d int) bool {
	n := max(0, min(p.max, p.scroll+d))
	moved := n != p.scroll
	p.scroll = n
	return moved
}

// Draw draws the box and the visible lines.
func (p *Pane) Draw(c *render.Canvas, r render.Rect, ctx widgets.DrawContext) {
	if cw := contentW(r.W); cw != p.width || p.lines == nil {
		p.width, p.lines = cw, layout(p.blocks, cw)
	}
	n := len(p.lines)
	rows := max(0, render.Inner(r).H) // the box pads (#144)
	p.page = max(1, rows-1)
	p.max = max(0, n-rows)
	p.scroll = max(0, min(p.scroll, p.max))
	foot := ""
	if more := n - p.scroll - rows; more > 0 {
		foot = fmt.Sprintf("↓ %d more", more)
	}
	in := c.Box(r, p.spec.Title, foot)
	widgets.Border(c, r, ctx)
	p.body = render.Rect{X: in.X, Y: in.Y, W: in.W, H: rows}
	x0, w := in.X+pad, max(0, in.W-2*pad)
	if w <= 0 {
		return
	}
	for i := 0; i < rows && p.scroll+i < n; i++ {
		drawLine(c, x0, in.Y+i, w, p.lines[p.scroll+i], ctx.Theme)
	}
	if p.scroll > 0 && in.Y > r.Y+1 { // in the padding row above the text
		c.RightText(in.X+in.W-pad, in.Y-1, fmt.Sprintf("↑ %d more", p.scroll), render.Dim, false)
	}
}

// drawLine writes one laid-out line, clipped to w.
func drawLine(c *render.Canvas, x, y, w int, l line, t theme.Theme) {
	end := x + w
	for _, r := range l {
		fg, bold := colors(r.role, t, c.UI)
		x0 := x
		for _, ch := range r.text {
			if x >= end {
				break
			}
			c.Set(x, y, ch, fg, bold)
			if r.role == code {
				c.Paint(x, y, c.UI.TipBg)
			}
			x++
		}
		if r.url != "" {
			c.Link(x0, y, x-x0, r.url)
		}
	}
}

// colors are a role's foreground and weight in theme t.
func colors(r role, t theme.Theme, ui render.UI) (render.RGB, bool) {
	switch r {
	case h1:
		return t.G[2], true
	case h2:
		return render.Title, true
	case h3:
		return render.Dim, true
	case strong:
		return render.Title, true
	case bright:
		return render.Title, false
	case code:
		return render.Title, false
	case link, bullet, bar:
		return t.G[1], false
	case host, number:
		return render.Dim, false
	case rule:
		return ui.Border, false
	}
	return render.Text, false
}
