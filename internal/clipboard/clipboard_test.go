package clipboard

import (
	"errors"
	"runtime"
	"testing"
)

// TestNoTool: on Linux without wl-copy or xclip, copying says which to
// install instead of failing quietly. (macOS and Windows always have
// their tool; a real copy would change the clipboard of whoever runs the
// tests, so it isn't run.)
func TestNoTool(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("the OS's own tool is always there")
	}
	t.Setenv("PATH", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	err := CopyPNG([]byte("\x89PNG"))
	if !errors.Is(err, ErrNoTool) || err.Error() != "no clipboard tool found: install wl-copy (Wayland) or xclip (X11)" {
		t.Errorf("%v", err)
	}
}
