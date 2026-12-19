package db

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// AttentionTodo is the content-free todo projection used by the attention-metrics read.
// DoneAt is CreatedAt's non-null scan fallback while Open is true; callers ignore it for open rows.
type AttentionTodo struct {
	ID        wireids.TodoID
	CreatedAt time.Time
	Open      bool
	DoneAt    time.Time
	DoneBy    string
	Failed    bool
	Lifecycle assistantwire.OverviewLifecycleState
}

// AttentionTodoRows returns closures in [since, until] and every open ask todo.
// Unlike ListTodos it reads no titles, notes, links, error text or image metadata.
func (d *DB) AttentionTodoRows(ctx context.Context, since, until time.Time) ([]AttentionTodo, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, created_at, done_at IS NULL, COALESCE(done_at, created_at),
		COALESCE(done_by, ''), start_error <> '', COALESCE(lifecycle_state, '')
		FROM todos
		WHERE (done_at >= $1 AND done_at <= $2) OR (done_at IS NULL AND starts_with(id, 'todo_ask_'))
		ORDER BY created_at, id`, since, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttentionTodo{}
	for rows.Next() {
		var row AttentionTodo
		if err := rows.Scan(&row.ID, &row.CreatedAt, &row.Open, &row.DoneAt, &row.DoneBy, &row.Failed, &row.Lifecycle); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// AttentionDecisionResponse is one owner-decision ledger row with its originating interaction identity.
// QuestionAt is the stable ask-round clock (interaction created_at); AskedAt is the first owner notification
// when known and is used only for duration. TodoID+QuestionAt joins duplicate acceptance/ledger samples.
type AttentionDecisionResponse struct {
	TodoID     wireids.TodoID
	QuestionAt time.Time
	AskedAt    time.Time
	AnsweredAt time.Time
}

// AttentionDecisionResponseRows joins owner decisions in [since, until] to their original interaction.
// Agent/outcome records are not owner responses. Card answers use source_message. Manual/thread answers qualify
// only for todo_ask_ rows, which are created exclusively when an ask_user card expires unanswered; the reconstructed
// interaction ID supplies their clock. Manual/thread notes on active ordinary todos are deliberately excluded.
// Superseded and multi-question card rows remain visible here; the aggregator keeps the first valid response per round.
func (d *DB) AttentionDecisionResponseRows(ctx context.Context, since, until time.Time) ([]AttentionDecisionResponse, error) {
	rows, err := d.pool.Query(ctx, `SELECT d.todo_id, i.created_at, COALESCE(i.user_notified_at, i.created_at), d.created_at
		FROM todo_decisions d
		JOIN todos t ON t.id = d.todo_id
		JOIN interactions i ON i.id = CASE
			WHEN d.source = 'card' THEN NULLIF(d.source_message, '')
			WHEN starts_with(t.id, 'todo_ask_') THEN 'ix_' || substring(t.id from 10)
			ELSE NULL END
		WHERE d.created_at >= $1 AND d.created_at <= $2
			AND d.source IN ('card', 'manual', 'thread')
		ORDER BY d.created_at, d.id`, since, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttentionDecisionResponse{}
	for rows.Next() {
		var row AttentionDecisionResponse
		if err := rows.Scan(&row.TodoID, &row.QuestionAt, &row.AskedAt, &row.AnsweredAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// AttentionReconcileProposal is the content-free PR2a projection used by the dismissal guardrail.
// The application still feature-detects the reader so lightweight stores and older schemas degrade cleanly.
type AttentionReconcileProposal struct {
	Status    assistantwire.ReconcileProposalState
	CreatedAt time.Time
}

// AttentionReconcileProposals returns proposals created in [since, until], without ids, todo links,
// evidence, payloads, proof URLs or decision timestamps. A missing table is a query error: the caller
// marks only this source unavailable while retaining every other attention metric.
func (d *DB) AttentionReconcileProposals(ctx context.Context, since, until time.Time) ([]AttentionReconcileProposal, error) {
	rows, err := d.pool.Query(ctx, `SELECT state, created_at FROM todo_reconcile_proposals
		WHERE created_at >= $1 AND created_at <= $2 ORDER BY created_at, id`, since, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttentionReconcileProposal{}
	for rows.Next() {
		var row AttentionReconcileProposal
		var state string
		if err := rows.Scan(&state, &row.CreatedAt); err != nil {
			return nil, err
		}
		row.Status = assistantwire.ReconcileProposalState(state)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
