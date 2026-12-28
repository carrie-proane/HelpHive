package timeutil

import (
	"testing"
	"time"
)

func TestReportTimes(t *testing.T) {
	now := time.Date(2026, 1, 1, 13, 30, 0, 0, time.Local)
	earlier := now.Add(-90 * time.Minute)
	if FormatTimeAgo(time.Time{}) != "Unknown" || FormatTimeAgo(now) != "1:30 pm" {
		t.Fatal("time label")
	}
	if ReadTimestamp(time.Time{}, earlier) != earlier || ReadTimestamp(now, earlier) != now {
		t.Fatal("timestamp fallback")
	}
	if HoursSince(time.Time{}, now) != 999 || HoursSince(now, earlier) != 0 || HoursSince(earlier, now) != 1.5 {
		t.Fatal("invalid report age")
	}
}
