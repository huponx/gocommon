package auditclient

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/huponx/gocommon/grpcclient"
	"github.com/huponx/gocommon/tlsconfig"
	auditv1 "github.com/huponx/protogen/go/audit/v1"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Switch is an Emitter whose target is set after the server is built: the interceptor must be in the options of the
// gRPC server, but the token client that reaches the audit service is created after it. Until Set it records nothing.
type Switch struct{ e atomic.Pointer[Emitter] }

// Set makes e the target.
func (s *Switch) Set(e Emitter) { s.e.Store(&e) }

// Emit sends the event to the target, if any.
func (s *Switch) Emit(ctx context.Context, e Event) {
	if p := s.e.Load(); p != nil {
		(*p).Emit(ctx, e)
	}
}

// ConnectConfig is what a service needs to reach the audit service.
type ConnectConfig struct {
	// Addr is the gRPC address of audit; empty returns Noop and a nil close.
	Addr     string
	Audience string // default "audit"
	Insecure bool
	TLS      tlsconfig.ClientConfig
	// Tokens signs the calls as the service (a *tokenexchange.Client); nil returns Noop.
	Tokens grpcclient.TokenProvider
	Client Config
	Logger *zap.Logger
	// Options are added to the dial (metrics, ...).
	Options []grpcclient.Option
	// Pool, when set, sends the critical events through the outbox in the database of the service (they survive an
	// audit service that is down); the relay runs until ctx ends. Nil: critical events are queued like the others.
	Pool *pgxpool.Pool
}

// Connect dials the audit service and starts a Client. The close function drains the queue and closes the connection.
func Connect(ctx context.Context, cc ConnectConfig) (Emitter, func(), error) {
	if cc.Addr == "" || cc.Tokens == nil {
		return Noop{}, func() {}, nil
	}
	if cc.Audience == "" {
		cc.Audience = "audit"
	}
	opts := append([]grpcclient.Option{
		grpcclient.WithInsecure(cc.Insecure),
		grpcclient.WithServiceToken(cc.Tokens, cc.Audience),
	}, cc.Options...)
	if cc.Logger != nil {
		opts = append(opts, grpcclient.WithLogger(cc.Logger))
	}
	if !cc.Insecure {
		opts = append(opts, grpcclient.WithTLSFiles(cc.TLS))
	}
	conn, err := grpcclient.Dial(ctx, cc.Addr, opts...)
	if err != nil {
		return nil, nil, err
	}
	cc.Client.Logger = cc.Logger
	c := New(auditv1.NewAuditServiceClient(conn), cc.Client)
	if cc.Pool != nil {
		c.UseOutbox(ctx, cc.Pool, 0)
	}
	return c, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.Close(ctx)
		_ = conn.Close()
	}, nil
}

// AnonymizeUser asks the audit service to remove the personal data of a deleted user from the log (identity calls it
// after DeleteUser). It needs the permission audit:privacy:anonymize and runs synchronously: the caller decides what
// to do when it fails (identity logs it and the cleanup job of audit repeats it).
func (c *Client) AnonymizeUser(ctx context.Context, userID string) (int64, error) {
	resp, err := c.rpc.AnonymizeUser(ctx, &auditv1.AnonymizeUserRequest{UserId: userID})
	if err != nil {
		return 0, err
	}
	return resp.GetEvents(), nil
}
