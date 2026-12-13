package main

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/neilpeterson/termetry/internal/config"
)

// Set at build time by a release (-ldflags "-X main.version=0.1.0 -X
// main.commit=… -X main.date=…"; see .goreleaser.yaml).
var version, commit, date = "dev", "", ""

// build is what termetry version prints.
type build struct {
	Version string // 0.1.0, without the v; dev for a local build
	Commit  string // short commit, "" when unknown
	Date    string // build or commit date, YYYY-MM-DD, "" when unknown
	Dirty   bool   // built from a tree with uncommitted changes
}

// buildInfo reads the release's stamped values, else Go's own build info:
// the module version for go install …@v0.1.0, the commit and its date for
// a build from a git checkout.
func buildInfo() build {
	b := build{Version: version, Commit: commit, Date: date}
	if bi, ok := debug.ReadBuildInfo(); ok {
		fillBuild(&b, bi)
	}
	b.Version = strings.TrimPrefix(b.Version, "v")
	if len(b.Commit) > 7 {
		b.Commit = b.Commit[:7]
	}
	if len(b.Date) > 10 {
		b.Date = b.Date[:10]
	}
	return b
}

func fillBuild(b *build, bi *debug.BuildInfo) {
	if b.Version == "dev" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		b.Version = bi.Main.Version
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if b.Commit == "" {
				b.Commit = s.Value
			}
		case "vcs.time":
			if b.Date == "" {
				b.Date = s.Value
			}
		case "vcs.modified":
			b.Dirty = s.Value == "true"
		}
	}
}

// String is termetry version's line: termetry 0.1.0 (commit abc1234,
// built 2026-12-08).
func (b build) String() string {
	var parts []string
	if b.Commit != "" {
		c := "commit " + b.Commit
		if b.Dirty {
			c += ", modified"
		}
		parts = append(parts, c)
	}
	if b.Date != "" {
		parts = append(parts, "built "+b.Date)
	}
	s := config.Name + " " + b.Version
	if len(parts) > 0 {
		s += fmt.Sprintf(" (%s)", strings.Join(parts, ", "))
	}
	return s
}

// styled is String on a terminal: the name and version bold, the rest
// gray.
func (b build) styled(s style) string {
	if !s.on {
		return b.String()
	}
	line := b.String()
	rest := strings.TrimPrefix(line, config.Name+" "+b.Version)
	return s.bold(config.Name+" "+b.Version) + s.dim(rest)
}
