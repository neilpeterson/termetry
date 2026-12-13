package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/picture"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/render/pixels"
)

// Export (#286), after Grafana's Export as image: `x` exports the selected
// pane, or with none selected the whole dashboard, as on screen (theme,
// zoom, sort), with charts drawn as images whatever the terminal draws.
// A small menu copies a PNG to the clipboard or saves a PNG or SVG in the
// Downloads folder.

type exportState struct {
	open bool
	idx  int
	pane int    // the pane to export; -1 = the whole dashboard
	what string // its title, or the dashboard's name
}

var exportItems = []struct{ key, desc string }{
	{"c", "copy PNG"},
	{"p", "save PNG"},
	{"s", "save SVG"},
}

// exportMsg is an export's outcome, for the header note.
type exportMsg struct{ note string }

func (m *Model) openExport() tea.Cmd {
	if len(m.ps) == 0 {
		m.setNote("nothing to export")
		return nil
	}
	m.exp = exportState{open: true, pane: -1, what: m.dash.Name}
	if p := m.selectedPane(); p != nil {
		m.exp.pane, m.exp.what = m.sel.pos, p.spec.Title
	}
	return nil
}

func (m *Model) exportKey(k string) tea.Cmd {
	x := &m.exp
	switch k {
	case "esc", "x", "q":
		x.open = false
	case "up", "k":
		x.idx = max(0, x.idx-1)
	case "down", "j":
		x.idx = min(len(exportItems)-1, x.idx+1)
	case "enter":
		return m.runExport(x.idx)
	default:
		for i, it := range exportItems {
			if k == it.key {
				return m.runExport(i)
			}
		}
	}
	return nil
}

// runExport draws the picture now, on the UI loop, and encodes and saves
// or copies it in the background.
func (m *Model) runExport(i int) tea.Cmd {
	x := m.exp
	m.exp.open = false
	s, crop, err := m.Picture(x.pane)
	if err != nil {
		m.setNote("can't export: " + err.Error())
		return nil
	}
	m.setNote(map[int]string{0: "copying PNG…", 1: "saving PNG…", 2: "saving SVG…"}[i])
	base := fileBase(m.dash.Name, x.pane >= 0, x.what, m.o.Now())
	dir, copyPNG := m.o.Downloads, m.o.Copy
	return func() tea.Msg {
		var b []byte
		var err error
		ext := ".png"
		if i == 2 {
			b, ext = s.SVG(crop), ".svg"
		} else if b, err = s.PNG(crop); err != nil {
			return exportMsg{"can't export: " + err.Error()}
		}
		if i == 0 {
			if err := copyPNG(b); err != nil {
				return exportMsg{"can't copy: " + err.Error() + " (p saves it instead)"}
			}
			return exportMsg{fmt.Sprintf("copied %s as PNG", x.what)}
		}
		path, err := saveNew(dir, base, ext, b)
		if err != nil {
			return exportMsg{"can't save: " + err.Error()}
		}
		return exportMsg{"saved " + path}
	}
}

// Picture draws the dashboard (pane < 0) or one pane full screen, as a
// terminal with Kitty graphics shows it: the dashboard has every pane,
// not only those on screen, and its header. crop reports a picture that
// starts at its pane (a pane's leaves the header out). The screen's state
// (theme, zoom, sort, an isolated series) is kept; the selection, hover,
// key hints and panels are left out.
func (m *Model) Picture(pane int) (*picture.Screen, bool, error) {
	if m.w == 0 {
		return nil, false, errors.New("nothing drawn yet")
	}
	if pane >= len(m.ps) {
		return nil, false, fmt.Errorf("no pane %d", pane+1)
	}
	saved := *m
	defer func() { *m = saved }()
	m.o.Pixels = pixels.New(true, picture.CellW*2, picture.CellH*2) // no Send: charts draw inline
	m.o.Pixels.Resend = true                                        // however long drawing takes (#292)
	m.hover, m.showHints, m.note, m.ball = -1, false, "", false
	m.drag.on, m.help.open, m.exp.open = false, false, false
	if pane >= 0 {
		m.sel = selection{pos: pane, full: true}
	} else {
		m.sel, m.shotAll = selection{}, true
	}
	m.View() // queues the images
	frame := m.View()
	h := m.h
	if m.canvas != nil {
		h = m.canvas.H
	}
	s, err := picture.Parse(frame, m.w, h)
	if err != nil {
		return nil, false, err
	}
	if strings.Contains(s.Plain(), "terminal too small") {
		return nil, false, fmt.Errorf("the terminal is too small: at least %dx%d", MinW, MinH)
	}
	return s, pane >= 0, nil
}

