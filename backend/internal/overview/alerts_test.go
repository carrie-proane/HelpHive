package overview

import (
	"math"
	"testing"
	"time"
)

func TestAlertDecay(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	trends := Trends{DecayPerHour: math.Log(2)}
	if got := trends.weight("critical", now.Add(-time.Hour), now); got != 1.2 {
		t.Fatal(got)
	}
	if got := trends.weight("urgent", now.Add(time.Hour), now); got != 1.5 {
		t.Fatal(got)
	}
	t.Setenv("SILENT_NEED_DECAY_LAMBDA", "NaN")
	t.Setenv("SILENT_NEED_LOOKBACK_DAYS", "-1")
	if got := LoadTrends(); got.DecayPerHour != 0.08 || got.LookbackDays != 5 {
		t.Fatal(got)
	}
}
