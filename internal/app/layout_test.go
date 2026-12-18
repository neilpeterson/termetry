package app

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/render"
	"github.com/neilpeterson/termetry/internal/widgets"
)

var update = flag.Bool("update", false, "rewrite golden files")

// panesOf builds panes from a short form: "type[ width][ hN]" per pane,
// separated by commas (for example "line 1/3, table full h20").
func panesOf(s string) []config.Pane {
	var ps []config.Pane
	for i, f := range strings.Split(s, ",") {
		w := strings.Fields(f)
		p := config.Pane{Title: fmt.Sprintf("p%d", i+1), Type: w[0]}
		for _, a := range w[1:] {
			if a[0] == 'h' {
				p.Height, _ = strconv.Atoi(a[1:])
			} else {
				p.Width = a
			}
		}
		ps = append(ps, p)
	}
	return ps
}

// existingLayouts are files written before fractional widths (no width or
// width: full); they must lay out exactly as they did.
var existingLayouts = []struct{ name, panes string }{
	{"sample", "line, line, table full"},
	{"demo", "line, line, line, line, line, line, table full, table, table"},
	{"one", "table"},
	{"three", "line, line, line"},
	{"fulls", "line full, line, table full, line, line, line"},
	{"heights", "line h20, line, line full h30, line, line"},
	{"tall", "line h40, table h16"},
	{"many", "line, line, line, line, line, line, line, line, line, line"},
}

// TestLayoutExistingGolden: existing files lay out as before at 100, 140
// and 200 columns, on a short and a tall screen. The golden file was written by the two-column layout.
func TestLayoutExistingGolden(t *testing.T) {
	var b strings.Builder
	for _, f := range existingLayouts {
		for _, w := range []int{100, 140, 200} {
			for _, h := range []int{24, 50} {
				rects, total := layoutPanes(panesOf(f.panes), catalog.Type, w, h-2)
				fmt.Fprintf(&b, "%s %dx%d total=%d\n", f.name, w, h, total)
				for _, r := range rects {
					fmt.Fprintf(&b, "  x=%d y=%d w=%d h=%d\n", r.X, r.Y, r.W, r.H)
				}
			}
		}
	}
	golden(t, "layout_existing.txt", b.String())
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.ReplaceAll(string(want), "\r\n", "\n"); w != got {
		t.Errorf("%s differs (go test ./internal/app -update rewrites it)\n%s", name, firstDiff(w, got))
	}
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range max(len(al), len(bl)) {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return fmt.Sprintf("line %d:\n want %q\n  got %q", i+1, x, y)
		}
	}
	return ""
}

// testTypes are the real line and table kinds plus stand-ins with the
// sizes the spec gives stat, text and bar (text fits 5 rows, or 9 under
// 40 columns), so these tests don't wait on those widgets.
func testTypes(typ string) (widgets.Type, bool) {
	switch typ {
	case "stat":
		return widgets.Type{Name: typ, MinWidth: 16, MinHeight: 7}, true
	case "bar":
		return widgets.Type{Name: typ, MinWidth: 32, MinHeight: 10}, true
	case "text":
		return widgets.Type{Name: typ, MinWidth: 20, MinHeight: 3, Fit: func(_ config.Pane, w int) int {
			if w < 40 {
				return 9
			}
			return 5
		}}, true
	case "tall": // a full-size widget taller than line
		return widgets.Type{Name: typ, MinWidth: 48, MinHeight: 20}, true
	}
	return catalog.Type(typ)
}

func lay(panes string, dw, vh int) ([]render.Rect, int) {
	return layoutPanes(panesOf(panes), testTypes, dw, vh)
}

// rowsOf groups pane numbers (from 1) by their row (same top edge of the
// row band, so centered panes count with their row).
func rowsOf(rs []render.Rect) [][]int {
	var out [][]int
	end := -1
	for i, r := range rs {
		if r.Y > end {
			out = append(out, nil)
		}
		out[len(out)-1] = append(out[len(out)-1], i+1)
		end = max(end, r.Y+r.H)
	}
	return out
}

