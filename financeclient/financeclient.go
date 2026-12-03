// Package financeclient is how a service that is built on top of Finance (billing) talks to it.
//
// Two kinds of call, two connections. The calls of a user (GetAccount, ListCategories, CreateTransaction,
// DeleteTransaction) are made on behalf of the user of the request: dial finance with
// grpcclient.WithTokenExchange(exchanger, "finance") so Finance applies the access of that user (an account the user
// cannot write is refused there, not here). The calls of the service (ListTransactionEvents, ListTransactionsBySource)
// carry the token of the service itself (grpcclient.WithServiceToken, role finance_event_reader) and see only the
// transactions that have a source.
//
// Errors keep the gRPC code and the reason of Finance (apperror.Wrap), so a caller tells a refusal that is certain
// (PERMISSION_DENIED, FAILED_PRECONDITION, INVALID_ARGUMENT, NOT_FOUND) from one whose outcome is unknown
// (DEADLINE_EXCEEDED, UNAVAILABLE, a canceled context): see Certain.
package financeclient

import (
	"context"
	"errors"
	"time"

	"github.com/huponx/gocommon/apperror"
	financev1 "github.com/huponx/protogen/go/finance/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
)

// Finance is what a service depends on; *Client and *Fake implement it.
type Finance interface {
	GetAccount(ctx context.Context, workspaceID, accountID string) (*financev1.Account, error)
	ListCategories(ctx context.Context, workspaceID string, includeArchived bool) ([]*financev1.Category, error)
	CreateTransaction(ctx context.Context, req *financev1.CreateTransactionRequest) (*financev1.Transaction, error)
	// DeleteTransaction voids a transaction; idempotent by state on the Finance side.
	DeleteTransaction(ctx context.Context, workspaceID, transactionID string) (*financev1.Transaction, error)
	ListTransactionEvents(ctx context.Context, afterID int64, limit int32) (*financev1.ListTransactionEventsResponse, error)
	ListTransactionsBySource(ctx context.Context, sourceType string, sourceIDs []string) ([]*financev1.SourceTransaction, error)
}

// Certain reports whether an error of a call is a definite answer of Finance (the call did not happen and will not
// succeed unchanged), as opposed to an unknown outcome (timeout, unavailable, canceled) after which the call may have
// been applied and must be retried with the same idempotency key.
func Certain(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	switch apperror.From(err).Code {
	case codes.InvalidArgument, codes.NotFound, codes.PermissionDenied, codes.FailedPrecondition, codes.AlreadyExists,
		codes.Unauthenticated, codes.OutOfRange, codes.Unimplemented:
		return true
	}
	return false
}

// Client calls the finance service.
type Client struct {
	user    financev1.FinanceServiceClient
	service financev1.FinanceServiceClient
	timeout time.Duration
}

// Option configures a Client.
type Option func(*Client)

// WithTimeout bounds every call (default 10 seconds).
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// New wraps the connection that exchanges the token of the request (user) and the one that uses the token of the
// service (service; may be nil when only the calls of the user are needed).
func New(user, service grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{user: financev1.NewFinanceServiceClient(user), timeout: 10 * time.Second}
	if service != nil {
		c.service = financev1.NewFinanceServiceClient(service)
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

func (c *Client) ctx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, c.timeout)
}

func wrap(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	return apperror.From(err) // keeps the code, the message and the reason of Finance
}

// GetAccount implements Finance.
func (c *Client) GetAccount(ctx context.Context, workspaceID, accountID string) (*financev1.Account, error) {
	ctx, cancel := c.ctx(ctx)
	defer cancel()
	r, err := c.user.GetAccount(ctx, &financev1.GetAccountRequest{WorkspaceId: workspaceID, AccountId: accountID})
	if err != nil {
		return nil, wrap(err)
	}
	return r.GetAccount(), nil
}

// ListCategories implements Finance.
func (c *Client) ListCategories(ctx context.Context, workspaceID string, includeArchived bool) ([]*financev1.Category, error) {
	ctx, cancel := c.ctx(ctx)
	defer cancel()
	var inc int32
	if includeArchived {
		inc = 1
	}
	r, err := c.user.ListCategories(ctx, &financev1.ListCategoriesRequest{WorkspaceId: workspaceID, IncludeArchived: inc})
	if err != nil {
		return nil, wrap(err)
	}
	return r.GetCategories(), nil
}

// CreateTransaction implements Finance.
func (c *Client) CreateTransaction(ctx context.Context, req *financev1.CreateTransactionRequest) (*financev1.Transaction, error) {
	ctx, cancel := c.ctx(ctx)
	defer cancel()
	r, err := c.user.CreateTransaction(ctx, req)
	if err != nil {
		return nil, wrap(err)
	}
	return r.GetTransaction(), nil
}

// DeleteTransaction implements Finance.
func (c *Client) DeleteTransaction(ctx context.Context, workspaceID, transactionID string) (*financev1.Transaction, error) {
	ctx, cancel := c.ctx(ctx)
	defer cancel()
	r, err := c.user.DeleteTransaction(ctx, &financev1.DeleteTransactionRequest{WorkspaceId: workspaceID, TransactionId: transactionID})
	if err != nil {
		return nil, wrap(err)
	}
	return r.GetTransaction(), nil
}

// ListTransactionEvents implements Finance.
func (c *Client) ListTransactionEvents(ctx context.Context, afterID int64, limit int32) (*financev1.ListTransactionEventsResponse, error) {
	if c.service == nil {
		return nil, apperror.Internal("finance client has no service connection")
	}
	ctx, cancel := c.ctx(ctx)
	defer cancel()
	r, err := c.service.ListTransactionEvents(ctx, &financev1.ListTransactionEventsRequest{AfterId: afterID, Limit: limit})
	return r, wrap(err)
}

// ListTransactionsBySource implements Finance.
func (c *Client) ListTransactionsBySource(ctx context.Context, sourceType string, sourceIDs []string) ([]*financev1.SourceTransaction, error) {
	if c.service == nil {
		return nil, apperror.Internal("finance client has no service connection")
	}
	ctx, cancel := c.ctx(ctx)
	defer cancel()
	r, err := c.service.ListTransactionsBySource(ctx, &financev1.ListTransactionsBySourceRequest{SourceType: sourceType, SourceIds: sourceIDs})
	if err != nil {
		return nil, wrap(err)
	}
	return r.GetTransactions(), nil
}
