package recurrence

import (
	"errors"
	"testing"
	"time"
)

func d(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func anchored(t *testing.T, r Rule, start string) Rule {
	t.Helper()
	a, err := FirstAnchor(r, d(start))
	if err != nil {
		t.Fatal(err)
	}
	r.AnchorOn = a
	return r
}

func dates(t *testing.T, r Rule, n int) []string {
	t.Helper()
	var out []string
	for i := 0; i < n; i++ {
		x, err := Nth(r, i)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, x.Format("2006-01-02"))
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		r    Rule
		ok   bool
	}{
		{"day 1", Rule{Unit: Day, Every: 1}, true},
		{"day 366", Rule{Unit: Day, Every: 366}, true},
		{"day 367", Rule{Unit: Day, Every: 367}, false},
		{"week 520", Rule{Unit: Week, Every: 520, DayOfWeek: 6}, true},
		{"week 521", Rule{Unit: Week, Every: 521}, false},
		{"week dow 7", Rule{Unit: Week, Every: 1, DayOfWeek: 7}, false},
		{"week dow -1", Rule{Unit: Week, Every: 1, DayOfWeek: -1}, false},
		{"month 120", Rule{Unit: Month, Every: 120, DayOfMonth: 1}, true},
		{"month 121", Rule{Unit: Month, Every: 121, DayOfMonth: 1}, false},
		{"month dom 0", Rule{Unit: Month, Every: 1}, false},
		{"month dom 32", Rule{Unit: Month, Every: 1, DayOfMonth: 32}, false},
		{"year 10", Rule{Unit: Year, Every: 10, Month: 3, DayOfMonth: 1}, true},
		{"year 11", Rule{Unit: Year, Every: 11, Month: 3, DayOfMonth: 1}, false},
		{"year month 13", Rule{Unit: Year, Every: 1, Month: 13, DayOfMonth: 1}, false},
		{"year 30 feb", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 30}, false},
		{"year 29 feb", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, true},
		{"year 31 apr", Rule{Unit: Year, Every: 1, Month: 4, DayOfMonth: 31}, false},
		{"every 0", Rule{Unit: Day, Every: 0}, false},
		{"every negative", Rule{Unit: Day, Every: -2}, false},
		{"bad unit", Rule{Unit: "hour", Every: 1}, false},
		{"empty unit", Rule{Every: 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.r.Validate()
			if (err == nil) != tt.ok {
				t.Fatalf("Validate() = %v, want ok=%v", err, tt.ok)
			}
			if err != nil && !errors.Is(err, ErrInvalidRule) {
				t.Errorf("error does not wrap ErrInvalidRule: %v", err)
			}
		})
	}
}

