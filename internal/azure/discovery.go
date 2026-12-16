package azure

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

// DiscoveryAPI lists what a dashboard parameter can choose (#39): ARM GET
// /subscriptions and GET /subscriptions/{id}/resourcegroups, both reads
// through the guard.
type DiscoveryAPI interface {
	Subscriptions(ctx context.Context) ([]Named, error)
	ResourceGroups(ctx context.Context, subscription string) ([]Named, error)
	ResourceTypes(ctx context.Context, subscription string) ([]Named, error)
}

func newDiscovery(cred azcore.TokenCredential, transport policy.Transporter) (DiscoveryAPI, error) {
	return newARMLister(cred, transport)
}
