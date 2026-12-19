package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const TodoCategorySettingsKey = "assistant.todo_categories"

func (d *DB) TodoCategoryAssignments(ctx context.Context, ids []string) (map[string]assistantwire.TodoCategoryAssignment, error) {
	rows, err := d.pool.Query(ctx, `SELECT todo_id, COALESCE(category_id, ''), category_source
		FROM todo_category_assignments WHERE todo_id = ANY($1) AND ai_attempt IS NULL`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]assistantwire.TodoCategoryAssignment)
	for rows.Next() {
		var id string
		var assignment assistantwire.TodoCategoryAssignment
		if err := rows.Scan(&id, &assignment.CategoryID, &assignment.CategorySource); err != nil {
			return nil, err
		}
		out[id] = assignment
	}
	return out, rows.Err()
}

// SetTodoCategory changes only category metadata. An automatic writer cannot replace a manual row, including a
// deliberately uncategorized one. The to-do must still exist when the assignment is saved.
func (d *DB) SetTodoCategory(ctx context.Context, id string, a assistantwire.TodoCategoryAssignment) (bool, error) {
	if a.CategorySource == "" {
		tag, err := d.pool.Exec(ctx, `DELETE FROM todo_category_assignments WHERE todo_id = $1 AND category_source <> 'manual'`, id)
		return tag.RowsAffected() != 0, err
	}
	err := d.pool.QueryRow(ctx, `INSERT INTO todo_category_assignments (todo_id, category_id, category_source)
		SELECT id, NULLIF($2, ''), $3 FROM todos WHERE id = $1 FOR KEY SHARE
		ON CONFLICT (todo_id) DO UPDATE SET category_id = EXCLUDED.category_id, category_source = EXCLUDED.category_source, ai_attempt = NULL
		WHERE (todo_category_assignments.category_source <> 'manual' OR EXCLUDED.category_source = 'manual')
		AND (todo_category_assignments.ai_attempt IS NOT NULL OR
			(todo_category_assignments.category_id, todo_category_assignments.category_source)
				IS DISTINCT FROM (EXCLUDED.category_id, EXCLUDED.category_source))
		RETURNING todo_id`, id, a.CategoryID, a.CategorySource).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// StageTodoCategoryAI records an unmatched input. The attempt is private and a newer edit can replace it.
func (d *DB) StageTodoCategoryAI(ctx context.Context, id, attempt string) (bool, error) {
	tag, err := d.pool.Exec(ctx, `INSERT INTO todo_category_assignments (todo_id, category_source, ai_attempt)
		SELECT id, 'auto_ai', $2 FROM todos WHERE id = $1 FOR KEY SHARE
		ON CONFLICT (todo_id) DO UPDATE SET category_id = NULL, category_source = 'auto_ai', ai_attempt = EXCLUDED.ai_attempt
		WHERE todo_category_assignments.category_source <> 'manual'`, id, attempt)
	return tag.RowsAffected() != 0, err
}

// FinishTodoCategoryAI applies a result only for the latest input and settings revision. A foreground write already
// holding the row wins immediately. The AI worker can persist this result without holding the manager's category lock.
func (d *DB) FinishTodoCategoryAI(ctx context.Context, id, attempt string, categoryID assistantwire.TodoCategoryID, revision int64) (bool, error) {
	tag, err := d.pool.Exec(ctx, `WITH current_attempt AS (
		SELECT assignment.todo_id FROM todo_category_assignments AS assignment
		INNER JOIN `+d.settingsTable()+` AS catalog ON catalog.key = $4
			AND catalog.value->'revision' = to_jsonb($5::bigint)
			AND catalog.value @> '{"enabled":true,"use_ai":true}'::jsonb
		WHERE assignment.todo_id = $1 AND assignment.ai_attempt = $2
		FOR UPDATE OF assignment SKIP LOCKED
		FOR SHARE OF catalog SKIP LOCKED
	)
	UPDATE todo_category_assignments AS assignment SET category_id = $3, ai_attempt = NULL
	FROM current_attempt WHERE assignment.todo_id = current_attempt.todo_id`, id, attempt, categoryID, TodoCategorySettingsKey, revision)
	return tag.RowsAffected() != 0, err
}
