package financeclient

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/huponx/gocommon/apperror"
	financev1 "github.com/huponx/protogen/go/finance/v1"
)

// Fake is a Finance for the tests of a service: accounts and categories are Set, transactions are kept in memory with
// the events Finance would write. Fail and Delay inject the slow or broken Finance the saga must survive.
type Fake struct {
	mu         sync.Mutex
	accounts   map[string]*financev1.Account
	categories map[string][]*financev1.Category
	txs        map[string]*financev1.Transaction // by id
	byKey      map[string]string                 // finance idempotency key -> transaction id
	events     []*financev1.TransactionEvent
	counter    int64
	purgedUpTo int64             // events up to this id were purged
	wsOf       map[string]string // transaction id -> workspace

	// Fail, if set, is called with the name of each call (CreateTransaction, GetAccount...) and returns the error to return, or nil.
	Fail func(call string) error
	// Delay, if set, is waited (honouring the context) before each call.
	Delay func(call string) time.Duration
	// Actor is who the events say made a change (the user of Finance); empty by default.
	Actor string
	// AfterCreate, if set, runs after CreateTransaction wrote the transaction and before it answers: it models a
	// Finance that applied the call whose answer was then lost (return an error from it).
	AfterCreate func() error
	calls       map[string]int
}

// NewFake returns an empty fake.
func NewFake() *Fake {
	return &Fake{accounts: map[string]*financev1.Account{}, categories: map[string][]*financev1.Category{}, txs: map[string]*financev1.Transaction{},
		byKey: map[string]string{}, calls: map[string]int{}}
}

var _ Finance = (*Fake)(nil)

// SetAccount registers an account of a workspace.
func (f *Fake) SetAccount(a *financev1.Account) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accounts[a.Id] = a
}

// SetCategories sets the categories of a workspace.
func (f *Fake) SetCategories(workspaceID string, cats ...*financev1.Category) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.categories[workspaceID] = cats
}

// Calls is how many times a call was made.
func (f *Fake) Calls(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[call]
}

