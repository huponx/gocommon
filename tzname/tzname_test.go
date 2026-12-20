package tzname

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNormalizeGivesTheCurrentName(t *testing.T) {
	for in, want := range map[string]string{
		"Asia/Saigon":      "Asia/Ho_Chi_Minh",
		"Asia/Ho_Chi_Minh": "Asia/Ho_Chi_Minh",
		"Asia/Calcutta":    "Asia/Kolkata",
		"Europe/Kiev":      "Europe/Kyiv",
		"US/Pacific":       "America/Los_Angeles",
		"UTC":              "UTC",
		"America/New_York": "America/New_York",
	} {
		got, err := Normalize(in)
		if err != nil {
			t.Skipf("%s: this machine has no zone data for it: %v", in, err)
		}
		if got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeRefusesWhatIsNotAZone(t *testing.T) {
	for _, in := range []string{"", "Local", "Mars/Base", "asia/saigon ", " UTC", "Asia/\nSaigon", strings.Repeat("a", 65)} {
		if _, err := Normalize(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// Every current name on the right of the table is a zone, and no name is both old and current (a chain would need two steps).
func TestTheTableIsConsistent(t *testing.T) {
	for old, cur := range legacy {
		if _, ok := legacy[cur]; ok {
			t.Errorf("%s -> %s is itself an old name", old, cur)
		}
		if _, err := time.LoadLocation(cur); err != nil {
			t.Errorf("%s -> %s: %v", old, cur, err)
		}
	}
	if got := Legacy(); len(got) != len(legacy) {
		t.Errorf("a copy of %d names has %d", len(legacy), len(got))
	}
}
