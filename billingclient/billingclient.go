// Package billingclient is how the workspace service asks the billing service whether a member still owns bills that
// must be handed over before the member leaves (CountOwnedBills). The call is made as the workspace service itself:
// dial billing with grpcclient.WithServiceToken(exchanger, "billing") (role billing_member_reader).
package billingclient

import (
	"context"
	"sync"
	"time"

	"github.com/huponx/gocommon/apperror"
	billingv1 "github.com/huponx/protogen/go/billing/v1"
	"google.golang.org/grpc"
)

// Owned is what a member owns in a workspace.
type Owned struct {
	SharedBills     int64
	SharedTemplates int64
}

// Total is the number of things to hand over.
func (o Owned) Total() int64 { return o.SharedBills + o.SharedTemplates }

// Counter is what the workspace service depends on; *Client and *Fake implement it.
type Counter interface {
	CountOwnedBills(ctx context.Context, workspaceID, userID string) (Owned, error)
}

// Client calls the billing service.
type Client struct {
	rpc     billingv1.BillingServiceClient
	timeout time.Duration
}

// New wraps a connection that carries the token of the calling service.
func New(conn grpc.ClientConnInterface) *Client {
	return &Client{rpc: billingv1.NewBillingServiceClient(conn), timeout: 5 * time.Second}
}

// CountOwnedBills implements Counter.
func (c *Client) CountOwnedBills(ctx context.Context, workspaceID, userID string) (Owned, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	r, err := c.rpc.CountOwnedBills(ctx, &billingv1.CountOwnedBillsRequest{WorkspaceId: workspaceID, UserId: userID})
	if err != nil {
		return Owned{}, apperror.From(err)
	}
	return Owned{SharedBills: r.GetSharedBills(), SharedTemplates: r.GetSharedTemplates()}, nil
}

// Fake is a Counter for tests: Set what a member owns; Err makes every call fail.
type Fake struct {
	mu    sync.Mutex
	owned map[string]Owned
	Err   error
}

// NewFake returns a fake in which nobody owns anything.
func NewFake() *Fake { return &Fake{owned: map[string]Owned{}} }

// Set sets what the user owns in the workspace.
func (f *Fake) Set(workspaceID, userID string, o Owned) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.owned[workspaceID+"/"+userID] = o
}

// CountOwnedBills implements Counter.
func (f *Fake) CountOwnedBills(_ context.Context, workspaceID, userID string) (Owned, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return Owned{}, f.Err
	}
	return f.owned[workspaceID+"/"+userID], nil
}
