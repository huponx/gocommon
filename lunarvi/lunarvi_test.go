package lunarvi

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// The first day of the lunar year (Tet) of Vietnam, from published calendars.
var tet = map[int]string{
	1990: "1990-01-27", 2000: "2000-02-05", 2010: "2010-02-14", 2014: "2014-01-31", 2015: "2015-02-19",
	2016: "2016-02-08", 2017: "2017-01-28", 2018: "2018-02-16", 2019: "2019-02-05", 2020: "2020-01-25",
	2021: "2021-02-12", 2022: "2022-02-01", 2023: "2023-01-22", 2024: "2024-02-10", 2025: "2025-01-29",
	2026: "2026-02-17", 2027: "2027-02-06", 2028: "2028-01-26", 2029: "2029-02-13",
}

// Leap months (thang nhuan) of the Vietnamese calendar.
var leapMonths = map[int]int{2001: 4, 2004: 2, 2006: 7, 2009: 5, 2012: 4, 2014: 9, 2017: 6, 2020: 4, 2023: 2, 2025: 6, 2028: 5, 2031: 3, 2033: 11}

func day(y, m, d int) time.Time { return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC) }

func TestTet(t *testing.T) {
	for y, want := range tet {
		sy, sm, sd, ok := ToSolar(Date{Day: 1, Month: 1, Year: y})
		if !ok {
			t.Fatalf("%d: no date", y)
		}
		if got := day(sy, sm, sd).Format("2006-01-02"); got != want {
			t.Errorf("Tet %d = %s, want %s", y, got, want)
		}
		l := FromSolar(sy, sm, sd)
		if l != (Date{Day: 1, Month: 1, Year: y}) {
			t.Errorf("%s converts back to %v", want, l)
		}
	}
}

func TestLeapMonths(t *testing.T) {
	for y := 2000; y <= 2035; y++ {
		if got := LeapMonth(y); got != leapMonths[y] {
			t.Errorf("leap month of %d = %d, want %d", y, got, leapMonths[y])
		}
	}
}

