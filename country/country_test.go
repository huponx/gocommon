package country

import (
	"strings"
	"testing"
)

func TestValidAndName(t *testing.T) {
	if !Valid("vn") || !Valid(" US ") || Valid("ZZ") || Valid("") || Valid("VNM") {
		t.Fatal("Valid is wrong")
	}
	if Name("vn") != "Vietnam" || Name("ZZ") != "" {
		t.Fatal("Name is wrong")
	}
}

func TestGuess(t *testing.T) {
	cases := []struct{ cur, tz, want string }{
		{"VND", "Asia/Ho_Chi_Minh", "VN"},
		{"VND", "", "VN"},
		{"", "Asia/Ho_Chi_Minh", "VN"},
		{"USD", "Europe/London", "GB"}, // the zone wins
		{"EUR", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := Guess(c.cur, c.tz); got != c.want {
			t.Errorf("Guess(%q,%q) = %q, want %q", c.cur, c.tz, got, c.want)
		}
	}
	for _, code := range byCurrency {
		if !Valid(code) {
			t.Errorf("currency table has %s, which is not a known country", code)
		}
	}
	for _, code := range byZone {
		if !Valid(code) {
			t.Errorf("zone table has %s, which is not a known country", code)
		}
	}
}

func TestAllISOCodes(t *testing.T) {
	if n := len(Codes()); n != 249 {
		t.Fatalf("%d codes, want the 249 of ISO 3166-1", n)
	}
	for c, n := range names {
		if len(c) != 2 || c != strings.ToUpper(c) || n == "" {
			t.Errorf("bad entry %q: %q", c, n)
		}
	}
	if Name("th") != "Thailand" {
		t.Fatal("Thailand missing")
	}
}
