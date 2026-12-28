package whatsapp

import (
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"testing"
)

func TestPinnedRequest(t *testing.T) {
	session, _, need := Advance(Session{}, Inbound{Pin: &geo.Coordinates{}})
	if need != nil || session.Step != AwaitingNeedType {
		t.Fatalf("unexpected location state %+v", session)
	}
	invalid, _, need := Advance(session, Inbound{Body: "?"})
	if need != nil || invalid.Step != AwaitingNeedType {
		t.Fatal("accepted unknown need")
	}
	pending, _, need := Advance(session, Inbound{Body: "food"})
	if need != nil || pending.Step != AwaitingSeverity {
		t.Fatal("missing severity prompt")
	}
	next, _, need := Advance(pending, Inbound{Body: "stable"})
	if need == nil || need.Type != "food" || need.Severity != "stable" || next.Step != AwaitingLocation || need.Coordinates != (geo.Coordinates{}) {
		t.Fatalf("unexpected report %+v", need)
	}
	reset, _, need := Advance(pending, Inbound{Body: "RESET!"})
	if need != nil || reset.Step != AwaitingLocation || reset.Pending.Latitude != nil {
		t.Fatal("reset retained location")
	}
}
