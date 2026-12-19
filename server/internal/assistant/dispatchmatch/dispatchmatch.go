// Package dispatchmatch holds the deterministic matching, separation-coverage, candidate-ranking, and
// grounded-evidence rules shared by task_plan, agent_start and their Start rechecks: normalized title equality,
// session-id prefixes, per-candidate distinct_from coverage, inverse-frequency bigram ranking, and exact-quote
// evidence verification. It never calls a model, reads the store or decides whether two scopes are similar.
// Every candidate that blocks a new task must be named exactly once with a nonempty reason, and the caller's
// reasons are then kept on the new task's brief. An unmentioned candidate or an empty reason is missing coverage,
// not a generic duplicate.
//
// The declarations travel as a map from the existing to-do id to its trimmed reason.
//
//persona:layer library
package dispatchmatch

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// NormalizeTitle applies the one title comparison form used by exact-title overlap detection.
func NormalizeTitle(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(title)), " "))
}

// SameTitle reports whether two nonempty titles are equal after normalization.
func SameTitle(a, b string) bool {
	na := NormalizeTitle(a)
	return na != "" && na == NormalizeTitle(b)
}

// SessionIDPrefix reports whether token is the first eight hex characters of session.
func SessionIDPrefix(token, session string) bool {
	if len(token) != 8 || !strings.HasPrefix(session, token) {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}

// Covered reports whether reasons contains a nonempty declaration for todoID.
func Covered(todoID string, reasons map[string]string) bool {
	return strings.TrimSpace(reasons[strings.TrimSpace(todoID)]) != ""
}

// Missing returns, in candidate order, the ids with no nonempty declaration. Duplicate candidate ids are reported
// once. Empty candidate ids are ignored; matchers only pass real to-do ids.
func Missing(candidateIDs []string, reasons map[string]string) []string {
	seen := make(map[string]bool, len(candidateIDs))
	var missing []string
	for _, id := range candidateIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if !Covered(id, reasons) {
			missing = append(missing, id)
		}
	}
	return missing
}

// ExistingTodoError is the one reuse refusal for both the planning check and the Start recheck. It names the
// existing to-do, offers continuation/reuse alternatives, and puts any uncovered ids first so the caller knows
// exactly which declarations to add.
func ExistingTodoError(todoID, title, match, target string, canSend bool, missing []string) error {
	var err error
	if canSend {
		err = fmt.Errorf("existing to-do %s (%q) %s. Use agent_send to %s if available, "+
			"use task_plan with continues and continues_why to replace it on the original to-do, "+
			"or give distinct_from for every matching todo_id with a nonempty reason why this is separate work "+
			"(for example a different functional scope or independent validation); the reasons are kept on the new task. "+
			"For follow-up requirements use task_scope with the full expanded done_when, then agent_send "+
			"(resume=true and resume_why if stopped) to the original session. Nothing was dispatched",
			todoID, title, match, target)
	} else {
		err = fmt.Errorf("existing to-do %s (%q) %s. "+
			"Use task_plan with continues and continues_why to replace it on the original to-do, "+
			"or give distinct_from for every matching todo_id with a nonempty reason why this work should be separate; "+
			"the reasons are kept on the new task. Nothing was dispatched", todoID, title, match)
	}
	if note := NeedsReason(missing); note != "" {
		return fmt.Errorf("%s %w", note, err)
	}
	return err
}

// NeedsReason names every uncovered to-do in one actionable sentence for a tool error. It returns "" when every id
// is covered.
func NeedsReason(missing []string) string {
	if len(missing) == 0 {
		return ""
	}
	return "distinct_from needs a nonempty reason for todo_id(s) " + strings.Join(missing, ", ") + "."
}

// ReadonlyGateSatisfied reports whether an execution-time read-only scope mismatch against todoID is cleared.
// Non-owner callers (auto-start, agent_start) never pass. An explicit owner Start passes when it carries
// overrideReason, or when the overlapping read-only to-do is already closed (so task_scope/continues cannot widen
// its brief) and the plan explicitly names it in distinct_from (#32128).
func ReadonlyGateSatisfied(todoID string, todoDone bool, reasons map[string]string, ownerStart bool, overrideReason string) bool {
	if !ownerStart {
		return false
	}
	id := strings.TrimSpace(todoID)
	if id == "" {
		return false
	}
	if overrideReason != "" && strings.TrimSpace(reasons[id]) == overrideReason {
		return true
	}
	return todoDone && Covered(id, reasons)
}

// ReadonlyOverlapErrorKey returns the i18n catalog key for a read-only scope mismatch refusal.
// A closed read-only to-do cannot be modified with task_scope, so callers are directed to a Start-gated separate plan.
func ReadonlyOverlapErrorKey(todoDone bool) string {
	if todoDone {
		return "assistant-tasks.readonly_overlap_closed"
	}
	return "assistant-tasks.readonly_overlap"
}
