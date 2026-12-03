package domain

import "time"

// The FOMC meeting table (D82, owner's 2026-12-03 fix of 85.11). The Federal Reserve's
// monetary-policy feed publishes a statement only after the meeting, and cactusTrade reads
// the sources only while no watched market is in session, so the statement arrives after the
// session it would have marked. The scheduled meetings are therefore a dated table here: the
// second (decision) day of each scheduled meeting, whose statement is released at 14:00
// New York time. A session whose event window holds that time is an event day — shrink only,
// like every event day (EventDayFactor, WithEventDay).
//
// Source: https://www.federalreserve.gov/monetarypolicy/fomccalendars.htm, read 2026-12-03
// (page "Last Update: November 18, 2026"; recorded in docs/sources.md). The Fed says each
// date is tentative until confirmed at the meeting before it. The table must be extended
// once a year: FOMCNeedsUpdate says when it no longer reaches FOMCUpdateHorizon ahead.

// fomcDay is one decision day of the table.
type fomcDay struct {
	y int
	m time.Month
	d int
}

// fomcTable returns the decision days, oldest first (a function, so no package state can be
// changed).
func fomcTable() []fomcDay {
	return []fomcDay{
		// 2026 meetings: Jan 27-28, Mar 17-18, Apr 28-29, Jun 16-17, Jul 28-29, Sep 15-16,
		// Oct 27-28, Dec 8-9.
		{2026, time.January, 28},
		{2026, time.March, 18},
		{2026, time.April, 29},
		{2026, time.June, 17},
		{2026, time.July, 29},
		{2026, time.September, 16},
		{2026, time.October, 28},
		{2026, time.December, 9},
		// 2027 meetings: Jan 26-27, Mar 16-17, Apr 27-28, Jun 8-9, Jul 27-28, Sep 14-15,
		// Oct 26-27, Nov 16-17.
		{2027, time.January, 27},
		{2027, time.March, 17},
		{2027, time.April, 28},
		{2027, time.June, 9},
		{2027, time.July, 28},
		{2027, time.September, 15},
		{2027, time.October, 27},
		{2027, time.November, 17},
		// The page's note: "A two-day meeting is scheduled for January 25-26, 2028."
		{2028, time.January, 26},
	}
}

// FOMCUpdateHorizon is how far ahead the table must reach; closer, the Knowledge page says
// "FOMC dates need updating".
const FOMCUpdateHorizon = 60 * 24 * time.Hour

// FOMCDecisionDays returns the table's decision days (midnight UTC of each date), oldest
// first.
func FOMCDecisionDays() []time.Time {
	days := fomcTable()
	out := make([]time.Time, 0, len(days))
	for _, d := range days {
		out = append(out, time.Date(d.y, d.m, d.d, 0, 0, 0, 0, time.UTC))
	}
	return out
}

// FOMCDatesUntil is the table's last decision day.
func FOMCDatesUntil() time.Time {
	days := FOMCDecisionDays()
	return days[len(days)-1]
}

// FOMCNeedsUpdate reports whether the table has no decision day after now + FOMCUpdateHorizon.
func FOMCNeedsUpdate(now time.Time) bool {
	return !FOMCDatesUntil().After(now.UTC().Add(FOMCUpdateHorizon))
}

// usEasternDST reports whether US daylight saving time is in force on the date (from the
// second Sunday of March to the first Sunday of November, the rule since 2007). The table's
// dates are never on a switch day, so the date alone decides.
func usEasternDST(y int, m time.Month, d int) bool {
	sunday := func(month time.Month, nth int) int {
		first := time.Date(y, month, 1, 0, 0, 0, 0, time.UTC).Weekday()
		return 1 + (7-int(first))%7 + 7*(nth-1)
	}
	switch {
	case m > time.March && m < time.November:
		return true
	case m == time.March:
		return d >= sunday(time.March, 2)
	case m == time.November:
		return d < sunday(time.November, 1)
	}
	return false
}

// FOMCStatementAt is when the statement of the meeting decided on day (a date of the table)
// is released: 14:00 New York time, in UTC.
func FOMCStatementAt(y int, m time.Month, d int) time.Time {
	hour := 19 // 14:00 EST = 19:00 UTC
	if usEasternDST(y, m, d) {
		hour = 18 // 14:00 EDT = 18:00 UTC
	}
	return time.Date(y, m, d, hour, 0, 0, 0, time.UTC)
}

// FOMCInWindow reports whether a scheduled FOMC statement (the table) falls in (from, to],
// the event window of a session (D82).
func FOMCInWindow(from, to time.Time) bool {
	for _, d := range fomcTable() {
		at := FOMCStatementAt(d.y, d.m, d.d)
		if at.After(from) && !at.After(to) {
			return true
		}
	}
	return false
}
