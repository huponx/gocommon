// Package recurrence is the date math of recurring things (a bill every month, a transfer every two weeks) on civil
// calendar dates, with no clock and no database.
//
// Dates are time.Time values at 00:00 UTC whose year, month and day are the civil date; every function normalizes its
// inputs that way (the clock fields and the zone of a time.Time are ignored, never converted) and returns values in that
// form. Today turns an instant into the civil date of a time zone.
//
// The one rule of the package is that occurrences are anchored and never drift: occurrence n is a pure function of
// (rule, n) and is never computed from occurrence n-1. A monthly rule on the 31st gives 31 Jan, 28 Feb, 31 Mar, 30 Apr,
// 31 May: February clamps, and March is back on the 31st instead of staying on the 28th.
//
//   - day:   anchor + every*n days.
//   - week:  anchor + 7*every*n days; the anchor is the first date >= the start whose weekday is DayOfWeek.
//   - month: occurrence n is in the month of the anchor + every*n, on day min(DayOfMonth, days in that month). Quarterly
//     is month with every = 3.
//   - year:  occurrence n is in the year of the anchor + every*n, on Month and min(DayOfMonth, days in that month), so 29
//     February falls on 28 February in a common year.
//
// Changing a rule is a decision of the caller (it may start the new rule after the last date it generated, or from
// today): FirstAfter computes the first occurrence of the new rule after a date, and the caller stores it as the new
// AnchorOn.
package recurrence

import (
	"errors"
	"fmt"
	"time"
)

// Unit is the unit of the interval of a rule.
type Unit string

// The units of a rule.
const (
	Day   Unit = "day"
	Week  Unit = "week"
	Month Unit = "month"
	Year  Unit = "year"
)

// Largest Every of each unit: more than a year of days, ten years of weeks, ten of months, ten of years.
const (
	MaxEveryDays   = 366
	MaxEveryWeeks  = 520
	MaxEveryMonths = 120
	MaxEveryYears  = 10
)

// DefaultLimit is how many occurrences Generate returns when it is given no limit.
const DefaultLimit = 1000

// Errors of the package. They wrap into the ones Validate and the helpers return, so use errors.Is.
var (
	ErrInvalidRule = errors.New("invalid recurrence rule")
	ErrNoAnchor    = errors.New("recurrence rule has no anchor")
	ErrBadTimezone = errors.New("unknown time zone")
)

// Rule is a recurrence. Which fields count depends on Unit: DayOfWeek for week, DayOfMonth for month and year, Month
// for year. A rule is stored as its fields, so the anchor is part of it.
type Rule struct {
	Unit Unit
	// Every is the interval in Units, at least 1.
	Every int
	// DayOfWeek is 0 (Sunday) to 6; week only.
	DayOfWeek int
	// DayOfMonth is 1 to 31; month and year. 31 means the end of the month.
	DayOfMonth int
	// Month is 1 to 12; year only.
	Month int
	// AnchorOn is the date of occurrence 0. Set it from FirstAnchor; every Nth/FirstAfter/Generate needs it.
	AnchorOn time.Time
	// EndOn, when not zero, is the last date an occurrence may fall on (inclusive).
	EndOn time.Time
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidRule, fmt.Sprintf(format, a...))
}

// Validate checks the shape of the rule (unit, interval limits and the fields its unit uses). It does not need the
// anchor; the helpers that do check it themselves.
func (r Rule) Validate() error {
	var max int
	switch r.Unit {
	case Day:
		max = MaxEveryDays
	case Week:
		max = MaxEveryWeeks
	case Month:
		max = MaxEveryMonths
	case Year:
		max = MaxEveryYears
	default:
		return invalid("unit %q is not day, week, month or year", r.Unit)
	}
	if r.Every < 1 || r.Every > max {
		return invalid("every must be 1 to %d for a %s rule, got %d", max, r.Unit, r.Every)
	}
	switch r.Unit {
	case Week:
		if r.DayOfWeek < 0 || r.DayOfWeek > 6 {
			return invalid("day_of_week must be 0 to 6, got %d", r.DayOfWeek)
		}
	case Month:
		if r.DayOfMonth < 1 || r.DayOfMonth > 31 {
			return invalid("day_of_month must be 1 to 31, got %d", r.DayOfMonth)
		}
	case Year:
		if r.Month < 1 || r.Month > 12 {
			return invalid("month must be 1 to 12, got %d", r.Month)
		}
		if r.DayOfMonth < 1 || r.DayOfMonth > maxDay(r.Month) {
			return invalid("day_of_month %d does not exist in month %d", r.DayOfMonth, r.Month)
		}
	}
	return nil
}

