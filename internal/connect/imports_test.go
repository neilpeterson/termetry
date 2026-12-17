package connect

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The import graph keeps the core source-neutral (spec, Direction): the core
// never imports a connector, so a connector can be added or removed without
// touching it. Paths here are relative to the module root.
const module = "github.com/neilpeterson/termetry/"

// core lists every core package and the module packages it may import
// (tests included; a package may always import itself). A new package under
// internal/ must be added here, to connectors or to wiring, or the test
// fails. Connectors (internal/azure and internal/connect/<name>) are never
// allowed.
var core = map[string][]string{
	// Exception: app and check find pane types through internal/catalog,
	// which also lists the connectors, so they reach the connectors
	// transitively. They must not import a connector directly.
	"internal/app": {"internal/catalog", "internal/check", "internal/clipboard", "internal/config", "internal/connect",
		"internal/data", "internal/frame", "internal/handoff", "internal/history", "internal/infocard", "internal/picture",
		"internal/prepare", "internal/render", "internal/render/chart", "internal/render/pixels", "internal/theme",
		"internal/widgets", "internal/widgets/bar", "internal/widgets/line", "internal/widgets/table"},
	"internal/check": {"internal/catalog", "internal/config", "internal/connect", "internal/data", "internal/frame",
		"internal/prepare", "internal/widgets"},
	"internal/clipboard": nil,
	// Exception: config's tests load the catalog to validate pane types and
	// query keys (config can't import widgets or connectors itself).
	"internal/config":        {"internal/catalog", "examples"},
	"internal/connect":       {"internal/config", "internal/data", "internal/frame"},
	"internal/data":          {"internal/frame"},
	"internal/frame":         nil,
	"internal/guard":         {"internal/config"},
	"internal/handoff":       {"skills"},
	"internal/history":       {"internal/config"},
	"internal/infocard":      nil,
	"internal/picture":       nil,
	"internal/prepare":       {"internal/frame"},
	"internal/render":        nil,
	"internal/render/chart":  {"internal/render"},
	"internal/render/pixels": {"internal/render", "internal/render/chart"},
	"internal/theme":         {"internal/render", "internal/widgets"},
	"internal/widgets": {"internal/config", "internal/connect", "internal/data", "internal/frame", "internal/prepare",
		"internal/render", "internal/render/chart", "internal/render/pixels", "internal/theme",
		"internal/widgets/bar", "internal/widgets/line", "internal/widgets/table"},
	"internal/widgets/bar":     pane("internal/connect", "internal/prepare", "internal/render/chart"),
	"internal/widgets/gauge":   pane("internal/prepare", "internal/widgets/stat"),
	"internal/widgets/heatmap": pane("internal/render/chart"),
	"internal/widgets/line":    pane("internal/connect", "internal/prepare", "internal/render/chart"),
	"internal/widgets/pie":     pane("internal/connect", "internal/prepare"),
	"internal/widgets/stat":    pane("internal/prepare"),
	"internal/widgets/table":   pane("internal/connect"),
	"internal/widgets/text":    pane(),
}

// pane is the allowlist every pane package shares, plus extra.
func pane(extra ...string) []string {
	return append([]string{"internal/config", "internal/data", "internal/frame", "internal/render",
		"internal/render/pixels", "internal/theme", "internal/widgets"}, extra...)
}

// isConnector reports whether a module package is a connector or a
// connector's client: never importable from the core.
func isConnector(pkg string) bool {
	return pkg == "internal/azure" || strings.HasPrefix(pkg, "internal/connect/")
}

// wiring is the composition root and the docs packages built on it: they may
// import anything. Connectors aren't in core either; they are held only to
// the Azure rule below.
var wiring = map[string]bool{"internal/catalog": true, "cmd/termetry": true, "site": true, "skills": true, "skills/evals": true, "examples": true}

// neutral are connector packages that import no other connector: the demo
// connection is given the connectors that make up data (connect.Demoer) by
// internal/catalog, so a new connector never edits it (#358).
var neutral = map[string]bool{"internal/connect/demo": true}

// shared are the libraries under internal/connect that connectors share;
// they aren't connectors themselves.
var shared = map[string]bool{"internal/connect/auth": true, "internal/connect/connecttest": true, "internal/connect/kql": true, "internal/connect/noise": true}

// azureAllowed may import internal/azure: the Azure clients themselves, the
// azure connector, the shared sign-in layer (its azure method is the Azure
// CLI sign-in, #217) and the binary's wiring.
var azureAllowed = map[string]bool{"internal/azure": true, "internal/connect/azure": true, "internal/connect/auth": true, "cmd/termetry": true}

// TestImportGraph: each core package imports only the module packages on its
// allowlist, never a connector; only allowed packages import internal/azure.
func TestImportGraph(t *testing.T) {
	root := filepath.Join("..", "..")
	checked, seen := 0, map[string]bool{}
	for _, top := range []string{"internal", "cmd", "site", "skills", "examples"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			pkg := filepath.ToSlash(filepath.Dir(rel))
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			checked++
			seen[pkg] = true
			allow, isCore := core[pkg]
			if !isCore && !wiring[pkg] && !isConnector(pkg) {
				t.Errorf("%s: package %s is not classified: add it to core (with its allowed imports), connectors or wiring", rel, pkg)
			}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				dep, ok := strings.CutPrefix(p, module)
				if !ok || dep == pkg {
					continue
				}
				if dep == "internal/azure" && !azureAllowed[pkg] {
					t.Errorf("%s imports internal/azure: go through a connection (internal/connect)", rel)
					continue
				}
				if neutral[pkg] && isConnector(dep) && !shared[dep] {
					t.Errorf("%s imports connector %s: the demo connection gets its connectors from internal/catalog", rel, dep)
					continue
				}
				if !isCore {
					continue
				}
				switch {
				case isConnector(dep):
					t.Errorf("%s imports connector %s: the core must stay source-neutral; only internal/catalog and cmd/termetry wire connectors", rel, dep)
				case !slices.Contains(allow, dep):
					t.Errorf("%s imports %s, which is not on %s's allowlist (internal/connect/imports_test.go)", rel, dep, pkg)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 50 {
		t.Fatalf("only %d files checked: wrong root?", checked)
	}
	var stale []string
	for pkg := range core {
		if !seen[pkg] {
			stale = append(stale, pkg)
		}
	}
	sort.Strings(stale)
	for _, pkg := range stale {
		t.Errorf("core lists %s, which has no Go files: remove it", pkg)
	}
}
