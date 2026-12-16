package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

// Item is one issue, pull request or Actions run, as the frames read it.
type Item struct {
	Number     int
	Title      string
	State      string // issues and PRs: open, closed (a merged PR: merged)
	Author     string
	Labels     []string
	Assignees  []string
	Comments   int
	Draft      bool
	Created    time.Time
	Updated    time.Time
	Closed     time.Time
	Merged     time.Time
	Started    time.Time // runs
	Workflow   string    // runs
	Branch     string    // runs
	Event      string    // runs
	Status     string    // runs: queued, in_progress, completed
	Conclusion string    // runs: success, failure, cancelled… ("" until completed)
	URL        string
}

// Query runs q for w.
func (c *Connection) Query(ctx context.Context, q connect.Query, w data.Window) ([]frame.Frame, error) {
	v, err := decode(q.Fields)
	if err != nil {
		return nil, err
	}
	repo := c.repo(v)
	if repo == "" {
		return nil, ErrNeedRepo
	}
	if err := checkRepo(repo); err != nil {
		return nil, err
	}
	var items []Item
	var total int
	switch v.Kind {
	case "issues", "prs":
		items, total, err = c.search(ctx, v, repo, w)
	case "runs":
		items, total, err = c.runs(ctx, v, repo, w)
	default:
		return nil, fmt.Errorf("unknown github query kind %q (%s)", v.Kind, strings.Join(Kinds, ", "))
	}
	if err != nil {
		return nil, err
	}
	capped := 0
	if total > len(items) && len(items) >= v.limit() {
		capped = v.limit()
	}
	return frames(v, items, w, c.clock(), capped), nil
}

// ---------- issues and pull requests: the search API ----------

