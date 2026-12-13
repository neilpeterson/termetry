package app

import (
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/render/pixels"
)

// TestCardImages: with graphics, the welcome card and the help draw as
// images over the panes; without graphics the text cards draw as before.
func TestCardImages(t *testing.T) {
	m, _, _ := edModelWith(t, pixels.New(true, 8, 16))
	m.intro = true
	m.View()
	if out := m.View(); !strings.Contains(out, "a=p,i=5100,") {
		t.Fatal("the welcome card isn't placed as an image")
	}
	key(m, "x") // any key closes it
	if m.intro {
		t.Fatal("the card stays up")
	}
	key(m, "?")
	m.help.t = 1
	m.View()
	if out := m.View(); !strings.Contains(out, "a=p,i=5101,") || !m.cards.help {
		t.Fatal("the help isn't placed as an image")
	}

	text, _, _ := edModelWith(t, pixels.New(false, 0, 0))
	text.intro = true
	if out := text.View(); strings.Contains(out, "a=p,i=5100,") || !strings.Contains(out, "welcome to the termetry demo") {
		t.Error("without graphics the text card draws")
	}
}
