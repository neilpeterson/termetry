package render

import (
	"strings"
	"testing"
)

// TestControlCharacters (#259): text drawn on the canvas, from data or a
// file, never reaches the terminal as an escape sequence.
func TestControlCharacters(t *testing.T) {
	hostile := []string{
		"\x1b]52;c;cHduZWQ=\x07",           // OSC 52: write the clipboard
		"\x1b]0;owned\x07",                 // set the window title
		"\x1b[2J\x1b[H",                    // clear the screen, move the cursor
		"\u009b31m",                        // C1 CSI
		"a\x00b\x7fc\x08d",                 // NUL, DEL, backspace
		"\x1b]8;;https://e.test\x1b\\link", // a link the file didn't vet
	}
	for _, s := range hostile {
		c := NewCanvas(40, 2, DefaultUI)
		c.Text(0, 0, s, Dim, false)
		out := c.String()
		for _, bad := range []string{"\x1b]52", "\x1b]0;", "\x1b[2J", "\x1b[H", "\u009b", "\x00", "\x7f", "\x08", "\x1b]8;;https://e.test"} {
			if strings.Contains(out, bad) {
				t.Errorf("%q: output contains %q", s, bad)
			}
		}
		if !strings.ContainsRune(out, '�') {
			t.Errorf("%q: control characters should be drawn as �", s)
		}
	}
	// whitespace controls become spaces; ordinary text is untouched
	c := NewCanvas(10, 1, DefaultUI)
	c.Text(0, 0, "a\tb\r\nc é", Dim, false)
	if got := strings.TrimRight(c.Plain(), " \n"); got != "a b  c é" {
		t.Errorf("whitespace: %q", got)
	}
	if got := Safe("ok\nnext\x1b[31m"); got != "ok\nnext�[31m" {
		t.Errorf("Safe: %q", got)
	}
}
