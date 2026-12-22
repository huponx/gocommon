// Package lunarvi converts between the solar (Gregorian) calendar and the Vietnamese lunar calendar (am lich).
//
// It uses the astronomical method of Ho Ngoc Duc (new moons and the longitude of the sun) with the time zone of
// Vietnam, UTC+7, which is what makes the Vietnamese calendar differ from the Chinese one in some years. It is valid
// for the years 1901 to 2199 and needs no table. The TypeScript twin in web/packages/agenda-engine implements the same
// steps, and both are checked with the same vectors (testdata/vectors.json).
//
// Dates are civil: a year, a month and a day, with no clock and no zone.
package lunarvi

import (
	"fmt"
	"math"
	"time"
)

// TimeZone is the offset in hours the calendar is computed in (Vietnam).
const TimeZone = 7

// The years the conversion is verified for.
const (
	MinYear = 1901
	MaxYear = 2199
)

// Date is a lunar date. Leap is true in a leap month (thang nhuan): the month that repeats the number of the one before.
type Date struct {
	Day, Month, Year int
	Leap             bool
}

// String is "D/M/Y", with "N" after the month in a leap month.
func (d Date) String() string {
	if d.Leap {
		return fmt.Sprintf("%d/%dN/%d", d.Day, d.Month, d.Year)
	}
	return fmt.Sprintf("%d/%d/%d", d.Day, d.Month, d.Year)
}

func jdFromDate(dd, mm, yy int) int {
	a := (14 - mm) / 12
	y := yy + 4800 - a
	m := mm + 12*a - 3
	jd := dd + (153*m+2)/5 + 365*y + y/4 - y/100 + y/400 - 32045
	if jd < 2299161 {
		jd = dd + (153*m+2)/5 + 365*y + y/4 - 32083
	}
	return jd
}

func jdToDate(jd int) (dd, mm, yy int) {
	var b, c int
	if jd > 2299160 {
		a := jd + 32044
		b = (4*a + 3) / 146097
		c = a - (b*146097)/4
	} else {
		b = 0
		c = jd + 32082
	}
	d := (4*c + 3) / 1461
	e := c - (1461*d)/4
	m := (5*e + 2) / 153
	dd = e - (153*m+2)/5 + 1
	mm = m + 3 - 12*(m/10)
	yy = b*100 + d - 4800 + m/10
	return
}

func newMoon(k int) int {
	const dr = math.Pi / 180
	kf := float64(k)
	t := kf / 1236.85
	t2, t3 := t*t, t*t*t
	jd1 := 2415020.75933 + 29.53058868*kf + 0.0001178*t2 - 0.000000155*t3
	jd1 += 0.00033 * math.Sin((166.56+132.87*t-0.009173*t2)*dr)
	m := 359.2242 + 29.10535608*kf - 0.0000333*t2 - 0.00000347*t3
	mpr := 306.0253 + 385.81691806*kf + 0.0107306*t2 + 0.00001236*t3
	f := 21.2964 + 390.67050646*kf - 0.0016528*t2 - 0.00000239*t3
	c1 := (0.1734-0.000393*t)*math.Sin(m*dr) + 0.0021*math.Sin(2*dr*m)
	c1 = c1 - 0.4068*math.Sin(mpr*dr) + 0.0161*math.Sin(dr*2*mpr)
	c1 -= 0.0004 * math.Sin(dr*3*mpr)
	c1 += 0.0104*math.Sin(dr*2*f) - 0.0051*math.Sin(dr*(m+mpr))
	c1 += -0.0074*math.Sin(dr*(m-mpr)) + 0.0004*math.Sin(dr*(2*f+m))
	c1 += -0.0004*math.Sin(dr*(2*f-m)) - 0.0006*math.Sin(dr*(2*f+mpr))
	c1 += 0.0010*math.Sin(dr*(2*f-mpr)) + 0.0005*math.Sin(dr*(2*mpr+m))
	var deltat float64
	if t < -11 {
		deltat = 0.001 + 0.000839*t + 0.0002261*t2 - 0.00000845*t3 - 0.000000081*t*t3
	} else {
		deltat = -0.000278 + 0.000265*t + 0.000262*t2
	}
	return int(math.Floor(jd1 + c1 - deltat + 0.5 + TimeZone/24.0))
}

