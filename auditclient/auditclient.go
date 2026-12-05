// Package auditclient is how a service records what happened in the audit service: a user logged in, a bill was voided, a
// member was removed. Recording never fails the call it describes and never slows it: Emit puts the event in a bounded
// queue, workers send it over gRPC, and when the audit service cannot be reached the event goes to a Redis Stream the
// audit worker reads (or, without Redis, is counted as dropped and logged).
//
// An event that must not be lost (severity critical) goes to the outbox of the service instead (see Outbox): it is
// written to the database and sent again until the audit service has it.
//
// Most services need nothing but UnaryInterceptor and a table of rules: each rule says which RPC is which action.
package auditclient

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/huponx/gocommon/authn"
	"github.com/huponx/gocommon/requestctx"
	auditv1 "github.com/huponx/protogen/go/audit/v1"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Metadata keys gatekeeper uses to pass the address and the browser of the person behind a call.
const (
	MDClientIP        = "x-client-ip"
	MDClientUserAgent = "x-client-user-agent"
)

// Event is what a service records. Fields left empty are filled from the context of the call: the actor from the
// principal, the address and browser from gatekeeper's metadata, the request id from requestctx.
type Event struct {
	Category   string
	Action     string // category.snake_case_verb
	Severity   auditv1.Severity
	Visibility auditv1.Visibility
	Result     auditv1.Result

	// ActorID is the user who did it; empty uses the caller of the context. SystemActor marks a job (no user).
	ActorID     string
	SystemActor bool
	WorkspaceID string
	TargetType  string
	TargetID    string

	// Metadata holds ids and the old and new values of what changed. Never a secret, never free text.
	Metadata       map[string]any
	IdempotencyKey string
	OccurredAt     time.Time

	IP, UserAgent, RequestID string
}

// Emitter records events. Every implementation is safe for concurrent use and never blocks the caller.
type Emitter interface {
	Emit(ctx context.Context, e Event)
}

// Noop records nothing (tests, and services run without an audit service).
type Noop struct{}

func (Noop) Emit(context.Context, Event) {}

// Recorder keeps the events it receives (tests).
type Recorder struct {
	mu     sync.Mutex
	events []Event
}

func (r *Recorder) Emit(ctx context.Context, e Event) {
	e = Enrich(ctx, e)
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

// Events returns the events recorded so far.
func (r *Recorder) Events() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Event(nil), r.events...)
}

// Enrich fills what the event leaves empty from the context. It is called when the event is emitted, while the context
// of the call is still there.
func Enrich(ctx context.Context, e Event) Event {
	if p := authn.FromContext(ctx); p != nil && e.ActorID == "" && !e.SystemActor {
		e.ActorID = p.Subject
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if e.IP == "" {
			e.IP = first(md, MDClientIP)
		}
		if e.UserAgent == "" {
			e.UserAgent = first(md, MDClientUserAgent)
		}
	}
	if e.RequestID == "" {
		e.RequestID = requestctx.From(ctx).RequestID
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	return e
}

func first(md metadata.MD, key string) string {
	if v := md.Get(key); len(v) > 0 {
		return v[0]
	}
	return ""
}

// Input maps an event to the message of the audit API. The service name is left empty: the audit service uses the client
// id of the token of the sender (set Service to name it explicitly).
func (e Event) Input(service string) *auditv1.EventInput {
	in := &auditv1.EventInput{
		Service: service, Category: e.Category, Action: e.Action, Severity: e.Severity, Visibility: e.Visibility, Result: e.Result,
		Actor: &auditv1.Actor{Id: e.ActorID}, WorkspaceId: e.WorkspaceID, Target: &auditv1.Target{Type: e.TargetType, Id: e.TargetID},
		Ip: e.IP, UserAgent: e.UserAgent, RequestId: e.RequestID, IdempotencyKey: e.IdempotencyKey,
	}
	if e.SystemActor {
		in.Actor = &auditv1.Actor{Id: "system"}
	}
	if !e.OccurredAt.IsZero() {
		in.OccurredAt = timestamppb.New(e.OccurredAt)
	}
	if len(e.Metadata) > 0 {
		if s, err := structpb.NewStruct(e.Metadata); err == nil {
			in.Metadata = s
		}
	}
	return in
}

// Config of a Client.
type Config struct {
	// Service is the name the events carry (the client id of the token when empty).
	Service string
	// Queue is the size of the buffer (default 4096); Workers send from it (default 2).
	Queue, Workers int
	// Timeout bounds one RecordEvent call (default 3s).
	Timeout time.Duration
	// Stream is the Redis the events go to when the audit service is unreachable; nil: they are dropped. StreamName
	// defaults to audit:events.
	Stream     *redis.Client
	StreamName string
	StreamMax  int64
	Logger     *zap.Logger
	// Registerer receives the counters (optional).
	Registerer prometheus.Registerer
}

// Client sends events to the audit service.
type Client struct {
	rpc auditv1.AuditServiceClient
	cfg Config
	log *zap.Logger
	q   chan queued
	wg  sync.WaitGroup

	closed atomic.Bool

	// outbox, when set, takes the events of severity critical (UseOutbox).
	outbox atomic.Pointer[Outbox]
	mu     sync.RWMutex // held for reading by Emit, for writing by Close: no send on a closed queue

	sent, viaStream, dropped atomic.Int64
	counter                  *prometheus.CounterVec
}

type queued struct {
	in *auditv1.EventInput
}

// New starts the workers of a client.
func New(rpc auditv1.AuditServiceClient, cfg Config) *Client {
	if cfg.Queue <= 0 {
		cfg.Queue = 4096
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 2
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	if cfg.StreamName == "" {
		cfg.StreamName = "audit:events"
	}
	if cfg.StreamMax <= 0 {
		cfg.StreamMax = 1000000
	}
	log := cfg.Logger
	if log == nil {
		log = zap.NewNop()
	}
	c := &Client{rpc: rpc, cfg: cfg, log: log, q: make(chan queued, cfg.Queue)}
	if cfg.Registerer != nil {
		c.counter = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "audit_client_events_total", Help: "Audit events by how they left the service."}, []string{"outcome"})
		if err := cfg.Registerer.Register(c.counter); err != nil {
			if are, ok := err.(prometheus.AlreadyRegisteredError); ok {
				c.counter = are.ExistingCollector.(*prometheus.CounterVec)
			} else {
				c.counter = nil
			}
		}
	}
	for i := 0; i < cfg.Workers; i++ {
		c.wg.Add(1)
		go c.work()
	}
	return c
}

