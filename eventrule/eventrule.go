// Package eventrule expands the recurrence of a calendar event (a birthday, a lesson every Tuesday, a death anniversary
// on the lunar calendar) into civil dates, with no clock and no database.
//
// Dates are time.Time values at 00:00 UTC whose year, month and day are the civil date. The start of an event is always
// its first occurrence, whatever the rule says (as in RFC 5545). Rules:
//
//   - daily:   every Interval days.
//   - weekly:  every Interval weeks, on the weekdays of the mask (the weekday of the start when the mask is empty); a week
//     begins on Monday.
//   - monthly: every Interval months, on the day of the month of the start (clamped to the last day of a short month) or,
//     with SetPos, on the SetPos-th weekday of the month (1 to 4, or -1 for the last) that the start falls on.
//   - yearly:  every Interval years, on the month and day of the start (29 February falls on the 28th in a common year).
//
// With Lunar the day and month of the start are read on the Vietnamese lunar calendar (package lunarvi): monthly is
// every Interval lunar months on the same lunar day, yearly is the same lunar day and month of every Interval-th lunar
// year; each occurrence is the solar date of that day. LeapPolicy and Day30 settle a leap month and a day 30 in a short
// month. The TypeScript twin in web/packages/agenda-engine is checked against the same vectors (testdata/vectors.json).
package eventrule

import (
	"errors"
	"fmt"
	"time"

	"github.com/huponx/gocommon/lunarvi"
)

// Freq is the unit of a rule.
type Freq string

// The units.
const (
	Daily   Freq = "daily"
	Weekly  Freq = "weekly"
	Monthly Freq = "monthly"
	Yearly  Freq = "yearly"
)

// Limits.
const (
	MaxInterval = 999
	MaxCount    = 5000
	maxPeriods  = 30000
)

// Rule is the recurrence of an event. The zero Freq means the event does not repeat.
type Rule struct {
	Freq     Freq
	Interval int // 0 is 1
	// Weekdays is a mask, Sunday is bit 0 and Saturday bit 6 (weekly).
	Weekdays uint8
	// SetPos is 0 for the same day of the month, 1 to 4 or -1 for the n-th (or last) weekday (monthly, solar).
	SetPos int
	// Count is the number of occurrences with the start, 0 for no limit.
	Count int
	// Until is the last date an occurrence may have; the zero time for none.
	Until time.Time

	Lunar      bool
	LeapPolicy lunarvi.LeapPolicy
	Day30      lunarvi.Day30Policy
}

// Validate checks a rule.
func (r Rule) Validate() error {
	switch r.Freq {
	case "", Daily, Weekly, Monthly, Yearly:
	default:
		return fmt.Errorf("freq %q is unknown", r.Freq)
	}
	if r.Interval < 0 || r.Interval > MaxInterval {
		return errors.New("interval is 1 to 999")
	}
	if r.Count < 0 || r.Count > MaxCount {
		return errors.New("count is at most 5000")
	}
	if r.Weekdays >= 1<<7 {
		return errors.New("weekdays is a mask of 7 bits")
	}
	if r.SetPos < -1 || r.SetPos > 4 {
		return errors.New("set_pos is 1 to 4, -1 for the last, 0 for the day of the month")
	}
	if r.Lunar && (r.Freq == Daily || r.Freq == Weekly) {
		return errors.New("a lunar rule is monthly or yearly")
	}
	if r.Lunar && r.SetPos != 0 {
		return errors.New("a lunar rule has no weekday position")
	}
	switch r.LeapPolicy {
	case "", lunarvi.LeapNormal, lunarvi.LeapBoth, lunarvi.LeapOnly:
	default:
		return fmt.Errorf("leap policy %q is unknown", r.LeapPolicy)
	}
	switch r.Day30 {
	case "", lunarvi.Use29, lunarvi.Skip:
	default:
		return fmt.Errorf("day 30 policy %q is unknown", r.Day30)
	}
	return nil
}

