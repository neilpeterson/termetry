// Package widgets defines what every type of pane implements (Widget), how
// a type is declared (Type), the optional capabilities a widget can opt
// into (Comparer, Chart, Backer, HitTester, Animator), and the helpers they
// share: states, the selection border, messages and field settings. A new
// type of pane is a package under internal/widgets plus one line in
// internal/catalog.
package widgets

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
	"github.com/neilpeterson/termetry/internal/prepare"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
	"github.com/neilpeterson/termetry/internal/theme"
)

// Widget is one pane on the dashboard. It draws the frames the app hands
// it and never fetches.
type Widget interface {
	// SetData stores a window's frames (from all the pane's queries, in
	// order). An error with no frames keeps the last good frames for that
	// window and marks them stale.
	SetData(w data.Window, fs []frame.Frame, err error)
	Draw(c *render.Canvas, r render.Rect, ctx DrawContext)
	// Key handles a key while the pane is selected; false = not handled.
	Key(k string) bool
	// Mouse handles a mouse event in the pane's own coordinates (the same
	// space it was drawn in); false = not handled (passes to the page).
	Mouse(m tea.MouseMsg) bool
	// Hints are shown in the header while the pane is selected.
	Hints() []Hint
}

// Type declares one type of widget, named by a pane's `type:`.
type Type struct {
	Name string // the pane's `type:`
	// Options returns a pointer to the widget's options struct; `options:`
	// is decoded into it strictly. Schema is its JSON Schema (a test keeps
	// them in step).
	Options func() any
	Schema  json.RawMessage
	// Prepare is the shape the widget reads (prepare.Raw when unset): the
	// app prepares a pane's frames to it once per fetch, before Accepts.
	Prepare prepare.Want
	// Accepts says why prepared frames can't be shown by this widget (nil =
	// they can).
	Accepts func(fs []frame.Frame) error
	// Lint says what about prepared frames shows, but likely not as meant
	// (a `termetry check` warning; "" = nothing). Optional.
	Lint func(fs []frame.Frame, fields *config.Fields) string
	New  func(spec config.Pane) (Widget, error)

	// MinHeight is the fewest rows the widget draws in, borders included;
	// a pane's height: must be at least this.
	MinHeight int
	// Height is how tall a compact widget is when its pane has no height:,
	// borders and the box's padding included (0 = MinHeight plus the
	// padding), for one that needs more room to look right than to draw.
	Height int
	// MinWidth is the fewest columns, borders included; layout widens a
	// pane's fraction until it fits.
	MinWidth int
	// Data says whether the widget reads a query. One that doesn't (text)
	// never fetches, and a pane of it with a query is an error.
	Data bool
	// Fit, when set, is the height the widget's content needs at a width
	// (borders included).
	Fit func(spec config.Pane, width int) int
	// Compare says the widget compares with the previous window (stat's
	// delta): the app then also fetches data.Previous of each window for
	// it and hands the frames to its Comparer. Only widgets that compare
	// pay for the extra query.
	Compare bool
}

// The interfaces below are optional capabilities: the app checks a widget
// for each one and never for a concrete widget type.

// Spreader is implemented by widgets that fill tiles with the theme's
// gradient (#205: a stat pane with color: background). Before a frame is
// drawn, the app asks each one how many tiles it will fill at width w, and
// spreads the gradient over every tile on the dashboard in file order
// (DrawContext.Spread).
type Spreader interface {
	SpreadTiles(ctx DrawContext, w int) int
}

// Spread places a pane's filled tiles on the dashboard's theme spread: its
// first tile is slot At of Of. Of 0 = the pane is on its own (the query
// editor's preview), so it spreads over its own tiles.
type Spread struct{ At, Of int }

// Slot is where tile i of n (this pane's) sits on the gradient, 0..1: the
// dashboard's tiles are evenly spaced from the first stop to the last, and
// a lone tile takes the middle.
func (s Spread) Slot(i, n int) float64 {
	at, of := s.At+i, s.Of
	if of == 0 {
		at, of = i, n
	}
	if of <= 1 {
		return 0.5
	}
	return float64(at) / float64(of-1)
}

// Comparer is implemented by widgets whose Type sets Compare.
type Comparer interface {
	// SetPrevious stores the previous window's frames for the window with
	// key k (all the pane's queries, in order). An error with no frames
	// means the previous fetch failed: the widget hides what it compares.
	SetPrevious(k string, fs []frame.Frame, err error)
}

