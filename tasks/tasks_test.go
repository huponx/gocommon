package tasks

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Needs the schema of db-migration; set GOCOMMON_TEST_POSTGRES_URL.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("GOCOMMON_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("GOCOMMON_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	clean := func() {
		pool.Exec(ctx, `DELETE FROM async_tasks WHERE service LIKE 'test-%'`) //nolint:errcheck
	}
	clean()
	t.Cleanup(clean)
	return pool
}

// A request is pending until a worker claims it; a second request of the kind while one is pending or running changes
// nothing; a finished one can be asked again; a running one that outlived the lease is taken over; the kinds and the
// services do not touch each other.
func TestRequests(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	s, other := New(pool, "test-svc"), New(pool, "test-other")
	const a, b = "a", "b"

	if r, err := s.Status(ctx, a); err != nil || r.Status != "" {
		t.Fatal(r, err)
	}
	if _, ok, err := s.Claim(ctx, []string{a, b}); err != nil || ok {
		t.Fatal("claimed with no request", ok, err)
	}
	r, made, err := s.Request(ctx, a)
	if err != nil || !made || r.Status != Pending || r.Kind != a || r.Service != "test-svc" {
		t.Fatal(r, made, err)
	}
	if r, made, err = s.Request(ctx, a); err != nil || made || r.Status != Pending {
		t.Fatal("second request while pending", r, made, err)
	}
	// the same kind of another service is its own task, and another service cannot claim ours
	if _, made, err = other.Request(ctx, a); err != nil || !made {
		t.Fatal(made, err)
	}
	if _, made, err = s.Request(ctx, b); err != nil || !made {
		t.Fatal(made, err)
	}
	if kind, ok, err := s.Claim(ctx, []string{b}); err != nil || !ok || kind != b {
		t.Fatal(kind, ok, err)
	}
	if kind, ok, err := s.Claim(ctx, []string{a, b}); err != nil || !ok || kind != a {
		t.Fatal(kind, ok, err)
	}
	if _, ok, err := s.Claim(ctx, []string{a, b}); err != nil || ok {
		t.Fatal("claimed twice", ok, err)
	}
	if r, err = other.Status(ctx, a); err != nil || r.Status != Pending {
		t.Fatal("the other service changed", r, err)
	}
	if r, made, err = s.Request(ctx, a); err != nil || made || r.Status != Running || r.StartedAt.IsZero() {
		t.Fatal("request while running", r, made, err)
	}
	if err := s.Finish(ctx, a, map[string]int{"words": 3}, ""); err != nil {
		t.Fatal(err)
	}
	r, err = s.Status(ctx, a)
	if err != nil || r.Status != Done || r.FinishedAt.IsZero() || string(r.Result) != `{"words": 3}` {
		t.Fatal(r, string(r.Result), err)
	}
	if r, err = s.Status(ctx, b); err != nil || r.Status != Running {
		t.Fatal("the other kind changed", r, err)
	}
	// asked again: the result of the last run is cleared
	if r, made, err = s.Request(ctx, a); err != nil || !made || r.Status != Pending || string(r.Result) != `{}` || !r.FinishedAt.IsZero() {
		t.Fatal(r, made, err)
	}
	// a running task whose worker died is taken over
	if _, _, err := s.Claim(ctx, []string{a}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE async_tasks SET started_at = now() - interval '2 hours' WHERE service = 'test-svc' AND kind = $1`, a); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Claim(ctx, []string{a}); err != nil || !ok {
		t.Fatal("stale task not taken over", ok, err)
	}
	if err := s.Finish(ctx, a, map[string]int{"words": 1}, "boom"); err != nil {
		t.Fatal(err)
	}
	if r, err = s.Status(ctx, a); err != nil || r.Status != Failed || r.Error != "boom" || string(r.Result) != `{"words": 1}` {
		t.Fatal(r, err)
	}
}

func TestRunOneRunsTheHandlerOfTheKindAndRecordsIt(t *testing.T) {
	ctx := context.Background()
	s := New(testPool(t), "test-run")
	var ran atomic.Int32
	handlers := map[string]Handler{
		"ok":   func(context.Context) (any, error) { ran.Add(1); return map[string]int{"n": 7}, nil },
		"fail": func(context.Context) (any, error) { return map[string]int{"n": 2}, errors.New("disk full") },
	}
	kinds := []string{"fail", "ok"}
	if RunOne(ctx, s, zap.NewNop(), kinds, handlers) {
		t.Fatal("ran with no request")
	}
	for _, k := range kinds {
		if _, _, err := s.Request(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	for range kinds {
		if !RunOne(ctx, s, zap.NewNop(), kinds, handlers) {
			t.Fatal("no task claimed")
		}
	}
	if ran.Load() != 1 {
		t.Fatal("the handler ran", ran.Load())
	}
	if r, err := s.Status(ctx, "ok"); err != nil || r.Status != Done || string(r.Result) != `{"n": 7}` {
		t.Fatal(r, err)
	}
	if r, err := s.Status(ctx, "fail"); err != nil || r.Status != Failed || r.Error != "disk full" || string(r.Result) != `{"n": 2}` {
		t.Fatal(r, err)
	}
}
