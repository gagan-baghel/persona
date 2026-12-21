package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func directionDecisionFacts(directionID string) Facts {
	asked := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	return Facts{
		ID:          "todo_direction-decision",
		DirectionID: directionID,
		Ask: &Ask{
			Outcome: outcomeDecide,
			Verdict: "Ask the direction leader or decide now?",
			AskedAt: asked,
			Options: []assistantwire.OwnerAskOption{
				{Label: "Option one"},
				{Label: "Option two"},
			},
		},
		Supervision:    &Supervision{State: reviewNeedsUser},
		DecisionReview: &DecisionReview{ReviewAt: asked},
	}
}

func hasAction(card *proto.PendingCard, key proto.PendingCardActionKey) bool {
	if card == nil {
		return false
	}
	for _, a := range card.Actions {
		if a.Key == key {
			return true
		}
	}
	return false
}

func directionTarget(card *proto.PendingCard) string {
	if card == nil {
		return ""
	}
	for _, a := range card.Actions {
		if a.Key == proto.PendingCardActionKeyAskInDirection {
			return a.Target
		}
	}
	return ""
}

// The manager predicate is the authority on whether a candidate conversation is a current direction leader.
func leaderPredicate(want string) func(string) bool {
	return func(id string) bool { return id == want }
}

func TestDecisionCardOffersAskInDirectionForLeader(t *testing.T) {
	f := directionDecisionFacts("leader-session")
	card := DecisionCardWithDirection(f, false, leaderPredicate("leader-session"))
	if !hasAction(card, proto.PendingCardActionKeyAskInMain) {
		t.Fatal("ask_in_main should still be offered on a qualifying decision")
	}
	if !hasAction(card, proto.PendingCardActionKeyAskInDirection) {
		t.Fatal("a direction-owned decision must offer ask_in_direction")
	}
	if got := directionTarget(card); got != "leader-session" {
		t.Fatalf("ask_in_direction target = %q, want leader-session", got)
	}
}

func TestDecisionCardWithoutDirectionOmitsAskInDirection(t *testing.T) {
	card := DecisionCardWithDirection(directionDecisionFacts(""), false, leaderPredicate("leader-session"))
	if hasAction(card, proto.PendingCardActionKeyAskInDirection) {
		t.Fatal("a non-direction decision must not offer ask_in_direction")
	}
	if !hasAction(card, proto.PendingCardActionKeyAskInMain) {
		t.Fatal("ask_in_main stays offered without a direction")
	}
}

func TestDecisionCardDirectionCandidateRejectedByPredicate(t *testing.T) {
	// Explicit direction id but the supervisor directory no longer treats it as a current leader: no item.
	card := DecisionCardWithDirection(directionDecisionFacts("ended-leader"), false, leaderPredicate("current-leader"))
	if hasAction(card, proto.PendingCardActionKeyAskInDirection) {
		t.Fatal("an ended/non-current direction must not offer ask_in_direction")
	}
}

func TestDecisionCardFallsBackToSupervisorAndOrigin(t *testing.T) {
	f := directionDecisionFacts("")
	f.DirectionID = ""
	f.Supervision.Supervisor = "supervisor-leader"
	card := DecisionCardWithDirection(f, false, leaderPredicate("supervisor-leader"))
	if got := directionTarget(card); got != "supervisor-leader" {
		t.Fatalf("supervisor fallback target = %q", got)
	}
	f.Supervision.Supervisor = ""
	f.Origin = "origin-leader"
	card = DecisionCardWithDirection(f, false, leaderPredicate("origin-leader"))
	if got := directionTarget(card); got != "origin-leader" {
		t.Fatalf("origin fallback target = %q", got)
	}
}

func TestDecisionCardAskInDirectionFollowsMainConditions(t *testing.T) {
	f := directionDecisionFacts("leader-session")
	pred := leaderPredicate("leader-session")
	// An expired question form keeps neither ask action.
	if card := DecisionCardWithDirection(f, true, pred); hasAction(card, proto.PendingCardActionKeyAskInDirection) {
		t.Fatal("expired form must not offer ask_in_direction")
	}
	// A blocked (refused) round offers no other way to answer.
	f.Ask.Delivery = deliveryBlocked
	if card := DecisionCardWithDirection(f, false, pred); hasAction(card, proto.PendingCardActionKeyAskInDirection) {
		t.Fatal("blocked round must not offer ask_in_direction")
	}
}

func TestDecisionCardPlainCallerHasNoDirectionAction(t *testing.T) {
	card := DecisionCard(directionDecisionFacts("leader-session"), false)
	if hasAction(card, proto.PendingCardActionKeyAskInDirection) {
		t.Fatal("the plain DecisionCard caller must keep its old action set")
	}
}
