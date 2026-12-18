package app

import (
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/widgets"
)

// Widths are counted in twelfths of a row, so every fraction is whole.
const rowUnits = 12

// widthUnits are the pane widths a file may name; no width is a half.
var widthUnits = map[string]int{"1/4": 3, "1/3": 4, "": 6, "1/2": 6, "2/3": 8, "3/4": 9, "full": 12}

// widenSteps are the widths a narrow pane widens through, one at a time.
var widenSteps = []int{3, 4, 6, 8, 12}

// Without a widget kind (an unknown type), a pane keeps the line and table
// minimums, which is how such panes laid out before fractional widths.
const defaultMinWidth = 48

// unitWidth is how many columns a pane of u twelfths takes in a row of such
// panes on a dashboard dw columns wide (gaps and edge margins taken out).
func unitWidth(u, dw int) int {
	return u*(dw-2*edgeMargin+colGap)/rowUnits - colGap
}

// paneSize is what layout needs from a pane's widget kind.
type paneSize struct {
	minW, minH int
	height     int // a compact widget's default height (0 = minH and the padding)
	fit        func(config.Pane, int) int
}

func sizeOf(p config.Pane, kind func(string) (widgets.Type, bool)) paneSize {
	s := paneSize{minW: defaultMinWidth, minH: config.MinHeight}
	if k, ok := kind(p.Type); ok {
		if k.MinWidth > 0 {
			s.minW = k.MinWidth
		}
		if k.MinHeight > 0 {
			s.minH = k.MinHeight
		}
		s.height = k.Height
		s.fit = k.Fit
	}
	// A compact widget grows by the box's padding (#144), so the padding
	// never takes rows from its content. Fit already counts it; panes that
	// share the screen fill it as before. A widget with a default height of
	// its own (gauge, #407) takes that instead.
	if s.compact() && s.fit == nil {
		if s.height > 0 {
			s.minH = s.height
		} else {
			s.minH += 2 * render.BoxPad
		}
	}
	return s
}

// compact is a widget shorter than the shared-row minimum (stat, text…): a
// row of only such widgets keeps its own height instead of sharing the
// screen, and in a taller row it is drawn at that height, centered.
func (s paneSize) compact() bool { return s.minH < config.MinHeight }

// natural is the height a compact widget draws at, w columns wide in a
// pane area vh rows high: its pane's height:, else what its content needs
// (Fit, at most half the pane area), else its default height.
func (s paneSize) natural(p config.Pane, w, vh int) int {
	if p.Height > 0 {
		return p.Height
	}
	if s.fit != nil {
		return max(s.minH, min(s.fit(p, w), vh/2))
	}
	return s.minH
}

// layoutPanes places panes on a dashboard dw columns wide with vh rows
// below the header, returning a rect per pane (in the tall pane area) and
// the area's height, which is more than vh when it scrolls.
//
// Widths (spec component 8): each pane's fraction widens one step at a
// time until it is at least its widget's MinWidth here; panes then pack
// into rows in file order, a row closing when the next pane would take it
// past the full width, and a row that isn't full stretches its panes in
// proportion. Heights: a row with height: panes takes the largest; a row of
// only compact widgets takes their tallest natural height; the other rows
// share the screen, or keep their largest MinHeight and scroll.
func layoutPanes(panes []config.Pane, kind func(string) (widgets.Type, bool), dw, vh int) ([]render.Rect, int) {
	type row struct {
		idx   []int
		units int
		h     int // fixed or compact height; 0 shares the screen
		min   int // a shared row's largest MinHeight
	}
	sizes := make([]paneSize, len(panes))
	var rows []row
	var cur row
	for i, p := range panes {
		sizes[i] = sizeOf(p, kind)
		u := packedUnits(p, sizes[i], dw)
		if cur.units+u > rowUnits {
			rows = append(rows, cur)
			cur = row{}
		}
		cur.idx = append(cur.idx, i)
		cur.units += u
	}
	if len(cur.idx) > 0 {
		rows = append(rows, cur)
	}

	// x positions first: a compact row's height can depend on its widths.
	rects := make([]render.Rect, len(panes))
	for ri := range rows {
		r := &rows[ri]
		n := len(r.idx)
		avail := dw - 2*edgeMargin - colGap*(n-1)
		cum := 0
		for k, i := range r.idx {
			u := packedUnits(panes[i], sizes[i], dw)
			x0 := edgeMargin + avail*cum/r.units + colGap*k
			cum += u
			x1 := edgeMargin + avail*cum/r.units + colGap*k
			rects[i] = render.Rect{X: x0, W: x1 - x0}
		}
		allCompact := true
		for _, i := range r.idx {
			r.h = max(r.h, panes[i].Height)
			r.min = max(r.min, sizes[i].minH)
			allCompact = allCompact && sizes[i].compact()
		}
		if r.h == 0 && allCompact {
			for _, i := range r.idx {
				r.h = max(r.h, sizes[i].natural(panes[i], rects[i].W, vh))
			}
		}
	}

	nFlex, sumFixed := 0, 0
	for _, r := range rows {
		if r.h > 0 {
			sumFixed += r.h
		} else {
			nFlex++
		}
	}
	shareH := vh - rowGap*max(0, len(rows)-1)
	flexH, extra, scroll := 0, 0, false
	if nFlex > 0 {
		flexH = (shareH - sumFixed) / nFlex
		for _, r := range rows {
			scroll = scroll || (r.h == 0 && flexH < r.min)
		}
		if !scroll {
			extra = shareH - sumFixed - flexH*nFlex
		}
	}
	y := 0
	for _, r := range rows {
		h := r.h
		if h == 0 {
			if scroll { // fixed rows, two to a screen, that scroll
				h = max(r.min, shareH/2)
			} else {
				h = flexH
				if extra > 0 { // spread the remainder so rows fill the screen
					h++
					extra--
				}
			}
		}
		for _, i := range r.idx {
			rc := &rects[i]
			rc.Y, rc.H = y, h
			if s := sizes[i]; s.compact() {
				if nat := s.natural(panes[i], rc.W, vh); nat < h {
					rc.Y, rc.H = y+(h-nat)/2, nat
				}
			}
		}
		y += h + rowGap
	}
	y -= rowGap
	return rects, max(y, vh)
}

// packedUnits is p's width in twelfths after widening to its MinWidth on a
// dashboard dw columns wide.
func packedUnits(p config.Pane, s paneSize, dw int) int {
	u, ok := widthUnits[p.Width]
	if !ok { // validation rules this out; lay it out as a half
		u = widthUnits[""]
	}
	if unitWidth(u, dw) >= s.minW {
		return u
	}
	for _, step := range widenSteps {
		if step <= u {
			continue
		}
		u = step
		if unitWidth(u, dw) >= s.minW {
			return u
		}
	}
	return rowUnits
}
