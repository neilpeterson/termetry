package app

import (
	"strconv"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/neilpeterson/termetry/internal/render"
)

// textEdit is the query editor's text area (#181): a small editor for YAML
// drawn on the canvas like everything else. Lines never wrap; the view
// scrolls to keep the cursor in sight.
type textEdit struct {
	lines     [][]rune
	row, col  int
	top, left int         // the first line and column shown
	rows      int         // lines shown, for page keys (fit)
	drawn     render.Rect // where it was drawn, for clicks
}

const gutter = 4 // line numbers' columns

// click moves the cursor to the screen cell x, y.
func (t *textEdit) click(x, y int) {
	r := t.drawn
	t.row = max(0, min(len(t.lines)-1, t.top+y-r.Y))
	t.col = max(0, min(len(t.lines[t.row]), t.left+x-(r.X+gutter+1)))
}

func newTextEdit(s string) *textEdit {
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	t := &textEdit{}
	for _, l := range strings.Split(s, "\n") {
		t.lines = append(t.lines, []rune(l))
	}
	return t
}

// Value is the text, ending in a newline.
func (t *textEdit) Value() string {
	var b strings.Builder
	for _, l := range t.lines {
		b.WriteString(string(l))
		b.WriteByte('\n')
	}
	return b.String()
}

// Key edits or moves; it reports whether the text changed.
func (t *textEdit) Key(msg tea.KeyMsg) bool {
	line := t.lines[t.row]
	switch msg.Type {
	case tea.KeyRunes:
		t.insert(msg.Runes)
		return true
	case tea.KeySpace:
		t.insert([]rune{' '})
		return true
	case tea.KeyTab:
		t.insert([]rune("  ")) // YAML indents with spaces
		return true
	case tea.KeyShiftTab: // dedent the line
		n := 0
		for n < 2 && n < len(line) && line[n] == ' ' {
			n++
		}
		if n == 0 {
			return false
		}
		t.lines[t.row] = line[n:]
		t.col = max(0, t.col-n)
		return true
	case tea.KeyEnter:
		t.newline()
		return true
	case tea.KeyBackspace:
		switch {
		case t.col > 0:
			t.lines[t.row] = append(line[:t.col-1:t.col-1], line[t.col:]...)
			t.col--
		case t.row > 0:
			prev := t.lines[t.row-1]
			t.col = len(prev)
			t.lines[t.row-1] = append(prev[:len(prev):len(prev)], line...)
			t.lines = append(t.lines[:t.row], t.lines[t.row+1:]...)
			t.row--
		default:
			return false
		}
		return true
	case tea.KeyDelete:
		switch {
		case t.col < len(line):
			t.lines[t.row] = append(line[:t.col:t.col], line[t.col+1:]...)
		case t.row+1 < len(t.lines):
			t.lines[t.row] = append(line[:len(line):len(line)], t.lines[t.row+1]...)
			t.lines = append(t.lines[:t.row+1], t.lines[t.row+2:]...)
		default:
			return false
		}
		return true
	case tea.KeyCtrlUnderscore: // ctrl+/ in most terminals: toggle a comment
		return t.toggleComment()
	case tea.KeyCtrlK: // delete to the end of the line
		if t.col >= len(line) {
			return false
		}
		t.lines[t.row] = line[:t.col]
		return true
	case tea.KeyLeft:
		if t.col > 0 {
			t.col--
		} else if t.row > 0 {
			t.row--
			t.col = len(t.lines[t.row])
		}
	case tea.KeyRight:
		if t.col < len(line) {
			t.col++
		} else if t.row+1 < len(t.lines) {
			t.row, t.col = t.row+1, 0
		}
	case tea.KeyUp:
		t.moveRow(-1)
	case tea.KeyDown:
		t.moveRow(1)
	case tea.KeyPgUp:
		t.moveRow(-max(1, t.rows-1))
	case tea.KeyPgDown:
		t.moveRow(max(1, t.rows-1))
	case tea.KeyHome, tea.KeyCtrlA:
		t.col = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		t.col = len(line)
	}
	return false
}

