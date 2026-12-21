package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TodoReport is one task-private text report (Markdown or plain text) attached to a decision or
// acceptance card. It never carries a source path or machine id to clients.
type TodoReport struct {
	TodoID string
	ID     string
	Name   string
	Mime   string
	Data   []byte
	Size   int
}

// PutTodoReport stores one admitted report. The caller has authorized the task and validated
// containment, type and size.
func (d *DB) PutTodoReport(ctx context.Context, r TodoReport) error {
	_, err := d.pool.Exec(ctx, `INSERT INTO todo_reports (todo_id, id, name, mime, data, size)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (todo_id, id) DO UPDATE SET name=EXCLUDED.name, mime=EXCLUDED.mime,
			data=EXCLUDED.data, size=EXCLUDED.size`,
		r.TodoID, r.ID, r.Name, r.Mime, r.Data, r.Size)
	return err
}

// TodoReportContent reads one report owned by this task.
func (d *DB) TodoReportContent(ctx context.Context, todoID, reportID string) (TodoReport, error) {
	var r TodoReport
	err := d.pool.QueryRow(ctx, `SELECT todo_id, id, name, mime, data, size
		FROM todo_reports WHERE todo_id=$1 AND id=$2`, todoID, reportID).
		Scan(&r.TodoID, &r.ID, &r.Name, &r.Mime, &r.Data, &r.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		return TodoReport{}, ErrTodoImageNotFound
	}
	return r, err
}
