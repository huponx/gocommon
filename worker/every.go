package worker

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"
)

// EveryOption configures Every.
type EveryOption func(*everyOptions)

type everyOptions struct {
	logger    *zap.Logger
	immediate bool
}

// RunImmediately makes Every run fn once right away instead of waiting a full interval first.
func RunImmediately() EveryOption { return func(o *everyOptions) { o.immediate = true } }

// EveryLogger sets the logger that receives the errors and panics of fn (the default discards them).
func EveryLogger(log *zap.Logger) EveryOption {
	return func(o *everyOptions) {
		if log != nil {
			o.logger = log
		}
	}
}

// Every calls fn every interval until ctx is done, then returns. It blocks, so run it in its own goroutine (or hand
// it to Runner.Go).
//
// The first call is after one interval, not at once: a process that restarts often must not fire every job on each
// start, and the jobs that need a run at start (a catch-up) say so with RunImmediately. Runs never overlap: the loop
// is a single goroutine and the next interval is counted from the end of a run, so a slow fn delays the next run and
// never doubles up (with a ticker that dropped ticks, a long run would be followed by an immediate one). An error or a
// panic of fn is logged and does not stop the loop. fn gets ctx, so it can stop early on shutdown.
func Every(ctx context.Context, interval time.Duration, fn func(ctx context.Context) error, opts ...EveryOption) {
	o := everyOptions{logger: zap.NewNop()}
	for _, opt := range opts {
		opt(&o)
	}
	if interval <= 0 {
		o.logger.Error("worker every: interval must be positive", zap.Duration("interval", interval))
		return
	}
	if o.immediate && ctx.Err() == nil {
		runOnce(ctx, fn, o.logger)
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			runOnce(ctx, fn, o.logger)
			timer.Reset(interval)
		}
	}
}

func runOnce(ctx context.Context, fn func(context.Context) error, log *zap.Logger) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("worker every: panic", zap.String("panic", fmt.Sprint(r)))
		}
	}()
	if err := fn(ctx); err != nil {
		log.Error("worker every", zap.Error(err))
	}
}
