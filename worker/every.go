package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/huponx/gocommon/metrics"
	"go.uber.org/zap"
)

// EveryOption configures Every.
type EveryOption func(*everyOptions)

type everyOptions struct {
	logger    *zap.Logger
	immediate bool
	name      string
}

// EveryName names the job: its runs are then counted in the metrics of the process (worker_job_*, label task), which is what the alert
// WorkerJobStale watches. A job without a name is not counted. Use a short stable name ("generate", "purge_users"): it is a label.
func EveryName(name string) EveryOption { return func(o *everyOptions) { o.name = name } }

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
	if o.name != "" {
		metrics.Jobs.Start(o.name, interval)
	}
	if o.immediate && ctx.Err() == nil {
		runOnce(ctx, fn, &o)
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			runOnce(ctx, fn, &o)
			timer.Reset(interval)
		}
	}
}

func runOnce(ctx context.Context, fn func(context.Context) error, o *everyOptions) {
	start := time.Now()
	var err error
	panicked := true
	defer func() {
		if r := recover(); r != nil {
			o.logger.Error("worker every: panic", zap.String("panic", fmt.Sprint(r)))
		}
		if o.name != "" {
			metrics.Jobs.Done(o.name, time.Since(start), err, panicked)
		}
	}()
	err = fn(ctx)
	panicked = false
	if err != nil {
		o.logger.Error("worker every", zap.Error(err))
	}
}
