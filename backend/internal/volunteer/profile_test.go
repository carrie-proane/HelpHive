package volunteer

import (
	"slices"
	"testing"
)

func TestVerification(t *testing.T) {
	if v := BuildVerificationSummary(Profile{}); v.Ready || len(v.Missing) != 4 {
		t.Fatal(v)
	}
	profile := Profile{GovIDLast4: "1234", EmergencyContactName: "Parent", EmergencyContactPhone: "+91 98765-43210", VaccinationStatus: "partial"}
	if v := BuildVerificationSummary(profile); !v.Ready || len(v.Missing) != 0 {
		t.Fatal(v)
	}
	if NormalizeGovIDLast4("12-3456") != "3456" || NormalizePhoneValue(profile.EmergencyContactPhone) != "+919876543210" {
		t.Fatal("incorrect profile normalization")
	}
	if !slices.Equal(AvailabilitySignals("full-time afternoon"), []string{"afternoon", "on_call"}) {
		t.Error("expected deduplicated availability")
	}
}
