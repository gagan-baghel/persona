package meetingsession_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/meetingsession"
)

// TestNewTurnRejectsTheZeroRefAndAudience pins the core zero-value invariant at the constructor: an invalid zero
// part is a programmer defect, not a silently accepted mark.
func TestNewTurnRejectsTheZeroRefAndAudience(t *testing.T) {
	validRef := fixedRef(t)
	validDomain := fixedDomain(t)
	sentAt := at(0)

	// The zero values are named with var (the domain rules forbid constructing core values by literal).
	var zeroRef meetingsession.Ref
	var zeroAudience meetingsession.Audience

	raises(t, "meetingsession.NewTurn: the zero Ref", func() {
		meetingsession.NewTurn(zeroRef, validDomain, sentAt, meetingsession.AudienceAgent())
	})
	raises(t, "meetingsession.NewTurn: the zero Audience", func() {
		meetingsession.NewTurn(validRef, validDomain, sentAt, zeroAudience)
	})
}

// TestNewTurnAcceptsEveryKnownAudience covers the legal construction path for both closed audiences.
func TestNewTurnAcceptsEveryKnownAudience(t *testing.T) {
	validRef := fixedRef(t)
	validDomain := fixedDomain(t)

	for _, tc := range []struct {
		name     string
		audience meetingsession.Audience
		persona  bool
	}{
		{name: "agent", audience: meetingsession.AudienceAgent(), persona: false},
		{name: "persona", audience: meetingsession.AudiencePersona(), persona: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turn := meetingsession.NewTurn(validRef, validDomain, at(0), tc.audience)
			if !turn.AwaitingStart() || turn.HasStarted() || turn.HasEnded() {
				t.Fatalf("fresh turn must be awaiting/open: %+v", readTurn(t, turn))
			}
			if got := turn.IsPersona(); got != tc.persona {
				t.Fatalf("IsPersona = %v, want %v", got, tc.persona)
			}
		})
	}
}
