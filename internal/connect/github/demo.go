package github

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/connect/noise"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

var _ connect.Demoer = (*Connector)(nil)

// Demo answers an issues, prs or runs query with made-up items through the
// connection's own frame code, so demo frames have the real columns (#358).
func (*Connector) Demo(q connect.Query, w data.Window, s connect.DemoState) ([]frame.Frame, error) {
	v, _ := decode(q.Fields)
	return frames(v, demoItems(q.Fields, w), w, s.Now, 0), nil
}

// DemoDescribe describes a query as a connection would, named for the
// query's own repo.
func (*Connector) DemoDescribe(q connect.Query) connect.Description {
	v, _ := decode(q.Fields)
	return describe(v.Kind, "", q.Fields)
}

var (
	demoTitles = []string{
		"Crash when the config file is empty", "Add dark mode to the settings page", "Retry failed uploads",
		"Docs: explain the cache folder", "Slow start with many dashboards", "Flaky test in the loader",
		"Support proxies from the environment", "Wrong time zone in the header", "Bump the Go toolchain",
		"Table columns don't resize on Windows", "Login loop after token expiry", "Export a pane as CSV",
	}
	demoLabels    = []string{"bug", "enhancement", "documentation", "performance", "good first issue"}
	demoPeople    = []string{"octocat", "hubot", "monalisa", "mona", "dependabot[bot]"}
	demoWorkflows = []string{"CI", "Release", "CodeQL", "Docs"}
	demoBranches  = []string{"main", "main", "main", "feature/export", "fix/cache"}
	demoEvents    = []string{"push", "pull_request", "pull_request", "schedule"}
)

// demoHash is a stable number for parts.
func demoHash(parts ...any) uint64 {
	s := make([]string, len(parts))
	for i, p := range parts {
		s[i] = fmt.Sprint(p)
	}
	return noise.Seed(s...)
}

// demoItems are made-up items for a github query in w, for termetry demo:
// a function of the query and the window only, never of the clock. Issue
// and PR tables get a dozen items before the window's end; runs and counts
// get items spread over the window's buckets.
func demoItems(fields json.RawMessage, w data.Window) []Item {
	v, _ := decode(fields)
	seed := demoHash(v.Kind, v.Repo, v.Count, v.Split, v.Workflow)
	if v.Count == "" && v.Kind != "runs" {
		n := min(v.limit(), len(demoTitles))
		items := make([]Item, 0, n)
		for i := range n {
			at := w.End.Add(-time.Duration(i*7+3) * time.Hour).Truncate(time.Minute)
			items = append(items, demoItem(v, seed, i, at))
		}
		return items
	}
	g := w.Grain
	if g <= 0 {
		g = time.Minute
	}
	var items []Item
	i := 0
	for b := w.Start.Truncate(g); b.Before(w.End) && len(items) < MaxLimit; b = b.Add(g) {
		k := int(demoHash(seed, b.Unix()) % 4)
		for j := range k {
			at := b.Add(time.Duration(demoHash(seed, b.Unix(), j)%uint64(g/time.Second)) * time.Second)
			if !at.Before(w.End) || at.Before(w.Start) {
				continue
			}
			items = append(items, demoItem(v, seed, i, at))
			i++
		}
	}
	slices.Reverse(items) // newest first, as GitHub answers
	return items
}

func demoItem(v query, seed uint64, i int, at time.Time) Item {
	h := demoHash(seed, i)
	pick := func(xs []string, salt uint64) string { return xs[int((h>>salt)%uint64(len(xs)))] }
	it := Item{
		Number:  4200 - i,
		Title:   demoTitles[i%len(demoTitles)],
		Author:  pick(demoPeople, 3),
		Labels:  []string{pick(demoLabels, 7)},
		Created: at, Updated: at.Add(time.Duration(h%90) * time.Minute),
		Comments: int(h % 9),
		State:    "open",
		URL:      fmt.Sprintf("https://github.com/<owner>/<repo>/issues/%d", 4200-i),
	}
	if (h>>11)%3 == 0 {
		it.Assignees = []string{pick(demoPeople, 13)}
	}
	closed := v.Count == "closed" || v.Count == "merged" || v.State == "closed" || v.State == "merged" || (v.State == "all" || v.Count == "created") && (h>>17)%2 == 0
	if closed {
		it.State, it.Closed = "closed", at
		if v.Count == "created" {
			it.Closed = at.Add(time.Duration(h%300) * time.Minute)
		}
	}
	if v.Kind == "prs" {
		it.URL = fmt.Sprintf("https://github.com/<owner>/<repo>/pull/%d", it.Number)
		it.Draft = !closed && (h>>19)%4 == 0
		if closed && v.State != "closed" && (v.Count == "merged" || (h>>21)%5 != 0) {
			it.State, it.Merged = "merged", it.Closed
		}
	}
	if v.Kind == "runs" {
		it.Title = pick(demoTitles, 5)
		it.Labels, it.Assignees, it.Comments, it.State, it.Closed = nil, nil, 0, "", time.Time{}
		it.Workflow = pick(demoWorkflows, 23)
		if v.Workflow != "" {
			it.Workflow = v.Workflow
		}
		it.Branch, it.Event = pick(demoBranches, 27), pick(demoEvents, 31)
		it.Started = at.Add(time.Duration(h%40) * time.Second)
		it.Updated = it.Started.Add(time.Duration(60+h%600) * time.Second)
		it.Status, it.Conclusion = "completed", "success"
		switch (h >> 33) % 10 {
		case 0, 1:
			it.Conclusion = "failure"
		case 2:
			it.Conclusion = "cancelled"
		}
		if i < 2 && v.Count == "" {
			it.Status, it.Conclusion = "in_progress", ""
		}
		it.URL = fmt.Sprintf("https://github.com/<owner>/<repo>/actions/runs/%d", 9000000+i)
	}
	return it
}
