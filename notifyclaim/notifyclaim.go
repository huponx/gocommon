// Package notifyclaim is "claim before send": a sender records that it is about to send an alert and sends only if it
// is the one that recorded it. The first inserter of (workspace, key, period) wins, so several replicas, a restarted
// worker or a retried job never send the same alert twice. The price of the order is that a crash between the claim
// and the send loses that alert (at most once, never twice), which is the right side for a notification.
//
// The key says which alert ("budget:<id>", "debt_due:<id>") and the period says which occurrence of it (a month
// "2026-12", a day "2026-12-02"), so a recurring alert is claimed once per period. The table is chosen by the service;
// its name is checked against a plain identifier pattern because it is spliced into the SQL. The expected DDL
// (PostgreSQL):
//
//	CREATE TABLE billing_notification_log (
//	    workspace_id uuid        NOT NULL,
//	    key          text        NOT NULL,
//	    period       text        NOT NULL,
//	    sent_at      timestamptz NOT NULL DEFAULT now(),
//	    PRIMARY KEY (workspace_id, key, period)
//	);
//	CREATE INDEX ON billing_notification_log (sent_at);
package notifyclaim

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// DB is what the Claimer needs of a database; *pgxpool.Pool and pgx.Tx satisfy it.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

// Claimer claims alerts in one table.
type Claimer struct {
	db    DB
	table string
}

// New returns a Claimer over table (optionally schema-qualified). It fails when the name is not a plain identifier.
func New(db DB, table string) (*Claimer, error) {
	if db == nil {
		return nil, fmt.Errorf("notifyclaim: nil db")
	}
	if !identifier.MatchString(table) {
		return nil, fmt.Errorf("notifyclaim: %q is not a valid table name", table)
	}
	return &Claimer{db: db, table: table}, nil
}

// Claim records that the alert (workspace, key, period) is about to be sent and reports whether the caller won the
// claim and must send it. false with a nil error means someone else already claimed it.
func (c *Claimer) Claim(ctx context.Context, workspaceID, key, period string) (bool, error) {
	tag, err := c.db.Exec(ctx, `INSERT INTO `+c.table+` (workspace_id, key, period) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		workspaceID, key, period)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// Purge deletes the claims older than olderThan and returns how many; after that an old alert could be claimed again,
// so keep the retention longer than the longest period.
func (c *Claimer) Purge(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := c.db.Exec(ctx, `DELETE FROM `+c.table+` WHERE sent_at < now() - make_interval(secs => $1)`, olderThan.Seconds())
	return tag.RowsAffected(), err
}
