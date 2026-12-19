package attentionmetrics

import (
	"context"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const (
	acceptanceSettingKey = "assistant.acceptance"
	askTodosSettingKey   = "assistant.ask_todos"
	todoReopenedEvent    = "todo_reopened"
)

type settingsStore interface {
	Setting(context.Context, string, any) (bool, error)
}

type confirmationStore interface {
	ConfirmationCounts(context.Context, time.Time, time.Time) ([]db.ConfirmationCount, error)
}

type todoStore interface {
	AttentionTodoRows(context.Context, time.Time, time.Time) ([]db.AttentionTodo, error)
}

type decisionStore interface {
	AttentionDecisionResponseRows(context.Context, time.Time, time.Time) ([]db.AttentionDecisionResponse, error)
}

type reopenStore interface {
	WorkEventsBetween(context.Context, time.Time, time.Time, []string) ([]db.WorkEvent, error)
}

// reconcileStore remains a narrow feature-detected seam for lightweight stores and older schemas.
// Production *db.DB reads PR2a directly; a missing table/query error degrades only this source.
type reconcileStore interface {
	AttentionReconcileProposals(context.Context, time.Time, time.Time) ([]db.AttentionReconcileProposal, error)
}

var _ reconcileStore = (*db.DB)(nil)

type acceptanceAsk struct {
	AskedAt      time.Time      `json:"asked_at"`
	AcceptedAt   time.Time      `json:"accepted_at,omitzero"`
	BySupervisor bool           `json:"by_supervisor,omitempty"`
	ByAssistant  bool           `json:"by_assistant,omitempty"`
	ByDefault    bool           `json:"by_default,omitempty"`
	WithdrawnAt  time.Time      `json:"withdrawn_at,omitzero"`
	Outcome      string         `json:"outcome,omitempty"`
	WhyOwner     string         `json:"why_owner,omitempty"`
	Superseded   bool           `json:"superseded,omitempty"`
	AgentReply   map[string]any `json:"agent_reply,omitempty"`
}

type storedAskTodo struct {
	TodoID  string    `json:"todo_id"`
	AskedAt time.Time `json:"asked_at"`
}

type input struct {
	now               time.Time
	confirmations     map[int][]db.ConfirmationCount
	confirmationState map[int]sourceState
	todos             []db.AttentionTodo
	decisions         []db.AttentionDecisionResponse
	acceptance        map[string]acceptanceAsk
	askTodos          []storedAskTodo
	reopens           []db.WorkEvent
	reconcile         []db.AttentionReconcileProposal
	states            sourceStates
}

type sourceState = string

type sourceStates struct {
	todos      sourceState
	decisions  sourceState
	acceptance sourceState
	reopens    sourceState
	reconcile  sourceState
}

const (
	stateAvailable   = "available"
	stateUnavailable = "unavailable"
)

// Read loads the longest window once per source and builds both projections. Every read is independent:
// a missing method or a query error degrades only that source. ConfirmationCounts is called for each
// window because its grouped rows contain counts, not event timestamps that could be re-windowed locally.
func Read(ctx context.Context, store any, now time.Time) w.AttentionMetrics {
	in := input{
		now:               normalizedNow(now),
		confirmations:     map[int][]db.ConfirmationCount{},
		confirmationState: map[int]sourceState{7: stateUnavailable, 30: stateUnavailable},
		acceptance:        map[string]acceptanceAsk{},
		states: sourceStates{
			todos: stateUnavailable, decisions: stateUnavailable,
			acceptance: stateUnavailable, reopens: stateUnavailable, reconcile: stateUnavailable,
		},
	}
	if store == nil {
		return build(in)
	}
	since30, until := windowStart(in.now, 30), in.now
	if settings, ok := store.(settingsStore); ok {
		var acceptance map[string]acceptanceAsk
		if _, err := settings.Setting(ctx, acceptanceSettingKey, &acceptance); err == nil {
			in.acceptance, in.states.acceptance = acceptance, stateAvailable
			if in.acceptance == nil {
				in.acceptance = map[string]acceptanceAsk{}
			}
		}
		// The original asked_at is an optional refinement; an open ask todo's created_at remains the fallback.
		_, _ = settings.Setting(ctx, askTodosSettingKey, &in.askTodos)
	}
	if confirmations, ok := store.(confirmationStore); ok {
		for _, days := range []int{7, 30} {
			rows, err := confirmations.ConfirmationCounts(ctx, windowStart(in.now, days), until)
			if err == nil {
				in.confirmations[days], in.confirmationState[days] = rows, stateAvailable
			}
		}
	}
	if todos, ok := store.(todoStore); ok {
		rows, err := todos.AttentionTodoRows(ctx, since30, until)
		if err == nil {
			in.todos, in.states.todos = rows, stateAvailable
		}
	}
	if decisions, ok := store.(decisionStore); ok {
		rows, err := decisions.AttentionDecisionResponseRows(ctx, since30, until)
		if err == nil {
			in.decisions, in.states.decisions = rows, stateAvailable
		}
	}
	if reopens, ok := store.(reopenStore); ok {
		rows, err := reopens.WorkEventsBetween(ctx, since30, until, []string{todoReopenedEvent})
		if err == nil {
			in.reopens, in.states.reopens = rows, stateAvailable
		}
	}
	if reconcile, ok := store.(reconcileStore); ok {
		rows, err := reconcile.AttentionReconcileProposals(ctx, since30, until)
		if err == nil {
			in.reconcile, in.states.reconcile = rows, stateAvailable
		}
	}
	return build(in)
}
