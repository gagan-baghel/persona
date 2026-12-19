package inboxoffer

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/slot"
)

// targetsShown is how many sessions of each kind a hand-off names; the rest are counted.
const targetsShown = 3

// Candidate is one session a hand-off might go to: where the adapter keeps it, whether it can be reached now, what it is
// to a hand-off and when it last changed. The zero Candidate is no candidate; only NewCandidate makes one, and
// NewCandidates raises a defect on it.
type Candidate struct {
	at       slot.Slot
	reach    Reach
	standing Standing
	active   instant.Instant
}

// NewCandidate is the session the adapter keeps at at, with reach and standing, last changed at active (an unknown
// instant sorts last). A zero Reach or Standing is a defect.
func NewCandidate(at slot.Slot, reach Reach, standing Standing, active instant.Instant) Candidate {
	switch {
	case reach == Reach{}:
		defect.Raise("inboxoffer.NewCandidate", "the zero Reach")
	case standing == Standing{}:
		defect.Raise("inboxoffer.NewCandidate", "the zero Standing")
	}
	return Candidate{at: at, reach: reach, standing: standing, active: active}
}

// Candidates are the sessions a hand-off might go to, in the adapter's order (the tie-break between sessions that last
// changed at the same instant). The zero Candidates is none.
type Candidates struct{ candidates []Candidate }

// NewCandidates are list, in its order. A zero Candidate in it is a defect.
func NewCandidates(list []Candidate) Candidates {
	for _, c := range list {
		if c == (Candidate{}) {
			defect.Raise("inboxoffer.NewCandidates", "the zero Candidate")
		}
	}
	return Candidates{candidates: slices.Clone(list)}
}

// Targets are the sessions of one kind a hand-off can go to: the few named, newest first, and the rest it can also go to.
// The zero Targets is none named and none more.
type Targets struct {
	named []slot.Slot
	more  []slot.Slot
}

// TargetsVisitor is told the sessions a hand-off can go to.
type TargetsVisitor interface {
	// VisitTarget is one session named, newest first.
	VisitTarget(at slot.Slot)
	// VisitMore is one more session that can take it, in the same order.
	VisitMore(at slot.Slot)
}

// Accept tells v the sessions named, newest first, then the others that can take it.
func (t Targets) Accept(v TargetsVisitor) {
	for _, at := range t.named {
		v.VisitTarget(at)
	}
	for _, at := range t.more {
		v.VisitMore(at)
	}
}

// Pick chooses where a hand-off can go: of the candidates that take it now (an Agent that takes messages, live on a
// computer that is online; never an assistant conversation, an archived session or one that takes no message), the
// three that changed last are named, newest first, the rest counted. Agents that changed at the same instant keep the
// candidates' order.
func Pick(candidates Candidates) Targets {
	return pick(candidates, StandingAgent())
}

// PickConversations names the three eligible conversations that changed last, newest first, and counts the rest.
func PickConversations(candidates Candidates) Targets {
	return pick(candidates, StandingConversation())
}

func pick(candidates Candidates, standing Standing) Targets {
	var taking []Candidate
	for _, c := range candidates.candidates {
		if c.reach == ReachLive() && c.standing == standing {
			taking = append(taking, c)
		}
	}
	slices.SortStableFunc(taking, func(a, b Candidate) int {
		switch {
		case b.active.Before(a.active):
			return -1
		case a.active.Before(b.active):
			return 1
		}
		return 0
	})
	var t Targets
	for i, c := range taking {
		if i < targetsShown {
			t.named = append(t.named, c.at)
		} else {
			t.more = append(t.more, c.at)
		}
	}
	return t
}
