package taskapp

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Explicit follow-up disposition modes for accepted reviews (#25852).
const (
	FollowUpModeDone      = "done"
	FollowUpModeFixNow    = "fix_now"
	FollowUpModeDecide    = "decide"
	FollowUpModeScheduled = "scheduled"
	FollowUpModeDropped   = "dropped"
)

// NormalizeFollowUpMode trims and lowercases a task_review follow_up_mode argument.
func NormalizeFollowUpMode(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// ValidFollowUpMode reports whether mode is empty (legacy unspecified) or one of the
// explicit investigation follow-up dispositions.
func ValidFollowUpMode(mode string) bool {
	switch mode {
	case "", FollowUpModeDone, FollowUpModeFixNow, FollowUpModeDecide, FollowUpModeScheduled, FollowUpModeDropped:
		return true
	default:
		return false
	}
}

// FollowUpAllowsNoTodo reports whether mode may dispose of deferred_scope without linking
// a separate follow-up to-do (already resolved in place or explicitly dropped with rationale).
func FollowUpAllowsNoTodo(mode string) bool {
	return mode == FollowUpModeDone || mode == FollowUpModeDropped
}

// ValidateFollowUpArgs checks the argument-level contract for deferred_scope,
// follow_up_todo_id, and follow_up_mode before looking up any task state.
func ValidateFollowUpArgs(verdict, deferredScope, followUpID, mode, note, reason string) error {
	if !ValidFollowUpMode(mode) {
		return fmt.Errorf("follow_up_mode must be %s, %s, %s, %s, or %s",
			FollowUpModeDone, FollowUpModeFixNow, FollowUpModeDecide, FollowUpModeScheduled, FollowUpModeDropped)
	}
	if (deferredScope != "" || followUpID != "" || mode != "") && verdict != "accepted" {
		return errors.New("deferred_scope, follow_up_todo_id, and follow_up_mode apply to accepted only")
	}
	if followUpID != "" && deferredScope == "" {
		return errors.New("follow_up_todo_id requires deferred_scope")
	}
	if mode != "" && deferredScope == "" {
		return errors.New("follow_up_mode requires deferred_scope")
	}
	switch mode {
	case FollowUpModeDecide:
		if followUpID == "" {
			return errors.New("follow_up_mode decide requires follow_up_todo_id pointing to a linked to-do with an answerable needs_user decision, or review this task itself as needs_user")
		}
	case FollowUpModeFixNow:
		if followUpID == "" {
			return errors.New("follow_up_mode fix_now requires follow_up_todo_id pointing to a linked repair task with an active Agent, task plan, or completed repair, or use verdict=rework")
		}
	case FollowUpModeScheduled:
		if followUpID == "" {
			return errors.New("follow_up_mode scheduled requires follow_up_todo_id pointing to an open linked to-do with a reminder/due time or active park/watch wait")
		}
	case FollowUpModeDone:
		if followUpID == "" && strings.TrimSpace(note) == "" && strings.TrimSpace(reason) == "" {
			return errors.New("follow_up_mode done without follow_up_todo_id requires completion evidence in note or reason")
		}
	case FollowUpModeDropped:
		if followUpID == "" && strings.TrimSpace(note) == "" && strings.TrimSpace(reason) == "" {
			return errors.New("follow_up_mode dropped without follow_up_todo_id requires a no-action rationale in note or reason")
		}
	}
	return nil
}

// ValidateFollowUpDisposition verifies inside the review write boundary that followUpID
// satisfies structural linkage and, when mode is specified, is not an inert bare to-do.
func ValidateFollowUpDisposition(
	mode, parentID, followUpID string,
	found, linked, closed, cancelled, failedStart bool,
	hasOpenDecision, hasAnsweredDecision bool,
	hasActiveAgent, hasPlan, hasActiveSupervision bool,
	hasScheduleTime, hasActiveParkWait bool,
) error {
	if !found || followUpID == parentID || !linked {
		return DeferredScopeError(followUpID)
	}
	switch mode {
	case "":
		if closed {
			return DeferredScopeError(followUpID)
		}
		return nil
	case FollowUpModeDecide:
		if hasOpenDecision || hasAnsweredDecision {
			return nil
		}
		return fmt.Errorf(
			"accepted: follow_up_mode %q requires linked follow-up %q to carry an answerable (or owner-answered) needs_user decision, not a bare open to-do. Review %q with verdict=needs_user (for example Fix / Don't fix now / Already handled) or choose fix_now, scheduled, done, or dropped. Nothing was written.",
			mode, followUpID, followUpID,
		)
	case FollowUpModeFixNow:
		if cancelled || failedStart {
			return fmt.Errorf(
				"accepted: follow_up_mode %q cannot use cancelled or failed-start follow-up %q. Link an active or completed repair task, or use follow_up_mode dropped/decide. Nothing was written.",
				mode, followUpID,
			)
		}
		if hasActiveAgent || hasPlan || hasActiveSupervision || closed {
			return nil
		}
		return fmt.Errorf(
			"accepted: follow_up_mode %q requires linked follow-up %q to have an active Agent, task plan, active supervision, or completed repair, not an inert open to-do. Dispatch it with task_plan or choose decide/scheduled. Nothing was written.",
			mode, followUpID,
		)
	case FollowUpModeScheduled:
		if closed {
			return fmt.Errorf(
				"accepted: follow_up_mode %q requires linked follow-up %q to remain open with a next-review time or active park/watch wait. Nothing was written.",
				mode, followUpID,
			)
		}
		if hasScheduleTime || hasActiveParkWait {
			return nil
		}
		return fmt.Errorf(
			"accepted: follow_up_mode %q requires linked follow-up %q to have a reminder/due/someday time or an active parked/watch/event wait, not an unscheduled open to-do. Nothing was written.",
			mode, followUpID,
		)
	case FollowUpModeDone:
		if closed && !cancelled && !failedStart {
			return nil
		}
		return fmt.Errorf(
			"accepted: follow_up_mode %q requires linked follow-up %q to be completed (not open, cancelled, or failed-start). Nothing was written.",
			mode, followUpID,
		)
	case FollowUpModeDropped:
		if cancelled || (closed && hasAnsweredDecision) {
			return nil
		}
		return fmt.Errorf(
			"accepted: follow_up_mode %q requires linked follow-up %q to be cancelled or closed with an owner decision, not left open. Nothing was written.",
			mode, followUpID,
		)
	default:
		return fmt.Errorf("follow_up_mode must be %s, %s, %s, %s, or %s",
			FollowUpModeDone, FollowUpModeFixNow, FollowUpModeDecide, FollowUpModeScheduled, FollowUpModeDropped)
	}
}

// FollowUpDecisionPieceAllowed reports whether a supervisor may attach a needs_user owner
// decision directly to an unsupervised linked follow-up child of an ordinary (non-multi-issue)
// supervised parent task without starting an Agent on the child first (#25852).
func FollowUpDecisionPieceAllowed(
	parentFound, parentClosed, parentHasInvestigation, parentSupervised, canReviewParent bool,
	childClosed, childHasSupervision, childLinkedToParent bool,
) bool {
	return parentFound && !parentClosed && !parentHasInvestigation && parentSupervised && canReviewParent &&
		!childClosed && !childHasSupervision && childLinkedToParent
}

// DeferredScopeLedgerError refuses recording deferred_scope on a task review without a ledger.
func DeferredScopeLedgerError(ledger bool, deferredScope string) error {
	if !ledger && deferredScope != "" {
		return errors.New("accepted: deferred scope requires a review ledger. Ask the main conversation to review it or use accepted with user_check: true. Nothing was written.")
	}
	return nil
}

// DeferredScopeError builds the standard refusal for an invalid or missing deferred-scope follow-up.
func DeferredScopeError(followUpTodoID string) error {
	detail := ""
	if followUpTodoID != "" {
		detail = fmt.Sprintf(" Follow-up %q must be open and linked through part_of or after.", followUpTodoID)
	}
	return fmt.Errorf("accepted: deferred scope has no owner action.%s Use needs_user for a decision or "+
		"name an open linked follow-up to-do in follow_up_todo_id. Nothing was written.", detail)
}

// ReviewReply joins a review's note and check evidence into the reply text read by acceptance asks.
func ReviewReply(note string, checks []assistantwire.ReviewCheck) string {
	lines := []string{note}
	for _, c := range checks {
		lines = append(lines, c.Criterion+": "+c.Evidence)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// ReworkChecks converts review checks to prompt checks for supervisor rework instructions.
func ReworkChecks(list []assistantwire.ReviewCheck) []prompts.SuperviseCheck {
	out := make([]prompts.SuperviseCheck, 0, len(list))
	for _, c := range list {
		out = append(out, prompts.SuperviseCheck{Criterion: c.Criterion, Met: c.Met, Evidence: c.Evidence})
	}
	return out
}

// ReviewSupersededReason extracts the supervisor's natural-language reason when task_review
// supersedes an earlier pending needs_user decision.
func ReviewSupersededReason(verdict, reason, note, decisionReason string, checks []assistantwire.ReviewCheck) string {
	reason = strings.TrimSpace(reason)
	switch verdict {
	case "rework":
		if note != "" {
			return textfmt.Clip(textfmt.OneLine(note), 300)
		}
		for _, c := range checks {
			if !c.Met {
				if c.Evidence != "" {
					return textfmt.Clip(textfmt.OneLine(c.Criterion+": "+c.Evidence), 300)
				}
				return textfmt.Clip(textfmt.OneLine(c.Criterion), 300)
			}
		}
	case "needs_user":
		if s := cmp.Or(note, decisionReason, reason); s != "" {
			return textfmt.Clip(textfmt.OneLine(s), 300)
		}
	default:
		if s := cmp.Or(reason, note); s != "" {
			return textfmt.Clip(textfmt.OneLine(s), 300)
		}
	}
	return ""
}

// LinkedParentIDs returns the candidate parent IDs (part_of and after) for a linked child to-do.
func LinkedParentIDs(partOf string, after []string) []string {
	out := append([]string(nil), after...)
	if partOf != "" {
		out = append(out, partOf)
	}
	return out
}

// IsActiveSupervisionState reports whether an effective supervision state indicates active
// supervised execution or review rather than waiting on the owner, parked, or terminal.
func IsActiveSupervisionState(state string) bool {
	return state == "" || state == "working" || state == reviewPendingState || state == "rework" || state == UserCheckState
}

// HasScheduleTime reports whether a follow-up to-do carries an explicit reminder, due, or someday time.
func HasScheduleTime(remindAt, dueAt *time.Time, dueDate string, somedayUntil *time.Time) bool {
	return remindAt != nil || dueAt != nil || dueDate != "" || somedayUntil != nil
}

// ValidateVerdict checks review intent before looking up the task.
func ValidateVerdict(verdict, kind, note, reason string, withdraw, userCheck, qualityDefect bool) error {
	switch verdict {
	case "accepted", "rework", "needs_user", "parked", "cancelled":
	case "findings":
	default:
		return fmt.Errorf("verdict must be accepted, rework, needs_user, parked, cancelled or findings")
	}
	if err := ValidateReworkClassification(verdict, kind, qualityDefect); err != nil {
		return err
	}

	if withdraw && (verdict != "accepted" || userCheck) {
		return fmt.Errorf("withdraw_needs_user applies to accepted only (without user_check)")
	}
	if withdraw && note == "" && strings.TrimSpace(reason) == "" {
		return fmt.Errorf("withdraw_needs_user: say in note why the user is not needed after all (the decision card is closed with it)")
	}
	return nil
}