// Chart is implemented by widgets with a time axis: the app uses it for the
// shared crosshair and drag-to-zoom.
type Chart interface {
	// Graph is the plot area from the last Draw (zero when none).
	Graph() render.Rect
	// TimeAt maps a 0..1 position across the plot to a time.
	TimeAt(frac float64) (time.Time, bool)
}

// Backer is implemented by widgets with view state of their own that Esc
// undoes before the app's own back steps (a line chart's isolated series).
type Backer interface {
	// Back undoes the widget's own view state; false when there was none.
	Back() bool
}

// HitTester is implemented by widgets with clickable controls of their own
// (a table's column headers, a line chart's legend). A left press on one
// selects the pane and goes to the widget's Mouse; it never starts a drag
// or counts toward a double-click.
type HitTester interface {
	// Hit reports whether (x, y), in the pane's own coordinates, is on one
	// of the widget's controls.
	Hit(x, y int) bool
}

// Animator is implemented by widgets that draw new data in: the app keeps
// redrawing while one is animating.
type Animator interface {
	// Arrived is when the window's data arrived (zero when none).
	Arrived(w data.Window) time.Time
}

// Hint is a header hint: key and what it does.
type Hint struct{ Key, Desc string }

// Carrier is a widget that can take its view state (a table's sort and
// column widths) from the widget it replaces when a pane is rebuilt.
type Carrier interface{ CarryFrom(old Widget) }

// DrawContext is everything a widget needs from the app to draw.
type DrawContext struct {
	Window data.Window
	// Parent is the window under a zoom, whose data can stand in (sliced)
	// until the zoom's own fetch lands. Nil when not zoomed.
	Parent *data.Window
	Theme  theme.Theme
	// Pixels draws charts as images (#154: the one style); nil or disabled
	// = the terminal can't show them, so widgets draw text (blocks).
	Pixels *pixels.Compositor
	// OnScreen false skips image work for panes scrolled out of view.
	OnScreen bool
	// Occlude reports text drawn over a pixels chart (the tooltip), in the
	// canvas's coordinates, so the image gets a hole there.
	Occlude func(render.Rect)

	// Desc is what the pane's connection says about its queries (title
	// name, caption, where data comes from), one per query.
	Desc []connect.Description
	// Placeholder is a <placeholder> left in the pane's queries: nothing is
	// fetched and the pane says what to fill in.
	Placeholder string
	// Choose is what the pane says instead when Placeholder is a
	// parameter's value, not the file's (#241): to choose it, or why it has
	// no value yet (listing, failed, no choices).
	Choose string
	// Rejected is why the widget can't show the data it got (Type.Accepts).
	Rejected error

	Selected, Full bool
	Hover          float64 // shared crosshair position across the plot; < 0 = none
	Inspect        bool    // crosshair, markers and tooltip on
	Drag           *[2]float64
	ID             int       // stable pane index, for image ids
	Now            time.Time // for the draw-in animation
	Flash          float64   // 0..1 border flash after a change
	// Loading is how long the pane's fetch has run while it waits for data
	// (0 = not loading).
	Loading time.Duration
	// Slow is the pane's last full fetch duration when it was slow (#112),
	// shown in the caption; 0 otherwise.
	Slow time.Duration
	// Subtitle and CaptionText are the pane's overrides of Name and the
	// connection's caption (#143); nil keeps the connection's, "" hides.
	Subtitle, CaptionText *string
	// Spread places a Spreader's filled tiles on the dashboard's spread of
	// the theme's gradient (#205).
	Spread Spread
}

// Name is the data's short name for the title (the first query's).
func (ctx DrawContext) Name() string {
	if ctx.Subtitle != nil {
		return *ctx.Subtitle
	}
	if len(ctx.Desc) == 0 {
		return ""
	}
	return ctx.Desc[0].Name
}

// Caption joins the queries' captions for the bottom border, then
// "slow (43s)" when the last full fetch was slow.
func (ctx DrawContext) Caption() string {
	var parts []string
	if ctx.CaptionText != nil {
		parts = append(parts, *ctx.CaptionText)
	} else {
		for _, d := range ctx.Desc {
			if !slices.Contains(parts, d.Caption) {
				parts = append(parts, d.Caption)
			}
		}
	}
	if ctx.Slow > 0 {
		parts = append(parts, fmt.Sprintf("slow (%ds)", int(ctx.Slow.Round(time.Second)/time.Second)))
	}
	return Title(parts...)
}

// From is where the first query's data comes from, for "loading … from".
func (ctx DrawContext) From() string {
	if len(ctx.Desc) == 0 || ctx.Desc[0].From == "" {
		return "the data source"
	}
	return ctx.Desc[0].From
}

