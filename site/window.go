package main

import (
	"fmt"
	"strings"

	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/picture"
)

// The landing page's picture: one terminal window split in two, the demo
// dashboard on the left and the agent that edits it on the right. The
// dashboard is real; the agent's side is written here.
const (
	dashCols  = 100
	agentCols = 54
)

// window draws the picture from the whole demo dashboard, as termetry demo
// opens it, as tall as the dashboard is at dashCols.
func window(demo []byte) ([]byte, error) {
	d, err := config.Parse(demo)
	if err != nil {
		return nil, err
	}
	s, err := drawWhole(d, dashCols)
	if err != nil {
		return nil, err
	}
	split(s, agentPane(len(d.Panes), s.H))
	return inWindow(s, "~/dashboards"), nil
}

// drawWhole draws d at the fewest rows that show every pane without
// scrolling: shorter, and a scrollbar appears in the screen's last column;
// taller, and the panes that share the screen only stretch.
func drawWhole(d *config.Dashboard, cols int) (*picture.Screen, error) {
	scrolls := func(s *picture.Screen) bool {
		for y := range s.H {
			if s.At(cols-1, y).Ch != ' ' {
				return true
			}
		}
		return false
	}
	// from a guess, doubled until it fits; then the fewest rows that do
	lo, hi := 18, exampleRows(d) // 18 is the smallest screen termetry draws
	draw := open(d, cols, hi)
	var fit *picture.Screen
	for {
		s, err := draw(cols, hi)
		if err != nil {
			return nil, err
		}
		if !scrolls(s) {
			fit = s
			break
		}
		if hi > 1000 {
			return nil, fmt.Errorf("%q doesn't fit in %d rows", d.Name, hi)
		}
		lo, hi = hi+1, 2*hi
	}
	for lo < hi {
		mid := (lo + hi) / 2
		s, err := draw(cols, mid)
		if err != nil {
			return nil, err
		}
		if scrolls(s) {
			lo = mid + 1
		} else {
			hi, fit = mid, s
		}
	}
	return fit, nil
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

// An edit is the lines the agent adds to the demo, each exactly as it is in
// examples/cluster.yaml (a test checks), and how many more it adds unshown.
type edit struct {
	ask    string
	lines  []string
	hidden int
}

// edits are the agent's script: building the demo with someone.
var edits = []edit{
	{ask: "split requests per second by status code", lines: []string{
		"      promql: sum by (code) (rate(http_requests_total[$__rate_interval]))",
		`      legend: "{{code}}"`,
	}},
	{ask: "show memory by namespace as a pie, top 3", lines: []string{
		"    type: pie",
		"    options:",
		"      limit: 3",
	}},
	{ask: "now add restarts by pod over the last hour", hidden: 5, lines: []string{
		"  - title: restarts (1h)",
		"    type: bar",
		"    query:",
		"      kind: instant",
		"      promql: topk(6, sum by (pod) (increase(kube_pod_container_status_restarts_total[1h])))",
	}},
}

// agentPane is Claude Code building the demo dashboard with someone, rows
// high; panes is how many the demo has, for termetry check's answer.
func agentPane(panes, rows int) *picture.Screen {
	s := picture.New(agentCols, rows)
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
	update := func(e edit) {
		tool("Update", "cluster.yaml")
		n := len(e.lines) + e.hidden
		if n == 1 {
			result("Added 1 line")
		} else {
			result(fmt.Sprintf("Added %d lines", n))
		}
		// shown as a diff does: indented as in the file, less the edit's
		// own indent, and wrapped at the pane's edge
		indent := len(e.lines[0])
		for _, l := range e.lines {
			indent = min(indent, len(l)-len(strings.TrimLeft(l, " ")))
		}
		for _, l := range e.lines {
			for i, part := range wrap(l[indent:], agentCols-1-9) {
				fill(6, agentAdded)
				if i == 0 {
					put(7, "+", agentGreen, false)
				}
				put(9, part, agentText, false)
				y++
			}
		}
		if e.hidden > 0 {
			put(6, fmt.Sprintf("… +%d lines", e.hidden), agentDim, false)
			y++
		}
		y++
	}

	for i, e := range edits {
		ask(e.ask)
		if i == 0 {
			tool("Skill", "termetry")
			result("Successfully loaded skill")
			y++
		}
		update(e)
	}
	tool("Bash", "termetry check cluster")
	result(fmt.Sprintf("%d ok, 0 warnings, 0 errors", panes))
	y++
	say("Done. It's on your dashboard, a bar per pod.")

	y = rows - 5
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

// wrap breaks a line into pieces at most w wide, as a terminal wraps it at
// its edge, the pieces after the first indented past the line's own indent.
func wrap(l string, w int) []string {
	lead := strings.Repeat(" ", len(l)-len(strings.TrimLeft(l, " "))+2)
	var out []string
	for len(l) > w {
		out = append(out, l[:w])
		l = lead + l[w:]
	}
	return append(out, l)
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