// toggleComment comments the cursor's line out, or back in, the way
// editors' ctrl+/ does: after its indent, with // in a query's text (a
// block scalar, where # would be part of the query) and # elsewhere.
func (t *textEdit) toggleComment() bool {
	line := t.lines[t.row]
	s := string(line)
	body := strings.TrimLeft(s, " ")
	if body == "" {
		return false
	}
	ind := len(s) - len(body)
	mark := "# "
	if blockLines(t.lines)[t.row] {
		mark = "// "
	}
	strip := strings.TrimRight(mark, " ")
	if strings.HasPrefix(body, strip) { // uncomment: the mark and one space after it
		n := len(strip)
		if strings.HasPrefix(body[n:], " ") {
			n++
		}
		t.lines[t.row] = []rune(s[:ind] + body[n:])
		if t.col > ind {
			t.col = max(ind, t.col-n)
		}
		return true
	}
	t.lines[t.row] = []rune(s[:ind] + mark + body)
	if t.col >= ind {
		t.col += len(mark)
	}
	return true
}

func (t *textEdit) moveRow(d int) {
	t.row = max(0, min(len(t.lines)-1, t.row+d))
	t.col = min(t.col, len(t.lines[t.row]))
}

// insert types rs at the cursor; a newline in them (a paste) splits lines.
func (t *textEdit) insert(rs []rune) {
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == '\r' {
			if i+1 < len(rs) && rs[i+1] == '\n' {
				continue
			}
			r = '\n'
		}
		if r == '\n' {
			t.split()
			continue
		}
		if r == '\t' {
			r = ' '
		}
		line := t.lines[t.row]
		nl := make([]rune, 0, len(line)+1)
		nl = append(append(append(nl, line[:t.col]...), r), line[t.col:]...)
		t.lines[t.row] = nl
		t.col++
	}
}

// split breaks the line at the cursor, as is (for a paste).
func (t *textEdit) split() {
	line := t.lines[t.row]
	head := append([]rune(nil), line[:t.col]...)
	tail := append([]rune(nil), line[t.col:]...)
	t.lines[t.row] = head
	t.lines = append(t.lines[:t.row+1], append([][]rune{tail}, t.lines[t.row+1:]...)...)
	t.row, t.col = t.row+1, 0
}

// newline is enter: a new line indented like this one, and one step more
// after a key that opens a block (`query:`, `kql: |`).
func (t *textEdit) newline() {
	line := t.lines[t.row]
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	before := strings.TrimRightFunc(string(line[:t.col]), unicode.IsSpace)
	if strings.HasSuffix(before, ":") || strings.HasSuffix(before, "|") || strings.HasSuffix(before, ">") {
		indent += 2
	}
	t.split()
	t.lines[t.row] = append([]rune(strings.Repeat(" ", indent)), t.lines[t.row]...)
	t.col = indent
}

// fit scrolls so the cursor is in sight when the text is drawn in r
// (#360).
func (t *textEdit) fit(r render.Rect) {
	t.rows = r.H
	w := r.W - gutter - 1
	if r.H <= 0 || w <= 0 {
		return
	}
	if t.row < t.top {
		t.top = t.row
	}
	if t.row >= t.top+r.H {
		t.top = t.row - r.H + 1
	}
	if t.col < t.left {
		t.left = t.col
	}
	if t.col >= t.left+w {
		t.left = t.col - w + 1
	}
}

