// Package tasks is the shared way for a service to run something an administrator asks its worker for through the
// API ("run the cleanup now"): the API records a request in the table async_tasks, one worker replica claims it, runs
// the handler of its kind and records the result, and the API reads the state back. The table has a row per
// (service, kind): the latest request of that kind.
//
//	st := tasks.New(pool, "dictionary")              // in the API and in the worker
//	st.Request(ctx, "cleanup")                        // the RPC that asks; returns at once, state pending
//	st.Status(ctx, "cleanup")                         // the RPC that reads it
//	tasks.Run(ctx, st, log, map[string]tasks.Handler{ // in the worker
//		"cleanup": func(ctx context.Context) (any, error) { ... },
//	})
//
// A request made while one of the kind is pending or running changes nothing. A running task older than
// [Lease] is taken as dead and claimed again, so a handler that can run longer must be split or [Lease] raised.
package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Lease is how long a running task is left alone before another worker may take it over.
const Lease = 30 * time.Minute

// Task states.
const (
	Pending = "pending"
	Running = "running"
	Done    = "done"
	Failed  = "failed"
)

// Task is the latest request of one kind. The zero value (empty Status) is "never asked". Result is the JSON the
// kind defines, set when the task ended.
type Task struct {
	Service, Kind                      string
	Status                             string
	RequestedAt, StartedAt, FinishedAt time.Time // zero when not yet
	Result                             json.RawMessage
	Error                              string
}

// Store is the tasks of one service.
type Store struct {
	pool    *pgxpool.Pool
	service string
}

// New returns the tasks of the service (its name is the first part of the key of a task, so services do not meet).
func New(pool *pgxpool.Pool, service string) *Store { return &Store{pool: pool, service: service} }

const columns = `service, kind, status, requested_at, coalesce(started_at, 'epoch'), coalesce(finished_at, 'epoch'), result, error`

func scan(row pgx.Row) (Task, error) {
	var t Task
	var result []byte
	err := row.Scan(&t.Service, &t.Kind, &t.Status, &t.RequestedAt, &t.StartedAt, &t.FinishedAt, &result, &t.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return Task{}, nil
	}
	t.Result = result
	if t.StartedAt.Unix() == 0 {
		t.StartedAt = time.Time{}
	}
	if t.FinishedAt.Unix() == 0 {
		t.FinishedAt = time.Time{}
	}
	return t, err
}

// Status returns the latest request of the kind (empty Status when there was none).
func (s *Store) Status(ctx context.Context, kind string) (Task, error) {
	return scan(s.pool.QueryRow(ctx, `SELECT `+columns+` FROM async_tasks WHERE service = $1 AND kind = $2`, s.service, kind))
}

// Request asks for a task of the kind: the request becomes pending unless one of the kind is pending or running
// already (then that one stays). It returns the state after the call and whether a new request was made.
func (s *Store) Request(ctx context.Context, kind string) (task Task, requested bool, err error) {
	var n int
	err = s.pool.QueryRow(ctx, `WITH r AS (
			INSERT INTO async_tasks AS t (service, kind, status, requested_at) VALUES ($1, $2, 'pending', now())
			ON CONFLICT (service, kind) DO UPDATE SET status = 'pending', requested_at = now(), started_at = NULL, finished_at = NULL,
				result = '{}', error = ''
			WHERE t.status IN ('done', 'failed') OR (t.status = 'running' AND t.started_at < now() - make_interval(secs => $3))
			RETURNING 1)
		SELECT count(*) FROM r`, s.service, kind, Lease.Seconds()).Scan(&n)
	if err != nil {
		return Task{}, false, err
	}
	task, err = s.Status(ctx, kind)
	return task, n == 1, err
}

// Claim takes the oldest pending request among the kinds (or a running one that outlived the lease) for this
// worker; ok is false when there is none. Of several replicas one wins a request.
func (s *Store) Claim(ctx context.Context, kinds []string) (kind string, ok bool, err error) {
	err = s.pool.QueryRow(ctx, `UPDATE async_tasks SET status = 'running', started_at = now()
		WHERE (service, kind) = (SELECT service, kind FROM async_tasks
			WHERE service = $1 AND kind = ANY($2) AND (status = 'pending' OR (status = 'running' AND started_at < now() - make_interval(secs => $3)))
			ORDER BY requested_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING kind`, s.service, kinds, Lease.Seconds()).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return kind, err == nil, err
}

// Finish records the result of the claimed task of the kind (any value that marshals to JSON; nil keeps {}), or why
// it failed (msg not empty; the result is kept, a failed task can have done part of its work).
func (s *Store) Finish(ctx context.Context, kind string, result any, msg string) error {
	status := Done
	if msg != "" {
		status = Failed
	}
	raw := []byte("{}")
	if result != nil {
		var err error
		if raw, err = json.Marshal(result); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `UPDATE async_tasks SET status = $3, finished_at = now(), result = $4, error = $5
		WHERE service = $1 AND kind = $2 AND status = 'running'`, s.service, kind, status, raw, msg)
	return err
}

// Handler runs one task and returns its result (any value that marshals to JSON, nil for none). A non-nil error
// marks the task failed; the result returned with it is kept.
type Handler func(ctx context.Context) (result any, err error)

// poll is how often a worker looks for a task that was asked for.
const poll = 5 * time.Second

// Run claims and runs tasks of the kinds in handlers every few seconds until ctx ends. Of several replicas one claims
// a task; a replica that dies leaves it running and another takes it over after [Lease].
func Run(ctx context.Context, s *Store, log *zap.Logger, handlers map[string]Handler) {
	kinds := make([]string, 0, len(handlers))
	for k := range handlers {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			RunOne(ctx, s, log, kinds, handlers)
		}
	}
}

// RunOne claims one task among the kinds and runs it; it reports whether there was one.
func RunOne(ctx context.Context, s *Store, log *zap.Logger, kinds []string, handlers map[string]Handler) bool {
	kind, ok, err := s.Claim(ctx, kinds)
	if err != nil {
		log.Warn("claim task", zap.Error(err))
		return false
	}
	if !ok {
		return false
	}
	log.Info("task asked for", zap.String("service", s.service), zap.String("kind", kind))
	result, err := handlers[kind](ctx)
	msg := ""
	if err != nil {
		msg = err.Error()
		log.Warn("task failed", zap.String("kind", kind), zap.Error(err))
	}
	// the context of a shutdown may be over, but the result is still to be recorded
	if err := s.Finish(context.WithoutCancel(ctx), kind, result, msg); err != nil {
		log.Warn("record task result", zap.String("kind", kind), zap.Error(err))
	}
	return true
}
