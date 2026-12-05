package auditclient

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/huponx/gocommon/authn"
	auditv1 "github.com/huponx/protogen/go/audit/v1"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

type fakeRPC struct {
	auditv1.AuditServiceClient
	mu   sync.Mutex
	got  []*auditv1.EventInput
	fail error
}

func (f *fakeRPC) RecordEvent(_ context.Context, in *auditv1.RecordEventRequest, _ ...grpc.CallOption) (*auditv1.RecordEventResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	f.got = append(f.got, in.Event)
	return &auditv1.RecordEventResponse{Id: "x"}, nil
}

func (f *fakeRPC) events() []*auditv1.EventInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*auditv1.EventInput(nil), f.got...)
}

func callerCtx() context.Context {
	ctx := authn.WithPrincipal(context.Background(), &authn.Principal{Subject: "user-1", ClientID: "web"})
	return metadata.NewIncomingContext(ctx, metadata.Pairs(MDClientIP, "203.0.113.9", MDClientUserAgent, "Firefox"))
}

func TestEmitFillsFromTheContextAndSends(t *testing.T) {
	rpc := &fakeRPC{}
	c := New(rpc, Config{Service: "billing", Workers: 1})
	c.Emit(callerCtx(), Event{Category: "billing", Action: "billing.bill_voided", TargetType: "bill", TargetID: "b1", WorkspaceID: "w1", Metadata: map[string]any{"amount": 5}})
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := rpc.events()
	if len(got) != 1 {
		t.Fatalf("got %d", len(got))
	}
	e := got[0]
	if e.Service != "billing" || e.Actor.Id != "user-1" || e.Ip != "203.0.113.9" || e.UserAgent != "Firefox" || e.IdempotencyKey == "" || e.OccurredAt == nil || e.Metadata.Fields["amount"].GetNumberValue() != 5 {
		t.Fatalf("event: %+v", e)
	}
	// after Close the client does not panic or block
	c.Emit(context.Background(), Event{Category: "x", Action: "x.y"})
	if _, _, dropped := c.Stats(); dropped != 1 {
		t.Fatalf("dropped %d", dropped)
	}
}

func TestEmitDropsWhenTheServiceIsDownAndThereIsNoStream(t *testing.T) {
	rpc := &fakeRPC{fail: errors.New("down")}
	c := New(rpc, Config{Service: "billing", Workers: 1})
	c.Emit(context.Background(), Event{Category: "billing", Action: "billing.a"})
	_ = c.Close(context.Background())
	if sent, _, dropped := c.Stats(); sent != 0 || dropped != 1 {
		t.Fatalf("sent %d dropped %d", sent, dropped)
	}
}