// Draw draws the text in r with line numbers, YAML keys and comments
// tinted, and the cursor when focused. fit has scrolled it for r.
func (t *textEdit) Draw(c *render.Canvas, r render.Rect, accent render.RGB, focus bool) {
	t.drawn = r
	w := r.W - gutter - 1
	if r.H <= 0 || w <= 0 {
		return
	}
	block := blockLines(t.lines)
	for y := 0; y < r.H; y++ {
		n := t.top + y
		if n >= len(t.lines) {
			break
		}
		num := render.Dim
		if n == t.row {
			num = render.Text
		}
		c.RightText(r.X+gutter-1, r.Y+y, strconv.Itoa(n+1), num, false)
		line := t.lines[n]
		key, comment := keyEnd(line), commentAt(line)
		if block[n] { // a query's text: no keys, and # is part of it; // starts a KQL comment
			key, comment = 0, slashComment(line)
		}
		for x := 0; x < w; x++ {
			i := t.left + x
			if i >= len(line) {
				break
			}
			col := render.Text
			switch {
			case comment >= 0 && i >= comment:
				col = render.Dim
			case i < key:
				col = render.Title
			}
			c.Set(r.X+gutter+1+x, r.Y+y, line[i], col, i < key)
		}
	}
	if focus { // the cursor: a block in the accent color
		x, y := r.X+gutter+1+t.col-t.left, r.Y+t.row-t.top
		if cell := c.At(x, y); cell != nil {
			if cell.Ch == 0 || cell.Ch == ' ' {
				cell.Ch = ' '
			}
			cell.BG, cell.FG = accent, c.UI.Bg
		}
	}
}

// keyEnd is where a `key:` at the start of a line ends (0 = none): the
// part drawn as a key.
func keyEnd(line []rune) int {
	s := string(line)
	t := strings.TrimLeft(strings.TrimPrefix(strings.TrimLeft(s, " "), "- "), " ")
	if t == "" || strings.HasPrefix(t, "#") {
		return 0
	}
	i := strings.Index(t, ":")
	if i <= 0 || strings.ContainsAny(t[:i], " {[\"'") || i+1 < len(t) && t[i+1] != ' ' {
		return 0
	}
	return len([]rune(s[:len(s)-len(t)+i]))
}

// commentAt is where a # comment starts (-1 = none): at the start of the
// line or after a space, outside quotes.
func commentAt(line []rune) int {
	var q rune
	for i, r := range line {
		switch {
		case q != 0:
			if r == q {
				q = 0
			}
		case r == '"' || r == '\'':
			q = r
		case r == '#' && (i == 0 || line[i-1] == ' '):
			return i
		}
	}
	return -1
}

// blockLines marks the lines that are a block scalar's text (after a key
// ending in | or >, indented deeper than it): YAML keeps them as written,
// # included.
func blockLines(lines [][]rune) []bool {
	out := make([]bool, len(lines))
	in, keyIndent := false, 0
	for i, l := range lines {
		s := string(l)
		indent := len(s) - len(strings.TrimLeft(s, " "))
		if in {
			if strings.TrimSpace(s) == "" || indent > keyIndent {
				out[i] = true
				continue
			}
			in = false
		}
		t := s
		if c := commentAt(l); c >= 0 {
			t = string(l[:c])
		}
		t = strings.TrimRight(t, " ")
		if keyEnd(l) > 0 && (strings.HasSuffix(t, "|") || strings.HasSuffix(t, ">") ||
			strings.HasSuffix(t, "|-") || strings.HasSuffix(t, ">-") || strings.HasSuffix(t, "|+") || strings.HasSuffix(t, ">+")) {
			in, keyIndent = true, indent
			if strings.HasPrefix(strings.TrimLeft(s, " "), "- ") {
				keyIndent += 2 // `- kql: |`: the key sits after the dash
			}
		}
	}
	return out
}

// slashComment is where a // comment starts in a query's text (-1 = none),
// outside quotes.
func slashComment(line []rune) int {
	var q rune
	for i, r := range line {
		switch {
		case q != 0:
			if r == q {
				q = 0
			}
		case r == '"' || r == '\'':
			q = r
		case r == '/' && i+1 < len(line) && line[i+1] == '/':
			return i
		}
	}
	return -1
}
