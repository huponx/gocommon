// Package idempotency makes a creating write happen at most once per client-chosen key, and answers a retry with the
// response the first attempt stored.
//
// The key is recorded in the same database transaction as the write, so it exists if and only if the write committed:
// a crash in between leaves neither, and the client's retry simply runs again. A replay (same key, same rpc, same
// request hash) returns the stored response and writes nothing; the same key with another rpc or request is refused
// with ErrKeyReused (an apperror with the reason "key_reused"); two concurrent first uses of a key serialize on the
// primary key: the second INSERT waits for the first transaction, then sees its row and replays (or, if the first
// rolled back, writes itself).
//
// A key is scoped to (workspace, user): two users may use the same UUID without meeting. The table is chosen by the
// service (each owns its table, e.g. "billing_idempotency_keys"); its name is checked against a plain identifier
// pattern because it is spliced into the SQL. The expected DDL (PostgreSQL):
//
//	CREATE TABLE billing_idempotency_keys (
//	    workspace_id uuid        NOT NULL,
//	    user_id      uuid        NOT NULL,
//	    key          uuid        NOT NULL,
//	    rpc          text        NOT NULL,
//	    request_hash bytea       NOT NULL,
//	    result       bytea,
//	    created_at   timestamptz NOT NULL DEFAULT now(),
//	    PRIMARY KEY (workspace_id, user_id, key)
//	);
//	CREATE INDEX ON billing_idempotency_keys (created_at);
//
// result holds whatever bytes the service chose to keep: JSON (see DoJSON) or a marshaled proto response. The
// created_at index serves Purge, which drops keys older than the retention a service picks (a retry later than that is
// no longer a retry).
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/huponx/gocommon/apperror"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"
)

// ReasonKeyReused is the reason of the error returned when a key is used again with a different request.
const ReasonKeyReused = "key_reused"

// ErrKeyReused is what Do returns for a key that was used with another rpc or request hash. Compare with errors.Is; the
// value is an *apperror.Error (FailedPrecondition) so it reaches the client with its reason.
var ErrKeyReused = apperror.FailedPrecondition("idempotency key reused with a different request").WithReason(ReasonKeyReused)

// DB is what the Store needs of a database; *pgxpool.Pool satisfies it.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

// Store keeps the keys of one table.
type Store struct {
	db    DB
	table string
}

// New returns a Store over table (optionally schema-qualified). It fails when the name is not a plain identifier.
func New(db DB, table string) (*Store, error) {
	if db == nil {
		return nil, fmt.Errorf("idempotency: nil db")
	}
	if !identifier.MatchString(table) {
		return nil, fmt.Errorf("idempotency: %q is not a valid table name", table)
	}
	return &Store{db: db, table: table}, nil
}

// Key identifies one attempt of a write.
type Key struct {
	WorkspaceID string
	UserID      string
	// Key is the idempotency key the client sent; it must be a UUID.
	Key string
	// RPC names the operation, so one key cannot be replayed on another operation.
	RPC string
	// RequestHash is the hash of the request (see Hash, HashProto, HashJSON): the same key with another request is refused.
	RequestHash []byte
}

// Validate checks the key before any database work: the idempotency key must be present and a UUID.
func (k Key) Validate() error {
	if k.Key == "" {
		return apperror.InvalidArgument("idempotency_key is required")
	}
	if len(k.Key) != 36 {
		return apperror.InvalidArgument("idempotency_key must be a UUID")
	}
	return nil
}

// Do runs fn at most once for the key. fn gets the transaction (so its writes commit together with the key) and returns
// the response bytes to keep. When the key was already used with the same request, Do returns the stored response and
// replayed = true without calling fn. fn's error rolls everything back, key included, so the client may retry.
func (s *Store) Do(ctx context.Context, k Key, fn func(tx pgx.Tx) ([]byte, error)) (result []byte, replayed bool, err error) {
	if err := k.Validate(); err != nil {
		return nil, false, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO `+s.table+` (workspace_id, user_id, key, rpc, request_hash)
			VALUES ($1, $2, $3::uuid, $4, $5) ON CONFLICT DO NOTHING`, k.WorkspaceID, k.UserID, k.Key, k.RPC, k.RequestHash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var oldRPC string
			var oldHash, stored []byte
			if err := tx.QueryRow(ctx, `SELECT rpc, request_hash, result FROM `+s.table+`
				WHERE workspace_id = $1 AND user_id = $2 AND key = $3::uuid`, k.WorkspaceID, k.UserID, k.Key).Scan(&oldRPC, &oldHash, &stored); err != nil {
				return err
			}
			if !Matches(oldRPC, oldHash, k.RPC, k.RequestHash) {
				return ErrKeyReused
			}
			result, replayed = stored, true
			return nil
		}
		out, err := fn(tx)
		if err != nil {
			return err
		}
		if out == nil {
			out = []byte{}
		}
		if _, err := tx.Exec(ctx, `UPDATE `+s.table+` SET result = $4 WHERE workspace_id = $1 AND user_id = $2 AND key = $3::uuid`,
			k.WorkspaceID, k.UserID, k.Key, out); err != nil {
			return err
		}
		result = out
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return result, replayed, nil
}

// Purge deletes the keys older than olderThan and returns how many.
func (s *Store) Purge(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM `+s.table+` WHERE created_at < now() - make_interval(secs => $1)`, olderThan.Seconds())
	return tag.RowsAffected(), err
}

// DoJSON is Do for a response that is a JSON-serializable value: it stores T as JSON and decodes the replay back into T.
func DoJSON[T any](ctx context.Context, s *Store, k Key, fn func(tx pgx.Tx) (T, error)) (out T, replayed bool, err error) {
	raw, replayed, err := s.Do(ctx, k, func(tx pgx.Tx) ([]byte, error) {
		v, err := fn(tx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
	if err != nil {
		return out, false, err
	}
	if replayed {
		if len(raw) == 0 {
			return out, true, nil
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return out, true, fmt.Errorf("idempotency: stored response is not valid: %w", err)
		}
		return out, true, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, false, err
	}
	return out, false, nil
}

// Matches reports whether a stored (rpc, hash) is the same request as the new one.
func Matches(oldRPC string, oldHash []byte, rpc string, hash []byte) bool {
	return oldRPC == rpc && string(oldHash) == string(hash)
}

// Hash is the request hash to store for raw canonical request bytes: their SHA-256.
func Hash(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

// HashProto hashes a request message. Marshaling is deterministic (map fields sorted), which is stable for one build
// of the service; the hash only has to agree between a request and its retry.
func HashProto(m proto.Message) ([]byte, error) {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		return nil, err
	}
	return Hash(b), nil
}

// HashJSON hashes a request value through its JSON form (struct fields in order, map keys sorted).
func HashJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return Hash(b), nil
}
