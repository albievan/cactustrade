package domain

import (
	"testing"
	"time"
)

func TestFOMCTable(t *testing.T) {
	days := FOMCDecisionDays()
	for i, d := range days {
		if d.Weekday() != time.Tuesday && d.Weekday() != time.Wednesday {
			t.Errorf("%s is a %s: decision days are Tuesdays or Wednesdays", d.Format(time.DateOnly), d.Weekday())
		}
		if i > 0 && !d.After(days[i-1]) {
			t.Errorf("%s is not after %s", d.Format(time.DateOnly), days[i-1].Format(time.DateOnly))
		}
	}
	// 2026 and 2027 are published (eight meetings each), and the January 2028 meeting.
	per := map[int]int{}
	for _, d := range days {
		per[d.Year()]++
	}
	if per[2026] != 8 || per[2027] != 8 || per[2028] != 1 {
		t.Fatalf("meetings per year %v", per)
	}
	if !FOMCDatesUntil().Equal(time.Date(2028, 1, 26, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("until %s", FOMCDatesUntil())
	}
}

func TestFOMCStatementAt(t *testing.T) {
	tests := []struct {
		y    int
		m    time.Month
		d    int
		want int // UTC hour
	}{
		{2026, time.January, 28, 19}, // EST
		{2026, time.March, 18, 18},   // EDT from 8 March
		{2027, time.March, 17, 18},   // EDT from 14 March
		{2026, time.October, 28, 18}, // EDT until 1 November
		{2026, time.December, 9, 19}, // EST
		{2027, time.November, 17, 19},
		{2026, time.March, 7, 19}, // the day before the switch (not a meeting: the rule only)
		{2026, time.November, 1, 19},
		{2026, time.October, 31, 18},
	}
	for _, tt := range tests {
		if got := FOMCStatementAt(tt.y, tt.m, tt.d); got.Hour() != tt.want || got.Day() != tt.d {
			t.Errorf("%d-%02d-%02d: %s, want %02d:00 UTC", tt.y, tt.m, tt.d, got, tt.want)
		}
	}
}

// TestFOMCInWindow: a session's window (close − 24 h, close] holds the statement on the
// decision day for NYSE; London's window that day closes before it, so its next session has it.
func TestFOMCInWindow(t *testing.T) {
	nyseClose := time.Date(2026, 12, 9, 21, 0, 0, 0, time.UTC)
	lseClose := time.Date(2026, 12, 9, 16, 30, 0, 0, time.UTC)
	tests := []struct {
		name     string
		from, to time.Time
		want     bool
	}{
		{"NYSE on the decision day", nyseClose.Add(-24 * time.Hour), nyseClose, true},
		{"NYSE the day before", nyseClose.Add(-48 * time.Hour), nyseClose.Add(-24 * time.Hour), false},
		{"NYSE the day after", nyseClose, nyseClose.Add(24 * time.Hour), false},
		{"LSE on the decision day (closed before 14:00 New York)", lseClose.Add(-24 * time.Hour), lseClose, false},
		{"LSE the next day", lseClose, lseClose.Add(24 * time.Hour), true},
		{"a day without a meeting", time.Date(2026, 11, 22, 21, 0, 0, 0, time.UTC), time.Date(2026, 11, 23, 21, 0, 0, 0, time.UTC), false},
		{"exactly at the statement (inclusive end)", time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC), time.Date(2026, 12, 9, 19, 0, 0, 0, time.UTC), true},
		{"exactly at the start (exclusive)", time.Date(2026, 12, 9, 19, 0, 0, 0, time.UTC), time.Date(2026, 12, 10, 19, 0, 0, 0, time.UTC), false},
	}
	for _, tt := range tests {
		if got := FOMCInWindow(tt.from, tt.to); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestFOMCNeedsUpdate: "FOMC dates need updating" once the table has no date more than 60
// days ahead.
func TestFOMCNeedsUpdate(t *testing.T) {
	last := FOMCDatesUntil()
	tests := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"today (2026-12-03)", time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC), false},
		{"61 days before the last date", last.Add(-61 * 24 * time.Hour), false},
		{"exactly 60 days before", last.Add(-60 * 24 * time.Hour), true},
		{"59 days before", last.Add(-59 * 24 * time.Hour), true},
		{"after the last date", last.Add(24 * time.Hour), true},
	}
	for _, tt := range tests {
		if got := FOMCNeedsUpdate(tt.now); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