func checkGaps(t *testing.T, name string, rs []render.Rect, dw int) {
	t.Helper()
	for _, row := range rowsOf(rs) {
		first, last := rs[row[0]-1], rs[row[len(row)-1]-1]
		if first.X != edgeMargin || last.X+last.W != dw-edgeMargin {
			t.Errorf("%s: row %v doesn't span the width: %+v", name, row, rs)
		}
		for k := 1; k < len(row); k++ {
			a, b := rs[row[k-1]-1], rs[row[k]-1]
			if b.X != a.X+a.W+colGap {
				t.Errorf("%s: gap between panes %d and %d is %d: %+v", name, row[k-1], row[k], b.X-a.X-a.W, rs)
			}
		}
	}
}

// TestLayoutPacking: fractions pack left to right in file order; a row
// closes when the next pane would overflow it and stretches to fill.
func TestLayoutPacking(t *testing.T) {
	for _, c := range []struct {
		panes string
		rows  string
	}{
		{"line 2/3, line 1/2", "[[1] [2]]"},
		{"line 1/3, line 1/3, line 1/3", "[[1 2 3]]"},
		{"line 1/3, line 2/3, line 1/2, line 1/2", "[[1 2] [3 4]]"},
		{"line 3/4, stat 1/4, line 1/2, stat 1/4", "[[1 2] [3 4]]"},
		{"line 1/2, line 1/3, line 1/2", "[[1 2] [3]]"},
		{"stat 1/4, stat 1/4, stat 1/4, stat 1/4, stat 1/4", "[[1 2 3 4] [5]]"},
		{"line 1/3, line full, line 1/3", "[[1] [2] [3]]"},
		{"line, line 1/2", "[[1 2]]"},
	} {
		rs, _ := lay(c.panes, 200, 60)
		if got := fmt.Sprint(rowsOf(rs)); got != c.rows {
			t.Errorf("%s: rows %s, want %s", c.panes, got, c.rows)
		}
		checkGaps(t, c.panes, rs, 200)
	}
	// stretching is in proportion: 2/3 + 1/2 closes after the 2/3, which
	// spans the row; 1/2 + 1/3 split the row 3:2
	rs, _ := lay("line 2/3, line 1/2", 200, 60)
	if rs[0].W != 198 || rs[1].W != 198 {
		t.Errorf("2/3 then 1/2: %+v", rs)
	}
	rs, _ = lay("line 1/2, line 1/3, line 1/2", 200, 60)
	if avail := 198 - colGap; rs[0].W != avail*3/5 || rs[1].W != avail-avail*3/5 {
		t.Errorf("1/2 + 1/3 stretched: %+v", rs)
	}
}

// TestLayoutGaps: the gap holds between every pane in rows of 3 and 4, at
// every width.
func TestLayoutGaps(t *testing.T) {
	for _, w := range []int{100, 140, 200} {
		for _, dw := range []int{w} {
			for _, p := range []string{
				"line 1/3, line 1/3, line 1/3",
				"stat 1/4, stat 1/4, stat 1/4, stat 1/4",
				"stat 1/4, line 1/2, stat 1/4",
				"text 1/3, stat 1/3, bar 1/3",
			} {
				rs, _ := lay(p, dw, 40)
				checkGaps(t, fmt.Sprintf("%s at %d", p, dw), rs, dw)
			}
		}
	}
	rs, _ := lay("stat 1/4, stat 1/4, stat 1/4, stat 1/4", 200, 40)
	if len(rowsOf(rs)) != 1 {
		t.Errorf("four quarters at 200: %+v", rs)
	}
}

