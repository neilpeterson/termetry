package handoff

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Rex drives the Rex terminal through its CLI. Every command runs with a
// fixed argument list, never through a shell.
type Rex struct {
	Bin   string // the rex CLI
	Block string // termetry's own block (REX_BLOCK)
	run   func(bin string, args ...string) ([]byte, error)
}

// rexBundle is where the CLI is when Rex.app's shell integration hasn't put
// it on PATH.
const rexBundle = "/Applications/Rex.app/Contents/Helpers/Rex Server.rex/Contents/MacOS/rex"

// DetectRex returns Rex when termetry runs in a Rex block, or nil.
func DetectRex() *Rex {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return nil
	}
	bin, err := lookPath("rex")
	if err != nil {
		if _, err := os.Stat(rexBundle); err != nil {
			return nil
		}
		bin = rexBundle
	}
	return &Rex{Bin: bin, Block: block}
}

func (r *Rex) exec(args ...string) ([]byte, error) {
	if r.run != nil {
		return r.run(r.Bin, args...)
	}
	out, err := exec.Command(r.Bin, args...).Output()
	if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
		return out, fmt.Errorf("rex %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
	}
	return out, err
}

// Split opens argv in a new block beside termetry's (right, left, below or
// above), working in dir, and returns the new block's ID.
func (r *Rex) Split(dir, label, where string, argv []string) (string, error) {
	args := []string{"split", "--json", "-b", r.Block, "--split", where, "--ratio", fmt.Sprint(int(agentShare * 100)), "--cwd", dir, "--label", label, "--"}
	out, err := r.exec(append(args, argv...)...)
	if err != nil {
		return "", err
	}
	var v any
	if err := json.Unmarshal(out, &v); err != nil {
		return "", fmt.Errorf("rex split: %w", err)
	}
	if id := findID(v); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("rex split: no block ID in %s", strings.TrimSpace(string(out)))
}

// agentShare is the agent's part of the window's width. Rex's Autobalance
// Splits setting, when on, evens the panes out instead: that's the user's
// choice, so termetry doesn't resize after it.
const agentShare = 0.25

// findID finds the new block's ID in rex's JSON: the first of block_ids
// (the split API's result), else a block_id or id; never anchor_id, which
// is termetry's own block.
func findID(v any) string {
	switch t := v.(type) {
	case map[string]any:
		if ids, ok := t["block_ids"].([]any); ok {
			for _, x := range ids {
				if s, ok := x.(string); ok && s != "" {
					return s
				}
			}
		}
		for _, k := range []string{"block_id", "id"} {
			if s, ok := t[k].(string); ok && strings.HasPrefix(s, "block:") {
				return s
			}
		}
		for k, x := range t {
			if k == "anchor_id" {
				continue
			}
			if id := findID(x); id != "" {
				return id
			}
		}
	case []any:
		for _, x := range t {
			if id := findID(x); id != "" {
				return id
			}
		}
	}
	return ""
}

// Alive reports whether a block is still open.
func (r *Rex) Alive(block string) bool {
	_, err := r.exec("block", "inspect", block, "--json")
	return err == nil
}

// Close closes a block, ending what runs in it.
func (r *Rex) Close(block string) error {
	_, err := r.exec("block", "close", block)
	return err
}

// Focus focuses a block.
func (r *Rex) Focus(block string) error {
	_, err := r.exec("focus", block)
	return err
}
