package azure

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// ActivityQuery reads a subscription's Activity Log (#352) between Start
// and End, narrowed on the server by at most one of a resource group, a
// resource or a resource provider (the only filters the API takes).
type ActivityQuery struct {
	Subscription  string
	ResourceGroup string
	Resource      string // a resource ID
	Provider      string // a resource provider namespace (Microsoft.Compute)
	Start, End    time.Time
	Max           int // the most events to read, over pages
}

// Event is one Activity Log event, as the frames read it.
type Event struct {
	Time          time.Time
	OperationID   string
	Operation     string // the operation's display name
	OperationName string // its name: Microsoft.Compute/virtualMachines/write
	Status        string
	SubStatus     string
	Caller        string
	Level         string
	Category      string
	ResourceGroup string
	ResourceType  string
	ResourceID    string
	CorrelationID string
	EventID       string
}

// ActivityAPI reads the Activity Log: GET on ARM, newest event first.
// Truncated reports that more events matched than Max.
type ActivityAPI interface {
	Events(ctx context.Context, q ActivityQuery) (events []Event, truncated bool, err error)
}

const activityAPI = "2015-04-01"

type activityClient struct{ c *arm.Client }

func newActivity(cred azcore.TokenCredential, transport policy.Transporter) (*activityClient, error) {
	c, err := arm.NewClient("termetry", "v1.0.0", cred, &arm.ClientOptions{ClientOptions: ClientOptions(transport)})
	if err != nil {
		return nil, err
	}
	return &activityClient{c: c}, nil
}

// ActivityFilter is the API's $filter for q: the time range and at most
// one of resource, resource group or provider.
func ActivityFilter(q ActivityQuery) string {
	f := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
	lit := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	out := "eventTimestamp ge " + lit(f(q.Start)) + " and eventTimestamp le " + lit(f(q.End))
	switch {
	case q.Resource != "":
		out += " and resourceUri eq " + lit(q.Resource)
	case q.ResourceGroup != "":
		out += " and resourceGroupName eq " + lit(q.ResourceGroup)
	case q.Provider != "":
		out += " and resourceProvider eq " + lit(q.Provider)
	}
	return out
}

type value struct {
	Value          string `json:"value"`
	LocalizedValue string `json:"localizedValue"`
}

type activityEvent struct {
	EventTimestamp    time.Time `json:"eventTimestamp"`
	OperationID       string    `json:"operationId"`
	OperationName     value     `json:"operationName"`
	Status            value     `json:"status"`
	SubStatus         value     `json:"subStatus"`
	Caller            string    `json:"caller"`
	Level             string    `json:"level"`
	Category          value     `json:"category"`
	ResourceGroupName string    `json:"resourceGroupName"`
	ResourceType      value     `json:"resourceType"`
	ResourceID        string    `json:"resourceId"`
	CorrelationID     string    `json:"correlationId"`
	EventDataID       string    `json:"eventDataId"`
}

func (e activityEvent) event() Event {
	op := e.OperationName.LocalizedValue
	if op == "" {
		op = e.OperationName.Value
	}
	status := e.Status.Value
	if status == "" {
		status = e.Status.LocalizedValue
	}
	return Event{
		Time: e.EventTimestamp.UTC(), OperationID: e.OperationID, Operation: op, OperationName: e.OperationName.Value,
		Status: status, SubStatus: e.SubStatus.LocalizedValue, Caller: e.Caller, Level: e.Level, Category: e.Category.Value,
		ResourceGroup: e.ResourceGroupName, ResourceType: e.ResourceType.Value, ResourceID: e.ResourceID,
		CorrelationID: e.CorrelationID, EventID: e.EventDataID,
	}
}

// activitySelect asks for only the fields termetry reads (the API may
// answer with more).
const activitySelect = "eventTimestamp,operationId,operationName,status,subStatus,caller,level,category,resourceGroupName,resourceType,resourceId,correlationId,eventDataId"

// Events reads q's events, following nextLink until it has Max.
func (a *activityClient) Events(ctx context.Context, q ActivityQuery) ([]Event, bool, error) {
	sub := q.Subscription
	if sub == "" {
		sub = Subscription(q.Resource)
	}
	params := url.Values{"api-version": {activityAPI}, "$filter": {ActivityFilter(q)}, "$select": {activitySelect}}
	next := runtime.JoinPaths(a.c.Endpoint(), "/subscriptions/"+url.PathEscape(sub)+"/providers/Microsoft.Insights/eventtypes/management/values") +
		"?" + strings.ReplaceAll(params.Encode(), "+", "%20")
	var out []Event
	for next != "" {
		req, err := runtime.NewRequest(ctx, http.MethodGet, next)
		if err != nil {
			return out, false, err
		}
		resp, err := a.c.Pipeline().Do(req)
		if err != nil {
			return out, false, Explain(err, "")
		}
		if !runtime.HasStatusCode(resp, http.StatusOK) {
			return out, false, Explain(runtime.NewResponseError(resp), "")
		}
		var page struct {
			Value    []activityEvent `json:"value"`
			NextLink string          `json:"nextLink"`
		}
		if err := runtime.UnmarshalAsJSON(resp, &page); err != nil {
			return out, false, err
		}
		for i, e := range page.Value {
			out = append(out, e.event())
			if q.Max > 0 && len(out) >= q.Max {
				return out, i < len(page.Value)-1 || page.NextLink != "", nil
			}
		}
		next = page.NextLink
	}
	return out, false, nil
}
