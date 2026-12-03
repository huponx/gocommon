package integrationclient

import (
	"context"
	"sync"

	"github.com/google/uuid"
	integrationv1 "github.com/huponx/protogen/go/integration/v1"
	"google.golang.org/protobuf/proto"
)

// Fake is an Integration for the tests of a consumer: Upsert adds or changes a record and writes the change a real
// service would; Purge drops changes to model a lost cursor. Fail injects an error.
type Fake struct {
	mu      sync.Mutex
	records map[string]*integrationv1.Record
	changes []*integrationv1.Change
	counter int64
	purged  int64
	// Fail, if set, is called with the name of each call and returns the error to return, or nil.
	Fail func(call string) error
}

// NewFake returns an empty fake.
func NewFake() *Fake { return &Fake{records: map[string]*integrationv1.Record{}} }

var _ Integration = (*Fake)(nil)

// Upsert stores the record (id is filled when empty) and logs a change for ownerID's connection.
func (f *Fake) Upsert(r *integrationv1.Record, ownerID string) *integrationv1.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Id == "" {
		r.Id = uuid.NewString()
	}
	f.records[r.Id] = proto.Clone(r).(*integrationv1.Record)
	f.counter++
	f.changes = append(f.changes, &integrationv1.Change{Id: f.counter, ConnectionId: r.ConnectionId, WorkspaceId: r.WorkspaceId,
		Kind: r.Kind, RecordId: r.Id, Op: "upsert", OwnerId: ownerID})
	return r
}

// Purge forgets every change up to and including id (a purged log).
func (f *Fake) Purge(upTo int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kept := f.changes[:0]
	for _, c := range f.changes {
		if c.Id > upTo {
			kept = append(kept, c)
		}
	}
	f.changes = kept
	if upTo > f.purged {
		f.purged = upTo
	}
}

// Reset models a database that was wiped: no records, no changes, counter back to zero.
func (f *Fake) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records, f.changes, f.counter, f.purged = map[string]*integrationv1.Record{}, nil, 0, 0
}

// ListChanges implements Integration.
func (f *Fake) ListChanges(_ context.Context, _ string, afterID int64, limit int32) (*integrationv1.ListChangesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Fail != nil {
		if err := f.Fail("ListChanges"); err != nil {
			return nil, err
		}
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	resp := &integrationv1.ListChangesResponse{MaxAvailableId: f.counter, MinAvailableId: f.counter}
	if len(f.changes) > 0 {
		resp.MinAvailableId = f.changes[0].Id
	}
	for _, c := range f.changes {
		if c.Id > afterID && int32(len(resp.Changes)) < limit {
			resp.Changes = append(resp.Changes, proto.Clone(c).(*integrationv1.Change))
		}
	}
	return resp, nil
}

// GetRecords implements Integration.
func (f *Fake) GetRecords(_ context.Context, _ string, ids []string) ([]*integrationv1.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Fail != nil {
		if err := f.Fail("GetRecords"); err != nil {
			return nil, err
		}
	}
	var out []*integrationv1.Record
	for _, id := range ids {
		if r, ok := f.records[id]; ok {
			out = append(out, proto.Clone(r).(*integrationv1.Record))
		}
	}
	return out, nil
}

// All returns every record, for assertions.
func (f *Fake) All() []*integrationv1.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*integrationv1.Record
	for _, r := range f.records {
		out = append(out, proto.Clone(r).(*integrationv1.Record))
	}
	return out
}
