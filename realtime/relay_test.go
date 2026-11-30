package realtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

func runRelay(ctx context.Context, ev <-chan string, send func(string) error, beat func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- Relay(ctx, ev, send, beat, WithHeartbeat(20*time.Millisecond)) }()
	return done
}

func wait(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not end")
	}
	return nil
}

func TestRelayForwardsEventsAndBeats(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ev := make(chan string)
	got := make(chan string, 4)
	beats := make(chan struct{}, 16)
	done := runRelay(ctx, ev, func(s string) error { got <- s; return nil }, func() error { beats <- struct{}{}; return nil })
	ev <- "a"
	ev <- "b"
	if x, y := <-got, <-got; x != "a" || y != "b" {
		t.Fatalf("got %s %s", x, y)
	}
	select {
	case <-beats:
	case <-time.After(3 * time.Second):
		t.Fatal("no heartbeat")
	}
	cancel()
	if err := wait(t, done); err != nil {
		t.Fatalf("ctx end should be nil, got %v", err)
	}
}

func TestRelayEndsWhenChannelCloses(t *testing.T) {
	ev := make(chan string)
	done := runRelay(context.Background(), ev, func(string) error { return nil }, func() error { return nil })
	close(ev)
	if err := wait(t, done); err == nil {
		t.Fatal("want ErrUnavailable")
	}
}

func TestRelayEndsOnSendAndBeatError(t *testing.T) {
	boom := errors.New("boom")
	ev := make(chan string, 1)
	ev <- "a"
	done := runRelay(context.Background(), ev, func(string) error { return boom }, func() error { return nil })
	if err := wait(t, done); !errors.Is(err, boom) {
		t.Fatalf("send error: %v", err)
	}
	done = runRelay(context.Background(), make(chan string), func(string) error { return nil }, func() error { return boom })
	if err := wait(t, done); !errors.Is(err, boom) {
		t.Fatalf("beat error: %v", err)
	}
}
