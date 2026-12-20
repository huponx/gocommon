package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huponx/gocommon/metrics"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// runEvery runs Every until the deadline and returns when it has stopped.
func runEvery(t *testing.T, d time.Duration, interval time.Duration, fn func(context.Context) error, opts ...EveryOption) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	done := make(chan struct{})
	go func() { Every(ctx, interval, fn, opts...); close(done) }()
	select {
	case <-done:
	case <-time.After(d + 2*time.Second):
		t.Fatal("Every did not stop with its context")
	}
}

func TestEveryRunsPeriodically(t *testing.T) {
	var n atomic.Int32
	runEvery(t, 200*time.Millisecond, 20*time.Millisecond, func(context.Context) error { n.Add(1); return nil })
	if got := n.Load(); got < 4 || got > 10 {
		t.Errorf("runs = %d", got)
	}
}

func TestEveryFirstRun(t *testing.T) {
	tests := []struct {
		name string
		opts []EveryOption
		want int32
	}{
		{"waits one interval first", nil, 0},
		{"immediate option", []EveryOption{RunImmediately()}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var n atomic.Int32
			runEvery(t, 50*time.Millisecond, time.Hour, func(context.Context) error { n.Add(1); return nil }, tt.opts...)
			if n.Load() != tt.want {
				t.Errorf("runs = %d, want %d", n.Load(), tt.want)
			}
		})
	}
}

func TestEveryImmediateSkippedWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var n atomic.Int32
	Every(ctx, time.Hour, func(context.Context) error { n.Add(1); return nil }, RunImmediately())
	if n.Load() != 0 {
		t.Errorf("runs = %d", n.Load())
	}
}

func TestEveryNeverOverlaps(t *testing.T) {
	var running, max, n atomic.Int32
	runEvery(t, 300*time.Millisecond, 5*time.Millisecond, func(context.Context) error {
		c := running.Add(1)
		if c > max.Load() {
			max.Store(c)
		}
		time.Sleep(30 * time.Millisecond) // much longer than the interval
		running.Add(-1)
		n.Add(1)
		return nil
	})
	if max.Load() != 1 {
		t.Errorf("concurrent runs = %d", max.Load())
	}
	if n.Load() < 2 {
		t.Errorf("runs = %d", n.Load())
	}
}

func TestEverySurvivesErrorsAndPanics(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	var n atomic.Int32
	runEvery(t, 200*time.Millisecond, 10*time.Millisecond, func(context.Context) error {
		switch n.Add(1) % 3 {
		case 0:
			panic("boom")
		case 1:
			return errors.New("failed")
		}
		return nil
	}, EveryLogger(zap.New(core)))
	if n.Load() < 5 {
		t.Fatalf("loop stopped after %d runs", n.Load())
	}
	var errs, panics int
	for _, e := range logs.All() {
		if e.Message == "worker every: panic" {
			panics++
		} else if e.Message == "worker every" {
			errs++
		}
	}
	if errs == 0 || panics == 0 {
		t.Errorf("logged errors=%d panics=%d", errs, panics)
	}
}

func TestEveryStopsWhileWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { Every(ctx, time.Hour, func(context.Context) error { return nil }); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Every ignored cancellation")
	}
}

func TestEveryCancelsRunningFn(t *testing.T) {
	started := make(chan struct{})
	var sawCancel atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Every(ctx, time.Millisecond, func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			sawCancel.Store(true)
			return ctx.Err()
		})
		close(done)
	}()
	<-started
	cancel()
	<-done
	if !sawCancel.Load() {
		t.Error("fn did not get the cancelled context")
	}
}

func TestEveryBadInterval(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		var n atomic.Int32
		Every(context.Background(), d, func(context.Context) error { n.Add(1); return nil }, RunImmediately())
		if n.Load() != 0 {
			t.Errorf("interval %v ran fn", d)
		}
	}
}

func TestNamedEveryCountsItsRunsAndRemembersTheLastGoodOne(t *testing.T) {
	const name = "every_test_job"
	runs := func(result string) float64 { return testutil.ToFloat64(metrics.Jobs.RunsFor(name, result)) }

	var n atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		Every(ctx, 5*time.Millisecond, func(context.Context) error {
			switch n.Add(1) {
			case 1:
				return errors.New("boom")
			case 2:
				panic("oops")
			}
			return nil
		}, EveryName(name), RunImmediately())
	}()
	deadline := time.Now().Add(5 * time.Second)
	for n.Load() < 5 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	<-done
	if runs("error") != 1 || runs("panic") != 1 || runs("ok") < 1 {
		t.Fatalf("error %v panic %v ok %v", runs("error"), runs("panic"), runs("ok"))
	}
	if testutil.ToFloat64(metrics.Jobs.LastSuccessFor(name)) == 0 {
		t.Fatal("no last success after good runs")
	}
	if got := testutil.ToFloat64(metrics.Jobs.IntervalFor(name)); got != 0.005 {
		t.Fatalf("interval %v", got)
	}
}

func TestUnnamedEveryCountsNothing(t *testing.T) {
	before, _ := testutil.GatherAndCount(metrics.NewRegistry(), "worker_job_runs_total")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		Every(ctx, time.Millisecond, func(context.Context) error { return nil }, RunImmediately())
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	after, _ := testutil.GatherAndCount(metrics.NewRegistry(), "worker_job_runs_total")
	if after != before {
		t.Fatalf("series %d -> %d", before, after)
	}
}
