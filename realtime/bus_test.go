package realtime

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/huponx/gocommon/apperror"
)

type msg struct {
	Entity string `json:"entity"`
}

// needs a Redis (GOCOMMON_TEST_REDIS_URL)
func newTestBus(t *testing.T) *Bus {
	t.Helper()
	url := os.Getenv("GOCOMMON_TEST_REDIS_URL")
	if url == "" {
		t.Skip("GOCOMMON_TEST_REDIS_URL is not set")
	}
	b, err := New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func recv[T any](t *testing.T, ch <-chan T) (T, bool) {
	t.Helper()
	select {
	case v, ok := <-ch:
		return v, ok
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for a message")
	}
	var zero T
	return zero, false
}

func TestPublishSubscribeRoundTrip(t *testing.T) {
	b := newTestBus(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := Subscribe[msg](ctx, b, "test:rt:a")
	if err != nil {
		t.Fatal(err)
	}
	// published right after Subscribe returns: not lost
	if err := b.Publish(ctx, "test:rt:a", msg{Entity: "ledger"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, "test:rt:other", msg{Entity: "other"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, "test:rt:a", "not an object"); err != nil { // cannot decode into msg: skipped
		t.Fatal(err)
	}
	if err := b.Publish(ctx, "test:rt:a", msg{Entity: "accounts"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ledger", "accounts"} {
		got, ok := recv(t, ch)
		if !ok || got.Entity != want {
			t.Fatalf("got %+v ok=%v, want %s", got, ok, want)
		}
	}
}

func TestSubscribeClosesWithContext(t *testing.T) {
	b := newTestBus(t)
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := Subscribe[msg](ctx, b, "test:rt:close")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, ok := recv(t, ch); ok {
		t.Fatal("channel should be closed")
	}
}

func TestNilBus(t *testing.T) {
	var b *Bus
	if err := b.Publish(context.Background(), "x", msg{}); err != nil {
		t.Fatalf("nil bus publish: %v", err)
	}
	_, err := Subscribe[msg](context.Background(), b, "x")
	if err == nil {
		t.Fatal("nil bus subscribe should fail")
	}
	if reason, _ := apperror.ReasonOf(apperror.From(err).GRPCStatus()); reason != "stream_unavailable" {
		t.Fatalf("reason %q", reason)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if b.Ping(context.Background()) == nil {
		t.Fatal("nil bus ping should fail")
	}
}

func TestNewRejectsBadURL(t *testing.T) {
	if _, err := New(context.Background(), "://nope"); err == nil {
		t.Fatal("want error")
	}
	var e *apperror.Error
	_ = errors.As(ErrUnavailable(), &e)
}