// LoadAll fetches every pane now and waits for the data: for a picture
// taken without a terminal (termetry export, the docs site). Timers never
// run, so nothing refreshes.
func (m *Model) LoadAll() { settle(m, m.load()) }

// settle runs what cmd starts and feeds the data back in.
func settle(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			settle(m, c)
		}
	case data.Msg:
		_, next := m.Update(msg)
		settle(m, next)
	}
}

// fileBase names an export: the dashboard, the pane's title when it's one
// pane, and the time, as file-name-safe words (web-app-requests-20261212-1407).
func fileBase(dash string, isPane bool, pane string, now time.Time) string {
	parts := []string{Slug(dash)}
	if isPane {
		parts = append(parts, Slug(pane))
	}
	return strings.Join(append(parts, now.Format("20060102-150405")), "-")
}

// Slug makes a name file-name-safe: letters and digits, lowercased; every
// other run becomes one dash. Empty is "termetry".
func Slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
		if b.Len() >= 60 {
			break
		}
	}
	if b.Len() == 0 {
		return "termetry"
	}
	return b.String()
}

// saveNew writes b to a new file in dir: base+ext, or base-2+ext and on if
// that exists. It never replaces a file or writes through a link (#263).
func saveNew(dir, base, ext string, b []byte) (string, error) {
	for n := 1; n < 100; n++ {
		name := base + ext
		if n > 1 {
			name = fmt.Sprintf("%s-%d%s", base, n, ext)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(b)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("%s: too many files named %s", dir, base)
}

// DownloadsDir is where exports are saved, as a browser's downloads are:
// $XDG_DOWNLOAD_DIR, else Downloads in the home folder, else the current
// folder.
func DownloadsDir() string {
	if d := os.Getenv("XDG_DOWNLOAD_DIR"); d != "" {
		return d
	}
	if home, err := os.UserHomeDir(); err == nil {
		d := filepath.Join(home, "Downloads")
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// drawExport renders the export menu as a small panel at the top center.
func (m *Model) drawExport(c *render.Canvas, view render.Rect) render.Rect {
	if !m.exp.open {
		return render.Rect{}
	}
	title := " export · " + m.exp.what + " "
	foot := " ↑↓ pick · enter go · esc close "
	w := min(view.W-4, max(36, len([]rune(foot))+4, len([]rune(title))+4))
	r := render.Rect{X: view.X + (view.W-w)/2, Y: view.Y + 1, W: w, H: len(exportItems) + 4}
	c.Fill(r, render.TipBg)
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c.Set(x, y, ' ', render.Text, false)
		}
	}
	accent := m.baseTheme().G[1]
	c.Frame(r, render.Lerp(render.Border, accent, 0.7))
	c.Text(r.X+2, r.Y, render.Clip(title, r.W-4), render.Title, true)
	c.Text(r.X+2, r.Y+r.H-1, render.Clip(foot, r.W-4), render.Dim, false)
	for i, it := range exportItems {
		y := r.Y + 2 + i
		if i == m.exp.idx {
			for x := r.X + 1; x < r.X+r.W-1; x++ {
				c.Paint(x, y, render.Lerp(render.TipBg, accent, 0.3))
			}
		}
		x := c.Text(r.X+3, y, it.key, accent, true)
		c.Text(x+2, y, it.desc, render.Text, false)
	}
	return r
}
