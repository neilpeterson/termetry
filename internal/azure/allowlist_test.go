package azure

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/neilpeterson/termetry/internal/guard"
)

const guardRes = "/subscriptions/s/resourceGroups/g/providers/Microsoft.ApiManagement/service/x"

func TestAllowlist(t *testing.T) {
	allow := []struct{ m, u string }{
		{"GET", "https://management.azure.com" + guardRes + "/providers/Microsoft.Insights/metrics?api-version=2023"},
		{"GET", "https://management.azure.com" + guardRes + "/providers/Microsoft.Insights/metricDefinitions"},
		{"POST", "https://api.loganalytics.io/v1" + guardRes + "/query"},
		{"POST", "https://api.loganalytics.io/v1/workspaces/abc/query"},
		{"POST", "https://westus2.metrics.monitor.azure.com/subscriptions/s/metrics:getBatch"},
		{"POST", "https://management.azure.com/providers/Microsoft.ResourceGraph/resources?api-version=2022-10-01"},                              // #350
		{"GET", "https://management.azure.com/subscriptions/s/providers/Microsoft.Insights/eventtypes/management/values?api-version=2015-04-01"}, // #352
	}
	for _, c := range allow {
		u, _ := url.Parse(c.u)
		if err := Allowlist.Check(c.m, u); err != nil {
			t.Errorf("%s %s: %v", c.m, c.u, err)
		}
	}
	block := []struct{ m, u string }{
		{"PUT", "https://management.azure.com" + guardRes},
		{"PATCH", "https://management.azure.com" + guardRes},
		{"DELETE", "https://management.azure.com" + guardRes},
		{"POST", "https://management.azure.com" + guardRes + "/restart"},
		{"POST", "https://management.azure.com/subscriptions/s/resourceGroups/g/providers/Microsoft.Storage/storageAccounts/a/listKeys"},
		{"GET", "https://management.azure.com/subscriptions/s/resourceGroups/g/providers/Microsoft.Web/sites/w/config/appsettings"},
		{"POST", "https://management.azure.com/subscriptions/s/resourceGroups/g/providers/Microsoft.Web/sites/w/config/appsettings/list"},
		{"GET", "https://management.azure.com/subscriptions/s/resourceGroups/g/providers/Microsoft.KeyVault/vaults/v/secrets"},
		{"POST", "https://management.azure.com" + guardRes + "/listSecrets"},
		{"GET", "https://example.com/anything"},
		{"GET", "http://management.azure.com" + guardRes},
		{"POST", "https://api.loganalytics.io/v1" + guardRes + "/query/../../delete"},
		{"POST", "https://evil.metrics.monitor.azure.com.example.com/subscriptions/s/metrics:getBatch"},
		// the discovery endpoints (#2) allow only their reads
		{"PUT", "https://management.azure.com/providers/Microsoft.ResourceGraph/resources"},
		{"PATCH", "https://management.azure.com/providers/Microsoft.ResourceGraph/resources"},
		{"DELETE", "https://management.azure.com/providers/Microsoft.ResourceGraph/resources"},
		{"PUT", "https://management.azure.com/subscriptions/s/resourceGroups/g/providers/Microsoft.ResourceGraph/queries/saved"},
		{"POST", "https://management.azure.com/providers/Microsoft.ResourceGraph/resourcesHistory"},
		{"POST", "https://management.azure.com/providers/Microsoft.ResourceGraph/resources/../../subscriptions/s/resourceGroups/g/providers/Microsoft.Storage/storageAccounts/a/listKeys"},
		{"POST", "https://management.azure.com/providers/Microsoft.ResourceGraph/resourceChanges"},
		{"POST", "https://management.azure.com" + guardRes + "/providers/Microsoft.Insights/metricDefinitions"},
		{"PUT", "https://management.azure.com" + guardRes + "/providers/Microsoft.Insights/metricDefinitions"},
		{"DELETE", "https://management.azure.com" + guardRes + "/providers/Microsoft.Insights/metricDefinitions"},
		{"PUT", "https://management.azure.com" + guardRes + "/providers/Microsoft.Insights/diagnosticSettings/d"},
		{"GET", "https://api.loganalytics.io/v1" + guardRes + "/metadata"},
		{"POST", "https://api.loganalytics.io/v1" + guardRes + "/search"},
		{"GET", "https://management.azure.com" + guardRes + "/subscriptions/listSecrets"},
	}
	for _, c := range block {
		u, _ := url.Parse(c.u)
		if err := Allowlist.Check(c.m, u); !errors.Is(err, guard.ErrBlocked) {
			t.Errorf("%s %s: expected a block, got %v", c.m, c.u, err)
		}
	}
}

