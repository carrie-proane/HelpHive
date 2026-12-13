// Package task defines task statuses and rules used by intake and dispatch.
package task

import (
	"strings"
	"unicode"
)

type Status string

const (
	StatusOpen           Status = "open"
	StatusPendingReview  Status = "pending_review"
	StatusPendingVetting Status = "pending_vetting"
	StatusRejected       Status = "rejected"
	StatusCompleted      Status = "completed"
	StatusPending        Status = "pending"
	StatusConfirmed      Status = "confirmed"
	StatusAutoAccepted   Status = "auto_accepted"
)

// NormalizeStatus accepts case and whitespace variations of stored statuses.
// Use StatusOpen for the default fallback.
func NormalizeStatus(value string, fallback Status) Status {
	words := strings.FieldsFunc(value, func(r rune) bool {
		// Preserve the whitespace recognized by the JavaScript normalizer.
		return r == '\ufeff' || (r != '\u0085' && unicode.IsSpace(r))
	})
	candidate := Status(lowerASCII(strings.Join(words, "_")))
	switch candidate {
	case StatusOpen, StatusPendingReview, StatusPendingVetting, StatusRejected,
		StatusCompleted, StatusPending, StatusConfirmed, StatusAutoAccepted:
		return candidate
	default:
		return fallback
	}
}

type LiveFilter struct {
	Status         Status
	IncompleteOnly bool
	UnassignedOnly bool
}

// LiveTaskFilter selects open tasks with no completion timestamp.
// Dispatch can also restrict the selection to unassigned tasks.
func LiveTaskFilter(unassignedOnly bool) LiveFilter {
	return LiveFilter{
		Status:         StatusOpen,
		IncompleteOnly: true,
		UnassignedOnly: unassignedOnly,
	}
}

func IsHighImpactTask(severity string, peopleServed int, description string) bool {
	return severity == "critical" ||
		peopleServed >= 50 ||
		strings.Contains(lowerASCII(description), "large aid request")
}

func lowerASCII(value string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, value)
}
