package billingclient

import (
	"context"
	"errors"
	"testing"
)

func TestFake(t *testing.T) {
	f := NewFake()
	f.Set("w", "u", Owned{SharedBills: 2, SharedTemplates: 1})
	o, err := f.CountOwnedBills(context.Background(), "w", "u")
	if err != nil || o.Total() != 3 {
		t.Fatalf("got %v %v", o, err)
	}
	if o, _ := f.CountOwnedBills(context.Background(), "w", "x"); o.Total() != 0 {
		t.Fatal("unknown member owns nothing")
	}
	f.Err = errors.New("down")
	if _, err := f.CountOwnedBills(context.Background(), "w", "u"); err == nil {
		t.Fatal("want error")
	}
}
