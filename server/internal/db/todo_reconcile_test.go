package db

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTodoReconcileProposalPersistenceAndDismissalIdentity(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.CreateTodo(ctx, TodoRow{ID: "todo_reconcile", Title: "reconcile", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	fingerprint := strings.Repeat("a", 64)
	payload := json.RawMessage(`{"id":"rcp_1","todo_id":"todo_reconcile","evidence_grade":"A","evidence_kind":"external_completed","source":"workflow","external_ref":"run-1","summary":"done","proof_ref":"https://proof.example/run-1","observed_at":"2026-12-05T11:00:00Z","created_at":"2026-12-05T12:00:00Z","state":"proposed"}`)
	row := TodoReconcileProposal{ID: "rcp_1", TodoID: "todo_reconcile", EvidenceFingerprint: fingerprint,
		Payload: payload, State: TodoReconcileProposalProposed, CreatedAt: now}
	created, err := d.CreateTodoReconcileProposal(ctx, row)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	created, err = d.CreateTodoReconcileProposal(ctx, row)
	if err != nil || created {
		t.Fatalf("replay created=%v err=%v", created, err)
	}
	byFingerprint, err := d.TodoReconcileProposalByFingerprint(ctx, "todo_reconcile", fingerprint)
	if err != nil || byFingerprint == nil || byFingerprint.ID != "rcp_1" {
		t.Fatalf("by fingerprint=%+v err=%v", byFingerprint, err)
	}
	decided, changed, err := d.DecideTodoReconcileProposal(ctx, "todo_reconcile", "rcp_1", TodoReconcileProposalProposed,
		TodoReconcileProposalDismissed, now.Add(time.Minute))
	if err != nil || !changed || decided.State != TodoReconcileProposalDismissed || decided.DecidedAt == nil {
		t.Fatalf("decided=%+v changed=%v err=%v", decided, changed, err)
	}
	again, changed, err := d.DecideTodoReconcileProposal(ctx, "todo_reconcile", "rcp_1", TodoReconcileProposalProposed,
		TodoReconcileProposalConfirmed, now.Add(2*time.Minute))
	if err != nil || changed || again.State != TodoReconcileProposalDismissed || !again.DecidedAt.Equal(*decided.DecidedAt) {
		t.Fatalf("dismissal changed to confirmed: %+v changed=%v err=%v", again, changed, err)
	}

	row.ID, row.EvidenceFingerprint = "rcp_2", strings.Repeat("b", 64)
	row.Payload = json.RawMessage(strings.ReplaceAll(string(payload), `"rcp_1"`, `"rcp_2"`))
	created, err = d.CreateTodoReconcileProposal(ctx, row)
	if err != nil || !created {
		t.Fatalf("second created=%v err=%v", created, err)
	}
	confirmed, changed, err := d.DecideTodoReconcileProposal(ctx, "todo_reconcile", "rcp_2", TodoReconcileProposalProposed,
		TodoReconcileProposalConfirmed, now.Add(3*time.Minute))
	if err != nil || !changed || confirmed.State != TodoReconcileProposalConfirmed {
		t.Fatalf("confirmed=%+v changed=%v err=%v", confirmed, changed, err)
	}
	proposed, err := d.ListTodoReconcileProposals(ctx, "todo_reconcile", TodoReconcileProposalProposed)
	if err != nil || len(proposed) != 0 {
		t.Fatalf("proposed=%+v err=%v", proposed, err)
	}

	marked, err := d.MarkTodoRecipientInvalid(ctx, "todo_reconcile", now.Add(4*time.Minute))
	if err != nil || !marked {
		t.Fatalf("marked=%v err=%v", marked, err)
	}
	todo, err := d.GetTodo(ctx, "todo_reconcile")
	if err != nil || todo.LifecycleState != ItemLifecycleRecipientInvalid || todo.DoneAt != nil {
		t.Fatalf("todo=%+v err=%v", todo, err)
	}
	marked, err = d.MarkTodoRecipientInvalid(ctx, "todo_reconcile", now.Add(5*time.Minute))
	if err != nil || marked {
		t.Fatalf("sticky replay marked=%v err=%v", marked, err)
	}

	var closeReasonCheck string
	if err := d.pool.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'todos'::regclass AND conname = 'todos_close_reason_valid'`).Scan(&closeReasonCheck); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(closeReasonCheck, "reconcile") {
		t.Fatalf("close_reason FSM changed: %s", closeReasonCheck)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET close_reason = 'reconcile_closed' WHERE id = 'todo_reconcile'`); err == nil {
		t.Fatal("close_reason accepted a reconcile-specific value")
	}
	done, ownerReason := true, "owner confirmed https://proof.example/run-1"
	edited, err := d.EditTodo(ctx, "todo_reconcile", TodoEdit{Done: &done, DoneReason: &ownerReason}, now.Add(6*time.Minute))
	if err != nil || edited.DoneAt == nil || edited.DoneBy != "" || edited.DoneReason != ownerReason {
		t.Fatalf("owner close with evidence=%+v err=%v", edited, err)
	}
	if err := d.DeleteTodo(ctx, "todo_reconcile"); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM todo_reconcile_proposals WHERE todo_id = 'todo_reconcile'`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("remaining proposals=%d err=%v", remaining, err)
	}
}

func TestTodoReconcileMigrationIsAdditive(t *testing.T) {
	ctx := context.Background()
	d, err := Attach(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const version = 20261205123000
	before := buildOf(t, func(v int64) bool { return v < version }, nil)
	if err := d.migrateFrom(ctx, before); err != nil {
		t.Fatal(err)
	}
	var beforeCheck string
	if err := d.pool.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'todos'::regclass AND conname = 'todos_close_reason_valid'`).Scan(&beforeCheck); err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	var afterCheck string
	if err := d.pool.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'todos'::regclass AND conname = 'todos_close_reason_valid'`).Scan(&afterCheck); err != nil {
		t.Fatal(err)
	}
	if beforeCheck != afterCheck {
		t.Fatalf("close_reason constraint changed:\nbefore %s\nafter  %s", beforeCheck, afterCheck)
	}
	if _, err := d.pool.Exec(ctx, `DROP TABLE todo_reconcile_proposals`); err != nil {
		t.Fatalf("manual rollback: %v", err)
	}
}
