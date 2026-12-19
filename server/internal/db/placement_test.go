package db

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestPlacementHistorySurvivesBindAndResume(t *testing.T) {
	d, ctx := open(t), context.Background()
	p := PlacementRow{ID: "first", Machine: "box", TaskID: "task", At: time.Now().UTC(), Decision: json.RawMessage(`{"policy_version":1,"choice":"box"}`)}
	if err := d.PutPlacement(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.SessionID = "agent"
	if err := d.PutPlacement(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.ID = "resume"
	if err := d.PutPlacement(ctx, p); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM agent_placements WHERE task_id=$1 AND machine=$2 AND session_id=$3 AND decision->>'choice'=$2`, p.TaskID, p.Machine, p.SessionID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("persisted %d placements, %v", count, err)
	}
}

func TestConfirmPendingPlacementPromotesOnlyPendingRow(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC()
	rows := []PlacementRow{
		{ID: "failed-row", TaskID: "todo_1", Machine: "", SessionID: "", At: now.Add(-2 * time.Minute),
			Decision: json.RawMessage(`{"id":"failed-row","status":"failed","target":"box","error":"boom"}`)},
		{ID: "audit-row", TaskID: "todo_1", Machine: "box", SessionID: "", At: now.Add(-time.Minute),
			Decision: json.RawMessage(`{"id":"audit-row","status":"pending","target":"box","scheduler_action":"forced"}`)},
		{ID: "pending-row", TaskID: "todo_1", Machine: "", SessionID: "", At: now,
			Decision: json.RawMessage(`{"id":"pending-row","status":"pending","target":"box"}`)},
	}
	for _, r := range rows {
		if err := d.PutPlacement(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	updated, err := d.ConfirmPendingPlacement(ctx, "todo_1", "box", "sess_confirmed")
	if err != nil || !updated {
		t.Fatalf("ConfirmPendingPlacement = %v, %v, want true, nil", updated, err)
	}
	var machine, sid, status, choice string
	if err := d.pool.QueryRow(ctx, `SELECT machine, session_id, decision->>'status', decision->>'choice' FROM agent_placements WHERE id='pending-row'`).
		Scan(&machine, &sid, &status, &choice); err != nil {
		t.Fatal(err)
	}
	if machine != "box" || sid != "sess_confirmed" || status != "chosen" || choice != "box" {
		t.Fatalf("promoted row = machine:%q sid:%q status:%q choice:%q", machine, sid, status, choice)
	}
	// Repeating confirmation does not touch failed or scheduler-audit rows.
	updated, err = d.ConfirmPendingPlacement(ctx, "todo_1", "box", "sess_second")
	if err != nil || updated {
		t.Fatalf("second ConfirmPendingPlacement = %v, %v, want false, nil", updated, err)
	}
	var failedStatus, failedChoice string
	if err := d.pool.QueryRow(ctx, `SELECT decision->>'status', COALESCE(decision->>'choice','') FROM agent_placements WHERE id='failed-row'`).
		Scan(&failedStatus, &failedChoice); err != nil {
		t.Fatal(err)
	}
	if failedStatus != "failed" || failedChoice != "" {
		t.Fatalf("failed row modified: status=%q choice=%q", failedStatus, failedChoice)
	}
}
