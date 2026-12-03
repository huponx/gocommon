package sealer

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func key(t *testing.T, id string) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return id + ":" + base64.StdEncoding.EncodeToString(b)
}

func TestSealOpenRotateAndAAD(t *testing.T) {
	k1, k2 := key(t, "k1"), key(t, "k2")
	old, err := New([]string{k1})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := old.Seal([]byte("hunter2"), "ws|conn")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hunter2")) {
		t.Fatal("plaintext in the sealed data")
	}
	got, err := old.Open(sealed, "ws|conn")
	if err != nil || string(got) != "hunter2" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := old.Open(sealed, "ws|other"); err == nil {
		t.Fatal("a wrong aad must not open")
	}
	// rotation: the new key goes first, the old one still opens and is flagged for reseal
	rot, err := New([]string{k2, k1})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rot.Open(sealed, "ws|conn"); err != nil || string(got) != "hunter2" {
		t.Fatalf("rotated open: %q %v", got, err)
	}
	if !rot.NeedsReseal(sealed) {
		t.Fatal("old key must need reseal")
	}
	re, _ := rot.Seal(got, "ws|conn")
	if rot.NeedsReseal(re) || rot.KeyID() != "k2" {
		t.Fatal("resealed data must use the current key")
	}
	// the key dropped: unknown key
	only2, _ := New([]string{k2})
	if _, err := only2.Open(sealed, "ws|conn"); err == nil {
		t.Fatal("a dropped key must not open")
	}
}

func TestNewRejectsBadKeys(t *testing.T) {
	for _, e := range []string{"", "nokey", "id:", "id:" + base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := New([]string{e}); err == nil {
			t.Fatalf("%q must be rejected", e)
		}
	}
	if _, err := New(nil); err == nil {
		t.Fatal("no keys must be rejected")
	}
}
