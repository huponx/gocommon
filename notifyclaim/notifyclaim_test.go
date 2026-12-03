package notifyclaim

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNewTableName(t *testing.T) {
	tests := []struct {
		table string
		ok    bool
	}{
		{"billing_notification_log", true}, {"public.log", true},
		{"", false}, {"1log", false}, {"a-b", false}, {"x; DROP TABLE y", false}, {"a.b.c", false},
	}
	for _, tt := range tests {
		t.Run(tt.table, func(t *testing.T) {
			if _, err := New(stubDB{}, tt.table); (err == nil) != tt.ok {
				t.Errorf("New(%q) err = %v", tt.table, err)
			}
		})
	}
	if _, err := New(nil, "t"); err == nil {
		t.Error("nil db must fail")
	}
}

// stubDB answers Exec with a fixed row count or error, to test the won/lost mapping without a database.
type stubDB struct {
	rows int64
	err  error
}

func (s stubDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.NewCommandTag(fmt.Sprintf("INSERT 0 %d", s.rows)), s.err
}

func TestClaimMapping(t *testing.T) {
	boom := errors.New("down")
	tests := []struct {
		name string
		db   stubDB
		won  bool
		err  error
	}{
		{"inserted", stubDB{rows: 1}, true, nil},
		{"conflict", stubDB{rows: 0}, false, nil},
		{"error", stubDB{err: boom}, false, boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := New(tt.db, "t")
			won, err := c.Claim(context.Background(), "w", "k", "p")
			if won != tt.won || !errors.Is(err, tt.err) {
				t.Errorf("got %v, %v", won, err)
			}
		})
	}
}

func testClaimer(t *testing.T) *Claimer {
	t.Helper()
	url := os.Getenv("GOCOMMON_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("GOCOMMON_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	table := "gc_claim_" + uuid.NewString()[:8]
	if _, err := pool.Exec(ctx, fmt.Sprintf(`CREATE TABLE %s (workspace_id uuid NOT NULL, key text NOT NULL, period text NOT NULL,
		sent_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (workspace_id, key, period))`, table)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP TABLE "+table) })
	c, err := New(pool, table)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClaimOncePerPeriod(t *testing.T) {
	c := testClaimer(t)
	ctx := context.Background()
	ws := uuid.NewString()
	tests := []struct {
		name        string
		ws, key, pd string
		want        bool
	}{
		{"first", ws, "bill:1", "2026-12", true},
		{"again", ws, "bill:1", "2026-12", false},
		{"next period", ws, "bill:1", "2027-01", true},
		{"other key", ws, "bill:2", "2026-12", true},
		{"other workspace", uuid.NewString(), "bill:1", "2026-12", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := c.Claim(ctx, tt.ws, tt.key, tt.pd)
			if err != nil || got != tt.want {
				t.Errorf("got %v, %v", got, err)
			}
		})
	}
}

func TestClaimConcurrent(t *testing.T) {
	c := testClaimer(t)
	ws := uuid.NewString()
	var won atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := c.Claim(context.Background(), ws, "k", "p")
			if err != nil {
				t.Error(err)
			}
			if ok {
				won.Add(1)
			}
		}()
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Errorf("winners = %d", won.Load())
	}
}

func TestPurge(t *testing.T) {
	c := testClaimer(t)
	ctx := context.Background()
	_, _ = c.Claim(ctx, uuid.NewString(), "k", "p")
	if n, err := c.Purge(ctx, time.Hour); err != nil || n != 0 {
		t.Errorf("fresh: %d %v", n, err)
	}
	time.Sleep(20 * time.Millisecond)
	if n, err := c.Purge(ctx, 0); err != nil || n != 1 {
		t.Errorf("all: %d %v", n, err)
	}
}