// searchQuery is the GitHub search q for an issues or prs query on repo:
// its filters as qualifiers and, for a count, the window on the counted
// time (GitHub's ranges include their end, so it ends a second before the
// window's).
func searchQuery(v query, repo string, w data.Window) string {
	is := "is:issue"
	if v.Kind == "prs" {
		is = "is:pr"
	}
	parts := []string{"repo:" + repo, is}
	state := v.State
	if state == "" && v.Count == "" {
		state = "open"
	}
	if state != "" && state != "all" {
		parts = append(parts, "is:"+state)
	}
	for _, l := range v.Labels {
		parts = append(parts, `label:"`+strings.ReplaceAll(l, `"`, ``)+`"`)
	}
	if v.Author != "" {
		parts = append(parts, "author:"+v.Author)
	}
	if v.Assignee != "" {
		parts = append(parts, "assignee:"+v.Assignee)
	}
	if v.Count != "" {
		parts = append(parts, v.Count+":"+dateRange(w))
	}
	if s := strings.TrimSpace(v.Search); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// dateRange is w as a GitHub range, start..end, both included.
func dateRange(w data.Window) string {
	f := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
	return f(w.Start) + ".." + f(w.End.Add(-time.Second))
}

type searchAnswer struct {
	Total int          `json:"total_count"`
	Items []searchItem `json:"items"`
}

type searchItem struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	User   struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Assignees []struct {
		Login string `json:"login"`
	} `json:"assignees"`
	Comments    int        `json:"comments"`
	Draft       bool       `json:"draft"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
	ClosedAt    *time.Time `json:"closed_at"`
	HTMLURL     string     `json:"html_url"`
	PullRequest *struct {
		MergedAt *time.Time `json:"merged_at"`
	} `json:"pull_request"`
}

func (c *Connection) search(ctx context.Context, v query, repo string, w data.Window) ([]Item, int, error) {
	limit := v.limit()
	per := min(100, limit)
	params := url.Values{"q": {searchQuery(v, repo, w)}, "per_page": {strconv.Itoa(per)}}
	if v.Count == "" {
		params.Set("sort", "updated")
		params.Set("order", "desc")
	}
	var items []Item
	total := 0
	for page := 1; len(items) < limit; page++ {
		params.Set("page", strconv.Itoa(page))
		var a searchAnswer
		if err := c.get(ctx, "/search/issues", params, repo, &a); err != nil {
			return nil, 0, err
		}
		total = a.Total
		for _, it := range a.Items {
			items = append(items, it.item())
		}
		if len(a.Items) < per || len(items) >= total {
			break
		}
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items, total, nil
}

func (s searchItem) item() Item {
	it := Item{Number: s.Number, Title: s.Title, State: s.State, Author: s.User.Login, Comments: s.Comments,
		Draft: s.Draft, Created: tm(s.CreatedAt), Updated: tm(s.UpdatedAt), Closed: tm(s.ClosedAt), URL: s.HTMLURL}
	for _, l := range s.Labels {
		it.Labels = append(it.Labels, l.Name)
	}
	for _, a := range s.Assignees {
		it.Assignees = append(it.Assignees, a.Login)
	}
	if s.PullRequest != nil {
		it.Merged = tm(s.PullRequest.MergedAt)
		if !it.Merged.IsZero() {
			it.State = "merged"
		}
	}
	return it
}

func tm(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

// ---------- Actions runs ----------

type runsAnswer struct {
	Total int   `json:"total_count"`
	Runs  []run `json:"workflow_runs"`
}

type run struct {
	RunNumber    int        `json:"run_number"`
	Name         string     `json:"name"`
	DisplayTitle string     `json:"display_title"`
	HeadBranch   string     `json:"head_branch"`
	Event        string     `json:"event"`
	Status       string     `json:"status"`
	Conclusion   *string    `json:"conclusion"`
	CreatedAt    *time.Time `json:"created_at"`
	UpdatedAt    *time.Time `json:"updated_at"`
	RunStartedAt *time.Time `json:"run_started_at"`
	HTMLURL      string     `json:"html_url"`
	Actor        struct {
		Login string `json:"login"`
	} `json:"actor"`
}

// runsPath is where a runs query reads: the repository's runs, or one
// workflow's.
func runsPath(repo, workflow string) string {
	owner, name, _ := strings.Cut(repo, "/")
	p := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/actions"
	if workflow != "" {
		return p + "/workflows/" + url.PathEscape(workflow) + "/runs"
	}
	return p + "/runs"
}

// runs reads the runs created in the window, newest first.
func (c *Connection) runs(ctx context.Context, v query, repo string, w data.Window) ([]Item, int, error) {
	limit := v.limit()
	per := min(100, limit)
	params := url.Values{"created": {dateRange(w)}, "per_page": {strconv.Itoa(per)}}
	for k, val := range map[string]string{"branch": v.Branch, "event": v.Event, "status": v.Status} {
		if val != "" {
			params.Set(k, val)
		}
	}
	what := repo
	if v.Workflow != "" {
		what = "workflow " + v.Workflow + " in " + repo
	}
	var items []Item
	total := 0
	for page := 1; len(items) < limit; page++ {
		params.Set("page", strconv.Itoa(page))
		var a runsAnswer
		if err := c.get(ctx, runsPath(repo, v.Workflow), params, what, &a); err != nil {
			return nil, 0, err
		}
		total = a.Total
		for _, r := range a.Runs {
			items = append(items, r.item())
		}
		if len(a.Runs) < per || len(items) >= total {
			break
		}
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items, total, nil
}

func (r run) item() Item {
	it := Item{Number: r.RunNumber, Title: r.DisplayTitle, Author: r.Actor.Login, Workflow: r.Name, Branch: r.HeadBranch,
		Event: r.Event, Status: r.Status, Created: tm(r.CreatedAt), Updated: tm(r.UpdatedAt), Started: tm(r.RunStartedAt), URL: r.HTMLURL}
	if r.Conclusion != nil {
		it.Conclusion = *r.Conclusion
	}
	return it
}

// ---------- frames ----------

// Frames is what a github query (its fields) returns for items read in w:
// a table of the items, or with count, a series-long frame of counts per
// bucket. The demo connection builds its answers with it.
func Frames(fields json.RawMessage, items []Item, w data.Window, now time.Time) []frame.Frame {
	v, _ := decode(fields)
	return frames(v, items, w, now, 0)
}

func frames(v query, items []Item, w data.Window, now time.Time, capped int) []frame.Frame {
	var f frame.Frame
	if v.Count != "" {
		f = countFrame(v, items, w)
	} else {
		f = tableFrame(v.Kind, v.Columns, items)
	}
	f.Name = v.Kind
	f.Meta.Fetched, f.Meta.Capped = now, capped
	return []frame.Frame{f}
}

// column is one table column: its name, type and how to read it.
type column = connect.Column[Item]

var col = connect.Col[Item]

func str(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func when(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func list(ss []string) any { return str(strings.Join(ss, ", ")) }

var (
	colNumber    = col("number", frame.Number, func(i Item) any { return float64(i.Number) })
	colTitle     = col("title", frame.String, func(i Item) any { return str(i.Title) })
	colState     = col("state", frame.String, func(i Item) any { return str(i.State) })
	colAuthor    = col("author", frame.String, func(i Item) any { return str(i.Author) })
	colLabels    = col("labels", frame.String, func(i Item) any { return list(i.Labels) })
	colAssignees = col("assignees", frame.String, func(i Item) any { return list(i.Assignees) })
	colComments  = col("comments", frame.Number, func(i Item) any { return float64(i.Comments) })
	colCreated   = col("createdAt", frame.Time, func(i Item) any { return when(i.Created) })
	colUpdated   = col("updatedAt", frame.Time, func(i Item) any { return when(i.Updated) })
	colClosed    = col("closedAt", frame.Time, func(i Item) any { return when(i.Closed) })
	colURL       = col("url", frame.String, func(i Item) any { return str(i.URL) })
)

// columns are each kind's table columns, in order.
var columns = map[string][]column{
	"issues": {colNumber, colTitle, colState, colAuthor, colLabels, colAssignees, colComments, colCreated, colUpdated, colClosed, colURL},
	"prs": {colNumber, colTitle, colState,
		col("draft", frame.Bool, func(i Item) any { return i.Draft }),
		colAuthor, colLabels, colAssignees, colComments, colCreated, colUpdated, colClosed,
		col("mergedAt", frame.Time, func(i Item) any { return when(i.Merged) }),
		colURL},
	"runs": {colNumber,
		col("workflow", frame.String, func(i Item) any { return str(i.Workflow) }),
		colTitle,
		col("branch", frame.String, func(i Item) any { return str(i.Branch) }),
		col("event", frame.String, func(i Item) any { return str(i.Event) }),
		col("status", frame.String, func(i Item) any { return str(i.Status) }),
		col("conclusion", frame.String, func(i Item) any { return str(i.Conclusion) }),
		colAuthor, colCreated,
		col("startedAt", frame.Time, func(i Item) any { return when(i.Started) }),
		colUpdated,
		col("duration", frame.Number, duration),
		colURL},
}

// defaultColumns are what a table shows when its query names no columns.
var defaultColumns = map[string][]string{
	"issues": {"number", "title", "author", "labels", "updatedAt"},
	"prs":    {"number", "title", "author", "labels", "updatedAt"},
	"runs":   {"workflow", "title", "branch", "conclusion", "createdAt", "duration"},
}

// Columns are every table column a kind has, in order.
func Columns(kind string) []string {
	if columns[kind] == nil {
		return nil
	}
	return connect.ColumnNames(columns[kind])
}

// duration is a completed run's time from start to its last update, in
// seconds.
func duration(i Item) any {
	if i.Status != "completed" || i.Started.IsZero() || i.Updated.Before(i.Started) {
		return nil
	}
	return i.Updated.Sub(i.Started).Seconds()
}

// tableFrame is items as a table of names (the kind's default columns
// when none are named), in that order.
func tableFrame(kind string, names []string, items []Item) frame.Frame {
	if len(names) == 0 {
		names = defaultColumns[kind]
	}
	f := connect.Table(columns[kind], names, items)
	for i := range f.Fields {
		if f.Fields[i].Name == "duration" {
			f.Fields[i].Config.Unit = "seconds"
		}
	}
	return f
}

// counted is the time an item is counted at for count ("" for none).
func counted(count string, it Item) time.Time {
	switch count {
	case "created":
		return it.Created
	case "closed":
		return it.Closed
	case "merged":
		return it.Merged
	}
	return time.Time{}
}

// splitValues are the values an item counts under for split (an item with
// two labels counts under each).
func splitValues(split string, it Item) []string {
	var vs []string
	switch split {
	case "state":
		vs = []string{it.State}
	case "label":
		vs = it.Labels
	case "author":
		vs = []string{it.Author}
	case "conclusion":
		c := it.Conclusion
		if c == "" {
			c = it.Status // not finished: queued, in_progress
		}
		vs = []string{c}
	case "status":
		vs = []string{it.Status}
	case "workflow":
		vs = []string{it.Workflow}
	case "branch":
		vs = []string{it.Branch}
	case "event":
		vs = []string{it.Event}
	}
	if len(vs) == 0 || (len(vs) == 1 && vs[0] == "") {
		return []string{"none"}
	}
	return vs
}

// countFrame counts items per bucket of the window's grain by their
// counted time, split when asked: a series-long frame of time, the split
// and count. Split values keep their case (GitHub's are exact).
func countFrame(v query, items []Item, w data.Window) frame.Frame {
	return connect.Count[Item]{
		At:     func(it Item) time.Time { return counted(v.Count, it) },
		Split:  v.Split,
		Values: func(it Item) []string { return splitValues(v.Split, it) },
	}.Frame(items, w)
}
