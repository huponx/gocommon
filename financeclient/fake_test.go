package financeclient

import (
	"context"
	"testing"

	"github.com/huponx/gocommon/apperror"
	financev1 "github.com/huponx/protogen/go/finance/v1"
)

func TestFakeFlow(t *testing.T) {
	f := NewFake()
	f.SetAccount(&financev1.Account{Id: "a1", Currency: "VND", CanWrite: true})
	ctx := context.Background()
	req := &financev1.CreateTransactionRequest{WorkspaceId: "w", IdempotencyKey: "k", AccountId: "a1", AmountMinor: 5,
		Source: &financev1.TransactionSource{Type: "BILL_PAYMENT", Id: "p1"}}
	t1, err := f.CreateTransaction(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	t2, _ := f.CreateTransaction(ctx, req)
	if t1.Id != t2.Id || len(f.Transactions()) != 1 {
		t.Fatal("replay must not create a second transaction")
	}
	req2 := &financev1.CreateTransactionRequest{WorkspaceId: "w", IdempotencyKey: "k2", AccountId: "a1", AmountMinor: 5, Source: req.Source}
	if _, err := f.CreateTransaction(ctx, req2); apperror.From(err).Reason != "linked_transaction" {
		t.Fatalf("want linked_transaction, got %v", err)
	}
	f.Void(t1.Id)
	f.Restore(t1.Id)
	ev, _ := f.ListTransactionEvents(ctx, 0, 0)
	if len(ev.Events) != 3 || ev.MinAvailableId != 1 || ev.MaxAvailableId != 3 {
		t.Fatalf("events %v", ev)
	}
	f.Purge(3)
	ev, _ = f.ListTransactionEvents(ctx, 0, 0)
	if len(ev.Events) != 0 || ev.MinAvailableId != 3 || ev.MaxAvailableId != 3 {
		t.Fatalf("after purge %v", ev)
	}
	if !Certain(apperror.NotFound("x")) || Certain(Unavailable()) || Certain(context.DeadlineExceeded) {
		t.Fatal("Certain")
	}
}
