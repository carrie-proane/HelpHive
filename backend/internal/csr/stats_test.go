package csr

import (
	"errors"
	"testing"
	"time"
)

func TestReportDateRange(t *testing.T) {
	d, err := (Filters{StartDate: " 2024-02-29 ", EndDate: "2024-02-29"}).DateRange()
	if err != nil || d.Start == nil || d.EndExclusive == nil || d.EndExclusive.Sub(*d.Start) != 24*time.Hour || d.EndExclusive.Day() != 1 {
		t.Fatalf("leap day %+v %v", d, err)
	}
	for _, f := range []Filters{{StartDate: "2025-02-29"}, {EndDate: "invalid"}, {StartDate: "2026-03-09", EndDate: "2026-03-08"}} {
		if _, err := f.DateRange(); !errors.Is(err, ErrInvalidDates) {
			t.Errorf("accepted %+v", f)
		}
	}
	if d, err := (Filters{}).DateRange(); err != nil || d.Start != nil || d.EndExclusive != nil {
		t.Error("expected unbounded filter")
	}
}
