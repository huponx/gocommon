package financeclient

import (
	"context"
	"errors"
	"testing"
)

func TestFakeResetter(t *testing.T) {
	f := NewFakeResetter()
	if err := f.ResetWorkspaceData(context.Background(), "w"); err != nil {
		t.Fatal(err)
	}
	f.Err = errors.New("down")
	if err := f.ResetWorkspaceData(context.Background(), "w2"); err == nil {
		t.Fatal("want error")
	}
	if c := f.Calls(); len(c) != 2 || c[0] != "w" || c[1] != "w2" {
		t.Fatalf("calls %v", c)
	}
}
