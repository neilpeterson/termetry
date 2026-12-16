package render

import "testing"

// TestNewUI (#111): the UI colors keep their offsets from the background,
// and the default background gives the default palette exactly.
func TestNewUI(t *testing.T) {
	was := DefaultUI
	ui := NewUI(Hex("#081614"))
	if ui.Bg != Hex("#081614") || ui.Grid == was.Grid {
		t.Fatalf("not moved: bg %v grid %v", ui.Bg, ui.Grid)
	}
	if int(ui.Grid.G)-int(ui.Bg.G) != int(was.Grid.G)-0x10 {
		t.Errorf("grid keeps its offset: %v on %v", ui.Grid, ui.Bg)
	}
	if got := NewUI(was.Bg); got != was {
		t.Errorf("default background: %v want %v", got, was)
	}
}