func TestEmitNeverBlocksOnAFullQueue(t *testing.T) {
	block := make(chan struct{})
	rpc := &blockingRPC{block: block}
	c := New(rpc, Config{Service: "billing", Workers: 1, Queue: 2})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 50; i++ {
			c.Emit(context.Background(), Event{Category: "billing", Action: "billing.a"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Emit blocked")
	}
	close(block)
	_ = c.Close(context.Background())
	if _, _, dropped := c.Stats(); dropped == 0 {
		t.Fatal("a full queue must drop (no stream)")
	}
}

type blockingRPC struct {
	auditv1.AuditServiceClient
	block chan struct{}
}

func (b *blockingRPC) RecordEvent(ctx context.Context, _ *auditv1.RecordEventRequest, _ ...grpc.CallOption) (*auditv1.RecordEventResponse, error) {
	select {
	case <-b.block:
	case <-ctx.Done():
	}
	return &auditv1.RecordEventResponse{}, nil
}

func TestInterceptor(t *testing.T) {
	rec := &Recorder{}
	ic := Interceptor{Emitter: rec, Rules: Rules{
		"/b.v1.B/Void": {Category: "billing", Action: "billing.bill_voided", Severity: auditv1.Severity_SEVERITY_WARN, Visibility: auditv1.Visibility_VISIBILITY_WORKSPACE,
			Target:    func(req, _ proto.Message) (string, string) { return "bill", Field(req, "fields.id.string_value") },
			Workspace: func(req, _ proto.Message) string { return Field(req, "fields.ws.string_value") }},
		"/b.v1.B/Login": {Category: "identity", Action: "identity.login", SuccessOnly: true},
	}}.Unary()
	req := &structpb.Struct{Fields: map[string]*structpb.Value{"id": structpb.NewStringValue("b1"), "ws": structpb.NewStringValue("w1")}}
	call := func(method string, err error) {
		_, _ = ic(callerCtx(), req, &grpc.UnaryServerInfo{FullMethod: method}, func(context.Context, any) (any, error) { return req, err })
	}
	call("/b.v1.B/Void", nil)
	call("/b.v1.B/Void", status.Error(codes.PermissionDenied, "no"))
	call("/b.v1.B/Void", status.Error(codes.InvalidArgument, "bad"))
	call("/b.v1.B/Void", status.Error(codes.Internal, "boom"))
	call("/b.v1.B/Login", status.Error(codes.PermissionDenied, "no"))
	call("/b.v1.B/Other", nil)
	got := rec.Events()
	if len(got) != 3 {
		t.Fatalf("recorded %d: %+v", len(got), got)
	}
	if got[0].Result != auditv1.Result_RESULT_SUCCESS || got[0].TargetID != "" && got[0].TargetID != "b1" || got[0].ActorID != "user-1" || got[0].IP != "203.0.113.9" {
		t.Fatalf("success: %+v", got[0])
	}
	if got[1].Result != auditv1.Result_RESULT_DENIED || got[1].Severity != auditv1.Severity_SEVERITY_WARN || got[1].Metadata["code"] != "PermissionDenied" {
		t.Fatalf("denied: %+v", got[1])
	}
	if got[2].Result != auditv1.Result_RESULT_FAILURE {
		t.Fatalf("failure: %+v", got[2])
	}
}

func TestFieldReadsNestedAndMissing(t *testing.T) {
	m := &auditv1.RecordEventRequest{Event: &auditv1.EventInput{Category: "c", Target: &auditv1.Target{Id: "t1"}}}
	if Field(m, "event.category") != "c" || Field(m, "event.target.id") != "t1" || Field(m, "event.nope") != "" || Field(nil, "x") != "" {
		t.Fatal("field")
	}
	if Field(&auditv1.RecordEventRequest{}, "event.category") != "" {
		t.Fatal("unset nested message")
	}
}

func TestOutbox(t *testing.T) {
	url := os.Getenv("AUDIT_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("AUDIT_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	schema := "audit_ob_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	adm, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adm.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = adm.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); adm.Close() })
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	pool, err := pgxpool.New(ctx, url+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `CREATE TABLE audit_outbox (id bigserial PRIMARY KEY, service text NOT NULL, payload jsonb NOT NULL, attempts integer NOT NULL DEFAULT 0,
		next_at timestamptz NOT NULL DEFAULT now(), claimed_until timestamptz, created_at timestamptz NOT NULL DEFAULT now(), sent_at timestamptz)`); err != nil {
		t.Fatal(err)
	}
	ob := NewOutbox(pool, "billing")
	other := NewOutbox(pool, "finance")
	// the event rolls back with the transaction of the change
	tx, _ := pool.Begin(ctx)
	if err := ob.Enqueue(ctx, tx, Event{Category: "billing", Action: "billing.lost"}); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)
	if n, _ := ob.Pending(ctx); n != 0 {
		t.Fatalf("rolled back change left %d events", n)
	}
	for _, a := range []string{"billing.one", "billing.two"} {
		if err := ob.Enqueue(ctx, nil, Event{Category: "billing", Action: a, Severity: auditv1.Severity_SEVERITY_CRITICAL}); err != nil {
			t.Fatal(err)
		}
	}
	_ = other.Enqueue(ctx, nil, Event{Category: "finance", Action: "finance.x"})

	var got []string
	fail := true
	send := func(_ context.Context, in *auditv1.EventInput) error {
		if fail {
			return errors.New("down")
		}
		got = append(got, in.Action+"|"+in.IdempotencyKey)
		return nil
	}
	if n, err := ob.Relay(ctx, send, 10, nil); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	if n, _ := ob.Pending(ctx); n != 2 {
		t.Fatalf("pending %d", n)
	}
	// the failed rows wait for their backoff
	fail = false
	if n, _ := ob.Relay(ctx, send, 10, nil); n != 0 {
		t.Fatalf("sent before the backoff ended: %d", n)
	}
	if _, err := pool.Exec(ctx, `UPDATE audit_outbox SET next_at = now()`); err != nil {
		t.Fatal(err)
	}
	if n, err := ob.Relay(ctx, send, 10, nil); err != nil || n != 2 || len(got) != 2 || !strings.HasPrefix(got[0], "billing.one|") {
		t.Fatalf("%d %v %v", n, err, got)
	}
	if n, _ := ob.Pending(ctx); n != 0 {
		t.Fatalf("pending %d", n)
	}
	if n, _ := other.Pending(ctx); n != 1 {
		t.Fatal("the relay of one service must not take the rows of another")
	}
}

func TestValidate(t *testing.T) {
	good := Rules{"/audit.v1.AuditService/GetEvent": {Category: "audit", Action: "audit.event_read"}}
	if err := Validate(good, auditv1.File_audit_v1_audit_proto); err != nil {
		t.Fatal(err)
	}
	bad := Rules{
		"/audit.v1.AuditService/Nope":     {Category: "audit", Action: "audit.x"},
		"/audit.v1.AuditService/GetEvent": {Category: "audit", Action: "billing.x"},
	}
	if err := Validate(bad, auditv1.File_audit_v1_audit_proto); err == nil {
		t.Fatal("want an error")
	}
}
