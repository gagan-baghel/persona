// Package reworkescalation is the pure policy for rework-driven model escalation (#31963, part 2): given the
// configured per-tier ladder and the rework round that just happened, it decides what the supervisor does next.
// It has no I/O and no exported structs: the assistant root owns persistence and execution, and this package only
// answers deterministic questions so the ladder rules are unit-tested without a hub.
//
//persona:layer library
package reworkescalation

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// Action is one ladder cell.
const (
	// ActionRetry reruns the same candidate with the review feedback verbatim (the existing rework send).
	ActionRetry = "retry"
	// ActionEffortUp bumps the current candidate one effort level; a model without effort levels skips the cell.
	ActionEffortUp = "effort+"
	// ActionNext continues the same to-do on the tier's next ordered candidate, carrying the handoff brief and
	// review feedback through the existing continues mechanism.
	ActionNext = "next"
	// ActionStay keeps reworking on the same candidate without escalating.
	ActionStay = "stay"
)

// DefaultLadder is the ladder every tier uses when it has no explicit one: round 1 retry, round 2 next, from round
// 3 on stay (keep reworking; the existing max_rework_rounds safety cap still turns a stuck task into needs_user).
var DefaultLadder = []string{ActionRetry, ActionNext, ActionStay}

// DefaultExcludedKinds preserve the default for input changes and unmarked substantive progress.
var DefaultExcludedKinds = []string{"external_input", "substantive_new"}

// LadderKind attributes a substantive rework to quality only when the reviewer explicitly marked it.
// The original kind still governs the stalled counter and remains readable by older hubs.
func LadderKind(kind string, qualityDefect bool) string {
	if qualityDefect && kind == "substantive_new" {
		return "quality_defect"
	}
	return kind
}

// DefaultIdleFailure counts a no-progress/idle stall (>= 30 minutes) as one failure by default.
const DefaultIdleFailure = true

// TopRetryTop is the top action "keep retrying on the top candidate" (the default); TopOwner hands the task to the owner.
const (
	TopRetryTop = "retry_top"
	TopOwner    = "owner"
)

// DefaultTopAction is retry_top.
const DefaultTopAction = TopRetryTop

// MaxLadderCells bounds a configured ladder (rounds beyond it use the final cell).
const MaxLadderCells = 10

// ValidAction reports whether a ladder cell is one of the closed set.
func ValidAction(a string) bool {
	switch a {
	case ActionRetry, ActionEffortUp, ActionNext, ActionStay:
		return true
	default:
		return false
	}
}

// NormalizeLadder validates and trims one tier ladder. An empty ladder means the default. It returns false on an
// unknown action or an over-long ladder.
func NormalizeLadder(cells []string) ([]string, bool) {
	if len(cells) == 0 {
		return slices.Clone(DefaultLadder), true
	}
	if len(cells) > MaxLadderCells {
		return nil, false
	}
	out := make([]string, 0, len(cells))
	for _, c := range cells {
		c = strings.TrimSpace(c)
		if !ValidAction(c) {
			return nil, false
		}
		out = append(out, c)
	}
	return out, true
}

// CountsTowardLadder reports whether this review round advances the ladder. A rework kind on the excluded list does
// not; an empty kind (legacy/auto review) counts. Idle/no-progress failures are counted by the caller with kind
// IdleKind when idleFailure is on.
func CountsTowardLadder(kind string, excluded []string) bool {
	if kind == "" {
		return true
	}
	return !slices.Contains(excluded, kind)
}

// CountFailures counts the rework rounds since the task's last acceptance (or its start) whose kind advances the
// ladder. verdicts/kinds are parallel review-history slices, oldest first; an acceptance before the last row resets
// the window (matching the ledger's reworkedSinceAccepted). Scalars/slices keep the package free of exported records.
func CountFailures(verdicts, kinds []string, excluded []string) int {
	n := 0
	for i := len(verdicts) - 1; i >= 0; i-- {
		switch verdicts[i] {
		case "rework":
			if CountsTowardLadder(kinds[i], excluded) {
				n++
			}
		case "accepted":
			if i < len(verdicts)-1 {
				return n
			}
		}
	}
	return n
}

// IdleKind is the synthetic rework reason a no-progress/idle stall contributes when idle counting is on. It is not a
// task_review rework_kind; it only indexes the ladder's failure count.
const IdleKind = "no_progress"

// Decide maps a 1-based counted failure round and the tier ladder to (action, effort, skipped). round <= 0 yields
// the first cell. supportedEfforts is the model's levels weakest-first (empty/unknown means the model takes no
// effort); currentEffort is the effort the round ran with. skipped is true when an effort+ cell could not apply and
// the answer advanced to a later cell; effort is the bumped level for ActionEffortUp, else "". Returning scalars keeps
// this component free of exported records (the domain guard holds a new application package to zero).
func Decide(round int, ladder []string, supportedEfforts []string, currentEffort string) (action, effort string, skipped bool) {
	cells, ok := NormalizeLadder(ladder)
	if !ok {
		cells = slices.Clone(DefaultLadder)
	}
	if round < 1 {
		round = 1
	}
	idx := round - 1
	if idx >= len(cells) {
		idx = len(cells) - 1 // the final cell applies to every later round
	}
	action = cells[idx]
	if action != ActionEffortUp {
		return action, "", false
	}
	next, ok := NextEffort(currentEffort, supportedEfforts)
	if !ok {
		// A model without effort levels (e.g. seed) skips effort+: walk forward to the next usable cell, and if the
		// whole tail is effort+ the ladder's terminal behavior is stay.
		for j := idx + 1; j < len(cells); j++ {
			if cells[j] != ActionEffortUp {
				return cells[j], "", true
			}
		}
		return ActionStay, "", true
	}
	return ActionEffortUp, next, false
}

// NextEffort returns the next stronger supported effort after current. When current is empty or not in the supported
// list, the first supported level is used; ok is false when the model advertises no levels or is already at max.
func NextEffort(current string, supported []string) (string, bool) {
	levels := ProjectEfforts(supported)
	if len(levels) == 0 {
		return "", false
	}
	// EffortWords is the canonical total order; project the model's advertised vocab onto it so an unknown/alias
	// current still resolves.
	order := proto.EffortWords
	rank := func(e string) int { return slices.Index(order, e) }
	curRank := rank(current)
	if curRank < 0 {
		return levels[0], true
	}
	for _, e := range levels {
		if rank(e) > curRank {
			return e, true
		}
	}
	return "", false
}

// ProjectEfforts keeps the model's advertised levels in canonical weakest-first order, de-duplicated, dropping
// values outside the known effort vocabulary.
func ProjectEfforts(supported []string) []string {
	out := []string{}
	for _, e := range proto.EffortWords {
		if slices.Contains(supported, e) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}
