// Package gate checks supervised step acceptance against the live task graph.
//
//persona:layer application
package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/assistant/matter/contract"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
)

// Host reconciles the durable root while the caller holds the task writer.
type Host interface {
	MatterContract(context.Context, string) (string, bool, error)
	BindMatterSteps(context.Context, string) error
}

// Linked preserves the existing child and prerequisite forms. Two unrelated
// roots with empty parent IDs do not constitute siblings.
func Linked(step, parent, nextParent string, after []string) bool {
	return nextParent == step || slices.Contains(after, step) || parent != "" && parent == nextParent
}

// Accept is called for a real child of an open task. The live child link
// takes precedence over a stale single-step projection after a rolling upgrade.
func Accept(ctx context.Context, h Host, root string, carried, leader bool, closing string) error {
	state := contract.InvariantStateOk()
	if h != nil {
		raw, single, err := h.MatterContract(ctx, root)
		if err != nil {
			return err
		}
		if single || raw == "" {
			if err := h.BindMatterSteps(ctx, root); err != nil {
				return err
			}
		}
		switch raw {
		case "", "ok":
		case "violation":
			state = contract.InvariantStateViolation()
		case "escalated":
			state = contract.InvariantStateEscalated()
		case "closed":
			return errors.New("the matter changed during review; reload its tasks")
		default:
			return errors.New("unknown matter state; reload its tasks")
		}
	}
	if jobs, ok := h.(interface {
		MatterJobContinues(context.Context, string, string) (bool, error)
	}); ok && !carried && closing != "" {
		var err error
		carried, err = jobs.MatterJobContinues(ctx, root, closing)
		if err != nil {
			return err
		}
	}
	c := contract.ContinuationAbsent()
	if carried {
		c = contract.ContinuationActive()
	}
	if state.CanAccept(c) {
		return nil
	}
	if leader {
		return autonomy.Refuse("continuation_required", true, "Use verdict=needs_user with reason and recommend so the supervisor can arrange the next step.")
	}
	return autonomy.Refuse("continuation_required", false,
		fmt.Sprintf("If the whole task is complete, verify all root criteria and call task_review with todo_id=%s and verdict=accepted to close the root first. Then retry verdict=accepted on this step.", root),
		"Retry verdict=accepted with deferred_scope and follow_up_todo_id naming an open linked step.",
		"Use verdict=parked with reason, waiting_on, evidence and until for a bounded wait.",
		"Use verdict=needs_user with why_owner, reason, recommend, options, cost_of_waiting, prior_decision and new_context for an owner decision.")
}

// RequireReport distinguishes an omitted field (also JSON null) from [].
func RequireReport(readonly, investigation, declared bool) error {
	f := contract.FindingsOrdinary()
	if readonly || investigation {
		f = contract.FindingsMissing()
		if declared {
			f = contract.FindingsClean()
		}
	}
	if !f.CanClose() {
		return autonomy.Refuse("findings_required", false, "Call report_to_supervisor(kind=done) with findings, using findings: [] for a clean report.")
	}
	return nil
}

// Disposed checks the result of validating every stored disposition against
// live evidence, including decisions and replacement tasks.
func Disposed(total, missing int) bool {
	f := contract.FindingsResolved()
	if total == 0 {
		f = contract.FindingsClean()
	}
	if missing > 0 {
		f = contract.FindingsUnresolved()
	}
	return f.CanClose()
}

// Decisions only lists the decisions still in effect on this task.
type Decisions interface {
	ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error)
}

// Park validates both the binding and the date. A supervisor's reason or a
// decision on a different task cannot authorize a long wait.
func Park(ctx context.Context, st Decisions, id, waitingOn, target string, now, until time.Time) (bool, error) {
	until = until.UTC()
	if until.Year() < 1678 || until.Year() > 2261 {
		return false, ParkDeadlineExceeded()
	}
	start, end := instant.At(now), instant.At(until)
	if contract.WaitBounded().Allows(start, end) {
		return false, nil
	}
	if waitingOn == "date" && target != "" && st != nil && contract.WaitOwnerDate().Allows(start, end) {
		rows, err := st.ListTodoDecisions(ctx, id, false)
		if err != nil {
			return false, err
		}
		for _, d := range rows {
			if d.ID != target || d.TodoID != id || d.SupersededBy != "" || !OwnerSource(d.Source) {
				continue
			}
			choice := strings.TrimSpace(d.Choice)
			at, err := time.Parse(time.RFC3339, choice)
			if err == nil && at.Equal(until) || choice == until.Format(time.DateOnly) {
				return true, nil
			}
		}
	}
	return false, ParkDeadlineExceeded()
}

// ParkDeadlineExceeded also covers requests without usable decision evidence.
func ParkDeadlineExceeded() error {
	return autonomy.Refuse("park_deadline_exceeded", false, "Use until within 14 days, or waiting_on=date with evidence.target naming a current owner decision whose choice is the requested UTC date or RFC 3339 time.", "Use verdict=needs_user to request a date.")
}

func OwnerSource(source string) bool {
	return source == db.DecisionManual || source == db.DecisionCard || source == db.DecisionThread
}

// StreakExceeded shows the evidence for the current streak, without
// replaying the history of unrelated waits into the next conversation.
func StreakExceeded[T any](count int, proposed *T, n int, at func(int) (time.Time, *T)) error {
	var readings []string
	for i := n - 1; i >= 0 && len(readings) < count-1; i-- {
		when, r := at(i)
		if r != nil {
			data, _ := json.Marshal(r)
			readings = append(readings, when.Format(time.RFC3339)+": "+string(data))
		}
	}
	slices.Reverse(readings)
	data, _ := json.Marshal(proposed)
	return autonomy.Refuse("park_streak_exceeded", true, fmt.Sprintf("Use verdict=needs_user with Change approach / Keep waiting, why_owner, reason, recommend, options and cost_of_waiting. No progress after %d consecutive identical results. Readings: %s; proposed: %s", count, strings.Join(readings, "; "), data))
}
