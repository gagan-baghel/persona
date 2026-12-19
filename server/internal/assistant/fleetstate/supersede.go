package fleetstate

import (
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Superseded reports whether a session's stale needs-you wait is overtaken by its
// to-do's lifecycle.
//
//   - closed: the to-do is done or cancelled. A failed start still open for a
//     retry (done_at set with a start error and no cancel marker) is not closed
//     for this purpose, so its failure path keeps projecting.
//   - detached: this session's own agent link was released or dismissed.
//   - hasSuccessor: another active agent now works the same open to-do (a
//     reassignment). A detached link without a successor is an orphaned task, not
//     a hand-off, and keeps its wait until the existing orphan handling settles it.
func Superseded(closed, detached, hasSuccessor bool) bool {
	if closed {
		return true
	}
	return detached && hasSuccessor
}

// OwnedAgent is one agent link a to-do's projection needs. Active is false when the
// link was released or dismissed. releasedAt is when that happened; zero for inputs
// that only carry the active bit.
type OwnedAgent struct {
	machine    string
	session    string
	active     bool
	releasedAt time.Time
}

// NewOwnedAgent builds an agent link for the supersession rule.
func NewOwnedAgent(machine, session string, active bool) OwnedAgent {
	return OwnedAgent{machine: machine, session: session, active: active}
}

// NewOwnedAgentAt snapshots the release or, if absent, dismissal of an agent link.
func NewOwnedAgentAt(machine, session string, releasedAt, dismissedAt *time.Time) OwnedAgent {
	if releasedAt == nil {
		releasedAt = dismissedAt
	}
	a := NewOwnedAgent(machine, session, releasedAt == nil)
	if releasedAt != nil {
		a.releasedAt = *releasedAt
	}
	return a
}

// OwnedTask is one to-do's lifecycle state and its agent links. Closed is true for
// a terminal done/cancelled to-do (not a retryable failed start). closedAt is the
// to-do's done/cancelled time; zero for inputs that only carry the closed bit.
type OwnedTask struct {
	closed   bool
	closedAt time.Time
	agents   []OwnedAgent
}

// NewOwnedTask builds a to-do's supersession input.
func NewOwnedTask(closed bool, agents []OwnedAgent) OwnedTask {
	return OwnedTask{closed: closed, agents: agents}
}

// NewOwnedTaskAt snapshots a to-do's close/cancel time. A retryable failed start has a
// done time but does not count as closed.
func NewOwnedTaskAt(closed bool, closedAt *time.Time, agents []OwnedAgent) OwnedTask {
	t := NewOwnedTask(closed, agents)
	if closedAt != nil {
		t.closedAt = *closedAt
	}
	return t
}

// SupersededKeys returns the (machine, session) keys whose needs-you wait must
// leave the owner's attention because their to-do closed/cancelled or their link
// was let go while another active agent took the to-do.
//
// A session that actively owns a non-terminal to-do is protected: the same
// session can be reused across a closed history row and a current open task, and
// its live wait must not be suppressed by the old task's closure.
func SupersededKeys(tasks []OwnedTask) map[[2]string]struct{} {
	cutoffs := SupersededCutoffs(tasks)
	out := make(map[[2]string]struct{}, len(cutoffs))
	for k := range cutoffs {
		out[k] = struct{}{}
	}
	return out
}

// SupersededCutoffs is SupersededKeys with the latest lifecycle time that
// justifies the supersession. A wait created at or before that cutoff is stale; a
// wait created after it is new activity (the owner resumed the old session after
// the close/hand-off) and must stay visible. The cutoff is the latest relevant
// close/release time across the qualifying tasks, so a wait after any of them is
// treated as fresh.
func SupersededCutoffs(tasks []OwnedTask) map[[2]string]time.Time {
	current := map[[2]string]struct{}{}
	for _, t := range tasks {
		if t.closed {
			continue
		}
		for _, a := range t.agents {
			if a.session != "" && a.active {
				current[[2]string{a.machine, a.session}] = struct{}{}
			}
		}
	}
	out := map[[2]string]time.Time{}
	for _, t := range tasks {
		// Describe this task's active keys without allocating a slice per task. A released link has a successor
		// when any active key differs from its own; multiple distinct active keys cover that case even when the
		// first active key is the released session's.
		var first [2]string
		haveActive, multipleActiveKeys := false, false
		for _, a := range t.agents {
			if a.session == "" || !a.active {
				continue
			}
			key := [2]string{a.machine, a.session}
			if !haveActive {
				first, haveActive = key, true
			} else if key != first {
				multipleActiveKeys = true
			}
		}
		for _, a := range t.agents {
			if a.session == "" {
				continue
			}
			key := [2]string{a.machine, a.session}
			if _, ok := current[key]; ok {
				continue
			}
			hasSuccessor := false
			if !t.closed && haveActive {
				hasSuccessor = first != key || multipleActiveKeys
			}
			if !Superseded(t.closed, !a.active, hasSuccessor) {
				continue
			}
			var cutoff time.Time
			if t.closed && t.closedAt.After(cutoff) {
				cutoff = t.closedAt
			}
			if !a.active && a.releasedAt.After(cutoff) {
				cutoff = a.releasedAt
			}
			if existing, ok := out[key]; !ok || cutoff.After(existing) {
				out[key] = cutoff
			}
		}
	}
	return out
}

// VisiblePendingCards filters a private copy of the pending inventory and its told IDs in place.
// Use the same supersession cutoffs as the session rows. Directory visibility uses the original
// machine id, while to-do ownership uses its canonical id. receivedAt is the hub first-receive
// time per card id; a zero entry leaves the node-stamped CreatedAt in effect (see EffectiveWaitAt).
func VisiblePendingCards(cards []proto.Interaction, told map[string]bool, cutoffs map[[2]string]time.Time,
	receivedAt map[string]time.Time, canonical func(string) string, hidden func(machine, session string) bool) ([]proto.Interaction, map[string]bool) {
	cards = slices.DeleteFunc(cards, func(ix proto.Interaction) bool {
		cutoff, gone := cutoffs[[2]string{canonical(ix.MachineID), ix.SessionID}]
		if (gone && StaleWait(cutoff, EffectiveWaitAt(ix.CreatedAt, receivedAt[ix.ID]))) || hidden(ix.MachineID, ix.SessionID) {
			delete(told, ix.ID)
			return true
		}
		return false
	})
	return cards, told
}

// StaleWait reports whether a wait timestamp is old enough to be hidden by a
// supersession cutoff. A zero cutoff means the book carried no event time; the
// safe historical behavior is to treat the wait as stale (callers that always
// have a real close/release time never hit this).
//
// Clock domain: the cutoff is stamped by the hub (DoneAt/ReleasedAt), while
// waitAt is the node-reported Interaction.CreatedAt from the node clock
// (internal/node/hooks.go). The hub runs no general node↔hub clock calibration,
// so callers map a skewed node time into the hub domain with EffectiveWaitAt
// before calling this; synced clocks pass through unchanged.
func StaleWait(cutoff, waitAt time.Time) bool {
	if cutoff.IsZero() {
		return true
	}
	return !waitAt.After(cutoff)
}

// SameSettledTurn reports whether two node turn timestamps identify the same
// turn. The hub compares node clocks only against node clocks (the close-bound
// identity is itself a node UpdatedAt), using the same ±2s window as
// agentdelivery.SameTurn. A zero time never matches.
func SameSettledTurn(current, settled time.Time) bool {
	if current.IsZero() || settled.IsZero() {
		return false
	}
	d := current.Sub(settled)
	return d > -2*time.Second && d < 2*time.Second
}

// ApplyStaleTurnSuppression implements the F1/round-3 owner decision for a
// superseded row with no fresh wait. The authoritative signal is the
// close-bound node turn identity (settledTurn, db.SessionWork.SettledTurnAt):
// suppress only when the session still sits on that exact turn, so a slow/fast
// node clock or a genuinely new post-close turn is never confused with the
// settled one. When a triage Work carries a hub stamp (Work.At) that predates
// the cutoff, it is a clock-independent supplement. With neither reliable hub
// evidence nor a matching identity the wait is kept (fail-open); this function
// never guesses from the hub clock. It mutates only the decorated copy after
// Work/Awaits decoration.
func ApplyStaleTurnSuppression(cutoff time.Time, sess *proto.Session, settledTurn time.Time) {
	if sess == nil {
		return
	}
	suppress := false
	if !settledTurn.IsZero() {
		suppress = SameSettledTurn(sess.UpdatedAt, settledTurn)
	} else if w := sess.Work; w != nil && !w.At.IsZero() {
		suppress = !w.At.After(cutoff)
	}
	if !suppress {
		return
	}
	if w := sess.Work; w != nil && w.Phase == proto.WorkBlocked && w.On == proto.WaitUser {
		sess.Work = nil
	}
	sess.AwaitsReply = false
}

// FreshActivity reports whether an activity timestamp is after the cutoff, i.e.
// new activity on the old session after the close/hand-off.
func FreshActivity(cutoff, at time.Time) bool {
	return !cutoff.IsZero() && at.After(cutoff)
}

// ClockSkewGuard is the largest disagreement allowed between the node clock
// that stamps Interaction.CreatedAt and the hub clock that stamps the
// close/release cutoff before the node time is treated as untrustworthy.
// NTP-synced hosts agree within seconds; a disagreement past this is an
// obviously slow or fast node clock rather than normal transport delay.
// Residual (by design): skew inside the guard cannot be distinguished from
// transport delay, so a node clock up to ClockSkewGuard slow can still hide a
// card made shortly after the cutoff and a fast clock can keep one made shortly
// before it. Tightening the guard would risk correcting ordinary delivery
// latency; a persisted first-receive time or per-machine offset estimate would
// close the gap (see PR follow-ups).
const ClockSkewGuard = 2 * time.Minute

// EffectiveWaitAt maps a node-stamped activity time into the hub clock domain
// the cutoff is expressed in. nodeAt is Interaction.CreatedAt (the node's
// clock; see internal/node/hooks.go, which falls back to the node's time.Now);
// receivedAt is when the hub first received the card (the hub clock, kept in
// memory only). When the two disagree by more than ClockSkewGuard the node clock
// is obviously skewed, so the hub receive time is used: a slow node clock must
// not make a genuinely post-cutoff card look old and get hidden, and a fast
// one must not keep a pre-cutoff card alive. Small skew passes nodeAt through,
// and a zero receivedAt (a card restored from storage, which carries no hub
// receive stamp) keeps nodeAt, so normal cutoff semantics never change.
func EffectiveWaitAt(nodeAt, receivedAt time.Time) time.Time {
	if receivedAt.IsZero() {
		return nodeAt
	}
	delta := nodeAt.Sub(receivedAt)
	if delta < 0 {
		delta = -delta
	}
	if delta > ClockSkewGuard {
		return receivedAt
	}
	return nodeAt
}

// DowngradeState recomputes a session's unified state without the stale owner-wait
// triggers (pending cards and a blocked terminal), so a superseded session falls
// back to its real turn/host state instead of staying needs_you. A stale blocked
// terminal settles to idle (a definite resting projection) rather than an
// unresolved unknown while the raw host status still reads blocked.
func DowngradeState(sess proto.Session, seenAt time.Time) string {
	cleared := sess
	cleared.PendingInteractions = 0
	if cleared.Status == proto.StatusBlocked {
		return proto.StateIdle
	}
	return AgentState(cleared, seenAt)
}