func TestKnownDays(t *testing.T) {
	cases := []struct {
		y, m, d int
		want    Date
	}{
		{2024, 4, 18, Date{Day: 10, Month: 3, Year: 2024}}, // Hung Kings
		{2023, 9, 29, Date{Day: 15, Month: 8, Year: 2023}}, // Mid-Autumn
		{2023, 2, 20, Date{Day: 1, Month: 2, Year: 2023}},
		{2023, 4, 20, Date{Day: 1, Month: 3, Year: 2023}}, // after the leap month 2
		{2000, 1, 1, Date{Day: 25, Month: 11, Year: 1999}},
		{2026, 2, 17, Date{Day: 1, Month: 1, Year: 2026}},
	}
	for _, c := range cases {
		if got := FromSolar(c.y, c.m, c.d); got != c.want {
			t.Errorf("%d-%02d-%02d = %v, want %v", c.y, c.m, c.d, got, c.want)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	d := day(1901, 2, 19)
	end := day(2199, 12, 31)
	for ; !d.After(end); d = d.AddDate(0, 0, 1) {
		l := FromSolar(d.Year(), int(d.Month()), d.Day())
		y, m, dd, ok := ToSolar(l)
		if !ok || !day(y, m, dd).Equal(d) {
			t.Fatalf("%s -> %v -> %d-%d-%d ok=%v", d.Format("2006-01-02"), l, y, m, dd, ok)
		}
	}
}

func TestMonthLengths(t *testing.T) {
	for y := 1950; y <= 2100; y++ {
		total := 0
		for m := 1; m <= 12; m++ {
			n := DaysInMonth(y, m, false)
			if n != 29 && n != 30 {
				t.Fatalf("%d/%d has %d days", y, m, n)
			}
			total += n
			if lm := LeapMonth(y); lm == m {
				l := DaysInMonth(y, m, true)
				if l != 29 && l != 30 {
					t.Fatalf("leap %d/%d has %d days", y, m, l)
				}
				total += l
			}
		}
		if (total < 353 || total > 356) && (total < 383 || total > 386) {
			t.Errorf("lunar year %d has %d days", y, total)
		}
	}
	if DaysInMonth(2024, 5, true) != 0 {
		t.Error("2024 has no leap month 5")
	}
}

func TestOccurrencesPolicies(t *testing.T) {
	// 2025 has a leap month 6
	if got := Occurrences(2025, 6, 10, true, LeapNormal, Use29); len(got) != 1 {
		t.Fatalf("normal: %v", got)
	}
	both := Occurrences(2025, 6, 10, true, LeapBoth, Use29)
	if len(both) != 2 || !both[0].Before(both[1]) {
		t.Fatalf("both: %v", both)
	}
	if got := Occurrences(2025, 6, 10, true, LeapOnly, Use29); len(got) != 1 || !got[0].Equal(both[1]) {
		t.Fatalf("only leap: %v", got)
	}
	// a year without that leap month: only_leap has nothing, both has the normal one
	if got := Occurrences(2024, 6, 10, true, LeapOnly, Use29); len(got) != 0 {
		t.Fatalf("only leap 2024: %v", got)
	}
	if got := Occurrences(2024, 6, 10, true, LeapBoth, Use29); len(got) != 1 {
		t.Fatalf("both 2024: %v", got)
	}
	// an event that started in a normal month never moves to a leap month
	if got := Occurrences(2025, 6, 10, false, LeapBoth, Use29); len(got) != 1 {
		t.Fatalf("normal start: %v", got)
	}
	// day 30 of a 29 day month
	for y := 2000; y < 2100; y++ {
		for m := 1; m <= 12; m++ {
			if DaysInMonth(y, m, false) == 29 {
				if got := Occurrences(y, m, 30, false, LeapNormal, Use29); len(got) != 1 {
					t.Fatalf("use_29 %d/%d: %v", y, m, got)
				}
				if got := Occurrences(y, m, 30, false, LeapNormal, Skip); len(got) != 0 {
					t.Fatalf("skip %d/%d: %v", y, m, got)
				}
				return
			}
		}
	}
}

// vectors.json is shared with the TypeScript twin (web/packages/agenda-engine): the same file, the same expectations.
type vectors struct {
	Solar [][]int `json:"solar"` // y, m, d, lunar day, lunar month, lunar year, leap
	Leap  [][]int `json:"leap"`  // lunar year, leap month
}

func TestSharedVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Skip("no vectors yet: run UPDATE_VECTORS=1 go test ./lunarvi")
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	for _, r := range v.Solar {
		got := FromSolar(r[0], r[1], r[2])
		want := Date{Day: r[3], Month: r[4], Year: r[5], Leap: r[6] == 1}
		if got != want {
			t.Errorf("%d-%d-%d = %v, want %v", r[0], r[1], r[2], got, want)
		}
	}
	for _, r := range v.Leap {
		if got := LeapMonth(r[0]); got != r[1] {
			t.Errorf("leap month of %d = %d, want %d", r[0], got, r[1])
		}
	}
}

func TestWriteVectors(t *testing.T) {
	if os.Getenv("UPDATE_VECTORS") == "" {
		t.Skip()
	}
	var v vectors
	for y := 1950; y <= 2100; y++ {
		for _, md := range [][2]int{{1, 1}, {2, 10}, {3, 31}, {5, 15}, {7, 20}, {9, 2}, {10, 31}, {12, 31}} {
			l := FromSolar(y, md[0], md[1])
			leap := 0
			if l.Leap {
				leap = 1
			}
			v.Solar = append(v.Solar, []int{y, md[0], md[1], l.Day, l.Month, l.Year, leap})
		}
		v.Leap = append(v.Leap, []int{y, LeapMonth(y)})
	}
	raw, _ := json.Marshal(v)
	if err := os.WriteFile("testdata/vectors.json", raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
