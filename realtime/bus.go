// Package realtime is the shared part of server-streaming over Redis pub/sub: a Bus that publishes and subscribes
// JSON messages per topic, and Relay, the loop of a gRPC/SSE stream (forward events, heartbeat). Delivery is at most
// once: a subscriber that is not connected loses the message, so a message should only say "something changed" and
// the client reads the data again through its normal calls.
package realtime

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/huponx/gocommon/apperror"
	"github.com/redis/go-redis/v9"
)

// ErrUnavailable is what a stream returns when realtime cannot serve it (no Redis, or the subscription ended).
func ErrUnavailable() error {
	return apperror.Unavailable("realtime is unavailable").WithReason("stream_unavailable")
}

// Bus is a Redis pub/sub connection. A nil *Bus is valid: Publish does nothing and Subscribe returns ErrUnavailable,
// so a service without Redis still runs.
type Bus struct {
	rdb *redis.Client
}

// New connects to redisURL and pings it.
func New(ctx context.Context, redisURL string) (*Bus, error) {
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	rdb := redis.NewClient(opt)
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redis ping: %w", err)
	}
	return &Bus{rdb: rdb}, nil
}

// Wrap is a Bus over a client the caller already owns; Close of that Bus closes the client too.
func Wrap(rdb *redis.Client) *Bus { return &Bus{rdb: rdb} }

// Close closes the connection.
func (b *Bus) Close() error {
	if b == nil {
		return nil
	}
	return b.rdb.Close()
}

// Ping checks the connection.
func (b *Bus) Ping(ctx context.Context) error {
	if b == nil {
		return ErrUnavailable()
	}
	return b.rdb.Ping(ctx).Err()
}

// Publish sends payload (JSON) to topic. It is fire and forget: the caller logs the error, a lost message is not fatal.
func (b *Bus) Publish(ctx context.Context, topic string, payload any) error {
	if b == nil {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return b.rdb.Publish(ctx, topic, raw).Err()
}

// Subscribe delivers the messages of topic, decoded into T, until ctx ends; the returned channel closes then (or when
// the connection is lost). A message that cannot be decoded is skipped. The subscription is confirmed before Subscribe
// returns: a message published right after is not lost.
func Subscribe[T any](ctx context.Context, b *Bus, topic string) (<-chan T, error) {
	if b == nil {
		return nil, ErrUnavailable()
	}
	sub := b.rdb.Subscribe(ctx, topic)
	if _, err := sub.Receive(ctx); err != nil {
		_ = sub.Close()
		return nil, err
	}
	out := make(chan T, 16)
	go func() {
		defer close(out)
		defer sub.Close()
		in := sub.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case m, ok := <-in:
				if !ok {
					return
				}
				var v T
				if json.Unmarshal([]byte(m.Payload), &v) != nil {
					continue
				}
				select {
				case out <- v:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
