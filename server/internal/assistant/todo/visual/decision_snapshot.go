package visual

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// decisionSnapshot is the complete material and observation read required before todo_visual.
// Accessors keep application records out of the exported-domain ratchet.
type decisionSnapshot struct {
	revision     string
	title        string
	todo         *db.TodoRow
	decisions    []db.TodoDecisionRow
	blockers     []db.TodoBlockerRow
	observations db.TodoMaterialObservation
}

func (s decisionSnapshot) Revision() string                         { return s.revision }
func (s decisionSnapshot) Title() string                            { return s.title }
func (s decisionSnapshot) Todo() *db.TodoRow                        { return s.todo }
func (s decisionSnapshot) Decisions() []db.TodoDecisionRow          { return s.decisions }
func (s decisionSnapshot) Blockers() []db.TodoBlockerRow            { return s.blockers }
func (s decisionSnapshot) Observations() db.TodoMaterialObservation { return s.observations }

// ReadDecisionSnapshot returns one coherent material/observation snapshot and its write token.
func ReadDecisionSnapshot(ctx context.Context, store any, todoID string) (decisionSnapshot, error) {
	out := decisionSnapshot{observations: db.TodoMaterialObservation{
		OtherPRs: []assistantwire.TodoJourneyPRStatus{}, FreshnessSignals: []db.TodoFreshnessObservation{}}}
	if snapshots, ok := store.(interface {
		TodoMaterialSnapshot(context.Context, string) (*db.TodoMaterialSnapshot, error)
	}); ok {
		snapshot, err := snapshots.TodoMaterialSnapshot(ctx, todoID)
		if err != nil {
			return out, err
		}
		visible := make([]db.TodoDecisionRow, 0, len(snapshot.Decisions))
		for _, decision := range snapshot.Decisions {
			if decision.SupersededBy == "" {
				visible = append(visible, decision)
			}
		}
		observation, err := snapshot.Observation()
		if err != nil {
			return out, err
		}
		out.revision = db.TodoVisualRevision(snapshot.MaterialHash(), db.TodoObservationHash(observation))
		out.title, out.todo = snapshot.Todo.Title, snapshot.Todo
		out.decisions, out.blockers, out.observations = visible, snapshot.Blockers, observation
		return out, nil
	}
	decisions, err := store.(interface {
		ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error)
	}).ListTodoDecisions(ctx, todoID, false)
	if err != nil {
		return out, err
	}
	material, err := materialRevisionFallback(ctx, store, todoID)
	if err != nil {
		return out, err
	}
	out.revision = db.TodoVisualRevision(material, "")
	out.decisions = decisions
	return out, nil
}

func materialRevisionFallback(ctx context.Context, store any, todoID string) (string, error) {
	row, err := store.(interface {
		GetTodo(context.Context, string) (*db.TodoRow, error)
	}).GetTodo(ctx, todoID)
	if err != nil {
		return "", err
	}
	decisions, err := store.(interface {
		ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error)
	}).ListTodoDecisions(ctx, todoID, true)
	if err != nil {
		return "", err
	}
	var blockers []db.TodoBlockerRow
	if lister, ok := store.(interface {
		ListTodoBlockersByTodo(context.Context, string) ([]db.TodoBlockerRow, error)
	}); ok {
		blockers, err = lister.ListTodoBlockersByTodo(ctx, todoID)
		if err != nil {
			return "", err
		}
	}
	return db.TodoVisualMaterialHashWithBlockers(db.TodoMaterialHash(row), decisions, blockers), nil
}

// BlockerViews returns blocker topology without attempt/wake bookkeeping.
func BlockerViews(rows []db.TodoBlockerRow) []assistantwire.TodoAgentBlockerView {
	out := make([]assistantwire.TodoAgentBlockerView, 0, len(rows))
	for _, row := range rows {
		view := assistantwire.TodoAgentBlockerView{ID: assistantwire.TodoAgentBlockerID(row.ID), Kind: assistantwire.TodoJourneyBlockerKind(row.Kind),
			TargetRef: row.TargetRef, ConditionJSON: row.ConditionJSON, State: assistantwire.TodoJourneyBlockerState(row.State),
			EdgeEpoch: row.EdgeEpoch, LegacyAfter: row.LegacyAfter}
		if row.ResolvedAt != nil {
			view.ResolvedAt = row.ResolvedAt.UTC()
		}
		out = append(out, view)
	}
	return out
}

// DecisionViews marks current versus earlier outcomes against the snapshot completion time.
func DecisionViews(doneAt *time.Time, list []db.TodoDecisionRow) []assistantwire.TodoAgentDecisionView {
	out := make([]assistantwire.TodoAgentDecisionView, 0, len(list))
	for _, row := range list {
		by := "user"
		if row.Source == db.DecisionAgent || row.Source == db.DecisionOutcome {
			by = "agent"
		}
		view := assistantwire.TodoAgentDecisionView{ID: assistantwire.TodoAgentDecisionID(row.ID), Question: row.Question, Choice: row.Choice, Reason: row.Reason, By: by,
			Supersedes: assistantwire.TodoAgentDecisionID(row.SupersedesID), At: row.CreatedAt.UTC().Format(time.RFC3339), GrantsExecute: row.GrantsExecute}
		if at, ok := CompletionOfDecision(row); ok {
			view.PhaseCompletedAt, view.SourceSession = at, row.SourceSession
			_, view.Historical = EarlierPhase(doneAt, row)
		}
		out = append(out, view)
	}
	return out
}

// CompletionOfDecision recognizes only rows written by outcomeDecisions.
func CompletionOfDecision(d db.TodoDecisionRow) (time.Time, bool) {
	if d.Source != db.DecisionOutcome {
		return time.Time{}, false
	}
	key, ok := strings.CutPrefix(d.SourceMessage, "outcome:"+d.TodoID+":")
	if !ok {
		return time.Time{}, false
	}
	stamp, _, ok := strings.Cut(key, "#")
	if !ok {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	return at, err == nil
}

// EarlierPhase reports whether an outcome belongs to an earlier completion of this todo.
func EarlierPhase(doneAt *time.Time, d db.TodoDecisionRow) (time.Time, bool) {
	at, ok := CompletionOfDecision(d)
	return at, ok && (doneAt == nil || !at.Truncate(time.Microsecond).Equal(doneAt.Truncate(time.Microsecond)))
}