func sunLongitude(jdn int) int {
	const dr = math.Pi / 180
	t := (float64(jdn) - 2451545.5 - TimeZone/24.0) / 36525
	t2 := t * t
	m := 357.52910 + 35999.05030*t - 0.0001559*t2 - 0.00000048*t*t2
	l0 := 280.46645 + 36000.76983*t + 0.0003032*t2
	dl := (1.914600-0.004817*t-0.000014*t2)*math.Sin(dr*m) + (0.019993-0.000101*t)*math.Sin(dr*2*m) + 0.000290*math.Sin(dr*3*m)
	l := (l0 + dl) * dr
	l -= math.Pi * 2 * math.Floor(l/(math.Pi*2))
	return int(l / math.Pi * 6)
}

func lunarMonth11(yy int) int {
	off := jdFromDate(31, 12, yy) - 2415021
	k := int(float64(off) / 29.530588853)
	nm := newMoon(k)
	if sunLongitude(nm) >= 9 {
		nm = newMoon(k - 1)
	}
	return nm
}

func leapMonthOffset(a11 int) int {
	k := int((float64(a11)-2415021.076998695)/29.530588853 + 0.5)
	last := 0
	i := 1
	arc := sunLongitude(newMoon(k + i))
	for {
		last = arc
		i++
		arc = sunLongitude(newMoon(k + i))
		if arc == last || i >= 14 {
			break
		}
	}
	return i - 1
}

// FromSolar converts a solar date to the lunar date of that day.
func FromSolar(year, month, day int) Date {
	dayNumber := jdFromDate(day, month, year)
	k := int((float64(dayNumber) - 2415021.076998695) / 29.530588853)
	// the estimate of k can be one lunation off near the boundary of a month: settle on the new moon day that starts
	// the month holding the day
	for newMoon(k+1) <= dayNumber {
		k++
	}
	for newMoon(k) > dayNumber {
		k--
	}
	monthStart := newMoon(k)
	a11 := lunarMonth11(year)
	b11 := a11
	var lunarYear int
	if a11 >= monthStart {
		lunarYear = year
		a11 = lunarMonth11(year - 1)
	} else {
		lunarYear = year + 1
		b11 = lunarMonth11(year + 1)
	}
	lunarDay := dayNumber - monthStart + 1
	diff := (monthStart - a11) / 29
	leap := false
	lunarMonth := diff + 11
	if b11-a11 > 365 {
		leapDiff := leapMonthOffset(a11)
		if diff >= leapDiff {
			lunarMonth = diff + 10
			if diff == leapDiff {
				leap = true
			}
		}
	}
	if lunarMonth > 12 {
		lunarMonth -= 12
	}
	if lunarMonth >= 11 && diff < 4 {
		lunarYear--
	}
	return Date{Day: lunarDay, Month: lunarMonth, Year: lunarYear, Leap: leap}
}

// ToSolar converts a lunar date to the solar date. ok is false when the date does not exist: a leap month that the
// year does not have, or a day that the month is too short for (day 30 of a month of 29 days).
func ToSolar(l Date) (year, month, day int, ok bool) {
	if l.Day < 1 || l.Day > 30 || l.Month < 1 || l.Month > 12 || l.Year < MinYear || l.Year > MaxYear {
		return 0, 0, 0, false
	}
	var a11, b11 int
	if l.Month < 11 {
		a11 = lunarMonth11(l.Year - 1)
		b11 = lunarMonth11(l.Year)
	} else {
		a11 = lunarMonth11(l.Year)
		b11 = lunarMonth11(l.Year + 1)
	}
	k := int(0.5 + (float64(a11)-2415021.076998695)/29.530588853)
	off := l.Month - 11
	if off < 0 {
		off += 12
	}
	if b11-a11 > 365 {
		leapOff := leapMonthOffset(a11)
		leapMonth := leapOff - 2
		if leapMonth < 0 {
			leapMonth += 12
		}
		if l.Leap && l.Month != leapMonth {
			return 0, 0, 0, false
		}
		if l.Leap || off >= leapOff {
			off++
		}
	} else if l.Leap {
		return 0, 0, 0, false
	}
	start := newMoon(k + off)
	jd := start + l.Day - 1
	if l.Day == 30 {
		// the month has 30 days only when the next one starts 30 days later
		if newMoon(k+off+1)-start < 30 {
			return 0, 0, 0, false
		}
	}
	d, m, y := jdToDate(jd)
	return y, m, d, true
}

