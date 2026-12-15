// Package clipboard copies a PNG to the system clipboard (#286).
//
// Terminals can set the clipboard only to text (OSC 52), so an image goes
// through the operating system's own tool: osascript on macOS, wl-copy or
// xclip on Linux, PowerShell on Windows. Each runs with fixed arguments and
// reads the image from a file termetry just wrote or from stdin, so nothing
// from a dashboard reaches a command line. Over SSH this sets the clipboard
// of the machine termetry runs on.
package clipboard

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// ErrNoTool is returned where no clipboard tool is found.
var ErrNoTool = errors.New("no clipboard tool found")

// CopyPNG puts the image on the clipboard.
func CopyPNG(img []byte) error {
	switch runtime.GOOS {
	case "darwin":
		return viaFile(img, func(path string) *exec.Cmd {
			return exec.Command("osascript", "-e", fmt.Sprintf(`set the clipboard to (read (POSIX file %q) as «class PNGf»)`, path))
		})
	case "windows":
		return viaFile(img, func(path string) *exec.Cmd {
			script := fmt.Sprintf(`Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $i = [System.Drawing.Image]::FromFile('%s'); [System.Windows.Forms.Clipboard]::SetImage($i); $i.Dispose()`, strings.ReplaceAll(path, "'", "''"))
			return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
		})
	}
	var cmd *exec.Cmd
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "" && has("wl-copy"):
		cmd = exec.Command("wl-copy", "--type", "image/png")
	case has("xclip"):
		cmd = exec.Command("xclip", "-selection", "clipboard", "-target", "image/png", "-in")
	default:
		return fmt.Errorf("%w: install wl-copy (Wayland) or xclip (X11)", ErrNoTool)
	}
	cmd.Stdin = bytes.NewReader(img)
	// wl-copy and xclip fork to keep serving the clipboard; a pipe for their
	// output would keep Run waiting until the clipboard is taken, so it
	// goes to the null device and the error is the exit status alone
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", cmd.Args[0], err)
	}
	return nil
}

func has(tool string) bool { _, err := exec.LookPath(tool); return err == nil }

// viaFile writes the image to a fresh temporary file for a tool that reads
// it from there, and removes the file afterwards.
func viaFile(img []byte, tool func(path string) *exec.Cmd) error {
	f, err := os.CreateTemp("", "termetry-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(img); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return run(tool(f.Name()))
}

// run runs the tool, with its own error output in the error.
func run(cmd *exec.Cmd) error {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%w: %s", ErrNoTool, cmd.Args[0])
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%s: %s", cmd.Args[0], msg)
		}
		return fmt.Errorf("%s: %w", cmd.Args[0], err)
	}
	return nil
}

// CopyText puts text on the clipboard with the operating system's tool
// (pbcopy, wl-copy, xclip, clip), on stdin.
func CopyText(s string) error {
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "darwin":
		cmd = exec.Command("pbcopy")
	case runtime.GOOS == "windows":
		cmd = exec.Command("clip")
	case os.Getenv("WAYLAND_DISPLAY") != "" && has("wl-copy"):
		cmd = exec.Command("wl-copy")
	case has("xclip"):
		cmd = exec.Command("xclip", "-selection", "clipboard", "-in")
	default:
		return fmt.Errorf("%w: install wl-copy (Wayland) or xclip (X11)", ErrNoTool)
	}
	cmd.Stdin = strings.NewReader(s)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", cmd.Args[0], err)
	}
	return nil
}
