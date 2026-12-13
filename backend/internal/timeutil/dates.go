// Package timeutil handles timestamps used by the task feed and reports.
package timeutil

import "time"

// FormatTimeAgo preserves the existing feed label as a local time of day.
// A zero timestamp represents a missing or invalid date.
func FormatTimeAgo(timestamp time.Time) string {
	if timestamp.IsZero() {
		return "Unknown"
	}
	return timestamp.Local().Format("3:04 pm")
}

// ReadTimestamp selects the preferred nonzero timestamp from a stored record.
func ReadTimestamp(preferred, fallback time.Time) time.Time {
	if !preferred.IsZero() {
		return preferred
	}
	return fallback
}

// HoursSince uses the supplied clock so callers can evaluate a batch at one time.
func HoursSince(timestamp, now time.Time) float64 {
	if timestamp.IsZero() {
		return 999
	}
	return max(0, now.Sub(timestamp).Hours())
}
