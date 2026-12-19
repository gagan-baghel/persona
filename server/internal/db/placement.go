package db

import (
	"context"
	"encoding/json"
	"time"
)

type PlacementRow struct {
	ID, TaskID, Machine, SessionID string
	At                             time.Time
	Decision                       json.RawMessage
}

func (d *DB) PutPlacement(ctx context.Context, p PlacementRow) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO agent_placements (id, task_id, machine, session_id, started_at, decision)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (id) DO UPDATE SET
		task_id=EXCLUDED.task_id, machine=EXCLUDED.machine, session_id=EXCLUDED.session_id, decision=EXCLUDED.decision`,
		p.ID, p.TaskID, p.Machine, p.SessionID, p.At, p.Decision)
	return err
}

// ConfirmPendingPlacement promotes the latest unconfirmed placement row for taskID
// once a session_id is observed asynchronously (for example via creation_id).
// Scheduler verdict audit rows and already-failed rows are left untouched.
// jsonb_build_object takes VARIADIC "any", so its parameters carry explicit casts: Postgres
// cannot infer a bare parameter's type there and refuses the statement (42P08).
func (d *DB) ConfirmPendingPlacement(ctx context.Context, taskID, machine, sessionID string) (bool, error) {
	if taskID == "" || machine == "" || sessionID == "" {
		return false, nil
	}
	tag, err := d.pool.Exec(ctx, `UPDATE agent_placements
		SET machine = $2,
		    session_id = $3,
		    decision = (decision || jsonb_build_object('status', 'chosen', 'target', $2::text, 'choice', $2::text, 'session_id', $3::text)) - 'error'
		WHERE id = (
			SELECT id FROM agent_placements
			WHERE task_id = $1
			  AND session_id = ''
			  AND COALESCE(decision->>'scheduler_action', '') = ''
			  AND COALESCE(decision->>'status', '') IN ('', 'pending')
			  AND (
				COALESCE(decision->>'target', '') = $2
				OR COALESCE(decision->>'choice', '') = $2
				OR (COALESCE(decision->>'target', '') = '' AND COALESCE(decision->>'choice', '') = '' AND COALESCE(decision->>'requested', '') IN ('', 'auto', $2))
			  )
			ORDER BY started_at DESC, id DESC
			LIMIT 1
		)`, taskID, machine, sessionID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}
