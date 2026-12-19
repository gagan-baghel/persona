package db

import (
	"testing"
	"time"
)

func TestMatterWakeDetailsRestoreTitleCriteriaAndOwner(t *testing.T) {
	d, ctx := open(t), t.Context()
	now := time.Now().UTC()
	const id = "todo_wake_details"
	if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: "Backfill the history source", ItemType: ItemTypeTask,
		CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todo_supervision(todo_id,supervisor,done_when)
 VALUES ($1,'conv_lead','["cursor caught up","checkpoint verified","report attached"]'::jsonb)`, id); err != nil {
		t.Fatal(err)
	}
	changes, err := d.ReconcileMatters(ctx, []string{id}, nil, true, now, true)
	if err != nil {
		t.Fatal(err)
	}
	var at time.Time
	for _, change := range changes {
		if change.ID == id && change.State == "violation" {
			at = change.At
		}
	}
	if at.IsZero() {
		t.Fatalf("no violation transition: %+v", changes)
	}
	count, err := d.MatterWakeCount(ctx, id, "conv_lead", at)
	if err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	rows, err := d.MatterWakeDetails(ctx, id, "conv_lead", at)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	row := rows[0]
	if row.Title != "Backfill the history source" || row.Supervisor != "conv_lead" ||
		len(row.DoneWhen) != 3 || row.DoneWhen[1] != "checkpoint verified" || row.Minutes < 0 {
		t.Fatalf("row=%+v", row)
	}
}
