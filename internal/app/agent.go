package app

import (
	"path/filepath"

	"github.com/neilpeterson/termetry/internal/render"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/clipboard"
	"github.com/neilpeterson/termetry/internal/handoff"
)

// The a key (#337): open the user's own coding agent beside the
// dashboard, with the termetry skill ready, or go back to the one it opened.
// A missing skill is installed only after asking, once a session per agent;
// an outdated one is updated.

type agentMsg struct {
	res handoff.Result
	err error
}

// agentAsk is the question before installing a missing skill.
type agentAsk struct {
	req handoff.Request
	dir string
}

// quit closes the agent termetry opened in Rex, if any (the agent's session
// belongs to the dashboard's), then quits. A block that's already gone is
// fine: closing it fails quietly.
func (m *Model) quit() tea.Cmd {
	if m.agentBlock != "" {
		if rex := handoff.DetectRex(); rex != nil {
			rex.Close(m.agentBlock)
		}
	}
	return tea.Quit
}

func (m *Model) openAgent() tea.Cmd {
	if m.o.Demo != nil || m.o.Path == "" {
		m.setNote("no dashboard file for an agent to edit: termetry new <name> makes one")
		return nil
	}
	a, err := handoff.Choose(m.o.Agent.Name, m.o.Agent.Command)
	if err != nil {
		m.setNote(err.Error())
		return nil
	}
	req := handoff.Request{Agent: a, Version: m.o.Version, Path: m.o.Path, Rex: handoff.DetectRex(), Block: m.agentBlock, Split: m.o.Agent.Split, Brief: m.o.AgentBrief}
	if req.Rex == nil || req.Block == "" || !req.Rex.Alive(req.Block) {
		if dir, missing := handoff.SkillMissing(a, filepath.Dir(m.o.Path), m.o.Version); missing && !m.skillAsked[a.Name] {
			m.ask = &agentAsk{req: req, dir: dir}
			return nil
		}
	}
	return m.startAgent(req)
}

// askKey answers the install question: y or enter installs, n opens the
// agent without the skill, esc cancels (nothing opens, and the next a asks
// again).
func (m *Model) askKey(k string) tea.Cmd {
	req := m.ask.req
	switch k {
	case "y", "Y", "enter":
		req.Install = true
	case "n", "N":
	case "esc":
		m.ask = nil
		return nil
	default:
		return nil
	}
	if m.skillAsked == nil {
		m.skillAsked = map[string]bool{}
	}
	m.skillAsked[req.Agent.Name] = true
	m.ask = nil
	return m.startAgent(req)
}

// drawAsk draws the install question centered over the dashboard until it's
// answered: an image card where the terminal draws images, as the ? panel
// is, else a text popup.
func (m *Model) drawAsk(c *render.Canvas, view render.Rect) render.Rect {
	if m.ask == nil {
		return render.Rect{}
	}
	if r, ok := m.drawAskCard(c, view); ok {
		return r
	}
	agent := m.ask.req.Agent.Display
	paras := []string{
		agent + " doesn't have the termetry skill yet. The skill teaches it termetry's dashboard format, which pane suits which question, how to write each source's queries, and to check its work with termetry check.",
		"termetry installs it in " + m.ask.dir + ". After that it's updated whenever you upgrade termetry.",
	}
	keys := [][2]string{{"y  enter", "install it and open " + agent}, {"n", "open " + agent + " without it"}, {"esc", "cancel and go back to the dashboard"}}
	w := min(view.W-4, 70)
	tw := w - 6
	var lines []string
	for i, p := range paras {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, wrap(p, tw)...)
	}
	h := len(lines) + len(keys) + 5
	r := render.Rect{X: view.X + (view.W-w)/2, Y: view.Y + max(1, (view.H-h)/2), W: w, H: min(h, view.H-1)}
	c.Fill(r, render.TipBg)
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
		}
	}
	g := m.baseTheme().G
	c.Frame(r, render.Lerp(render.Border, g[1], 0.7))
	c.Text(r.X+2, r.Y, render.Clip(" install the termetry skill? ", r.W-4), render.Title, true)
	c.Text(r.X+2, r.Y+r.H-1, render.Clip(" asked once a session ", r.W-4), render.Dim, false)
	y, bottom := r.Y+2, r.Y+r.H-1
	for _, l := range lines {
		if y >= bottom {
			return r
		}
		c.Text(r.X+3, y, l, render.Text, false)
		y++
	}
	y++
	for _, k := range keys {
		if y >= bottom {
			break
		}
		c.Text(r.X+3, y, k[0], render.Accent, true)
		c.Text(r.X+3+11, y, render.Clip(k[1], tw-11), render.Dim, false)
		y++
	}
	return r
}

func (m *Model) startAgent(req handoff.Request) tea.Cmd {
	m.setNote("opening " + req.Agent.Display + "…")
	return func() tea.Msg {
		res, err := handoff.Open(req)
		if err == nil && res.Command != "" {
			if cerr := clipboard.CopyText(res.Command); cerr == nil {
				res.Note += ": the command is on your clipboard"
			} else {
				res.Note += ": " + res.Command
			}
		}
		return agentMsg{res, err}
	}
}

func (m *Model) onAgent(msg agentMsg) {
	if msg.err != nil {
		m.setNote("can't open the agent: " + msg.err.Error())
		return
	}
	if msg.res.Block != "" {
		m.agentBlock = msg.res.Block
	}
	m.setNote(msg.res.Note)
}
