package text

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// role is what a run of text is, resolved to colors when drawn (so `C` and
// disco recolor it).
type role int

const (
	body   role = iota // paragraph text
	strong             // **bold**: bright and bold
	bright             // *italic*: plain bright text
	h1                 // # heading: the theme's top color, bold
	h2                 // ## heading: the title color, bold
	h3                 // ### heading: dim, bold
	code               // `code`, on the tooltip background
	link               // a link's text, in the theme's mid color
	host               // the dim host after a link
	bullet             // • in the theme's mid color
	number             // 1. in dim
	bar                // a quote's │ in the theme's mid color
	rule               // --- as a hairline
)

// run is text in one role; url is set on a link's text.
type run struct {
	text string
	role role
	url  string
}

// line is one row of laid-out content.
type line []run

// block kinds.
type kind int

const (
	para kind = iota
	heading
	item
	quote
	hr
)

// block is one Markdown block: its kind, level (heading 1–3, list nesting
// 0–1) and marker (a list's "•" or "1.").
type block struct {
	kind   kind
	level  int
	marker string
	text   string
}

var (
	headingRE = regexp.MustCompile(`^(#{1,3})\s+(.*)$`)
	itemRE    = regexp.MustCompile(`^(\s*)([-*]|\d{1,9}\.)\s+(.*)$`)
	hrRE      = regexp.MustCompile(`^\s{0,3}-{3,}\s*$`)
)

// parse splits Markdown into blocks. Lines that start nothing else join
// the paragraph (or list item, or quote) above them.
func parse(src string) []block {
	var out []block
	open := false // the last block takes continuation lines
	for _, ln := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		ln = strings.ReplaceAll(ln, "\t", "    ")
		t := strings.TrimSpace(ln)
		switch m := itemRE.FindStringSubmatch(ln); {
		case t == "":
			open = false
		case hrRE.MatchString(ln):
			out, open = append(out, block{kind: hr}), false
		case headingRE.MatchString(t) && len(ln)-len(strings.TrimLeft(ln, " ")) < 4:
			h := headingRE.FindStringSubmatch(t)
			out, open = append(out, block{kind: heading, level: len(h[1]), text: strings.TrimRight(h[2], " #")}), false
		case strings.HasPrefix(t, ">"):
			q := strings.TrimSpace(strings.TrimPrefix(t, ">"))
			if n := len(out); open && out[n-1].kind == quote {
				out[n-1].text += " " + q
			} else {
				out = append(out, block{kind: quote, text: q})
			}
			open = true
		case m != nil:
			level := 0
			if len(m[1]) >= 2 {
				level = 1 // one level of nesting
			}
			marker := "•"
			if strings.HasSuffix(m[2], ".") {
				marker = m[2]
			}
			out, open = append(out, block{kind: item, level: level, marker: marker, text: m[3]}), true
		default:
			if n := len(out); open && out[n-1].kind != heading {
				out[n-1].text += " " + t
			} else {
				out, open = append(out, block{kind: para, text: t}), true
			}
		}
	}
	return out
}

// inline reads a block's text into runs: **bold**, *italic*, `code` and
// [text](https://…) links; anything unclosed or unknown stays literal.
// base is the role of plain text in the block.
func inline(s string, base role) []run {
	var out []run
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			out = append(out, run{text: lit.String(), role: base})
			lit.Reset()
		}
	}
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\\`*_[]()#>-!.", s[i+1]) >= 0:
			lit.WriteByte(s[i+1])
			i += 2
			continue
		case s[i] == '`':
			if j := strings.IndexByte(s[i+1:], '`'); j > 0 {
				flush()
				out = append(out, run{text: s[i+1 : i+1+j], role: code})
				i += j + 2
				continue
			}
		case strings.HasPrefix(s[i:], "**"):
			if j := strings.Index(s[i+2:], "**"); j > 0 {
				flush()
				out = append(out, styled(inline(s[i+2:i+2+j], base), strong)...)
				i += j + 4
				continue
			}
		case s[i] == '*':
			if j := strings.IndexByte(s[i+1:], '*'); j > 0 && s[i+1] != ' ' {
				flush()
				out = append(out, styled(inline(s[i+1:i+1+j], base), bright)...)
				i += j + 2
				continue
			}
		case s[i] == '[':
			if txt, href, n, ok := linkAt(s[i:]); ok {
				if u, ok := safeURL(href); ok && strings.TrimSpace(txt) != "" {
					flush()
					out = append(out, run{text: txt, role: link, url: u.String()})
					if !namesTarget(txt, u) {
						out = append(out, run{text: " (" + u.Host + ")", role: host})
					}
					i += n
					continue
				}
				// Not an https link: plain text, as written.
				lit.WriteString(s[i : i+n])
				i += n
				continue
			}
		}
		lit.WriteByte(s[i])
		i++
	}
	flush()
	return out
}

// styled turns body text in rs into role r (links and code keep theirs).
func styled(rs []run, r role) []run {
	for i := range rs {
		if rs[i].role != code && rs[i].role != link && rs[i].role != host {
			rs[i].role = r
		}
	}
	return rs
}

