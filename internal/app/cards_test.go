package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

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

	// while the image renders, the card's place is held: no text card first,
	// and no fly-out
	slow := pixels.New(true, 8, 16)
	slow.Send = func(tea.Msg) {} // the render never lands
	sm, _, _ := edModelWith(t, slow)
	sm.intro = true
	if out := sm.View(); strings.Contains(out, "welcome to the termetry demo") {
		t.Error("the text card flashes before the image")
	}
	sm.intro = false
	key(sm, "?")
	sm.help.t = 1
	if out := sm.View(); strings.Contains(out, " commands ") {
		t.Error("the fly-out flashes before the help's image")
	}

	text, _, _ := edModelWith(t, pixels.New(false, 0, 0))
	text.intro = true
	if out := text.View(); strings.Contains(out, "a=p,i=5100,") || !strings.Contains(out, "welcome to the termetry demo") {
		t.Error("without graphics the text card draws")
	}
}