func (c *Client) count(outcome string) {
	switch outcome {
	case "sent":
		c.sent.Add(1)
	case "stream":
		c.viaStream.Add(1)
	case "outbox":
		// written to the database, sent by the relay: neither lost nor sent yet
	default:
		c.dropped.Add(1)
	}
	if c.counter != nil {
		c.counter.WithLabelValues(outcome).Inc()
	}
}

// Stats returns how many events were sent, sent through the stream, and dropped.
func (c *Client) Stats() (sent, viaStream, dropped int64) {
	return c.sent.Load(), c.viaStream.Load(), c.dropped.Load()
}

// Emit queues the event. It never blocks: a full queue sends the event through the stream at once, or drops it.
func (c *Client) Emit(ctx context.Context, e Event) {
	e = Enrich(ctx, e)
	if e.IdempotencyKey == "" {
		// a retry of the same event (a worker that failed after the audit service stored it) is not stored twice
		e.IdempotencyKey = uuid.NewString()
	}
	if o := c.outbox.Load(); o != nil && e.Severity == auditv1.Severity_SEVERITY_CRITICAL {
		// an event that must not be lost is written to the database of the service first and sent from there, so it
		// survives an audit service that is down (and a restart of this one); if even that fails it takes the queue
		octx, cancel := context.WithTimeout(context.Background(), c.cfg.Timeout)
		err := o.Enqueue(octx, nil, e)
		cancel()
		if err == nil {
			c.count("outbox")
			return
		}
		c.log.Warn("audit outbox unavailable, sending the critical event through the queue", zap.Error(err))
	}
	in := e.Input(c.cfg.Service)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed.Load() {
		c.fallback(in, "closed")
		return
	}
	select {
	case c.q <- queued{in: in}:
	default:
		c.fallback(in, "queue full")
	}
}

// Send sends the event now and tells whether the audit service stored it (the relay of the outbox uses it).
func (c *Client) Send(ctx context.Context, in *auditv1.EventInput) error {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	_, err := c.rpc.RecordEvent(ctx, &auditv1.RecordEventRequest{Event: in})
	return err
}

func (c *Client) work() {
	defer c.wg.Done()
	for q := range c.q {
		// the context of the call that emitted the event is over: the event has its own
		if err := c.Send(context.Background(), q.in); err != nil {
			c.fallback(q.in, err.Error())
			continue
		}
		c.count("sent")
	}
}

// fallback puts the event on the stream, or drops it.
func (c *Client) fallback(in *auditv1.EventInput, why string) {
	if c.cfg.Stream == nil {
		c.count("dropped")
		c.log.Warn("audit event dropped", zap.String("action", in.GetAction()), zap.String("why", why))
		return
	}
	b, err := protojson.Marshal(in)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), c.cfg.Timeout)
		defer cancel()
		err = c.cfg.Stream.XAdd(ctx, &redis.XAddArgs{
			Stream: c.cfg.StreamName, MaxLen: c.cfg.StreamMax, Approx: true,
			Values: map[string]any{"event": string(b), "service": c.cfg.Service},
		}).Err()
	}
	if err != nil {
		c.count("dropped")
		c.log.Error("audit event lost: neither the audit service nor the stream took it", zap.String("action", in.GetAction()), zap.String("why", why), zap.Error(err))
		return
	}
	c.count("stream")
}

// Close stops taking events and waits for the queue to be sent, until ctx ends.
func (c *Client) Close(ctx context.Context) error {
	c.mu.Lock()
	if !c.closed.Swap(true) {
		close(c.q)
	}
	c.mu.Unlock()
	done := make(chan struct{})
	go func() { c.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var _ Emitter = (*Client)(nil)

// UseOutbox makes the critical events of this client go through the outbox of the service (table audit_outbox, V88)
// and starts the relay that sends them, until ctx ends.
func (c *Client) UseOutbox(ctx context.Context, pool *pgxpool.Pool, every time.Duration) {
	if every <= 0 {
		every = 5 * time.Second
	}
	o := NewOutbox(pool, c.cfg.Service)
	c.outbox.Store(o)
	go o.Run(ctx, c.Send, every, c.log)
}