type guardSpy struct{ sent int }

func (s *guardSpy) Do(*http.Request) (*http.Response, error) {
	s.sent++
	return &http.Response{StatusCode: 200, Body: http.NoBody, Header: http.Header{}}, nil
}

// TestPolicyStopsBeforeSending runs real requests through an azcore pipeline
// and proves a refused request never reaches the transport.
func TestPolicyStopsBeforeSending(t *testing.T) {
	dir := t.TempDir()
	guard.SetAuditPath(filepath.Join(dir, "audit.log"))
	defer guard.SetAuditPath(filepath.Join(dir, "unused.log"))
	tr := &guardSpy{}
	pl := runtime.NewPipeline("test", "v0", runtime.PipelineOptions{}, &policy.ClientOptions{
		Transport:       tr,
		PerCallPolicies: []policy.Policy{Allowlist.Policy()},
		Retry:           policy.RetryOptions{MaxRetries: -1},
	})
	for _, m := range []string{"PUT", "PATCH", "DELETE", "POST"} {
		req, _ := runtime.NewRequest(context.Background(), m, "https://management.azure.com"+guardRes+"?api-version=1")
		if _, err := pl.Do(req); !errors.Is(err, guard.ErrBlocked) {
			t.Errorf("%s: %v", m, err)
		}
	}
	if tr.sent != 0 {
		t.Fatalf("%d blocked requests reached the transport", tr.sent)
	}
	req, _ := runtime.NewRequest(context.Background(), "GET", "https://management.azure.com"+guardRes+"?api-version=1&secret=x")
	if _, err := pl.Do(req); err != nil || tr.sent != 1 {
		t.Fatalf("GET: %v (sent %d)", err, tr.sent)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "audit.log"))
	s := string(log)
	if strings.Count(s, "BLOCK") != 4 || strings.Count(s, "allow GET") != 1 || strings.Contains(s, "secret=x") {
		t.Errorf("audit log:\n%s", s)
	}
}

// TestWorkspaceQueries (#34, #39): workspace and Application Insights
// queries use endpoints already on the list, so the list doesn't change.
// Their POSTs pass; other verbs on the query paths, the classic
// Application Insights API, and writes on subscription and resource-group
// paths are blocked. IDs are placeholders.
func TestWorkspaceQueries(t *testing.T) {
	const (
		ws   = "/subscriptions/s/resourceGroups/g/providers/Microsoft.OperationalInsights/workspaces/w"
		comp = "/subscriptions/s/resourceGroups/g/providers/Microsoft.Insights/components/app"
		guid = "00000000-0000-0000-0000-000000000000"
	)
	query := []string{
		"https://api.loganalytics.io/v1" + ws + "/query",
		"https://api.loganalytics.io/v1" + comp + "/query",
		"https://api.loganalytics.io/v1/workspaces/" + guid + "/query",
	}
	for _, q := range query {
		u, _ := url.Parse(q)
		if err := Allowlist.Check("POST", u); err != nil {
			t.Errorf("POST %s: %v", q, err)
		}
		for _, m := range []string{"GET", "PUT", "PATCH", "DELETE", "HEAD"} {
			if err := Allowlist.Check(m, u); !errors.Is(err, guard.ErrBlocked) {
				t.Errorf("%s %s: expected a block, got %v", m, q, err)
			}
		}
	}
	block := []struct{ m, u string }{
		{"POST", "https://api.applicationinsights.io/v1/apps/" + guid + "/query"},
		{"GET", "https://api.applicationinsights.io/v1/apps/" + guid + "/query?query=requests"},
		{"GET", "https://api.applicationinsights.io/v1/apps/" + guid + "/metrics/requests/count"},
		{"POST", "https://api.loganalytics.io/v1/workspaces/" + guid + "/query/../purge"},
		{"POST", "https://management.azure.com" + ws + "/purge"},
		{"POST", "https://management.azure.com" + ws + "/sharedKeys"},
		{"POST", "https://management.azure.com" + ws + "/regenerateSharedKey"},
		{"POST", "https://management.azure.com" + comp + "/ApiKeys"},
		{"PUT", "https://management.azure.com" + ws},
		{"DELETE", "https://management.azure.com" + comp},
		{"PUT", "https://management.azure.com/subscriptions/s"},
		{"DELETE", "https://management.azure.com/subscriptions/s/resourcegroups/g"},
		{"PUT", "https://management.azure.com/subscriptions/s/resourcegroups/g"},
		{"PATCH", "https://management.azure.com/subscriptions/s/resourcegroups/g"},
	}
	for _, c := range block {
		u, _ := url.Parse(c.u)
		if err := Allowlist.Check(c.m, u); !errors.Is(err, guard.ErrBlocked) {
			t.Errorf("%s %s: expected a block, got %v", c.m, c.u, err)
		}
	}
	// The parameter lists' reads (#39) are ARM GETs.
	for _, g := range []string{"https://management.azure.com/subscriptions?api-version=2022", "https://management.azure.com/subscriptions/s/resourcegroups?api-version=2022"} {
		u, _ := url.Parse(g)
		if err := Allowlist.Check("GET", u); err != nil {
			t.Errorf("GET %s: %v", g, err)
		}
	}
	if n := len(Allowlist.Allow); n != 5 {
		t.Errorf("the allowlist changed: %d rules", n)
	}
}