// TestLayoutWidening: a pane widens a step at a time until it reaches its
// widget's MinWidth.
func TestLayoutWidening(t *testing.T) {
	// 1/3 line panes at 100 columns become halves
	rs, _ := lay("line 1/3, line 1/3, line 1/3", 100, 40)
	if got := fmt.Sprint(rowsOf(rs)); got != "[[1 2] [3]]" || rs[0].W < 48 {
		t.Errorf("1/3 lines at 100: %s %+v", got, rs)
	}
	// 1/4 stat tiles stay side by side at 100
	rs, _ = lay("stat 1/4, stat 1/4, stat 1/4, stat 1/4", 100, 40)
	if got := fmt.Sprint(rowsOf(rs)); got != "[[1 2 3 4]]" || rs[0].W < 16 {
		t.Errorf("1/4 stats at 100: %s %+v", got, rs)
	}
	// at 60 columns line panes go full width and
	// stat tiles widen to thirds
	rs, _ = lay("line 1/3, line 1/2, line 2/3, line 3/4", 60, 40)
	if got := fmt.Sprint(rowsOf(rs)); got != "[[1] [2] [3] [4]]" {
		t.Errorf("lines at 60: %s %+v", got, rs)
	}
	for _, r := range rs {
		if r.W != 58 {
			t.Errorf("line at 60 not full width: %+v", rs)
		}
	}
	rs, _ = lay("stat 1/4, stat 1/4, stat 1/4, stat 1/4", 60, 40)
	if got := fmt.Sprint(rowsOf(rs)); got != "[[1 2 3] [4]]" || rs[0].W < 16 {
		t.Errorf("stats at 60: %s %+v", got, rs)
	}
	// halves pair down to 100 columns and go one per row below, as before
	for dw, want := range map[int]string{100: "[[1 2]]", 99: "[[1] [2]]"} {
		if rs, _ := lay("table, line", dw, 40); fmt.Sprint(rowsOf(rs)) != want {
			t.Errorf("halves at %d: %+v", dw, rs)
		}
	}
	// a widget that can't reach its minimum even at full width is full
	if rs, _ := lay("line 1/4", 40, 40); rs[0].W != 38 {
		t.Errorf("line at 40: %+v", rs)
	}
}

// TestLayoutHeights: compact rows keep their own height, mixed rows center
// the shorter widget, and shared rows scroll by their largest MinHeight.
func TestLayoutHeights(t *testing.T) {
	// a row of stats is 9 tall (MinHeight 7 and the box's padding, #144) and
	// doesn't share; the line row takes the rest
	rs, total := lay("stat 1/4, stat 1/4, stat 1/4, stat 1/4, line full", 200, 40)
	if rs[0].H != 9 || rs[3].H != 9 || rs[4].Y != 10 || rs[4].H != 30 || total != 40 {
		t.Errorf("stat row: total %d %+v", total, rs)
	}
	// a text pane takes its fitted height at its width; the row takes the
	// largest, and the shorter one is centered
	rs, _ = lay("text 1/2, text 1/4, stat 1/4, line full", 140, 40)
	if rs[1].W >= 40 || rs[1].H != 9 || rs[0].H != 5 || rs[0].Y != 2 || rs[2].H != 9 || rs[2].Y != 0 {
		t.Errorf("text row: %+v", rs)
	}
	if rs[3].Y != 10 || rs[3].H != 30 {
		t.Errorf("line under the text row: %+v", rs[3])
	}
	// a compact row of bars is 12 tall (10 and the padding)
	if rs, _ := lay("bar 1/2, bar 1/2, line full", 200, 40); rs[0].H != 12 || rs[2].Y != 13 {
		t.Errorf("bar row: %+v", rs)
	}
	// a stat beside a line shares the screen and is centered at 9 rows
	rs, _ = lay("line 1/2, stat 1/4, stat 1/4", 200, 40)
	if rs[0].H != 40 || rs[1].H != 9 || rs[1].Y != (40-9)/2 || rs[2] != (render.Rect{X: rs[2].X, Y: rs[1].Y, W: rs[2].W, H: 9}) {
		t.Errorf("mixed row: %+v", rs)
	}
	// a stat with height: keeps it, and so does its row
	rs, _ = lay("stat 1/2 h12, stat 1/2, line full", 200, 40)
	if rs[0].H != 12 || rs[1].H != 9 || rs[1].Y != 1 || rs[2].Y != 13 {
		t.Errorf("stat with height: %+v", rs)
	}
	// shared rows scroll when the share falls below a row's largest
	// MinHeight, here 20, and keep that height
	rs, total = lay("tall full, line full", 200, 30)
	if rs[0].H != 20 || rs[1].H != 16 || total != 20+1+16 {
		t.Errorf("scroll by MinHeight: total %d %+v", total, rs)
	}
	rs, total = lay("tall full, line full", 200, 60)
	if rs[0].H+rs[1].H+rowGap != 60 || total != 60 {
		t.Errorf("no scroll when it fits: total %d %+v", total, rs)
	}
	// compact rows don't count toward the scroll: they keep their height
	rs, total = lay("stat full, line full, line full", 100, 30)
	if rs[0].H != 9 || rs[1].H != 16 || total != 9+1+16+1+16 {
		t.Errorf("stat then scrolling lines: total %d %+v", total, rs)
	}
}

