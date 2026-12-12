package main

import (
	"fmt"
	"strings"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/picture"
)

// The landing page's picture: one terminal window split in two, a dashboard
// on the left and the agent that edits it on the right. The dashboard is
// real; the agent's side is written here.
const (
	dashCols   = 100
	agentCols  = 54
	windowRows = 46
)

// window draws the picture from the demo dashboard's four charts.
func window(demo []byte) ([]byte, error) {
	d, err := config.Parse(demo)
	if err != nil {
		return nil, err
	}
	d.Name, d.Panes = "gateway", d.Panes[:4]
	s, err := draw(d, dashCols, windowRows)
	if err != nil {
		return nil, err
	}
	split(s, agentPane())
	return inWindow(s, "~/dashboards"), nil
}

// The agent's colors, as Claude Code shows them.
const (
	agentWhite  = "#ffffff"
	agentText   = "#d6d6dc"
	agentDim    = "#8c8c96"
	agentClay   = "#d77757"
	agentGreen  = "#4eba65"
	agentPrompt = "#262a38"
	agentAdded  = "#17401f"
)

// agentPane is Claude Code building the dashboard with someone. The lines it
// adds are the demo's, so the two sides agree.
func agentPane() *picture.Screen {
	s := picture.New(agentCols, windowRows)
	y := 1
	put := func(x int, text, fg string, bold bool) int {
		for _, r := range text {
			c := s.At(x, y)
			c.Ch, c.Fg, c.Bold = r, fg, bold
			x++
		}
		return x
	}
	fill := func(x int, bg string) {
		for ; x < agentCols-1; x++ {
			s.At(x, y).Bg = bg
		}
	}
	tool := func(name, arg string) {
		put(1, "●", agentGreen, false)
		x := put(3, name, agentWhite, true)
		put(x, "("+arg+")", agentText, false)
		y++
	}
	result := func(text string) {
		put(3, "⎿", agentDim, false)
		put(6, text, agentText, false)
		y++
	}
	say := func(lines ...string) {
		put(1, "●", agentWhite, false)
		for _, l := range lines {
			put(3, l, agentText, false)
			y++
		}
	}

	put(1, " ▐▛███▜▌", agentClay, false)
	put(13, "Claude Code", agentWhite, true)
	y++
	put(1, "▝▜█████▛▘", agentClay, false)
	put(13, "Opus 5.5", agentDim, false)
	y++
	put(1, "  ▘▘ ▝▝", agentClay, false)
	put(13, "~/dashboards", agentDim, false)
	y += 2
	ask := func(text string) {
		fill(1, agentPrompt)
		put(1, "❯", agentDim, false)
		put(3, text, agentWhite, false)
		y += 2
	}
	update := func(hidden int, lines ...string) {
		tool("Update", "gateway.yaml")
		n := fmt.Sprintf("Added %d lines", len(lines)+hidden)
		if len(lines)+hidden == 1 {
			n = "Added 1 line"
		}
		result(n)
		for _, l := range lines {
			fill(6, agentAdded)
			put(7, "+", agentGreen, false)
			put(9, l, agentText, false)
			y++
		}
		if hidden > 0 {
			put(6, fmt.Sprintf("… +%d lines", hidden), agentDim, false)
			y++
		}
		y++
	}

	ask("split the gateway chart by status code")
	tool("Skill", "termetry")
	result("Successfully loaded skill")
	y++
	update(0, "    split: GatewayResponseCodeCategory")
	ask("show availability as a percent, in cooler colors")
	update(0, "  theme: lagoon", "  fields:", "    defaults:", "      unit: percent")
	ask("now add gateway capacity by region")
	update(5,
		"- title: gateway capacity",
		"  type: line",
		"  query:",
		"    metric: Capacity",
		"    aggregation: avg",
		"    split: Location",
	)
	tool("Bash", "termetry check gateway")
	result("4 ok, 0 warnings, 0 errors")
	y++
	say("Done. It's on your dashboard, a line per region.")

	y = windowRows - 5
	rule := strings.Repeat("─", agentCols-2)
	put(1, rule, agentDim, false)
	y++
	put(1, "❯", agentText, false)
	put(3, "█", agentText, false)
	y++
	put(1, rule, agentDim, false)
	y++
	put(3, "? for shortcuts", agentDim, false)
	return s
}

// split puts a second pane to the right of the screen, after a divider. Its
// empty background is the screen's.
func split(s, right *picture.Screen) {
	bg, dim := s.At(0, 0).Bg, "#3a3f52"
	for y := range s.Cells {
		s.Cells[y] = append(s.Cells[y], picture.Cell{Ch: '│', Fg: dim, Bg: bg})
		for _, c := range right.Cells[y] {
			if c.Bg == "" {
				c.Bg = bg
			}
			s.Cells[y] = append(s.Cells[y], c)
		}
	}
	s.W += 1 + right.W
}

// inWindow draws the whole screen inside a terminal window with a title.
func inWindow(s *picture.Screen, title string) []byte {
	const bar = 38
	W, H := s.W*picture.CellW+2*picture.Pad, s.H*picture.CellH+2*picture.Pad+bar
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="%s" font-size="14">`, W, H, W, H, picture.Mono)
	fmt.Fprintf(&b, `<rect x=".5" y=".5" width="%d" height="%d" rx="12" fill="%s"/>`, W-1, H-1, s.At(0, 0).Bg)
	for i, c := range []string{"#ff5f57", "#febc2e", "#28c840"} {
		fmt.Fprintf(&b, `<circle cx="%d" cy="19" r="6" fill="%s"/>`, 22+20*i, c)
	}
	fmt.Fprintf(&b, `<text x="%d" y="24" text-anchor="middle" fill="%s">%s</text><path d="M1 %d.5H%d" stroke="#262a38"/>`, W/2, agentDim, title, bar-1, W-1)
	b.WriteString(strings.Replace(string(s.SVGRows(0, s.H)), "<svg ", fmt.Sprintf(`<svg y="%d" `, bar), 1))
	// last, so the screen's background doesn't cover it
	fmt.Fprintf(&b, `<rect x=".5" y=".5" width="%d" height="%d" rx="12" fill="none" stroke="#3a3f52"/></svg>`+"\n", W-1, H-1)
	return []byte(b.String())
}
