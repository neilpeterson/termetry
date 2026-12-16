package main

import (
	"fmt"
	"html"
	"strings"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/picture"
)

// The landing page's picture: a terminal window split in two, the demo
// dashboard on the left and Claude Code editing it in a narrow pane on the
// right. The dashboard is real, drawn as termetry demo opens it in a large
// terminal; the agent's side is written here.
const (
	dashCols  = 190
	dashRows  = 73
	agentCols = 56
)

// window draws the picture from the whole demo dashboard, over its own range.
func window(demo []byte) ([]byte, error) {
	d, err := config.Parse(demo, catalog.Catalog{})
	if err != nil {
		return nil, err
	}
	s, err := drawWhole(d)
	if err != nil {
		return nil, err
	}
	a, err := agentPane(demo, len(d.Panes), dashRows)
	if err != nil {
		return nil, err
	}
	return inWindow(s, a), nil
}

// drawWhole draws d at dashCols by dashRows, which must show every pane: a
// dashboard that scrolls draws a scrollbar in the screen's last column.
func drawWhole(d *config.Dashboard) (*picture.Screen, error) {
	rng := d.Range
	if rng == "" {
		rng = "4h"
	}
	s, err := open(d, rng, dashCols, dashRows)(dashCols, dashRows)
	if err != nil {
		return nil, err
	}
	for y := range s.H {
		if s.At(dashCols-1, y).Ch != ' ' {
			return nil, fmt.Errorf("%q doesn't fit in %dx%d: it scrolls", d.Name, dashCols, dashRows)
		}
	}
	return s, nil
}

// The agent's colors, as Claude Code shows them.
const (
	agentWhite  = "#ffffff"
	agentText   = "#d6d6dc"
	agentDim    = "#8c8c96"
	agentClay   = "#d77757"
	agentGreen  = "#4eba65"
	agentAmber  = "#e5a54b"
	agentPrompt = "#262a38"
	agentAdded  = "#0f2e19"
)

// An edit is a turn of the conversation: what was asked, and the lines of
// examples/cluster.yaml it changed, shown as Claude Code's diff shows them.
// Lines starting with + are added; the others are context. Together they
// are a run of the file's lines (a test checks), so the line numbers are
// the file's.
type edit struct {
	ask   string
	skill bool // loads the termetry skill first
	diff  []string
	done  string
}

// edits are the agent's script: finishing the demo with someone.
var edits = []edit{
	{
		ask: "show memory by namespace as a pie, top 3", skill: true,
		diff: []string{
			"  - title: memory by namespace",
			"+    type: pie",
			`    caption: ""`,
			"    width: 1/4",
			"    height: 16",
			"+    options:",
			"+      limit: 3",
		},
		done: "Memory is now a pie: the top 3 namespaces, then other.",
	},
	{
		ask: "now add restarts by pod over the last hour",
		diff: []string{
			"+  - title: restarts (1h)",
			"+    type: bar",
			`+    caption: ""`,
			"+    width: 1/4",
			"+    height: 16",
			"+    query:",
			"+      connection: cluster",
			"+      kind: instant",
			"+      promql: topk(6, sum by (pod) (increase(kube_pod_container_status_restarts_total[1h])))",
			`+      legend: "{{pod}}"`,
		},
		done: "Restarts sit beside the pie, a bar per pod.",
	},
	{
		ask: "color node cpu: warn at 70%, critical at 90%",
		diff: []string{
			"        - match: value",
			"          unit: percent",
			"          display: meter",
			"+          thresholds:",
			"+            warn: 70",
			"+            critical: 90",
		},
		done: "Nodes over 70% cpu turn amber, over 90% red.",
	},
}

// firstLine is the line number in src where the diff's lines start, or 0
// when they aren't a run of its lines.
func firstLine(src []byte, diff []string) int {
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	for i := range lines {
		if i+len(diff) > len(lines) {
			break
		}
		ok := true
		for j, l := range diff {
			if lines[i+j] != strings.TrimPrefix(l, "+") {
				ok = false
				break
			}
		}
		if ok {
			return i + 1
		}
	}
	return 0
}