func civil(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func daysIn(y int, m time.Month) int { return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day() }

func monday(t time.Time) time.Time {
	back := (int(t.Weekday()) + 6) % 7
	return t.AddDate(0, 0, -back)
}

func addMonths(y, m, n int) (int, time.Month) {
	idx := y*12 + (m - 1) + n
	return idx / 12, time.Month(idx%12 + 1)
}

// nthWeekday is the date of the pos-th weekday of a month (pos 1 to 4, -1 for the last); false when it does not exist.
func nthWeekday(y int, m time.Month, wd time.Weekday, pos int) (time.Time, bool) {
	if pos == -1 {
		last := time.Date(y, m, daysIn(y, m), 0, 0, 0, 0, time.UTC)
		back := (int(last.Weekday()) - int(wd) + 7) % 7
		return last.AddDate(0, 0, -back), true
	}
	first := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	fwd := (int(wd) - int(first.Weekday()) + 7) % 7
	d := first.AddDate(0, 0, fwd+7*(pos-1))
	return d, d.Month() == m
}

// SetPosOf is the position of a date among the same weekdays of its month (1 to 4, or -1 for the fifth, which is read
// as the last: the "last Monday" of a month with five Mondays), for a rule made from an event on that date.
func SetPosOf(d time.Time) int {
	n := (d.Day()-1)/7 + 1
	if n >= 5 || d.Day()+7 > daysIn(d.Year(), d.Month()) {
		if n >= 4 && d.Day()+7 > daysIn(d.Year(), d.Month()) {
			return -1
		}
	}
	return n
}

// Expand lists the occurrences of an event that starts on `start`, between from and to (inclusive), oldest first, at
// most limit of them (0: no limit). The start is the first occurrence.
func Expand(r Rule, start, from, to time.Time, limit int) ([]time.Time, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	start, from, to = civil(start), civil(from), civil(to)
	if to.Before(from) {
		return nil, nil
	}
	end := to
	if !r.Until.IsZero() && civil(r.Until).Before(end) {
		end = civil(r.Until)
	}
	var out []time.Time
	add := func(d time.Time) bool { // false when the walk is over
		if d.After(end) {
			return false
		}
		if !d.Before(from) {
			out = append(out, d)
			if limit > 0 && len(out) >= limit {
				return false
			}
		}
		return true
	}
	counted := 0 // occurrences so far, the start included
	// the start is the first occurrence
	counted++
	if r.Freq == "" || (r.Count > 0 && counted >= r.Count) {
		if start.After(end) {
			return out, nil
		}
		add(start)
		return out, nil
	}
	if start.After(end) {
		return nil, nil
	}
	if !add(start) {
		return out, nil
	}
	iv := r.Interval
	if iv == 0 {
		iv = 1
	}
	n0 := 0
	if r.Count == 0 {
		n0 = r.skip(start, from, iv)
	}
	for n := n0; n < n0+maxPeriods; n++ {
		dates := r.period(start, n, iv)
		stop := false
		for _, d := range dates {
			if !d.After(start) {
				continue
			}
			counted++
			if !add(d) {
				return out, nil
			}
			if r.Count > 0 && counted >= r.Count {
				stop = true
				break
			}
		}
		if stop {
			return out, nil
		}
		if len(dates) > 0 && dates[0].After(end) {
			return out, nil
		}
		if len(dates) == 0 && r.periodStart(start, n, iv).After(end) {
			return out, nil
		}
	}
	return out, nil
}

// skip is a period number from which no period before `from` is missed (one or two periods of margin).
func (r Rule) skip(start, from time.Time, iv int) int {
	if !from.After(start) {
		return 0
	}
	days := int(from.Sub(start).Hours() / 24)
	var n int
	switch r.Freq {
	case Daily:
		n = days / iv
	case Weekly:
		n = days / (7 * iv)
	case Monthly:
		n = days / (31 * iv)
	case Yearly:
		n = days / (366 * iv)
	}
	if n -= 2; n < 0 {
		n = 0
	}
	return n
}

// periodStart is the first day the n-th period can hold, to know when the walk is past the end.
func (r Rule) periodStart(start time.Time, n, iv int) time.Time {
	switch r.Freq {
	case Daily:
		return start.AddDate(0, 0, n*iv)
	case Weekly:
		return monday(start).AddDate(0, 0, 7*iv*n)
	case Monthly:
		y, m := addMonths(start.Year(), int(start.Month()), n*iv)
		return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -31)
	default:
		return time.Date(start.Year()+n*iv, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -400)
	}
}

// period is the occurrences of the n-th period, oldest first (empty when the period has none).
func (r Rule) period(start time.Time, n, iv int) []time.Time {
	if r.Lunar {
		return r.lunarPeriod(start, n, iv)
	}
	switch r.Freq {
	case Daily:
		return []time.Time{start.AddDate(0, 0, n*iv)}
	case Weekly:
		mask := r.Weekdays
		if mask == 0 {
			mask = 1 << uint(start.Weekday())
		}
		w := monday(start).AddDate(0, 0, 7*iv*n)
		var out []time.Time
		for i := 0; i < 7; i++ { // Monday first: Monday is weekday 1, Sunday (0) is the last day of the week
			d := w.AddDate(0, 0, i)
			if mask&(1<<uint(d.Weekday())) != 0 {
				out = append(out, d)
			}
		}
		return out
	case Monthly:
		y, m := addMonths(start.Year(), int(start.Month()), n*iv)
		if r.SetPos != 0 {
			if d, ok := nthWeekday(y, m, start.Weekday(), r.SetPos); ok {
				return []time.Time{d}
			}
			return nil
		}
		day := start.Day()
		if dim := daysIn(y, m); day > dim {
			day = dim
		}
		return []time.Time{time.Date(y, m, day, 0, 0, 0, 0, time.UTC)}
	case Yearly:
		y := start.Year() + n*iv
		day := start.Day()
		if dim := daysIn(y, start.Month()); day > dim {
			day = dim
		}
		return []time.Time{time.Date(y, start.Month(), day, 0, 0, 0, 0, time.UTC)}
	}
	return nil
}

func (r Rule) lunarPeriod(start time.Time, n, iv int) []time.Time {
	l := lunarvi.FromSolar(start.Year(), int(start.Month()), start.Day())
	lp, dp := r.LeapPolicy, r.Day30
	switch r.Freq {
	case Yearly:
		return lunarvi.Occurrences(l.Year+n*iv, l.Month, l.Day, l.Leap, lp, dp)
	case Monthly:
		idx := l.Year*12 + (l.Month - 1) + n*iv
		return lunarvi.Occurrences(idx/12, idx%12+1, l.Day, l.Leap, lp, dp)
	}
	return nil
}
