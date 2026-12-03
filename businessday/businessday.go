// Package businessday decides which days are working days. A Calendar is plain data (the weekly days off, the
// holidays and the make-up working days of a country) and knows nothing about where the data comes from: the
// calendar service builds one from its tables, an app builds one from what the calendar client returns.
package businessday

import "time"

// Weekday masks: bit n is time.Weekday(n), so Sunday is bit 0 and Saturday is bit 6.
const (
	// Weekend is Saturday and Sunday, the default weekly days off.
	Weekend uint8 = 1<<uint(time.Saturday) | 1<<uint(time.Sunday)
	// FridaySaturday is the weekly days off of some countries.
	FridaySaturday uint8 = 1<<uint(time.Friday) | 1<<uint(time.Saturday)
)

// OnlyListed is a weekend mask without any weekday: with it a Calendar knows only the days it lists as Holidays.
// FromNonWorking uses it for a calendar rebuilt from a list of days off that already includes the weekly ones.
const OnlyListed uint8 = 1 << 7

// maxSearch bounds Next: a calendar in which a whole year is a day off is broken, not a reason to loop for ever.
const maxSearch = 366

// Day is a calendar date, without a time or a zone.
type Day struct {
	Year  int
	Month time.Month
	Date  int
}

// DayOf returns the calendar date of t, in the zone t is in.
func DayOf(t time.Time) Day {
	y, m, d := t.Date()
	return Day{y, m, d}
}

// Time returns midnight UTC of the day.
func (d Day) Time() time.Time { return time.Date(d.Year, d.Month, d.Date, 0, 0, 0, 0, time.UTC) }

// Calendar is the days off of one country.
type Calendar struct {
	// WeekendDays is the mask of the weekly days off; 0 means the default Weekend.
	WeekendDays uint8
	// Holidays are days off that are not weekly days off (public holidays, bridge days), and also a weekly day
	// off listed for the name only.
	Holidays map[Day]struct{}
	// Workdays are working days although they are weekly days off (a Saturday worked to make up for a bridge day).
	// A day that is both a holiday and a workday is a workday: the make-up rule is the more specific one.
	Workdays map[Day]struct{}
}

func (c Calendar) weekend() uint8 {
	if c.WeekendDays == 0 {
		return Weekend
	}
	return c.WeekendDays
}

// IsNonWorking reports whether the day is a day off.
func (c Calendar) IsNonWorking(d Day) bool {
	if _, ok := c.Workdays[d]; ok {
		return false
	}
	if _, ok := c.Holidays[d]; ok {
		return true
	}
	return c.weekend()&(1<<uint(d.Time().Weekday())) != 0
}

// Next returns the first working day from t on, t itself included, as midnight UTC of the date of t. The time of
// day is dropped. When no working day is found within a year (a broken calendar) the date of t is returned.
func (c Calendar) Next(t time.Time) time.Time {
	d := DayOf(t).Time()
	for i := 0; i < maxSearch; i++ {
		if !c.IsNonWorking(DayOf(d)) {
			return d
		}
		d = d.AddDate(0, 0, 1)
	}
	return DayOf(t).Time()
}

// NonWorking lists the days off from from to to, both included, in order.
func (c Calendar) NonWorking(from, to time.Time) []time.Time {
	var out []time.Time
	for d := DayOf(from).Time(); !d.After(DayOf(to).Time()); d = d.AddDate(0, 0, 1) {
		if c.IsNonWorking(DayOf(d)) {
			out = append(out, d)
		}
	}
	return out
}

// Shift returns Next as a function, or nil when on is false: the form a scheduler takes to move a due date.
func (c Calendar) Shift(on bool) func(time.Time) time.Time {
	if !on {
		return nil
	}
	return c.Next
}

// FromNonWorking builds the Calendar of a list of days off that already includes the weekly days off (what the
// calendar service returns): a day that is not listed is a working day.
func FromNonWorking(days []time.Time) Calendar {
	c := Calendar{WeekendDays: OnlyListed, Holidays: make(map[Day]struct{}, len(days))}
	for _, d := range days {
		c.Holidays[DayOf(d)] = struct{}{}
	}
	return c
}