// agentPane is Claude Code finishing the demo dashboard (src) with someone,
// rows high; panes is how many the demo has, for termetry check's answer.
func agentPane(src []byte, panes, rows int) (*picture.Screen, error) {
	s := picture.New(agentCols, rows)
	bottom := rows - 4 // the prompt box
	y, over := 1, false
	put := func(x int, text, fg string, bold bool) int {
		if y >= bottom {
			over = true
			return x
		}
		for _, r := range text {
			if x >= agentCols-1 {
				break
			}
			c := s.At(x, y)
			c.Ch, c.Fg, c.Bold = r, fg, bold
			x++
		}
		return x
	}
	fill := func(x int, bg string) {
		if y >= bottom {
			return
		}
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
	say := func(text string) {
		put(1, "●", agentWhite, false)
		for _, l := range wrap(text, agentCols-4, 0) {
			put(3, l, agentText, false)
			y++
		}
		y++
	}
	ask := func(text string) {
		fill(1, agentPrompt)
		put(1, ">", agentDim, false)
		put(3, text, agentWhite, false)
		y += 2
	}

	put(1, " ▐▛███▜▌", agentClay, false)
	x := put(12, "Claude Code", agentWhite, true)
	put(x+1, "v2.1.332", agentDim, false)
	y++
	put(1, "▝▜█████▛▘", agentClay, false)
	put(12, "Opus 5.5 · Claude Max", agentDim, false)
	y++
	put(1, "  ▘▘ ▝▝", agentClay, false)
	put(12, "~/dashboards", agentDim, false)
	y += 2

	for _, e := range edits {
		ask(e.ask)
		if e.skill {
			tool("Skill", "termetry")
			result("Successfully loaded skill")
			y++
		}
		n := firstLine(src, e.diff)
		if n == 0 {
			return nil, fmt.Errorf("the agent's edit for %q isn't a run of the demo's lines", e.ask)
		}
		added := 0
		for _, l := range e.diff {
			if strings.HasPrefix(l, "+") {
				added++
			}
		}
		tool("Update", "cluster.yaml")
		if added == 1 {
			result("Added 1 line")
		} else {
			result(fmt.Sprintf("Added %d lines", added))
		}
		const num, sign, text = 6, 11, 13 // columns of the diff
		for i, l := range e.diff {
			plus := strings.HasPrefix(l, "+")
			for j, part := range wrap(strings.TrimPrefix(l, "+"), agentCols-1-text, 2) {
				fg := agentDim
				if plus {
					fill(num, agentAdded)
					fg = agentText
				}
				if j == 0 {
					put(num, fmt.Sprintf("%4d", n+i), agentDim, false)
					if plus {
						put(sign, "+", agentGreen, false)
					}
				}
				put(text, part, fg, false)
				y++
			}
		}
		y++
		tool("Bash", "termetry check cluster")
		result(fmt.Sprintf("%d ok, 0 warnings, 0 errors", panes))
		y++
		say(e.done)
	}
	if over {
		return nil, fmt.Errorf("the agent's conversation doesn't fit in %d rows", rows)
	}

	y, bottom = bottom, rows
	rule := strings.Repeat("─", agentCols-2)
	put(1, rule, agentDim, false)
	y++
	put(1, "❯", agentText, false)
	put(3, "█", agentText, false)
	y++
	put(1, rule, agentDim, false)
	y++
	x = put(1, "▸▸ auto mode on", agentAmber, false)
	put(x, " (shift+tab to cycle)", agentDim, false)
	return s, nil
}

// wrap breaks a line into pieces at most w wide: at spaces when there are
// any (prose), else at w as a terminal wraps code, the pieces after the
// first indented past the line's own indent by more.
func wrap(l string, w, more int) []string {
	lead := strings.Repeat(" ", len(l)-len(strings.TrimLeft(l, " "))+more)
	var out []string
	for len(l) > w {
		cut := w
		if more == 0 {
			if i := strings.LastIndex(l[:w+1], " "); i > 0 {
				cut = i
			}
		}
		out = append(out, l[:cut])
		l = lead + strings.TrimLeft(l[cut:], " ")
	}
	return append(out, l)
}

// The window's chrome, in pixels: a terminal app with a title bar and a
// tab, and its two panes side by side, each with a header of its own.
const (
	titleBar   = 46
	paneHeader = 32
	margin     = 10
	chromeBg   = "#121419"
	chromeLine = "#2a2e38"
	chromeText = "#c9ccd6"
	chromeIcon = "#5f6372"
	sans       = "-apple-system,BlinkMacSystemFont,'Segoe UI',Helvetica,Arial,sans-serif"
)

// inWindow draws the dashboard and the agent side by side in the window.
func inWindow(dash, agent *picture.Screen) []byte {
	dw, aw := dash.W*picture.CellW+2*picture.Pad, agent.W*picture.CellW+2*picture.Pad
	h := dash.H*picture.CellH + 2*picture.Pad
	W := margin + dw + margin + aw + margin
	H := titleBar + paneHeader + h + margin
	bg := dash.At(0, 0).Bg
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="%s" font-size="14">`, W, H, W, H, picture.Mono)
	fmt.Fprintf(&b, `<rect x=".5" y=".5" width="%d" height="%d" rx="12" fill="%s"/>`, W-1, H-1, chromeBg)

	// title bar: the window's buttons (unfocused), a sidebar button, the tab
	for i := range 3 {
		fmt.Fprintf(&b, `<circle cx="%d" cy="23" r="6.5" fill="#3d4049"/>`, 24+22*i)
	}
	fmt.Fprintf(&b, `<rect x="118.5" y="16.5" width="15" height="13" rx="2.5" fill="none" stroke="%s" stroke-width="1.4"/><path d="M118.5 21.5H133.5" stroke="%s" stroke-width="1.4"/>`, chromeIcon, chromeIcon)
	fmt.Fprintf(&b, `<rect x="150" y="9" width="240" height="28" rx="8" fill="#1c1f27"/>`)
	promptIcon(&b, 164, 17, agentClay)
	fmt.Fprintf(&b, `<text x="188" y="28" font-family="%s" fill="%s">termetry <tspan fill="%s">~</tspan></text>`, sans, chromeText, chromeIcon)
	fmt.Fprintf(&b, `<path d="M%d 17v12M%d 23h12" stroke="%s" stroke-width="1.5"/>`, W-30, W-36, chromeIcon)

	pane := func(x, w int, title func(x, y int), s *picture.Screen) {
		y := titleBar
		fmt.Fprintf(&b, `<rect x="%d.5" y="%d.5" width="%d" height="%d" rx="8" fill="%s" stroke="%s"/>`, x, y, w-1, paneHeader+h-1, bg, chromeLine)
		title(x+14, y+10)
		paneIcons(&b, x+w-20, y+16)
		svg := strings.Replace(string(s.SVGRows(0, s.H)), "<svg ", fmt.Sprintf(`<svg x="%d" y="%d" `, x, y+paneHeader), 1)
		b.WriteString(svg)
	}
	pane(margin, dw, func(x, y int) {
		promptIcon(&b, x, y+1, chromeText)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" fill="%s">termetry <tspan fill="%s">~</tspan></text>`, x+22, y+11, sans, chromeText, chromeIcon)
	}, dash)
	pane(margin+dw+margin, aw, func(x, y int) {
		// Claude Code's mark, an asterisk
		cx, cy := x+6, y+6
		fmt.Fprintf(&b, `<path d="M%d %dv13M%.1f %.1fl11.3 6.5M%.1f %.1fl-11.3 6.5" stroke="%s" stroke-width="1.8" stroke-linecap="round"/>`,
			cx, cy-6, float64(cx)-5.65, float64(cy)-3.25, float64(cx)+5.65, float64(cy)-3.25, agentClay)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" fill="%s">%s</text>`, x+20, y+11, sans, chromeText, html.EscapeString("Claude Code"))
	}, agent)

	// last, so nothing covers it
	fmt.Fprintf(&b, `<rect x=".5" y=".5" width="%d" height="%d" rx="12" fill="none" stroke="%s"/></svg>`+"\n", W-1, H-1, chromeLine)
	return []byte(b.String())
}