func (f *Fake) enter(ctx context.Context, call string) error {
	f.mu.Lock()
	f.calls[call]++
	fail, delay := f.Fail, f.Delay
	f.mu.Unlock()
	if delay != nil {
		if d := delay(call); d > 0 {
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	if fail != nil {
		return fail(call)
	}
	return ctx.Err()
}

// GetAccount implements Finance.
func (f *Fake) GetAccount(ctx context.Context, workspaceID, accountID string) (*financev1.Account, error) {
	if err := f.enter(ctx, "GetAccount"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.accounts[accountID]
	if !ok {
		return nil, apperror.NotFound("account")
	}
	return a, nil
}

// ListCategories implements Finance.
func (f *Fake) ListCategories(ctx context.Context, workspaceID string, includeArchived bool) ([]*financev1.Category, error) {
	if err := f.enter(ctx, "ListCategories"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*financev1.Category
	for _, c := range f.categories[workspaceID] {
		if includeArchived || !c.Archived {
			out = append(out, c)
		}
	}
	return out, nil
}

func snapshot(t *financev1.Transaction, active bool) *financev1.TransactionSnapshot {
	return &financev1.TransactionSnapshot{TransactionId: t.Id, AccountId: t.AccountId, Type: t.Type, AmountMinor: t.AmountMinor, Currency: t.Currency,
		OccurredOn: t.OccurredOn, Active: active}
}

func (f *Fake) event(kind financev1.TransactionEventKind, t *financev1.Transaction, active bool) {
	f.counter++
	s := snapshot(t, active)
	s.WorkspaceId = f.wsOf[t.Id]
	s.ActorId = f.Actor
	f.events = append(f.events, &financev1.TransactionEvent{Id: f.counter, Kind: kind, Source: t.Source, Snapshot: s})
}

// CreateTransaction implements Finance. It is idempotent by IdempotencyKey, refuses a second active transaction for the
// source and an account that is missing, in another currency or not writable.
func (f *Fake) CreateTransaction(ctx context.Context, req *financev1.CreateTransactionRequest) (*financev1.Transaction, error) {
	if err := f.enter(ctx, "CreateTransaction"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	if id, ok := f.byKey[req.WorkspaceId+"/"+req.IdempotencyKey]; ok {
		t := f.txs[id]
		f.mu.Unlock()
		return t, nil
	}
	acc, ok := f.accounts[req.AccountId]
	switch {
	case !ok:
		f.mu.Unlock()
		return nil, apperror.NotFound("account")
	case !acc.CanWrite || acc.Archived:
		f.mu.Unlock()
		return nil, apperror.PermissionDenied("the account is not writable").WithReason("account_not_writable")
	}
	if src := req.Source; src != nil {
		for _, t := range f.txs {
			if t.Source != nil && t.Source.Id == src.Id && t.Source.Type == src.Type && !t.Voided {
				f.mu.Unlock()
				return nil, apperror.FailedPrecondition("another active transaction stands for the source").WithReason("linked_transaction")
			}
		}
	}
	t := &financev1.Transaction{Id: uuid.NewString(), Type: req.Type, AmountMinor: req.AmountMinor, Currency: acc.Currency, OccurredOn: req.OccurredOn,
		AccountId: req.AccountId, Note: req.Note, Splits: req.Splits, Source: req.Source, Version: 1}
	f.txs[t.Id] = t
	f.byKey[req.WorkspaceId+"/"+req.IdempotencyKey] = t.Id
	if f.wsOf == nil {
		f.wsOf = map[string]string{}
	}
	f.wsOf[t.Id] = req.WorkspaceId
	if req.Source != nil {
		f.event(financev1.TransactionEventKind_TRANSACTION_EVENT_KIND_CREATED, t, true)
	}
	after := f.AfterCreate
	f.mu.Unlock()
	if after != nil {
		if err := after(); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// DeleteTransaction implements Finance (voids; idempotent by state).
func (f *Fake) DeleteTransaction(ctx context.Context, workspaceID, transactionID string) (*financev1.Transaction, error) {
	if err := f.enter(ctx, "DeleteTransaction"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.txs[transactionID]
	if !ok {
		return nil, apperror.NotFound("transaction")
	}
	if !t.Voided {
		t.Voided = true
		if t.Source != nil {
			f.event(financev1.TransactionEventKind_TRANSACTION_EVENT_KIND_VOIDED, t, false)
		}
	}
	return t, nil
}

// Void voids a transaction as a user does in Finance (test helper; same as DeleteTransaction without the call count).
func (f *Fake) Void(transactionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.txs[transactionID]; ok && !t.Voided {
		t.Voided = true
		if t.Source != nil {
			f.event(financev1.TransactionEventKind_TRANSACTION_EVENT_KIND_VOIDED, t, false)
		}
	}
}

// Restore undoes the void of a transaction (test helper).
func (f *Fake) Restore(transactionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.txs[transactionID]; ok && t.Voided {
		t.Voided = false
		if t.Source != nil {
			f.event(financev1.TransactionEventKind_TRANSACTION_EVENT_KIND_RESTORED, t, true)
		}
	}
}

// Mutate changes a transaction behind the back of the service (test helper: an amount or account changed, as a bug or
// an administrator would), without an event.
func (f *Fake) Mutate(transactionID string, fn func(*financev1.Transaction)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.txs[transactionID]; ok {
		fn(t)
	}
}

// Remove deletes a transaction as if it never existed (test helper: a restored database).
func (f *Fake) Remove(transactionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.txs, transactionID)
}

// Purge drops the events up to an id, as the retention of Finance does (test helper).
func (f *Fake) Purge(upTo int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var keep []*financev1.TransactionEvent
	for _, e := range f.events {
		if e.Id > upTo {
			keep = append(keep, e)
		}
	}
	f.events = keep
	if upTo > f.purgedUpTo {
		f.purgedUpTo = upTo
	}
}

// ResetEvents empties the events and the counter, as a restored Finance database would (test helper).
func (f *Fake) ResetEvents() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events, f.counter, f.purgedUpTo = nil, 0, 0
}

// Transaction returns a transaction by id (test helper).
func (f *Fake) Transaction(id string) *financev1.Transaction {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.txs[id]
}

// Transactions returns every transaction, oldest first by id order of creation is not kept: sorted by id (test helper).
func (f *Fake) Transactions() []*financev1.Transaction {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*financev1.Transaction, 0, len(f.txs))
	for _, t := range f.txs {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Id < out[j].Id })
	return out
}

// ListTransactionEvents implements Finance.
func (f *Fake) ListTransactionEvents(ctx context.Context, afterID int64, limit int32) (*financev1.ListTransactionEventsResponse, error) {
	if err := f.enter(ctx, "ListTransactionEvents"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if limit <= 0 {
		limit = 200
	}
	resp := &financev1.ListTransactionEventsResponse{MinAvailableId: f.counter, MaxAvailableId: f.counter}
	if len(f.events) > 0 {
		resp.MinAvailableId = f.events[0].Id
	}
	for _, e := range f.events {
		if e.Id > afterID && int32(len(resp.Events)) < limit {
			resp.Events = append(resp.Events, e)
		}
	}
	return resp, nil
}

// ListTransactionsBySource implements Finance.
func (f *Fake) ListTransactionsBySource(ctx context.Context, sourceType string, sourceIDs []string) ([]*financev1.SourceTransaction, error) {
	if err := f.enter(ctx, "ListTransactionsBySource"); err != nil {
		return nil, err
	}
	if len(sourceIDs) > 100 {
		return nil, apperror.InvalidArgument("at most 100 sources")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	want := map[string]bool{}
	for _, id := range sourceIDs {
		want[id] = true
	}
	best := map[string]*financev1.Transaction{}
	for _, t := range f.txs {
		if t.Source == nil || t.Source.Type != sourceType || !want[t.Source.Id] {
			continue
		}
		if cur, ok := best[t.Source.Id]; !ok || (cur.Voided && !t.Voided) {
			best[t.Source.Id] = t
		}
	}
	var out []*financev1.SourceTransaction
	for sid, t := range best {
		s := snapshot(t, !t.Voided)
		s.WorkspaceId = f.wsOf[t.Id]
		out = append(out, &financev1.SourceTransaction{Source: &financev1.TransactionSource{Type: sourceType, Id: sid}, Snapshot: s})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source.Id < out[j].Source.Id })
	return out, nil
}

// Unavailable is an error of a Finance that cannot be reached (outcome unknown).
func Unavailable() error { return apperror.Unavailable("finance is unavailable") }
