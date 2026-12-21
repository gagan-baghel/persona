package projection

import (
	todoview "github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Written maps one committed task row onto the Core Task write receipt (TaskWritten). Every Core Task write path
// (create, edit, seen, Inbox commit and external-run put/clear) goes through this single pure mapper, so the additive
// v2 scalars and their normalization are consistent with the TaskSummary projection (#34745, W2-S2).
//
// facts is the same neutral task facts shape Summary reads; notes is the row's body, which the list facts do not
// carry; cancelled is the root book's authoritative predicate (stored marker, done_by=cancelled or a review-verdict
// cancellation), covering legacy rows whose own cancelled_at marker was never stored.
func Written(manager assistantwire.TaskManagerID, facts *todoview.Facts, cancelled bool, notes string) assistantwire.TaskWritten {
	return assistantwire.TaskWritten{
		ID:          assistantwire.TaskID(facts.ID),
		Manager:     manager,
		Title:       assistantwire.TaskTitle(facts.Title),
		Notes:       notes,
		CreatedAt:   utcTime(facts.CreatedAt),
		UpdatedAt:   utcTime(facts.UpdatedAt),
		DoneAt:      utcPtr(facts.DoneAt),
		ReopenedAt:  utcPtr(facts.ReopenedAt),
		SeenAt:      utcPtr(facts.SeenAt),
		CancelledAt: utcPtr(cancelledAtValue(facts.CancelledAt, facts.DoneAt, cancelled)),
		DueAt:       utcPtr(facts.DueAt),
		Project:     facts.Project,
		Priority:    priorityOf(facts.Priority),
		Quiet:       facts.Quiet,
		ExternalRun: ExternalRun(facts.ExternalRun),
	}
}
