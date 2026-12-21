package projection

import (
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// DecisionCard is the class and the secondary actions of the card of f's open ask (TodoDecisionAsk; #24104,
// spec/fixtures/card-actions), as the web client offers them today. Every ask can be put aside for later or not
// handled; Don't handle is disabled while no decision review waits on the owner (DecisionReview: the review the
// dismiss route takes, which refuses it otherwise). A decision the owner answers on its row (at least two labelled options, and not an expired form, which
// expired says) also offers Write another answer, and Ask in main chat while the decision is still theirs to make (the
// to-do open, its review needing them, the round not set aside). A decision is something to answer; the class of any
// other ask (a verification, a conclusion) is not decided here. A blocked decision (its recorded answer refused,
// #25490) takes only that answer again, its card's own answer: Later, and Don't handle, which hands the recorded answer
// to the supervisor (the asks route's decline, #25534), with no other way to answer it. No ask: no card.
func DecisionCard(f Facts, expired bool) *proto.PendingCard {
	return decisionCard(f, expired, nil)
}

// DecisionCardWithDirection is DecisionCard plus Ask in direction chat when isDirection names the to-do's owning
// direction leader conversation. The manager supplies the current-leader predicate (its supervision directory); the
// pure projection never decides membership itself. A nil predicate leaves the action off, as on older callers.
func DecisionCardWithDirection(f Facts, expired bool, isDirection func(string) bool) *proto.PendingCard {
	return decisionCard(f, expired, isDirection)
}

func decisionCard(f Facts, expired bool, isDirection func(string) bool) *proto.PendingCard {
	a := f.Ask
	if a == nil {
		return nil
	}
	c := &proto.PendingCard{Actions: []proto.PendingCardAction{{Key: proto.PendingCardActionKeyLater},
		{Key: proto.PendingCardActionKeyDismiss, Disabled: f.DecisionReview == nil}}}
	if a.Outcome != outcomeDecide {
		return c
	}
	c.CardClass = proto.PendingCardClassAnswer
	if a.Delivery == deliveryBlocked {
		c.Actions[1].Disabled = false
		return c
	}
	labelled := 0
	for _, o := range a.Options {
		if strings.TrimSpace(o.Label) != "" {
			labelled++
		}
	}
	if expired || labelled < 2 {
		return c
	}
	if f.DoneAt == nil && reviewState(&f) == reviewNeedsUser && !roundDismissed(&f) && a.Verdict != "" {
		c.Actions = append(c.Actions, proto.PendingCardAction{Key: proto.PendingCardActionKeyAskInMain})
		// A decision owned by a current direction leader can also be discussed in that leader conversation. The
		// candidate follows the same ownership order as the board: explicit direction, supervisor, then origin.
		if dirID := directionOwnerID(f); isDirection != nil && dirID != "" && isDirection(dirID) {
			c.Actions = append(c.Actions, proto.PendingCardAction{Key: proto.PendingCardActionKeyAskInDirection, Target: dirID})
		}
	}
	c.Actions = append(c.Actions, proto.PendingCardAction{Key: proto.PendingCardActionKeyWriteOther})
	return c
}

// directionOwnerID returns the conversation id that owns a to-do for the direction affordance: the explicit
// direction_id first, then the supervising conversation, then the originating one. The caller's current-leader
// predicate decides whether the id is a direction leader rather than the main chat, a background supervisor or a
// task-leader agent ref.
func directionOwnerID(f Facts) string {
	for _, id := range []string{f.DirectionID, supervisorID(f), f.Origin} {
		if id = strings.TrimSpace(id); id != "" {
			return id
		}
	}
	return ""
}

func supervisorID(f Facts) string {
	if f.Supervision == nil {
		return ""
	}
	return f.Supervision.Supervisor
}

// roundDismissed: the owner chose Don't handle on the decision round waiting now, its latest review's (the web
// client's decisionDismissed). A dismissal of an earlier round does not count.
func roundDismissed(f *Facts) bool {
	d := f.DecisionReview
	if d == nil || d.DismissalID == "" {
		return false
	}
	if s := f.Supervision; s != nil && len(s.Reviews) > 0 && !s.Reviews[len(s.Reviews)-1].At.IsZero() {
		return d.ReviewAt.Equal(s.Reviews[len(s.Reviews)-1].At)
	}
	return true
}
