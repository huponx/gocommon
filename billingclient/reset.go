package billingclient

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/huponx/gocommon/apperror"
	billingv1 "github.com/huponx/protogen/go/billing/v1"
	"google.golang.org/grpc"
)

// Resetter is what the workspace service uses to clear the billing data of a personal workspace; *ResetClient and
// *FakeResetter implement it. The call is idempotent, so a caller whose call failed in the middle calls it again.
type Resetter interface {
	ResetWorkspaceData(ctx context.Context, workspaceID string) error
	// DeleteWorkspaceData removes everything the service keeps for a workspace that is being deleted (settings
	// included, nothing is recreated). Idempotent.
	DeleteWorkspaceData(ctx context.Context, workspaceID string) error
}

// ResetClient calls ResetWorkspaceData of the billing service as the calling service itself: dial billing with
// grpcclient.WithServiceToken(exchanger, "billing") (role billing_workspace_resetter).
type ResetClient struct {
	rpc     billingv1.BillingServiceClient
	timeout time.Duration
}

// NewResetClient wraps a connection that carries the token of the calling service. A reset deletes a lot, so the
// timeout of a call is long (one minute).
func NewResetClient(conn grpc.ClientConnInterface) *ResetClient {
	return &ResetClient{rpc: billingv1.NewBillingServiceClient(conn), timeout: time.Minute}
}

// ResetWorkspaceData implements Resetter.
func (c *ResetClient) ResetWorkspaceData(ctx context.Context, workspaceID string) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	_, err := c.rpc.ResetWorkspaceData(ctx, &billingv1.ResetWorkspaceDataRequest{WorkspaceId: workspaceID})
	return wrapReset(err)
}

// DeleteWorkspaceData implements Resetter.
func (c *ResetClient) DeleteWorkspaceData(ctx context.Context, workspaceID string) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	_, err := c.rpc.ResetWorkspaceData(ctx, &billingv1.ResetWorkspaceDataRequest{WorkspaceId: workspaceID, Remove: true})
	return wrapReset(err)
}

// FakeResetter is a Resetter for tests: it records the workspaces it was asked to reset. Err makes every call fail;
// Hook, if set, runs first with the workspace and may return the error of the call.
type FakeResetter struct {
	mu    sync.Mutex
	calls []string
	// deleted are the workspaces of DeleteWorkspaceData, in order.
	deleted []string
	Err     error
	Hook    func(workspaceID string) error
}

// NewFakeResetter returns a fake that succeeds.
func NewFakeResetter() *FakeResetter { return &FakeResetter{} }

var _ Resetter = (*FakeResetter)(nil)

// ResetWorkspaceData implements Resetter.
func (f *FakeResetter) ResetWorkspaceData(_ context.Context, workspaceID string) error {
	f.mu.Lock()
	f.calls = append(f.calls, workspaceID)
	hook, err := f.Hook, f.Err
	f.mu.Unlock()
	if hook != nil {
		if herr := hook(workspaceID); herr != nil {
			return herr
		}
	}
	return err
}

// Calls returns the workspaces reset so far, in order.
func (f *FakeResetter) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func wrapReset(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	return apperror.From(err)
}

// DeleteWorkspaceData implements Resetter: it records the workspace in Deleted and fails like ResetWorkspaceData.
func (f *FakeResetter) DeleteWorkspaceData(_ context.Context, workspaceID string) error {
	f.mu.Lock()
	f.deleted = append(f.deleted, workspaceID)
	hook, err := f.Hook, f.Err
	f.mu.Unlock()
	if hook != nil {
		if herr := hook(workspaceID); herr != nil {
			return herr
		}
	}
	return err
}

// Deleted returns the workspaces removed so far, in order.
func (f *FakeResetter) Deleted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.deleted...)
}
