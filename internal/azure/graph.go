package azure

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// GraphQuery is one Azure Resource Graph query (#350): KQL in Resource
// Graph's dialect, over the given subscriptions or management group (or,
// with neither, every subscription the sign-in can see).
type GraphQuery struct {
	KQL             string
	Subscriptions   []string
	ManagementGroup string
	MaxRows         int // stop paging here; 0 = GraphMaxRows
}

// GraphPage is Resource Graph's page size, its most rows per request.
const GraphPage = 1000

// GraphMaxRows is the most rows a query reads, over pages.
const GraphMaxRows = 10000

// GraphResponse is a Resource Graph result: its table, and whether it was
// cut short (the row cap, or a result Resource Graph can't page).
type GraphResponse struct {
	LogResponse
	Truncated bool
}

// GraphAPI runs Resource Graph queries: a read-only POST to
// /providers/Microsoft.ResourceGraph/resources on the guard's allowlist.
type GraphAPI interface {
	Resources(ctx context.Context, q GraphQuery) (GraphResponse, error)
}

const graphAPI = "2022-10-01"

type graphClient struct{ c *arm.Client }

func newGraph(cred azcore.TokenCredential, transport policy.Transporter) (*graphClient, error) {
	c, err := arm.NewClient("termetry", "v1.0.0", cred, &arm.ClientOptions{ClientOptions: ClientOptions(transport)})
	if err != nil {
		return nil, err
	}
	return &graphClient{c: c}, nil
}

// graphTypes maps Resource Graph's column types to KQL's, which the frame
// code reads (an object is dynamic: JSON text in a table).
var graphTypes = map[string]string{"integer": "long", "number": "real", "object": "dynamic", "boolean": "bool"}

// Resources runs q, following $skipToken until it has MaxRows rows.
func (g *graphClient) Resources(ctx context.Context, q GraphQuery) (GraphResponse, error) {
	max := q.MaxRows
	if max <= 0 {
		max = GraphMaxRows
	}
	var out GraphResponse
	skip := ""
	for {
		opts := map[string]any{"resultFormat": "table", "$top": min(GraphPage, max-len(out.Rows))}
		if skip != "" {
			opts["$skipToken"] = skip
		}
		body := map[string]any{"query": q.KQL, "options": opts}
		if len(q.Subscriptions) > 0 {
			body["subscriptions"] = q.Subscriptions
		}
		if q.ManagementGroup != "" {
			body["managementGroups"] = []string{q.ManagementGroup}
		}
		req, err := runtime.NewRequest(ctx, http.MethodPost, runtime.JoinPaths(g.c.Endpoint(), "/providers/Microsoft.ResourceGraph/resources")+"?api-version="+graphAPI)
		if err != nil {
			return out, err
		}
		if err := runtime.MarshalAsJSON(req, body); err != nil {
			return out, err
		}
		resp, err := g.c.Pipeline().Do(req)
		if err != nil {
			return out, Explain(err, "")
		}
		if !runtime.HasStatusCode(resp, http.StatusOK) {
			return out, graphError(runtime.NewResponseError(resp))
		}
		var page struct {
			Truncated string `json:"resultTruncated"`
			SkipToken string `json:"$skipToken"`
			Data      struct {
				Columns []Column `json:"columns"`
				Rows    [][]any  `json:"rows"`
			} `json:"data"`
		}
		if err := runtime.UnmarshalAsJSON(resp, &page); err != nil {
			return out, err
		}
		if out.Cols == nil {
			for _, c := range page.Data.Columns {
				if t, ok := graphTypes[strings.ToLower(c.Type)]; ok {
					c.Type = t
				}
				out.Cols = append(out.Cols, c)
			}
		}
		out.Rows = append(out.Rows, page.Data.Rows...)
		switch {
		case strings.EqualFold(page.Truncated, "true"):
			out.Truncated = true // Resource Graph can't page this result
			return out, nil
		case page.SkipToken == "":
			return out, nil
		case len(out.Rows) >= max:
			out.Truncated = true
			return out, nil
		}
		skip = page.SkipToken
	}
}

// graphError explains a Resource Graph failure; a throttled one says when
// to retry, from Resource Graph's quota-reset header (hh:mm:ss).
func graphError(err error) error {
	e := Explain(err, "")
	var ae *Error
	var re *azcore.ResponseError
	if errors.As(e, &ae) && errors.As(err, &re) && re.StatusCode == http.StatusTooManyRequests && re.RawResponse != nil {
		if d, ok := quotaReset(re.RawResponse.Header.Get("x-ms-user-quota-resets-after")); ok {
			ae.RetryAfter = d
		}
	}
	return e
}

// quotaReset reads an hh:mm:ss duration.
func quotaReset(v string) (time.Duration, bool) {
	t, err := time.Parse("15:04:05", v)
	if err != nil {
		return 0, false
	}
	d := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
	return d, d > 0
}
