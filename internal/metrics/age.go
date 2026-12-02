package metrics

import "time"

// dateOnly drops the time of day (keeping the calendar date in t's own zone).
func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// AgeYears is the exact age at a date: completed years plus the elapsed
// fraction of the current year between two birthdays. It is negative when
// at lies before birth. Only the calendar dates matter.
func AgeYears(birth, at time.Time) float64 {
	b, a := dateOnly(birth), dateOnly(at)
	if a.Before(b) {
		return -AgeYears(at, birth)
	}
	years := a.Year() - b.Year()
	if b.AddDate(years, 0, 0).After(a) {
		years--
	}
	prev, next := b.AddDate(years, 0, 0), b.AddDate(years+1, 0, 0)
	return float64(years) + a.Sub(prev).Hours()/next.Sub(prev).Hours()
}