func TestFirstAnchor(t *testing.T) {
	tests := []struct {
		name  string
		r     Rule
		start string
		want  string
	}{
		{"day is start", Rule{Unit: Day, Every: 3}, "2026-03-04", "2026-03-04"},
		{"week same weekday", Rule{Unit: Week, Every: 1, DayOfWeek: 3}, "2026-12-02", "2026-12-02"}, // Wed
		{"week later in week", Rule{Unit: Week, Every: 1, DayOfWeek: 5}, "2026-12-02", "2026-12-04"},
		{"week wraps to next week", Rule{Unit: Week, Every: 2, DayOfWeek: 1}, "2026-12-02", "2026-12-07"},
		{"week sunday", Rule{Unit: Week, Every: 1, DayOfWeek: 0}, "2026-12-02", "2026-12-06"},
		{"month this month", Rule{Unit: Month, Every: 1, DayOfMonth: 15}, "2026-12-02", "2026-12-15"},
		{"month on the day", Rule{Unit: Month, Every: 1, DayOfMonth: 2}, "2026-12-02", "2026-12-02"},
		{"month passed goes next", Rule{Unit: Month, Every: 1, DayOfMonth: 1}, "2026-12-02", "2027-01-01"},
		{"month 31 in 30 day month", Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2026-04-10", "2026-04-30"},
		{"month 31 after April end", Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2026-05-01", "2026-05-31"},
		{"month 30 feb clamp passed", Rule{Unit: Month, Every: 1, DayOfMonth: 30}, "2026-03-01", "2026-03-30"},
		{"month 30 from late Feb", Rule{Unit: Month, Every: 1, DayOfMonth: 30}, "2026-02-10", "2026-02-28"},
		{"month 29 leap Feb", Rule{Unit: Month, Every: 1, DayOfMonth: 29}, "2028-02-10", "2028-02-29"},
		{"month year rollover", Rule{Unit: Month, Every: 1, DayOfMonth: 5}, "2026-12-31", "2027-01-05"},
		{"year ahead", Rule{Unit: Year, Every: 1, Month: 12, DayOfMonth: 25}, "2026-12-02", "2026-12-25"},
		{"year passed", Rule{Unit: Year, Every: 1, Month: 1, DayOfMonth: 25}, "2026-12-02", "2027-01-25"},
		{"year 29 feb common year start", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, "2027-01-10", "2027-02-28"},
		{"year 29 feb after common-year feb", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, "2027-03-01", "2028-02-29"},
		{"ignores clock and zone", Rule{Unit: Day, Every: 1}, "2026-12-02", "2026-12-02"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FirstAnchor(tt.r, d(tt.start))
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(d(tt.want)) {
				t.Errorf("got %s, want %s", got.Format("2006-01-02"), tt.want)
			}
		})
	}
	if _, err := FirstAnchor(Rule{Unit: Day}, d("2026-01-01")); err == nil {
		t.Error("invalid rule must fail")
	}
}

func TestFirstAnchorIgnoresClock(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	start := time.Date(2026, 12, 2, 23, 59, 0, 0, loc)
	got, err := FirstAnchor(Rule{Unit: Day, Every: 1}, start)
	if err != nil || !got.Equal(d("2026-12-02")) {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestNth(t *testing.T) {
	tests := []struct {
		name  string
		r     Rule
		start string
		want  []string
	}{
		{"daily", Rule{Unit: Day, Every: 1}, "2026-02-27", []string{"2026-02-27", "2026-02-28", "2026-03-01", "2026-03-02"}},
		{"every 10 days", Rule{Unit: Day, Every: 10}, "2026-12-25", []string{"2026-12-25", "2027-01-04", "2027-01-14"}},
		{"weekly friday", Rule{Unit: Week, Every: 1, DayOfWeek: 5}, "2026-12-02",
			[]string{"2026-12-04", "2026-12-11", "2026-12-18", "2026-12-25", "2027-01-01"}},
		{"weekly sunday", Rule{Unit: Week, Every: 1, DayOfWeek: 0}, "2026-12-02", []string{"2026-12-06", "2026-12-13"}},
		{"every 2 weeks monday", Rule{Unit: Week, Every: 2, DayOfWeek: 1}, "2026-12-02",
			[]string{"2026-12-07", "2026-12-21", "2027-01-04"}},
		{"every 52 weeks", Rule{Unit: Week, Every: 52, DayOfWeek: 1}, "2026-12-07", []string{"2026-12-07", "2027-12-06"}},
		{"monthly 31 non-leap", Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2026-01-01",
			[]string{"2026-01-31", "2026-02-28", "2026-03-31", "2026-04-30", "2026-05-31", "2026-06-30", "2026-07-31"}},
		{"monthly 31 leap", Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2028-01-01",
			[]string{"2028-01-31", "2028-02-29", "2028-03-31", "2028-04-30", "2028-05-31"}},
		{"monthly 30 across feb", Rule{Unit: Month, Every: 1, DayOfMonth: 30}, "2026-01-01",
			[]string{"2026-01-30", "2026-02-28", "2026-03-30", "2026-04-30", "2026-05-30"}},
		{"monthly 30 leap", Rule{Unit: Month, Every: 1, DayOfMonth: 30}, "2028-01-01",
			[]string{"2028-01-30", "2028-02-29", "2028-03-30"}},
		{"monthly 29 non-leap", Rule{Unit: Month, Every: 1, DayOfMonth: 29}, "2026-01-01",
			[]string{"2026-01-29", "2026-02-28", "2026-03-29"}},
		{"monthly 29 leap", Rule{Unit: Month, Every: 1, DayOfMonth: 29}, "2028-01-01",
			[]string{"2028-01-29", "2028-02-29", "2028-03-29"}},
		{"monthly 15", Rule{Unit: Month, Every: 1, DayOfMonth: 15}, "2026-11-20",
			[]string{"2026-12-15", "2027-01-15", "2027-02-15"}},
		{"quarterly 31", Rule{Unit: Month, Every: 3, DayOfMonth: 31}, "2026-01-01",
			[]string{"2026-01-31", "2026-04-30", "2026-07-31", "2026-10-31", "2027-01-31"}},
		{"quarterly from Nov 30 hits Feb", Rule{Unit: Month, Every: 3, DayOfMonth: 30}, "2026-11-30",
			[]string{"2026-11-30", "2027-02-28", "2027-05-30"}},
		{"every 5 months", Rule{Unit: Month, Every: 5, DayOfMonth: 31}, "2026-10-01",
			[]string{"2026-10-31", "2027-03-31", "2027-08-31", "2028-01-31"}},
		{"yearly", Rule{Unit: Year, Every: 1, Month: 6, DayOfMonth: 15}, "2026-01-01",
			[]string{"2026-06-15", "2027-06-15", "2028-06-15"}},
		{"yearly 29 feb leap anchor", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, "2028-01-01",
			[]string{"2028-02-29", "2029-02-28", "2030-02-28", "2031-02-28", "2032-02-29"}},
		{"yearly 29 feb common anchor", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, "2027-01-01",
			[]string{"2027-02-28", "2028-02-29", "2029-02-28"}},
		{"every 4 years 29 feb", Rule{Unit: Year, Every: 4, Month: 2, DayOfMonth: 29}, "2028-01-01",
			[]string{"2028-02-29", "2032-02-29", "2036-02-29"}},
		{"every 2 years 29 feb", Rule{Unit: Year, Every: 2, Month: 2, DayOfMonth: 29}, "2028-01-01",
			[]string{"2028-02-29", "2030-02-28", "2032-02-29"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := anchored(t, tt.r, tt.start)
			if got := dates(t, r, len(tt.want)); !eq(got, tt.want) {
				t.Errorf("got %v\nwant %v", got, tt.want)
			}
		})
	}
}

// TestNoDrift: occurrence n must not depend on the earlier ones, so a 31st rule is back on the 31st after every short month.
func TestNoDrift(t *testing.T) {
	r := anchored(t, Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2026-01-01")
	for n := 0; n < 240; n++ {
		got, _ := Nth(r, n)
		m := time.Month((int(time.January)-1+n)%12 + 1)
		y := 2026 + n/12
		want := Date(y, m+1, 0) // last day of the month: 31 clamps to it
		if !got.Equal(want) {
			t.Fatalf("n=%d got %s want %s", n, got.Format("2006-01-02"), want.Format("2006-01-02"))
		}
	}
	// the same number computed alone, far from the anchor
	far, _ := Nth(r, 1200)
	if !far.Equal(d("2126-01-31")) {
		t.Errorf("far = %s", far.Format("2006-01-02"))
	}
}

func TestNthErrors(t *testing.T) {
	good := anchored(t, Rule{Unit: Week, Every: 1, DayOfWeek: 1}, "2026-12-02")
	tests := []struct {
		name string
		r    Rule
		n    int
		want error
	}{
		{"no anchor", Rule{Unit: Day, Every: 1}, 0, ErrNoAnchor},
		{"invalid rule", Rule{Unit: Day, Every: 0, AnchorOn: d("2026-01-01")}, 0, ErrInvalidRule},
		{"week anchor wrong weekday", Rule{Unit: Week, Every: 1, DayOfWeek: 1, AnchorOn: d("2026-12-02")}, 0, ErrInvalidRule},
		{"month anchor wrong day", Rule{Unit: Month, Every: 1, DayOfMonth: 10, AnchorOn: d("2026-12-02")}, 0, ErrInvalidRule},
		{"year anchor wrong month", Rule{Unit: Year, Every: 1, Month: 3, DayOfMonth: 2, AnchorOn: d("2026-12-02")}, 0, ErrInvalidRule},
		{"negative n", good, -1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Nth(tt.r, tt.n)
			if err == nil {
				t.Fatal("want error")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("got %v, want %v", err, tt.want)
			}
		})
	}
	// a clamped month anchor is a valid anchor (31 on 30 April)
	r := Rule{Unit: Month, Every: 1, DayOfMonth: 31, AnchorOn: d("2026-04-30")}
	if got, err := Nth(r, 1); err != nil || !got.Equal(d("2026-05-31")) {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestFirstAfter(t *testing.T) {
	tests := []struct {
		name  string
		r     Rule
		start string
		after string
		want  string
		idx   int
	}{
		{"before anchor", Rule{Unit: Day, Every: 1}, "2026-03-10", "2026-01-01", "2026-03-10", 0},
		{"on anchor is not after", Rule{Unit: Day, Every: 1}, "2026-03-10", "2026-03-10", "2026-03-11", 1},
		{"day every 7", Rule{Unit: Day, Every: 7}, "2026-03-10", "2026-03-20", "2026-03-24", 2},
		{"day exactly on occurrence", Rule{Unit: Day, Every: 7}, "2026-03-10", "2026-03-17", "2026-03-24", 2},
		{"week mid", Rule{Unit: Week, Every: 2, DayOfWeek: 1}, "2026-12-02", "2026-12-21", "2027-01-04", 2},
		{"week between", Rule{Unit: Week, Every: 2, DayOfWeek: 1}, "2026-12-02", "2026-12-10", "2026-12-21", 1},
		// the rule change case: monthly on the 10th generated through Feb 10 and changed to the 15th. Pure math: the first
		// occurrence of the new rule strictly after 10 Feb is 15 Feb (the caller may pick another date to pass in).
		{"rule change monthly 15 after Feb 10", Rule{Unit: Month, Every: 1, DayOfMonth: 15}, "2026-01-01", "2026-02-10", "2026-02-15", 1},
		{"rule change monthly 15 after Feb 15", Rule{Unit: Month, Every: 1, DayOfMonth: 15}, "2026-01-01", "2026-02-15", "2026-03-15", 2},
		{"rule change monthly 15 after Feb 16", Rule{Unit: Month, Every: 1, DayOfMonth: 15}, "2026-01-01", "2026-02-16", "2026-03-15", 2},
		{"monthly 10 after its own date", Rule{Unit: Month, Every: 1, DayOfMonth: 10}, "2026-01-01", "2026-02-10", "2026-03-10", 2},
		{"month 31 clamped Feb", Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2026-01-01", "2026-02-27", "2026-02-28", 1},
		{"month 31 after clamped Feb", Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2026-01-01", "2026-02-28", "2026-03-31", 2},
		{"month every 3", Rule{Unit: Month, Every: 3, DayOfMonth: 31}, "2026-01-01", "2026-05-01", "2026-07-31", 2},
		{"month every 3 within period before date", Rule{Unit: Month, Every: 3, DayOfMonth: 10}, "2026-01-01", "2026-04-11", "2026-07-10", 2},
		{"year", Rule{Unit: Year, Every: 1, Month: 6, DayOfMonth: 15}, "2026-01-01", "2026-06-15", "2027-06-15", 1},
		{"year before date in year", Rule{Unit: Year, Every: 1, Month: 6, DayOfMonth: 15}, "2026-01-01", "2027-06-14", "2027-06-15", 1},
		{"year 29 feb clamp", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, "2028-01-01", "2028-02-29", "2029-02-28", 1},
		{"year every 4", Rule{Unit: Year, Every: 4, Month: 2, DayOfMonth: 29}, "2028-01-01", "2029-01-01", "2032-02-29", 1},
		{"ignores end_on", Rule{Unit: Day, Every: 1, EndOn: d("2026-03-11")}, "2026-03-10", "2026-03-20", "2026-03-21", 11},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := anchored(t, tt.r, tt.start)
			got, idx, err := FirstAfter(r, d(tt.after))
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(d(tt.want)) || idx != tt.idx {
				t.Errorf("got %s #%d, want %s #%d", got.Format("2006-01-02"), idx, tt.want, tt.idx)
			}
			// the result is consistent with Nth and nothing earlier is after the date
			if nth, _ := Nth(r, idx); !nth.Equal(got) {
				t.Errorf("Nth(%d) = %s", idx, nth)
			}
			if idx > 0 {
				if prev, _ := Nth(r, idx-1); prev.After(d(tt.after)) {
					t.Errorf("occurrence %d (%s) is already after %s", idx-1, prev, tt.after)
				}
			}
		})
	}
}

// TestFirstAfterBruteForce checks FirstAfter against a scan of Nth for many rules and dates.
func TestFirstAfterBruteForce(t *testing.T) {
	rules := []Rule{
		{Unit: Day, Every: 1}, {Unit: Day, Every: 9}, {Unit: Week, Every: 3, DayOfWeek: 4},
		{Unit: Month, Every: 1, DayOfMonth: 31}, {Unit: Month, Every: 2, DayOfMonth: 30}, {Unit: Month, Every: 7, DayOfMonth: 29},
		{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, {Unit: Year, Every: 3, Month: 12, DayOfMonth: 31},
	}
	for _, base := range rules {
		r := anchored(t, base, "2027-01-01")
		for off := -40; off < 1500; off += 7 {
			date := d("2027-01-01").AddDate(0, 0, off)
			got, idx, err := FirstAfter(r, date)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for {
				x, _ := Nth(r, n)
				if x.After(date) {
					if !x.Equal(got) || n != idx {
						t.Fatalf("%+v after %s: got %s #%d, want %s #%d", base, date.Format("2006-01-02"), got.Format("2006-01-02"), idx, x.Format("2006-01-02"), n)
					}
					break
				}
				n++
			}
		}
	}
}

func TestGenerate(t *testing.T) {
	tests := []struct {
		name    string
		r       Rule
		start   string
		from    string
		through string
		limit   int
		want    []string
		first   int
	}{
		{"both bounds inclusive", Rule{Unit: Day, Every: 1}, "2026-12-01", "2026-12-03", "2026-12-05", 0,
			[]string{"2026-12-03", "2026-12-04", "2026-12-05"}, 2},
		{"from before anchor", Rule{Unit: Day, Every: 1}, "2026-12-05", "2026-12-01", "2026-12-06", 0,
			[]string{"2026-12-05", "2026-12-06"}, 0},
		{"empty window", Rule{Unit: Month, Every: 1, DayOfMonth: 10}, "2026-01-01", "2026-02-11", "2026-03-09", 0, nil, 0},
		{"through before from", Rule{Unit: Day, Every: 1}, "2026-12-01", "2026-12-05", "2026-12-03", 0, nil, 0},
		{"month clamps", Rule{Unit: Month, Every: 1, DayOfMonth: 31}, "2026-01-01", "2026-02-01", "2026-05-31", 0,
			[]string{"2026-02-28", "2026-03-31", "2026-04-30", "2026-05-31"}, 1},
		{"limit", Rule{Unit: Week, Every: 1, DayOfWeek: 1}, "2026-12-01", "2026-12-01", "2027-12-01", 3,
			[]string{"2026-12-07", "2026-12-14", "2026-12-21"}, 0},
		{"end_on included", Rule{Unit: Day, Every: 1, EndOn: d("2026-12-04")}, "2026-12-01", "2026-12-01", "2026-12-31", 0,
			[]string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"}, 0},
		{"end_on between occurrences", Rule{Unit: Week, Every: 1, DayOfWeek: 1, EndOn: d("2026-12-20")}, "2026-12-01", "2026-12-01", "2027-01-31", 0,
			[]string{"2026-12-07", "2026-12-14"}, 0},
		{"end_on before from", Rule{Unit: Day, Every: 1, EndOn: d("2026-12-01")}, "2026-11-01", "2026-12-05", "2026-12-31", 0, nil, 0},
		{"end_on after through", Rule{Unit: Day, Every: 1, EndOn: d("2027-01-01")}, "2026-12-01", "2026-12-01", "2026-12-02", 0,
			[]string{"2026-12-01", "2026-12-02"}, 0},
		{"yearly feb 29", Rule{Unit: Year, Every: 1, Month: 2, DayOfMonth: 29}, "2027-01-01", "2027-01-01", "2029-12-31", 0,
			[]string{"2027-02-28", "2028-02-29", "2029-02-28"}, 0},
		{"quarterly", Rule{Unit: Month, Every: 3, DayOfMonth: 15}, "2026-01-01", "2026-04-15", "2026-12-31", 0,
			[]string{"2026-04-15", "2026-07-15", "2026-10-15"}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := anchored(t, tt.r, tt.start)
			occ, err := Generate(r, d(tt.from), d(tt.through), tt.limit)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, o := range occ {
				got = append(got, o.Date.Format("2006-01-02"))
			}
			if !eq(got, tt.want) {
				t.Fatalf("got %v want %v", got, tt.want)
			}
			if len(occ) > 0 && occ[0].Index != tt.first {
				t.Errorf("first index %d want %d", occ[0].Index, tt.first)
			}
			for _, o := range occ {
				if n, _ := Nth(r, o.Index); !n.Equal(o.Date) {
					t.Errorf("index %d does not match its date", o.Index)
				}
			}
		})
	}
}

func TestGenerateDefaultLimit(t *testing.T) {
	r := anchored(t, Rule{Unit: Day, Every: 1}, "2026-01-01")
	occ, err := Generate(r, d("2026-01-01"), d("2040-01-01"), 0)
	if err != nil || len(occ) != DefaultLimit {
		t.Fatalf("got %d, %v", len(occ), err)
	}
}

func TestGenerateErrors(t *testing.T) {
	if _, err := Generate(Rule{Unit: Day, Every: 1}, d("2026-01-01"), d("2026-02-01"), 0); !errors.Is(err, ErrNoAnchor) {
		t.Errorf("got %v", err)
	}
	if _, _, err := FirstAfter(Rule{Unit: Day, Every: 1}, d("2026-01-01")); !errors.Is(err, ErrNoAnchor) {
		t.Errorf("got %v", err)
	}
}

func TestToday(t *testing.T) {
	utc := func(s string) time.Time {
		x, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	tests := []struct {
		name string
		now  time.Time
		tz   string
		want string
		err  bool
	}{
		{"hcm is ahead", utc("2026-12-02 23:30"), "Asia/Ho_Chi_Minh", "2026-12-03", false},
		{"hcm same day", utc("2026-12-02 16:59"), "Asia/Ho_Chi_Minh", "2026-12-02", false},
		{"hcm boundary", utc("2026-12-02 17:00"), "Asia/Ho_Chi_Minh", "2026-12-03", false},
		{"utc", utc("2026-12-02 23:30"), "UTC", "2026-12-02", false},
		{"la is behind", utc("2026-12-02 03:00"), "America/Los_Angeles", "2026-12-01", false},
		{"year end", utc("2026-12-31 20:00"), "Asia/Tokyo", "2027-01-01", false},
		{"now already in another zone", utc("2026-12-02 23:30").In(time.FixedZone("x", 14*3600)), "UTC", "2026-12-02", false},
		{"bad tz", utc("2026-12-02 00:00"), "Mars/Base", "", true},
		{"empty tz", utc("2026-12-02 00:00"), "", "", true},
		{"local refused", utc("2026-12-02 00:00"), "Local", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Today(tt.now, tt.tz)
			if tt.err {
				if !errors.Is(err, ErrBadTimezone) {
					t.Fatalf("got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(d(tt.want)) || got.Location() != time.UTC {
				t.Errorf("got %v want %s", got, tt.want)
			}
		})
	}
}

func TestPresetsAndCustom(t *testing.T) {
	start := d("2026-12-02") // a Wednesday
	tests := []struct {
		name   string
		p      Preset
		unit   Unit
		every  int
		dow    int
		dom    int
		month  int
		preset Preset
	}{
		{"daily", Daily, Day, 1, 0, 0, 0, Daily},
		{"weekly", Weekly, Week, 1, 3, 0, 0, Weekly},
		{"monthly", Monthly, Month, 1, 0, 2, 0, Monthly},
		{"quarterly", Quarterly, Month, 3, 0, 2, 0, Quarterly},
		{"yearly", Yearly, Year, 1, 0, 2, 12, Yearly},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := tt.p.Rule(start)
			if err != nil {
				t.Fatal(err)
			}
			if r.Unit != tt.unit || r.Every != tt.every || r.DayOfWeek != tt.dow || r.DayOfMonth != tt.dom || r.Month != tt.month || !r.AnchorOn.Equal(start) {
				t.Errorf("got %+v", r)
			}
			if p, ok := PresetOf(r); !ok || p != tt.preset {
				t.Errorf("PresetOf = %q, %v", p, ok)
			}
			if err := r.checkAnchored(); err != nil {
				t.Errorf("preset rule is not anchored: %v", err)
			}
		})
	}
	if _, err := Preset("hourly").Rule(start); !errors.Is(err, ErrInvalidRule) {
		t.Errorf("got %v", err)
	}

	custom := []struct {
		name  string
		unit  Unit
		every int
		start string
		want  []string
		ok    bool
	}{
		{"every 3 days", Day, 3, "2026-12-02", []string{"2026-12-02", "2026-12-05"}, true},
		{"every 2 weeks", Week, 2, "2026-12-02", []string{"2026-12-02", "2026-12-16"}, true},
		{"every 6 months on 31st", Month, 6, "2026-01-31", []string{"2026-01-31", "2026-07-31", "2027-01-31"}, true},
		{"every 2 years on 29 feb", Year, 2, "2028-02-29", []string{"2028-02-29", "2030-02-28", "2032-02-29"}, true},
		{"every 0", Day, 0, "2026-12-02", nil, false},
		{"too many years", Year, 11, "2026-12-02", nil, false},
		{"bad unit", "fortnight", 1, "2026-12-02", nil, false},
	}
	for _, tt := range custom {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Custom(tt.unit, tt.every, d(tt.start))
			if !tt.ok {
				if !errors.Is(err, ErrInvalidRule) {
					t.Fatalf("got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := dates(t, r, len(tt.want)); !eq(got, tt.want) {
				t.Errorf("got %v want %v", got, tt.want)
			}
		})
	}
	if _, ok := PresetOf(Rule{Unit: Month, Every: 2}); ok {
		t.Error("every 2 months is custom")
	}
}
