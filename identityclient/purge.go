package identityclient

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/huponx/gocommon/apperror"
	identityv1 "github.com/huponx/protogen/go/identity/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// DeletedUser is a deleted account whose data the calling service has not purged yet.
type DeletedUser struct {
	ID        string
	DeletedAt time.Time
}

// Purger is what a service that keeps data per user uses to purge it when the account is deleted: list the deleted
// users it has not marked, delete its rows of each (in batches, whatever way it likes), MarkPurged. The last service
// to run FinishDelete after the grace period removes the row of the user in identity once all services marked it.
// *PurgeClient and *FakePurger implement it.
type Purger interface {
	// ListDeleted returns up to limit deleted users after the id `after` that `service` has not marked, ordered by id.
	ListDeleted(ctx context.Context, service, after string, limit int) ([]DeletedUser, error)
	// MarkPurged says the service holds nothing of the user (purged = false takes it back: rows were written later).
	MarkPurged(ctx context.Context, service, userID string, purged bool) error
	// FinishDelete asks identity to delete the row of the user; false when a service has not marked it yet or the grace
	// period has not passed.
	FinishDelete(ctx context.Context, userID string) (bool, error)
}

// PurgeClient calls identity as the calling service (role identity_user_purger).
type PurgeClient struct {
	rpc identityv1.IdentityServiceClient
}

// NewPurgeClient wraps a connection that carries the token of the calling service.
func NewPurgeClient(conn grpc.ClientConnInterface) *PurgeClient {
	return &PurgeClient{rpc: identityv1.NewIdentityServiceClient(conn)}
}

var _ Purger = (*PurgeClient)(nil)

func rpcErr(err error) error {
	if err == nil {
		return nil
	}
	return apperror.Wrap(status.Code(err), "identity service", err)
}

// ListDeleted implements Purger.
func (c *PurgeClient) ListDeleted(ctx context.Context, service, after string, limit int) ([]DeletedUser, error) {
	resp, err := c.rpc.ListDeletedUsers(ctx, &identityv1.ListDeletedUsersRequest{Service: service, After: after, Limit: int32(limit)})
	if err != nil {
		return nil, rpcErr(err)
	}
	out := make([]DeletedUser, 0, len(resp.GetUsers()))
	for _, u := range resp.GetUsers() {
		out = append(out, DeletedUser{ID: u.GetUserId(), DeletedAt: time.Unix(u.GetDeletedAt(), 0)})
	}
	return out, nil
}

// MarkPurged implements Purger.
func (c *PurgeClient) MarkPurged(ctx context.Context, service, userID string, purged bool) error {
	_, err := c.rpc.MarkUserPurged(ctx, &identityv1.MarkUserPurgedRequest{UserId: userID, Service: service, Purged: purged})
	return rpcErr(err)
}

// FinishDelete implements Purger.
func (c *PurgeClient) FinishDelete(ctx context.Context, userID string) (bool, error) {
	resp, err := c.rpc.FinishUserDelete(ctx, &identityv1.FinishUserDeleteRequest{UserId: userID})
	if err != nil {
		return false, rpcErr(err)
	}
	return resp.GetDeleted(), nil
}

// FakePurger is a Purger for tests: Delete accounts, then see what the service marked.
type FakePurger struct {
	mu       sync.Mutex
	deleted  map[string]time.Time
	marks    map[string]map[string]bool // user -> service -> purged
	finished map[string]bool
	// Err makes every call fail.
	Err error
}

// NewFakePurger returns a fake without deleted users.
func NewFakePurger() *FakePurger {
	return &FakePurger{deleted: map[string]time.Time{}, marks: map[string]map[string]bool{}, finished: map[string]bool{}}
}

var _ Purger = (*FakePurger)(nil)

// Delete records the user as deleted.
func (f *FakePurger) Delete(userID string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted[userID] = at
}

// Marked reports whether the service marked the user purged.
func (f *FakePurger) Marked(service, userID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.marks[userID][service]
}

// Finished reports whether FinishDelete was called for the user and succeeded.
func (f *FakePurger) Finished(userID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.finished[userID]
}

// ListDeleted implements Purger.
func (f *FakePurger) ListDeleted(_ context.Context, service, after string, limit int) ([]DeletedUser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	var ids []string
	for id := range f.deleted {
		if id > after && !f.marks[id][service] && !f.finished[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	out := make([]DeletedUser, 0, len(ids))
	for _, id := range ids {
		out = append(out, DeletedUser{ID: id, DeletedAt: f.deleted[id]})
	}
	return out, nil
}

// MarkPurged implements Purger.
func (f *FakePurger) MarkPurged(_ context.Context, service, userID string, purged bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	if _, ok := f.deleted[userID]; !ok {
		return apperror.NotFound("not found")
	}
	if f.marks[userID] == nil {
		f.marks[userID] = map[string]bool{}
	}
	f.marks[userID][service] = purged
	return nil
}

// FinishDelete implements Purger: it succeeds when at least one service marked the user.
func (f *FakePurger) FinishDelete(_ context.Context, userID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return false, f.Err
	}
	for _, p := range f.marks[userID] {
		if p {
			f.finished[userID] = true
			return true, nil
		}
	}
	return false, nil
}
