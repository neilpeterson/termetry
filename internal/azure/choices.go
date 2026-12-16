package azure

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// Named is a subscription or resource group a dashboard parameter can
// choose (#39): the value used in resource IDs, and a name to show.
type Named struct {
	ID   string `json:"id"`   // a subscription's GUID, a group's name
	Name string `json:"name"` // a subscription's display name, a group's name
}

// API versions of the two ARM list reads.
const (
	subscriptionsAPI  = "2022-12-01"
	resourceGroupsAPI = "2021-04-01"
	resourcesAPI      = "2021-04-01"
)

// maxPages bounds a list's paging (each page holds up to 1000 entries).
const maxPages = 20

// subRE is a subscription ID as a path segment: the parameter value rule,
// so nothing else can reach the URL path.
var subRE = regexp.MustCompile(`^[A-Za-z0-9._()\-]{1,90}$`)

// armLister lists subscriptions and resource groups with plain ARM GETs
// (GET /subscriptions, GET /subscriptions/{id}/resourcegroups), through the
// guarded pipeline.
type armLister struct {
	c *arm.Client
}

func newARMLister(cred azcore.TokenCredential, transport policy.Transporter) (*armLister, error) {
	c, err := arm.NewClient("termetry", "v1.0.0", cred, &arm.ClientOptions{ClientOptions: ClientOptions(transport)})
	if err != nil {
		return nil, err
	}
	return &armLister{c: c}, nil
}

// Subscriptions lists the subscriptions the signed-in identity can read,
// by name.
func (l *armLister) Subscriptions(ctx context.Context) ([]Named, error) {
	var out []Named
	err := l.list(ctx, "/subscriptions", subscriptionsAPI, func(raw map[string]any) {
		id, _ := raw["subscriptionId"].(string)
		name, _ := raw["displayName"].(string)
		if id != "" {
			out = append(out, Named{ID: id, Name: name})
		}
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// ResourceGroups lists a subscription's resource groups, by name.
func (l *armLister) ResourceGroups(ctx context.Context, sub string) ([]Named, error) {
	if !subRE.MatchString(sub) {
		return nil, fmt.Errorf("%q isn't a subscription ID", sub)
	}
	var out []Named
	err := l.list(ctx, "/subscriptions/"+url.PathEscape(sub)+"/resourcegroups", resourceGroupsAPI, func(raw map[string]any) {
		name, _ := raw["name"].(string)
		if name != "" {
			out = append(out, Named{ID: name, Name: name})
		}
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// ResourceTypes lists the types of a subscription's resources, such as
// Microsoft.Web/sites, each once.
func (l *armLister) ResourceTypes(ctx context.Context, sub string) ([]Named, error) {
	if !subRE.MatchString(sub) {
		return nil, fmt.Errorf("%q isn't a subscription ID", sub)
	}
	seen := map[string]bool{}
	var out []Named
	err := l.list(ctx, "/subscriptions/"+url.PathEscape(sub)+"/resources", resourcesAPI, func(raw map[string]any) {
		t, _ := raw["type"].(string)
		if t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			out = append(out, Named{ID: t, Name: t})
		}
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// list GETs path and its next pages, handing each entry to add.
func (l *armLister) list(ctx context.Context, path, api string, add func(map[string]any)) error {
	next := runtime.JoinPaths(l.c.Endpoint(), path) + "?api-version=" + api
	for page := 0; next != "" && page < maxPages; page++ {
		req, err := runtime.NewRequest(ctx, http.MethodGet, next)
		if err != nil {
			return err
		}
		resp, err := l.c.Pipeline().Do(req)
		if err != nil {
			return Explain(err, "")
		}
		if !runtime.HasStatusCode(resp, http.StatusOK) {
			return Explain(runtime.NewResponseError(resp), "")
		}
		var body struct {
			Value    []map[string]any `json:"value"`
			NextLink string           `json:"nextLink"`
		}
		if err := runtime.UnmarshalAsJSON(resp, &body); err != nil {
			return err
		}
		for _, v := range body.Value {
			add(v)
		}
		next = body.NextLink
	}
	return nil
}