// maxDay is the most days a month can have (February counts its leap 29).
func maxDay(month int) int {
	switch time.Month(month) {
	case time.February:
		return 29
	case time.April, time.June, time.September, time.November:
		return 30
	}
	return 31
}

// Date returns the civil date y-m-d (m and d may overflow, as in time.Date).
func Date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// Civil drops the clock and the zone of t, keeping its own year, month and day.
func Civil(t time.Time) time.Time {
	y, m, d := t.Date()
	return Date(y, m, d)
}

// Today is the civil date at the instant now in the IANA time zone tz: 23:30 UTC on 2 December is already 3 December in
// Asia/Ho_Chi_Minh. An empty or unknown zone is an error (never silently UTC, and "Local" is refused because it
// depends on the machine).
func Today(now time.Time, tz string) (time.Time, error) {
	if tz == "" || tz == "Local" {
		return time.Time{}, fmt.Errorf("%w: %q", ErrBadTimezone, tz)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %q", ErrBadTimezone, tz)
	}
	return Civil(now.In(loc)), nil
}

func daysIn(y int, m time.Month) int { return Date(y, m+1, 0).Day() }

// inMonth is the date of the month (y, m) a day-of-month rule falls on: the day, or the last day of a shorter month.
func inMonth(y int, m time.Month, dom int) time.Time {
	if n := daysIn(y, m); dom > n {
		dom = n
	}
	return Date(y, m, dom)
}

// monthIndex counts months from year 0 so month arithmetic is one addition.
func monthIndex(t time.Time) int { return t.Year()*12 + int(t.Month()) - 1 }

func fromMonthIndex(i, dom int) time.Time { return inMonth(i/12, time.Month(i%12+1), dom) }

// FirstAnchor is the first date >= start that the rule can start on: start itself for a day rule, the first date with
// DayOfWeek for a week rule, the first occurrence date for a month rule (this month's day, or next month's when it has
// passed) and the same for a year rule. The caller stores it as AnchorOn.
func FirstAnchor(r Rule, start time.Time) (time.Time, error) {
	if err := r.Validate(); err != nil {
		return time.Time{}, err
	}
	s := Civil(start)
	switch r.Unit {
	case Day:
		return s, nil
	case Week:
		return s.AddDate(0, 0, (r.DayOfWeek-int(s.Weekday())+7)%7), nil
	case Month:
		if c := inMonth(s.Year(), s.Month(), r.DayOfMonth); !c.Before(s) {
			return c, nil
		}
		return fromMonthIndex(monthIndex(s)+1, r.DayOfMonth), nil
	default: // Year
		if c := inMonth(s.Year(), time.Month(r.Month), r.DayOfMonth); !c.Before(s) {
			return c, nil
		}
		return inMonth(s.Year()+1, time.Month(r.Month), r.DayOfMonth), nil
	}
}

// checkAnchored validates the rule and that its anchor is a date the rule can produce.
func (r Rule) checkAnchored() error {
	if err := r.Validate(); err != nil {
		return err
	}
	if r.AnchorOn.IsZero() {
		return ErrNoAnchor
	}
	a := Civil(r.AnchorOn)
	var ok bool
	switch r.Unit {
	case Day:
		ok = true
	case Week:
		ok = int(a.Weekday()) == r.DayOfWeek
	case Month:
		ok = a.Equal(inMonth(a.Year(), a.Month(), r.DayOfMonth))
	default:
		ok = int(a.Month()) == r.Month && a.Equal(inMonth(a.Year(), a.Month(), r.DayOfMonth))
	}
	if !ok {
		return invalid("anchor %s is not a date of the rule", a.Format("2006-01-02"))
	}
	return nil
}

// Nth is occurrence n (0 is the anchor) of the rule. It ignores EndOn: the end bounds a series, not a position.
func Nth(r Rule, n int) (time.Time, error) {
	if err := r.checkAnchored(); err != nil {
		return time.Time{}, err
	}
	if n < 0 {
		return time.Time{}, fmt.Errorf("occurrence index %d is negative", n)
	}
	return r.nth(n), nil
}

// nth assumes a checked rule and n >= 0.
func (r Rule) nth(n int) time.Time {
	a := Civil(r.AnchorOn)
	switch r.Unit {
	case Day:
		return a.AddDate(0, 0, r.Every*n)
	case Week:
		return a.AddDate(0, 0, 7*r.Every*n)
	case Month:
		return fromMonthIndex(monthIndex(a)+r.Every*n, r.DayOfMonth)
	default:
		return inMonth(a.Year()+r.Every*n, time.Month(r.Month), r.DayOfMonth)
	}
}

