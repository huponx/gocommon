package auditclient

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	auditv1 "github.com/huponx/protogen/go/audit/v1"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

// Execer is a pool or a transaction: Enqueue in the transaction of the change keeps the event and the change together.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Outbox is the table audit_outbox, as one service uses it: the events that must not be lost are written here (in the
// transaction of the change when there is one), and Run sends them to the audit service until it has them. Delivery is
// at least once; the audit service stores an idempotency key once.
type Outbox struct {
	pool    *pgxpool.Pool
	service string
}

// NewOutbox returns the outbox of a service.
func NewOutbox(pool *pgxpool.Pool, service string) *Outbox {
	return &Outbox{pool: pool, service: service}
}

// Enqueue writes the event. tx nil uses the pool. An event without an idempotency key gets one, so that a resend of the
// row is not stored twice.
func (o *Outbox) Enqueue(ctx context.Context, tx Execer, e Event) error {
	if e.IdempotencyKey == "" {
		e.IdempotencyKey = uuid.NewString()
	}
	b, err := protojson.Marshal(e.Input(o.service))
	if err != nil {
		return fmt.Errorf("audit outbox: %w", err)
	}
	if tx == nil {
		tx = o.pool
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_outbox (service, payload) VALUES ($1, $2::jsonb)`, o.service, string(b))
	if err != nil {
		return fmt.Errorf("audit outbox: %w", err)
	}
	return nil
}

// Sender sends one event to the audit service (Client.Send).
type Sender func(ctx context.Context, in *auditv1.EventInput) error

// Relay sends a batch of the events of this service that are due and returns how many were sent.
func (o *Outbox) Relay(ctx context.Context, send Sender, batch int, log *zap.Logger) (int, error) {
	if log == nil {
		log = zap.NewNop()
	}
	rows, err := o.pool.Query(ctx, `
		UPDATE audit_outbox SET claimed_until = now() + interval '60 seconds'
		WHERE id IN (
			SELECT id FROM audit_outbox
			WHERE service = $1 AND sent_at IS NULL AND next_at <= now() AND (claimed_until IS NULL OR claimed_until < now())
			ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED)
		RETURNING id, payload::text, attempts`, o.service, batch)
	if err != nil {
		return 0, err
	}
	type row struct {
		id       int64
		payload  string
		attempts int
	}
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.payload, &r.attempts); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range todo {
		var in auditv1.EventInput
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal([]byte(r.payload), &in); err != nil {
			log.Error("audit outbox: unreadable row, marked as sent", zap.Int64("id", r.id), zap.Error(err))
			o.mark(ctx, r.id)
			continue
		}
		err := send(ctx, &in)
		switch {
		case err == nil:
			o.mark(ctx, r.id)
			sent++
		case status.Code(err) == codes.InvalidArgument:
			// the audit service will never take it: sending it again would only block the rows behind it
			log.Error("audit outbox: event refused by the audit service, dropped", zap.Int64("id", r.id), zap.Error(err))
			o.mark(ctx, r.id)
		default:
			delay := time.Duration(1<<min(r.attempts, 8)) * time.Second
			delay = min(delay, 5*time.Minute)
			if _, e := o.pool.Exec(ctx, `UPDATE audit_outbox SET attempts = attempts + 1, claimed_until = NULL, next_at = now() + make_interval(secs => $2) WHERE id = $1`, r.id, delay.Seconds()); e != nil {
				log.Warn("audit outbox: reschedule", zap.Int64("id", r.id), zap.Error(e))
			}
			log.Warn("audit outbox: send failed, will be retried", zap.Int64("id", r.id), zap.Duration("in", delay), zap.Error(err))
		}
	}
	return sent, nil
}

func (o *Outbox) mark(ctx context.Context, id int64) {
	_, _ = o.pool.Exec(context.WithoutCancel(ctx), `UPDATE audit_outbox SET sent_at = now(), claimed_until = NULL WHERE id = $1`, id)
}

// Pending is the number of events not yet sent (metrics, readiness).
func (o *Outbox) Pending(ctx context.Context) (int64, error) {
	var n int64
	err := o.pool.QueryRow(ctx, `SELECT count(*) FROM audit_outbox WHERE service = $1 AND sent_at IS NULL`, o.service).Scan(&n)
	return n, err
}

// Run relays every interval until ctx ends, and forgets the rows sent more than a day ago.
func (o *Outbox) Run(ctx context.Context, send Sender, every time.Duration, log *zap.Logger) {
	if log == nil {
		log = zap.NewNop()
	}
	t := time.NewTicker(every)
	defer t.Stop()
	purge := time.NewTicker(time.Hour)
	defer purge.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-purge.C:
			if _, err := o.pool.Exec(ctx, `DELETE FROM audit_outbox WHERE service = $1 AND sent_at < now() - interval '1 day'`, o.service); err != nil {
				log.Warn("audit outbox: purge", zap.Error(err))
			}
		case <-t.C:
			for ctx.Err() == nil {
				n, err := o.Relay(ctx, send, 100, log)
				if err != nil {
					if ctx.Err() == nil {
						log.Warn("audit outbox: relay", zap.Error(err))
					}
					break
				}
				if n < 100 {
					break
				}
			}
		}
	}
}
