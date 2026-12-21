// Package compactliveness owns the pure decision rules for the node's pre-send
// compaction wait: separating a transient inventory miss from a real Agent
// exit, classifying a turn collision, and deciding when a turn is fresh enough
// to race /compact.
//
// The package has no node/host dependencies so the rules can be tested with
// plain facts; the root node adapts its inventory, screen and rollout reads to
// them. State types keep their fields unexported and classifications are int
// aliases, so a new library package adds no domain ratchet records.
//
//persona:layer library
package compactliveness

import (
	"time"

	"github.com/nwverse/persona/server/internal/screen"
)

// Class is how a failed pre-send compaction should be handled. An int alias
// (not `type Class int`) adds no named primitive to the domain ratchet.
type Class = int

const (
	// ClassOther is a normal compaction failure (no record, timeout, runtime error).
	ClassOther Class = iota
	// ClassHoldTurn means a live turn owned the terminal: hold the message and retry after the turn ends.
	ClassHoldTurn
	// ClassQuit means the Agent's exit was confirmed through the debounced live-evidence check.
	ClassQuit
)

// Observation is one probe's facts about a session's terminal. Its fields are
// unexported; construct it with NewObservation so callers cannot build a
// partially classified record.
type Observation struct {
	registered bool
	terminal   bool
	evidence   bool
}

// NewObservation builds one probe observation.
func NewObservation(registered, terminal, evidence bool) Observation {
	return Observation{registered: registered, terminal: terminal, evidence: evidence}
}

// Tracker debounces a missing registry entry. A wholesale inventory rebuild can
// drop a live Codex pane for one refresh while its pane/thread identity is
// unresolved (a busy home index, an identity lookup timeout). One absent probe
// must therefore not be reported as "the agent quit"; a real exit is still
// confirmed after a few consecutive empty probes, or immediately on a definite
// terminal signal.
type Tracker struct {
	confirm int
	missing int
}

// NewTracker returns a tracker that confirms an exit after confirmTicks
// consecutive probes with neither registration nor live evidence.
func NewTracker(confirmTicks int) *Tracker {
	if confirmTicks < 1 {
		confirmTicks = 1
	}
	return &Tracker{confirm: confirmTicks}
}

// Observe records one probe and reports whether the Agent is confirmed gone.
func (t *Tracker) Observe(o Observation) bool {
	if o.terminal {
		return true
	}
	if o.registered || o.evidence {
		t.missing = 0
		return false
	}
	t.missing++
	return t.missing >= t.confirm
}

// TurnFacts are the authoritative signs of a running turn immediately before
// /compact is typed. Fields stay unexported and are set via NewTurnFacts.
type TurnFacts struct {
	hostBusy          bool
	rolloutFresh      bool
	screenTurnWorking bool
}

// NewTurnFacts builds the collision facts.
func NewTurnFacts(hostBusy, rolloutFresh, screenTurnWorking bool) TurnFacts {
	return TurnFacts{hostBusy: hostBusy, rolloutFresh: rolloutFresh, screenTurnWorking: screenTurnWorking}
}

// Collision reports whether typing /compact now would race a live turn. An open
// but stale rollout turn alone is not a collision; the fresh-activity and
// screen/host signs are. A compaction already under way is not a collision.
func (f TurnFacts) Collision() bool {
	return f.hostBusy || f.rolloutFresh || f.screenTurnWorking
}

// FreshOpenTurn reports whether an open rollout turn's newest activity is recent.
func FreshOpenTurn(open bool, activityAt, now time.Time, window time.Duration) bool {
	return open && !activityAt.IsZero() && window > 0 && !now.Before(activityAt) && now.Sub(activityAt) <= window
}

// ScreenEvidence classifies one Codex TUI read for the gone decision. A
// readable Codex view is live evidence; a host/terminal error the node maps
// to the ErrTerminalGone sentinel confirms the terminal is gone. Any other
// read failure is unknown (neither live nor dead).
func ScreenEvidence(view string, working, compacting bool, terminalErr bool) (live, terminal bool) {
	if terminalErr {
		return false, true
	}
	if working || compacting {
		return true, false
	}
	switch view {
	case screen.CodexComposer, screen.CodexApproval, screen.CodexQuestion, screen.CodexDialog,
		screen.CodexTranscript, screen.CodexAsyncPane:
		return true, false
	}
	return false, false
}

// Classify maps the two node-level facts to the handling class. The node
// wrapper derives them from its typed errors; keeping this a pure function
// makes the policy independently testable.
func Classify(turnActive, confirmedQuit bool) Class {
	switch {
	case turnActive:
		return ClassHoldTurn
	case confirmedQuit:
		return ClassQuit
	default:
		return ClassOther
	}
}
