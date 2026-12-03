// Package integrationclient is how an app that consumes provider data (billing: invoices; a usage app) talks to the
// integration service. It calls as the service itself (grpcclient.WithServiceToken, role integration_record_reader), so
// the service sees only the connections that opted in to the consumer named in the call.
//
// The change log works like the one of Finance: ListChanges returns min_available_id and max_available_id so that a
// reader whose cursor fell out of what is kept (or above it, after a reset) knows it must reconcile. Errors keep the gRPC
// code and the reason (apperror.Wrap).
package integrationclient

import (
	"context"
	"errors"
	"time"

	"github.com/huponx/gocommon/apperror"
	integrationv1 "github.com/huponx/protogen/go/integration/v1"
	"google.golang.org/grpc"
)

// Integration is what a consumer depends on; *Client and *Fake implement it.
type Integration interface {
	ListChanges(ctx context.Context, consumer string, afterID int64, limit int32) (*integrationv1.ListChangesResponse, error)
	GetRecords(ctx context.Context, consumer string, ids []string) ([]*integrationv1.Record, error)
}

// Client calls the integration service.
type Client struct {
	svc     integrationv1.IntegrationServiceClient
	timeout time.Duration
}

// Option configures a Client.
type Option func(*Client)

// WithTimeout bounds every call (default 10 seconds).
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// New wraps the connection that uses the token of the service.
func New(conn grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{svc: integrationv1.NewIntegrationServiceClient(conn), timeout: 10 * time.Second}
	for _, o := range opts {
		o(c)
	}
	return c
}

func wrap(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	return apperror.From(err)
}

// ListChanges implements Integration.
func (c *Client) ListChanges(ctx context.Context, consumer string, afterID int64, limit int32) (*integrationv1.ListChangesResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	r, err := c.svc.ListChanges(ctx, &integrationv1.ListChangesRequest{Consumer: consumer, AfterId: afterID, Limit: limit})
	return r, wrap(err)
}

// GetRecords implements Integration.
func (c *Client) GetRecords(ctx context.Context, consumer string, ids []string) ([]*integrationv1.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	r, err := c.svc.GetRecords(ctx, &integrationv1.GetRecordsRequest{Consumer: consumer, Ids: ids})
	if err != nil {
		return nil, wrap(err)
	}
	return r.GetRecords(), nil
}