// namesTarget reports whether a link's text already says where it goes:
// it is the URL itself or its host (with or without https:// and a
// trailing slash), so the host isn't repeated after it (#365).
func namesTarget(txt string, u *url.URL) bool {
	bare := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		s = strings.TrimPrefix(s, "https://")
		return strings.TrimSuffix(s, "/")
	}
	t := bare(txt)
	return t == bare(u.String()) || t == bare(u.Host)
}

// linkAt reads [text](href) at the start of s and its length.
func linkAt(s string) (txt, href string, n int, ok bool) {
	end := strings.Index(s, "](")
	if end < 1 || strings.ContainsAny(s[1:end], "[]") {
		return "", "", 0, false
	}
	close := strings.IndexByte(s[end+2:], ')')
	if close < 0 {
		return "", "", 0, false
	}
	return s[1:end], strings.TrimSpace(s[end+2 : end+2+close]), end + 3 + close, true
}

// safeURL accepts only an absolute https URL with a host, and nothing that
// could break out of the terminal escape it rides in.
func safeURL(href string) (*url.URL, bool) {
	for _, r := range href {
		if r <= ' ' || r == 0x7f || r > unicode.MaxASCII {
			return nil, false
		}
	}
	u, err := url.Parse(href)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" {
		return nil, false
	}
	u.User = nil // the host shown is where it goes; no credentials in it
	return u, true
}

// layout lays the blocks out at width w (the content width, inside the
// side padding): word-wrapped, a blank row between blocks (none between
// items of one list).
func layout(bs []block, w int) []line {
	w = max(1, w)
	var out []line
	for i, b := range bs {
		if i > 0 && !(b.kind == item && bs[i-1].kind == item) {
			out = append(out, nil)
		}
		switch b.kind {
		case hr:
			out = append(out, line{{text: strings.Repeat("─", w), role: rule}})
		case heading:
			out = append(out, wrap(inline(b.text, h1+role(b.level-1)), w, nil, nil)...)
		case quote:
			pre := line{{text: "│ ", role: bar}}
			out = append(out, wrap(inline(b.text, body), w, pre, pre)...)
		case item:
			ind := strings.Repeat(" ", 2*b.level)
			mr := bullet
			if b.marker != "•" {
				mr = number
			}
			first := line{{text: ind, role: body}, {text: b.marker, role: mr}, {text: " ", role: body}}
			rest := line{{text: ind + strings.Repeat(" ", len([]rune(b.marker))+1), role: body}}
			out = append(out, wrap(inline(b.text, body), w, first, rest)...)
		default:
			out = append(out, wrap(inline(b.text, body), w, nil, nil)...)
		}
	}
	return out
}

// atom is a word piece or a space, in one run's role.
type atom struct {
	r     run
	space bool
}

// wrap word-wraps runs into lines of width w, starting the first line with
// first and every later one with rest. Words longer than a line are split.
func wrap(rs []run, w int, first, rest line) []line {
	var words [][]atom // each word: its pieces, then the spaces after it
	var cur []atom
	spaceNext := false
	for _, r := range rs {
		for _, piece := range splitSpaces(r.text) {
			sp := strings.TrimSpace(piece) == ""
			if !sp && spaceNext {
				words = append(words, cur)
				cur, spaceNext = nil, false
			}
			if sp {
				spaceNext = true
				if len(cur) == 0 {
					continue // no leading spaces
				}
			}
			a := r
			a.text = piece
			cur = append(cur, atom{a, sp})
		}
	}
	if len(cur) > 0 {
		words = append(words, cur)
	}
	var out []line
	ln, lw := clone(first), width(first)
	pw := lw
	avail := func() int { return max(1, w-pw) }
	start := true // nothing but the prefix on ln
	emit := func() {
		out = append(out, trimEnd(ln))
		ln, lw = clone(rest), width(rest)
		pw, start = lw, true
	}
	for _, wd := range words {
		ww := 0 // the word without its trailing spaces
		for _, a := range wd {
			if !a.space {
				ww += len([]rune(a.r.text))
			}
		}
		if !start && lw+ww > w {
			emit()
		}
		for _, a := range wd {
			if a.space {
				if lw < w {
					ln = append(ln, a.r)
					lw += len([]rune(a.r.text))
				}
				continue
			}
			t := []rune(a.r.text)
			for len(t) > 0 {
				room := w - lw
				if room <= 0 {
					emit()
					room = avail()
				}
				n := min(room, len(t))
				p := a.r
				p.text = string(t[:n])
				ln = append(ln, p)
				lw += n
				t = t[n:]
				start = false
			}
		}
	}
	if !start || len(out) == 0 {
		out = append(out, trimEnd(ln))
	}
	return out
}

// splitSpaces splits s into alternating words and runs of spaces.
func splitSpaces(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		j := i
		sp := s[i] == ' '
		for j < len(s) && (s[j] == ' ') == sp {
			j++
		}
		out = append(out, s[i:j])
		i = j
	}
	return out
}

func clone(l line) line { return append(line(nil), l...) }

func width(l line) int {
	n := 0
	for _, r := range l {
		n += len([]rune(r.text))
	}
	return n
}

// trimEnd drops trailing spaces from a line.
func trimEnd(l line) line {
	for len(l) > 0 {
		last := &l[len(l)-1]
		t := strings.TrimRight(last.text, " ")
		if t != "" || last.role == code {
			if last.role != code {
				last.text = t
			}
			break
		}
		l = l[:len(l)-1]
	}
	return l
}