// LeapMonth returns the number of the leap month of a lunar year, or 0 when the year has none. A lunar year runs from
// its month 1 to its month 12; the stretch between two months 11 covers months 11 and 12 of one year and months 1 to 10
// of the next, so a leap month of 11 or 12 is found in the stretch that starts in the year itself.
func LeapMonth(lunarYear int) int {
	if m := leapIn(lunarYear-1, lunarYear); m >= 1 && m <= 10 {
		return m
	}
	if m := leapIn(lunarYear, lunarYear+1); m == 11 || m == 12 {
		return m
	}
	return 0
}

// leapIn is the leap month of the stretch between the month 11 of two solar years, 0 when it has none.
func leapIn(from, to int) int {
	a11 := lunarMonth11(from)
	b11 := lunarMonth11(to)
	if b11-a11 <= 365 {
		return 0
	}
	m := leapMonthOffset(a11) - 2
	if m < 0 {
		m += 12
	}
	return m
}

// DaysInMonth is 29 or 30; 0 when the month does not exist.
func DaysInMonth(lunarYear, month int, leap bool) int {
	if _, _, _, ok := ToSolar(Date{Day: 30, Month: month, Year: lunarYear, Leap: leap}); ok {
		return 30
	}
	if _, _, _, ok := ToSolar(Date{Day: 1, Month: month, Year: lunarYear, Leap: leap}); ok {
		return 29
	}
	return 0
}

// LeapPolicy says what a lunar rule does about a leap month, for an event that started in one.
type LeapPolicy string

// The policies. Normal is the default.
const (
	// LeapNormal keeps the event in the normal month of the following years (the usual way to keep an anniversary).
	LeapNormal LeapPolicy = "normal"
	// LeapBoth keeps it in the normal month and also in the leap month of the years that have one.
	LeapBoth LeapPolicy = "both"
	// LeapOnly keeps it only in the leap month, in the years that have that leap month.
	LeapOnly LeapPolicy = "only_leap"
)

// Day30Policy says what to do with day 30 in a month of 29 days.
type Day30Policy string

// The policies. Use29 is the default.
const (
	Use29 Day30Policy = "use_29"
	Skip  Day30Policy = "skip"
)

// Occurrences returns the solar dates of the lunar day and month in one lunar year, as civil dates at 00:00 UTC.
// startedInLeap is whether the first occurrence of the event was in a leap month: only then does the leap policy
// matter (a normal month is always the normal month). The result has 0, 1 or 2 dates, oldest first.
func Occurrences(lunarYear, month, day int, startedInLeap bool, lp LeapPolicy, dp Day30Policy) []time.Time {
	var out []time.Time
	try := func(leap bool) {
		y, m, d, ok := ToSolar(Date{Day: day, Month: month, Year: lunarYear, Leap: leap})
		if !ok && day == 30 && dp != Skip {
			y, m, d, ok = ToSolar(Date{Day: 29, Month: month, Year: lunarYear, Leap: leap})
		}
		if ok {
			out = append(out, time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC))
		}
	}
	switch {
	case !startedInLeap || lp == LeapNormal || lp == "":
		try(false)
	case lp == LeapBoth:
		try(false)
		try(true)
	case lp == LeapOnly:
		try(true)
	}
	if len(out) == 2 && out[1].Before(out[0]) {
		out[0], out[1] = out[1], out[0]
	}
	return out
}
