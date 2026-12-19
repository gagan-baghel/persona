package assistantwire

import "testing"

func TestTodoJourneyWaitingKindClosedSet(t *testing.T) {
	for _, kind := range []TodoJourneyWaitingKind{
		TodoJourneyWaitingNone,
		TodoJourneyWaitingOwnerDecision,
		TodoJourneyWaitingOwnerAction,
		TodoJourneyWaitingExternal,
	} {
		if !kind.Valid() {
			t.Errorf("waiting kind %q rejected", kind)
		}
	}
	for _, kind := range []TodoJourneyWaitingKind{"unknown", "owner", "external_event", " "} {
		if kind.Valid() {
			t.Errorf("unknown waiting kind %q accepted", kind)
		}
	}
}