// promptIcon is a terminal's mark, >_, 16 wide at (x, y).
func promptIcon(b *strings.Builder, x, y int, color string) {
	fmt.Fprintf(b, `<path d="M%d %dl5 4.5-5 4.5M%d %dh7" fill="none" stroke="%s" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>`, x, y+1, x+7, y+11, color)
}

// paneIcons are a pane header's buttons, right to left from x: close,
// maximize, pop out, split down, split right; each about 12 square,
// centered on y.
func paneIcons(b *strings.Builder, x, y int) {
	st := fmt.Sprintf(`fill="none" stroke="%s" stroke-width="1.3" stroke-linecap="round"`, chromeIcon)
	at := func(i int) int { return x - 26*i - 6 }
	fmt.Fprintf(b, `<path d="M%d %dl10 10M%d %dl-10 10" %s/>`, at(0)+1, y-5, at(0)+11, y-5, st)
	fmt.Fprintf(b, `<path d="M%d %dh4v4M%d %dl-4 4M%d %dh-4v-4M%d %dl4 -4" %s/>`, at(1)+7, y-5, at(1)+11, y-5, at(1)+5, y+5, at(1)+1, y+5, st)
	fmt.Fprintf(b, `<rect x="%d.5" y="%d.5" width="8" height="8" rx="1.5" %s/><path d="M%d %dv-3h8v8h-3" %s/>`, at(2)+1, y-3, st, at(2)+4, y-4, st)
	fmt.Fprintf(b, `<rect x="%d.5" y="%d.5" width="12" height="10" rx="2" %s/><path d="M%d %d.5h12" %s/>`, at(3), y-5, st, at(3), y, st)
	fmt.Fprintf(b, `<rect x="%d.5" y="%d.5" width="12" height="10" rx="2" %s/><path d="M%d.5 %dv10" %s/>`, at(4), y-5, st, at(4)+6, y-5, st)
}