// TestLayoutGaugeHeight (#407): a gauge is 13 rows by default, tall enough
// for a dial, alone or beside other panes; a height: still wins.
func TestLayoutGaugeHeight(t *testing.T) {
	rs, _ := lay("gauge 1/2, gauge 1/2, line full", 200, 50)
	if rs[0].H != 13 || rs[1].H != 13 || rs[2].Y != 14 {
		t.Errorf("gauge row: %+v", rs)
	}
	rs, _ = lay("gauge 1/2, stat 1/2, line full", 200, 50)
	if rs[0].H != 13 || rs[1].H != 9 || rs[1].Y != 2 {
		t.Errorf("gauge beside stat: %+v", rs)
	}
	rs, _ = lay("line 1/2, gauge 1/2", 200, 40)
	if rs[0].H != 40 || rs[1].H != 13 {
		t.Errorf("gauge beside line: %+v", rs)
	}
	if rs, _ := lay("gauge 1/2 h7, line full", 200, 50); rs[0].H != 7 {
		t.Errorf("gauge with height: %+v", rs)
	}
}

// TestLayoutFractionalGolden: mixed widths at 100, 140 and 200 columns.
func TestLayoutFractionalGolden(t *testing.T) {
	var b strings.Builder
	for _, f := range []struct{ name, panes string }{
		{"thirds", "line 1/3, line 1/3, line 1/3, table full"},
		{"stats", "stat 1/4, stat 1/4, stat 1/4, stat 1/4, line 2/3, line 1/3, table full"},
		{"mixed", "text 1/3, stat 1/3, stat 1/3, line 3/4, bar 1/4, line 2/3, line 1/2"},
	} {
		for _, w := range []int{100, 140, 200} {
			rects, total := lay(f.panes, w, 48)
			fmt.Fprintf(&b, "%s %dx50 total=%d\n", f.name, w, total)
			for _, r := range rects {
				fmt.Fprintf(&b, "  x=%d y=%d w=%d h=%d\n", r.X, r.Y, r.W, r.H)
			}
		}
	}
	golden(t, "layout_fractional.txt", b.String())
}

// TestLayoutStandIns: the stand-in kinds the layout tests use have the real
// widgets' sizes, and text fits its content.
func TestLayoutStandIns(t *testing.T) {
	for _, typ := range []string{"stat", "bar", "text"} {
		real, ok := catalog.Type(typ)
		fake, _ := testTypes(typ)
		if !ok || real.MinWidth != fake.MinWidth || real.MinHeight != fake.MinHeight || (real.Fit != nil) != (fake.Fit != nil) {
			t.Errorf("%s: real %d×%d, stand-in %d×%d", typ, real.MinWidth, real.MinHeight, fake.MinWidth, fake.MinHeight)
		}
	}
	// a real text pane beside a stat: the row takes the taller natural
	// height, at most half the pane area, and the shorter one is centered
	ps := []config.Pane{
		{Title: "a", Type: "text", Width: "1/2", Options: map[string]any{"content": strings.Repeat("- step\n", 30)}},
		{Title: "b", Type: "stat", Width: "1/2"},
	}
	rs, _ := layoutPanes(ps, catalog.Type, 160, 40)
	if rs[0].H != 20 || rs[1].H != 9 || rs[1].Y != (20-9)/2 {
		t.Errorf("text beside stat: %+v", rs)
	}
}
