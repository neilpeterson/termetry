package azure

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// activityPages answers Activity Log GETs: page 1 links to page 2.
type activityPages struct{ reqs []*http.Request }

func (a *activityPages) Do(req *http.Request) (*http.Response, error) {
	a.reqs = append(a.reqs, req)
	var evs []string
	from, next := 0, `,"nextLink":"https://management.azure.com/subscriptions/s/providers/Microsoft.Insights/eventtypes/management/values?api-version=2015-04-01&$skiptoken=p2"`
	if req.URL.Query().Get("$skiptoken") == "p2" {
		from, next = 3, ""
	}
	for i := from; i < from+3; i++ {
		evs = append(evs, fmt.Sprintf(`{"eventTimestamp":"2026-12-15T10:%02d:00Z","operationId":"op%d","operationName":{"value":"Microsoft.Web/sites/write","localizedValue":"Create or Update Web App"},"status":{"value":"Succeeded","localizedValue":"Succeeded"},"caller":"ana@contoso.com","level":"Informational","category":{"value":"Administrative"},"resourceGroupName":"rg","resourceType":{"value":"Microsoft.Web/sites"},"resourceId":"/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/app","claims":{"secret":"x"}}`, 50-i, i))
	}
	body := `{"value":[` + strings.Join(evs, ",") + `]` + next + `}`
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

// TestActivityEvents (#352): a GET on the subscription's Activity Log with
// the filter, following nextLink until Max; Truncated when more remain.
func TestActivityEvents(t *testing.T) {
	tr := &activityPages{}
	a, err := newActivity(staticCred{}, tr)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	q := ActivityQuery{Subscription: "s", ResourceGroup: "rg", Start: start, End: start.Add(2 * time.Hour)}
	evs, trunc, err := a.Events(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 6 || trunc || len(tr.reqs) != 2 {
		t.Fatalf("want 6 events over 2 pages, untruncated: got %d over %d, truncated %v", len(evs), len(tr.reqs), trunc)
	}
	r := tr.reqs[0]
	if r.Method != http.MethodGet || r.URL.Path != "/subscriptions/s/providers/Microsoft.Insights/eventtypes/management/values" {
		t.Errorf("request: %s %s", r.Method, r.URL.Path)
	}
	if got := r.URL.Query().Get("$filter"); got != activityFilter(q) {
		t.Errorf("$filter %q", got)
	}
	if e := evs[0]; e.Operation != "Create or Update Web App" || e.OperationName != "Microsoft.Web/sites/write" || e.Status != "Succeeded" ||
		e.Caller != "ana@contoso.com" || e.ResourceType != "Microsoft.Web/sites" || e.Category != "Administrative" || e.Time.Minute() != 50 {
		t.Errorf("event: %+v", e)
	}

	tr = &activityPages{}
	a, _ = newActivity(staticCred{}, tr)
	q.Max = 4
	evs, trunc, err = a.Events(context.Background(), q)
	if err != nil || len(evs) != 4 || !trunc {
		t.Errorf("Max 4: %d events, truncated %v, %v", len(evs), trunc, err)
	}
	q.Max = 6
	tr = &activityPages{}
	a, _ = newActivity(staticCred{}, tr)
	if evs, trunc, _ = a.Events(context.Background(), q); len(evs) != 6 || trunc {
		t.Errorf("Max 6 of 6: %d events, truncated %v", len(evs), trunc)
	}
}

// TestActivityFilter: the time range and a quoted resource group.
func TestActivityFilter(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	got := activityFilter(ActivityQuery{Start: t0, End: t0.Add(time.Hour), ResourceGroup: "o'neil"})
	want := "eventTimestamp ge '2026-12-15T10:00:00Z' and eventTimestamp le '2026-12-15T11:00:00Z' and resourceGroupName eq 'o''neil'"
	if got != want {
		t.Errorf("filter:\n got %s\nwant %s", got, want)
	}
}
