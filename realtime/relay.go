package realtime

import (
	"context"
	"time"
)

// HeartbeatEvery keeps proxies and the browser from closing an idle stream.
const HeartbeatEvery = 25 * time.Second

type relayConfig struct{ every time.Duration }

// RelayOption changes Relay.
type RelayOption func(*relayConfig)

// WithHeartbeat overrides HeartbeatEvery (tests).
func WithHeartbeat(d time.Duration) RelayOption { return func(c *relayConfig) { c.every = d } }

// Relay is the loop of a server stream: every event goes to send, and beat is called when nothing was sent for the
// heartbeat interval. It returns nil when ctx ends, ErrUnavailable when events closes (the subscription is lost, the
// client reconnects) and the error of send or beat otherwise.
func Relay[T any](ctx context.Context, events <-chan T, send func(T) error, beat func() error, opts ...RelayOption) error {
	cfg := relayConfig{every: HeartbeatEvery}
	for _, o := range opts {
		o(&cfg)
	}
	tick := time.NewTicker(cfg.every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := beat(); err != nil {
				return err
			}
		case ev, ok := <-events:
			if !ok {
				return ErrUnavailable()
			}
			if err := send(ev); err != nil {
				return err
			}
		}
	}
}
