package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Custody parent kinds: the party that started an agent is an assistant conversation or another agent.
const (
	CustodyParentConversation = "conversation"
	CustodyParentAgent        = "agent"
)

// CustodyRow is one custody record (migrations/manager/20261204060000_assistant_custody.sql): the agent session
// ChildMachine/ChildSession and the party that started it and answers for it. ParentMachine is empty for a
// conversation, which its session id names on its own. Origin, A2ATaskID and TodoID say how it was started; they are
// shown and counted, never used to decide who answers for it.
type CustodyRow struct {
	ChildMachine, ChildSession   string
	ParentKind                   string
	ParentMachine, ParentSession string
	Origin, A2ATaskID, TodoID    string
	ResolvedLaunch               json.RawMessage
	UpdatedAt                    time.Time
}

const custodyColumns = `child_machine, child_session, parent_kind, parent_machine, parent_session, origin, a2a_task_id, todo_id, resolved_launch, updated_at`

func scanCustody(row pgx.Row) (*CustodyRow, error) {
	var r CustodyRow
	var resolved []byte
	err := row.Scan(&r.ChildMachine, &r.ChildSession, &r.ParentKind, &r.ParentMachine, &r.ParentSession, &r.Origin,
		&r.A2ATaskID, &r.TodoID, &resolved, &r.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(resolved) > 0 {
		r.ResolvedLaunch = json.RawMessage(resolved)
	}
	return &r, nil
}

// PutCustody records r, replacing the record of the same agent: a later launch or a custody transfer names the party
// that answers for it now. An empty origin, A2A task, to-do, or resolved launch keeps what was stored. A resolved launch
// is a JSON object (the column's shape check, migrations/manager/20261205190203_assistant_custody_resolved_launch_shape.sql):
// anything else is refused here, before the database would.
func (d *DB) PutCustody(ctx context.Context, r CustodyRow) error {
	if r.ChildMachine == "" || r.ChildSession == "" || r.ParentSession == "" {
		return errors.New("custody: a record needs the agent and its parent")
	}
	if r.ParentKind != CustodyParentConversation && r.ParentKind != CustodyParentAgent {
		return errors.New("custody: parent kind must be conversation or agent")
	}
	if len(r.ResolvedLaunch) > 0 && !jsonObject(r.ResolvedLaunch) {
		return errors.New("custody: a resolved launch must be a JSON object")
	}
	var resolved any
	if len(r.ResolvedLaunch) > 0 {
		resolved = []byte(r.ResolvedLaunch)
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO assistant_custody
		(child_machine, child_session, parent_kind, parent_machine, parent_session, origin, a2a_task_id, todo_id, resolved_launch)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (child_machine, child_session) DO UPDATE SET
		  parent_kind = EXCLUDED.parent_kind,
		  parent_machine = EXCLUDED.parent_machine,
		  parent_session = EXCLUDED.parent_session,
		  origin = COALESCE(NULLIF(EXCLUDED.origin, ''), assistant_custody.origin),
		  a2a_task_id = COALESCE(NULLIF(EXCLUDED.a2a_task_id, ''), assistant_custody.a2a_task_id),
		  todo_id = COALESCE(NULLIF(EXCLUDED.todo_id, ''), assistant_custody.todo_id),
		  resolved_launch = COALESCE(EXCLUDED.resolved_launch, assistant_custody.resolved_launch),
		  updated_at = now()`,
		r.ChildMachine, r.ChildSession, r.ParentKind, r.ParentMachine, r.ParentSession, r.Origin, r.A2ATaskID, r.TodoID, resolved)
	return err
}

// Custody is the custody record of the agent session machine/session, or nil when there is none.
func (d *DB) Custody(ctx context.Context, machine, session string) (*CustodyRow, error) {
	return scanCustody(d.pool.QueryRow(ctx, `SELECT `+custodyColumns+` FROM assistant_custody
		WHERE child_machine = $1 AND child_session = $2`, machine, session))
}

// CustodyChildren is every custody record whose parent is the session parentSession (on parentMachine, or any machine
// when parentMachine is empty, as a conversation is named), newest first.
func (d *DB) CustodyChildren(ctx context.Context, parentMachine, parentSession string) ([]CustodyRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+custodyColumns+` FROM assistant_custody
		WHERE parent_session = $1 AND ($2 = '' OR parent_machine = $2)
		ORDER BY updated_at DESC, child_machine, child_session`, parentSession, parentMachine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CustodyRow
	for rows.Next() {
		r, err := scanCustody(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// jsonObject reports whether raw is one valid JSON object.
func jsonObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(raw)
}