// suffix adds a widget's note to a caption, after a space ("" caption: the
// note alone).
func suffix(caption, note string) string {
	if caption == "" {
		return note
	}
	return caption + " " + note
}

// Title joins a box title's parts, leaving out empty ones.
func Title(parts ...string) string {
	out := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if out != "" {
			out += " · "
		}
		out += p
	}
	return out
}

// Waiting draws the states before data: a placeholder to fill in, data the
// widget can't show, an error with nothing to keep, or loading. It reports
// whether it drew one (the widget then draws nothing else).
func Waiting(c *render.Canvas, in render.Rect, ctx DrawContext, have bool, err error) bool {
	switch {
	case ctx.Placeholder != "" && ctx.Choose != "":
		Center(c, in, ctx.Choose, render.Dim)
	case ctx.Placeholder != "":
		Center(c, in, "fill in this pane's "+ctx.Placeholder+" in the dashboard file", render.Dim)
	case ctx.Rejected != nil:
		Center(c, in, ctx.Rejected.Error(), render.Dim)
	case !have && err != nil:
		Center(c, in, "error: "+err.Error(), render.Accent)
	case !have:
		s := "loading " + ctx.Window.Label() + " from " + ctx.From() + "…"
		if n := int(ctx.Loading / time.Second); n > 0 {
			s += fmt.Sprintf(" %ds", n)
		}
		Center(c, in, s, render.Dim)
	default:
		return false
	}
	return true
}

// Entry is a stored result.
type Entry struct {
	Frames []frame.Frame // nil = none yet
	Err    error
}

// Results keeps per-window results with the keep-last-good rule.
type Results map[string]Entry

// Set stores an outcome for window key k.
func (rs Results) Set(k string, fs []frame.Frame, err error) {
	if fs == nil && err != nil {
		if old, ok := rs[k]; ok && old.Frames != nil {
			old.Err = err
			rs[k] = old
			return
		}
	}
	rs[k] = Entry{fs, err}
}

// Border lights the box when selected and fades a flash after a change.
func Border(c *render.Canvas, r render.Rect, ctx DrawContext) {
	if ctx.Selected && !ctx.Full {
		c.Recolor(r, ctx.Theme.G[1])
	}
	if ctx.Flash > 0 {
		c.Recolor(r, render.Lerp(c.UI.Border, ctx.Theme.G[1], ctx.Flash))
	}
}

// Center writes a dim message in the middle of in.
func Center(c *render.Canvas, in render.Rect, msg string, col render.RGB) {
	msg = render.Clip(msg, in.W-2)
	c.Text(in.X+max(1, (in.W-render.Width(msg))/2), in.Y+in.H/2, msg, col, false)
}

// HTTPStatus is the http-status mapping: a numeric HTTP status colored by
// class, the same in every theme (#111).
func HTTPStatus(code float64) render.RGB {
	switch {
	case code >= 500:
		return render.StatusError
	case code >= 400:
		return render.StatusWarn
	case code >= 300:
		return render.StatusInfo
	case code >= 200:
		return render.StatusOK
	}
	return render.Other
}

// StaleText is what a pane shows under data kept from an earlier fetch
// when the latest one failed: "refresh delayed" while it backs off (a
// throttle), else the failure.
func StaleText(err error) string {
	if data.DelayOf(err) > 0 {
		return "refresh delayed"
	}
	return "refresh failed: " + err.Error()
}

// Footer writes caption into the bottom border of box r.
func Footer(c *render.Canvas, r render.Rect, caption string) {
	if caption == "" || r.W < 8 {
		return
	}
	y := r.Y + r.H - 1
	c.Set(r.X+2, y, ' ', c.UI.Border, false)
	x := c.Text(r.X+3, y, render.Clip(caption, r.W-6), render.Dim, false)
	c.Set(x, y, ' ', c.UI.Border, false)
}

// CappedCaption is the queries' captions, ending "(truncated)" when a
// query in the window's results (else its parent's, while the window has
// none) hit its row cap.
func CappedCaption(ctx DrawContext, results Results) string {
	s := ctx.Caption()
	key := ctx.Window.Key
	if e, ok := results[key]; !ok || e.Frames == nil {
		if ctx.Parent == nil {
			return s
		}
		key = ctx.Parent.Key
	}
	for _, f := range results[key].Frames {
		if f.Meta.Capped > 0 {
			return suffix(s, "(truncated)")
		}
	}
	return s
}