// firstIndexAfter is the index of the first occurrence strictly after d (d is a civil date), for a checked rule.
func (r Rule) firstIndexAfter(d time.Time) int {
	a := Civil(r.AnchorOn)
	if d.Before(a) {
		return 0
	}
	var n int
	switch r.Unit {
	case Day:
		n = int(d.Sub(a)/(24*time.Hour)) / r.Every
	case Week:
		n = int(d.Sub(a)/(24*time.Hour)) / (7 * r.Every)
	case Month:
		n = (monthIndex(d) - monthIndex(a)) / r.Every
	default:
		n = (d.Year() - a.Year()) / r.Every
	}
	// n is the last index that can be on or before d, so at most one step is left (month and year: the clamped day of
	// the same period may still be on or before d).
	for !r.nth(n).After(d) {
		n++
	}
	return n
}

// FirstAfter returns the first occurrence of the rule strictly after date, and its index in the rule. It is the pure
// math behind "the rule changed, continue after what was already generated": for a monthly rule on the 15th and a
// date of 10 February it returns 15 February. Whether that is the right place to continue (versus the day after the
// last generated date, or today) is the caller's decision; to start a changed rule from there the caller builds the
// new rule, takes FirstAnchor(newRule, date + 1 day) and stores it as AnchorOn. EndOn is ignored, so the result may
// be past it.
func FirstAfter(r Rule, date time.Time) (time.Time, int, error) {
	if err := r.checkAnchored(); err != nil {
		return time.Time{}, 0, err
	}
	n := r.firstIndexAfter(Civil(date))
	return r.nth(n), n, nil
}

// Occurrence is a date of a rule with its index.
type Occurrence struct {
	Index int
	Date  time.Time
}

// Generate returns the occurrences in [from, through], both inclusive, and on or before EndOn when the rule has one (an
// occurrence exactly on EndOn is included, a later one is not). At most limit are returned (DefaultLimit when limit <=
// 0), earliest first; a caller that gets exactly limit continues from the last date plus one day.
func Generate(r Rule, from, through time.Time, limit int) ([]Occurrence, error) {
	if err := r.checkAnchored(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	from, through = Civil(from), Civil(through)
	if !r.EndOn.IsZero() && Civil(r.EndOn).Before(through) {
		through = Civil(r.EndOn)
	}
	var out []Occurrence
	for n := r.firstIndexAfter(from.AddDate(0, 0, -1)); len(out) < limit; n++ {
		d := r.nth(n)
		if d.After(through) {
			break
		}
		out = append(out, Occurrence{Index: n, Date: d})
	}
	return out, nil
}

// Preset is a named common rule.
type Preset string

// The presets. Anything else is a custom (unit, every).
const (
	Daily     Preset = "daily"
	Weekly    Preset = "weekly"
	Monthly   Preset = "monthly"
	Quarterly Preset = "quarterly"
	Yearly    Preset = "yearly"
)

// Rule builds the rule of the preset that starts on start: weekly keeps the weekday of start, monthly and quarterly its
// day of the month, yearly its month and day. The anchor is start itself.
func (p Preset) Rule(start time.Time) (Rule, error) {
	switch p {
	case Daily:
		return Custom(Day, 1, start)
	case Weekly:
		return Custom(Week, 1, start)
	case Monthly:
		return Custom(Month, 1, start)
	case Quarterly:
		return Custom(Month, 3, start)
	case Yearly:
		return Custom(Year, 1, start)
	}
	return Rule{}, invalid("unknown preset %q", string(p))
}

// Custom builds the rule "every N units" that starts on start, filling the unit's fields from start like Preset.Rule.
func Custom(unit Unit, every int, start time.Time) (Rule, error) {
	s := Civil(start)
	r := Rule{Unit: unit, Every: every, AnchorOn: s}
	switch unit {
	case Week:
		r.DayOfWeek = int(s.Weekday())
	case Month:
		r.DayOfMonth = s.Day()
	case Year:
		r.Month, r.DayOfMonth = int(s.Month()), s.Day()
	}
	if err := r.Validate(); err != nil {
		return Rule{}, err
	}
	return r, nil
}

// PresetOf names the rule when it is one of the presets, for display; ok is false for a custom rule.
func PresetOf(r Rule) (Preset, bool) {
	switch {
	case r.Unit == Day && r.Every == 1:
		return Daily, true
	case r.Unit == Week && r.Every == 1:
		return Weekly, true
	case r.Unit == Month && r.Every == 1:
		return Monthly, true
	case r.Unit == Month && r.Every == 3:
		return Quarterly, true
	case r.Unit == Year && r.Every == 1:
		return Yearly, true
	}
	return "", false
}
