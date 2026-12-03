package businessday

import (
	"testing"
	"time"
)

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func set(days ...time.Time) map[Day]struct{} {
	m := map[Day]struct{}{}
	for _, d := range days {
		m[DayOf(d)] = struct{}{}
	}
	return m
}

func TestNext(t *testing.T) {
	// 2026-05-01 is a Friday: a holiday that joins the weekend. 2026-05-09 is a Saturday worked to make up for it.
	c := Calendar{Holidays: set(date(2026, 5, 1)), Workdays: set(date(2026, 5, 9))}
	cases := []struct {
		name     string
		cal      Calendar
		in, want time.Time
	}{
		{"weekday stays", c, date(2026, 4, 29), date(2026, 4, 29)},
		{"saturday goes to monday", c, date(2026, 4, 25), date(2026, 4, 27)},
		{"sunday goes to monday", c, date(2026, 4, 26), date(2026, 4, 27)},
		{"holiday joined to the weekend", c, date(2026, 5, 1), date(2026, 5, 4)},
		{"make-up saturday is a working day", c, date(2026, 5, 9), date(2026, 5, 9)},
		{"time of day is dropped", c, time.Date(2026, 4, 25, 23, 59, 0, 0, time.UTC), date(2026, 4, 27)},
		{"friday-saturday weekend", Calendar{WeekendDays: FridaySaturday}, date(2026, 4, 24), date(2026, 4, 26)},
		{"holiday on a workday that is also listed as workday", Calendar{Holidays: set(date(2026, 4, 29)), Workdays: set(date(2026, 4, 29))}, date(2026, 4, 29), date(2026, 4, 29)},
		{"across the year end", Calendar{Holidays: set(date(2026, 12, 31), date(2027, 1, 1))}, date(2026, 12, 31), date(2027, 1, 4)},
	}
	for _, tc := range cases {
		if got := tc.cal.Next(tc.in); !got.Equal(tc.want) {
			t.Errorf("%s: Next(%s) = %s, want %s", tc.name, tc.in.Format("2006-01-02"), got.Format("2006-01-02"), tc.want.Format("2006-01-02"))
		}
	}
}

func TestNextBrokenCalendarTerminates(t *testing.T) {
	c := Calendar{WeekendDays: 0x7f} // every day of the week is a day off
	in := date(2026, 4, 25)
	if got := c.Next(in); !got.Equal(in) {
		t.Fatalf("Next on a calendar without working days = %s, want the input", got)
	}
}

func TestNonWorking(t *testing.T) {
	c := Calendar{Holidays: set(date(2026, 5, 1))}
	got := c.NonWorking(date(2026, 4, 30), date(2026, 5, 4))
	want := []time.Time{date(2026, 5, 1), date(2026, 5, 2), date(2026, 5, 3)}
	if len(got) != len(want) {
		t.Fatalf("NonWorking = %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Fatalf("NonWorking[%d] = %s, want %s", i, got[i], want[i])
		}
	}
	if n := len(c.NonWorking(date(2026, 5, 5), date(2026, 5, 4))); n != 0 {
		t.Fatalf("an empty range lists %d days", n)
	}
}

func TestShift(t *testing.T) {
	c := Calendar{}
	if c.Shift(false) != nil {
		t.Fatal("Shift(false) must be nil")
	}
	if got := c.Shift(true)(date(2026, 4, 25)); !got.Equal(date(2026, 4, 27)) {
		t.Fatalf("Shift(true) = %s", got)
	}
}

func TestFromNonWorking(t *testing.T) {
	// the list has the weekend of 25-26 April and the Friday holiday, but not the make-up Saturday of 9 May
	c := FromNonWorking([]time.Time{date(2026, 4, 25), date(2026, 4, 26), date(2026, 5, 1), date(2026, 5, 2), date(2026, 5, 3)})
	for in, out := range map[time.Time]time.Time{
		date(2026, 4, 25): date(2026, 4, 27), date(2026, 5, 1): date(2026, 5, 4), date(2026, 5, 9): date(2026, 5, 9), date(2026, 4, 29): date(2026, 4, 29),
	} {
		if got := c.Next(in); !got.Equal(out) {
			t.Errorf("Next(%s) = %s, want %s", in.Format("2006-01-02"), got.Format("2006-01-02"), out.Format("2006-01-02"))
		}
	}
}
