package task

import (
	"math"
	"testing"
)

func TestVerifiedPosition(t *testing.T) {
	x, y := 90.0, -180.0
	coords := ConfirmationCoordinates{Latitude: &x, Longitude: &y}
	if _, err := coords.VerifiedPosition("timestamp"); err != nil {
		t.Fatal(err)
	}
	if _, err := coords.VerifiedPosition(" "); err == nil {
		t.Error("missing timestamp")
	}
	for _, invalid := range []float64{91, -91, math.NaN(), math.Inf(1)} {
		x = invalid
		if _, err := coords.VerifiedPosition("timestamp"); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
}

func TestTaskRules(t *testing.T) {
	if NormalizeStatus("  PeNDing   ReView ", StatusOpen) != StatusPendingReview || NormalizeStatus("unknown", StatusRejected) != StatusRejected {
		t.Fatal("status normalization failed")
	}
	if IsHighImpactTask("stable", 49, "") || !IsHighImpactTask("stable", 50, "") || !IsHighImpactTask("critical", 1, "") || !IsHighImpactTask("stable", 1, "LARGE AID REQUEST") {
		t.Fatal("incorrect escalation")
	}
	for _, tc := range []struct{ text, kind string }{{"water and food", "water"}, {"कचरा", "sanitation"}, {"unknown", "volunteer"}} {
		if got := InferNeedType(tc.text); got != tc.kind {
			t.Errorf("%q got %s", tc.text, got)
		}
	}
}