// TestParameterLists (#39): a dashboard parameter lists its choices with
// ARM GET /subscriptions and GET /subscriptions/{id}/resourcegroups. Those
// reads pass the guard; every write on the same paths is stopped before it
// is sent. IDs are placeholders.
func TestParameterLists(t *testing.T) {
	guard.SetAuditPath("")
	tr := &guardSpy{}
	pl := runtime.NewPipeline("test", "v0", runtime.PipelineOptions{}, &policy.ClientOptions{
		Transport:       tr,
		PerCallPolicies: []policy.Policy{Allowlist.Policy()},
		Retry:           policy.RetryOptions{MaxRetries: -1},
	})
	const sub = "00000000-0000-0000-0000-000000000000"
	paths := []string{
		"/subscriptions",
		"/subscriptions/" + sub,
		"/subscriptions/" + sub + "/resourcegroups",
		"/subscriptions/" + sub + "/resourcegroups/rg",
		"/subscriptions/" + sub + "/resourceGroups/rg",
	}
	for _, p := range paths {
		for _, m := range []string{"PUT", "PATCH", "DELETE", "POST"} {
			req, _ := runtime.NewRequest(context.Background(), m, "https://management.azure.com"+p+"?api-version=2021-04-01")
			if _, err := pl.Do(req); !errors.Is(err, guard.ErrBlocked) {
				t.Errorf("%s %s: expected a block, got %v", m, p, err)
			}
		}
	}
	for _, p := range []string{"/subscriptions/" + sub + "/resourcegroups/rg/exportTemplate", "/subscriptions/" + sub + "/resourcegroups/rg/moveResources"} {
		req, _ := runtime.NewRequest(context.Background(), "POST", "https://management.azure.com"+p+"?api-version=2021-04-01")
		if _, err := pl.Do(req); !errors.Is(err, guard.ErrBlocked) {
			t.Errorf("POST %s: expected a block, got %v", p, err)
		}
	}
	if tr.sent != 0 {
		t.Fatalf("%d blocked requests reached the transport", tr.sent)
	}
	for _, p := range []string{"/subscriptions?api-version=2022-12-01", "/subscriptions/" + sub + "/resourcegroups?api-version=2021-04-01"} {
		req, _ := runtime.NewRequest(context.Background(), "GET", "https://management.azure.com"+p)
		if _, err := pl.Do(req); err != nil {
			t.Errorf("GET %s: %v", p, err)
		}
	}
	if tr.sent != 2 {
		t.Errorf("the two list reads were sent %d times", tr.sent)
	}
}
