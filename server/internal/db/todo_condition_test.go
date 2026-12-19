package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestTodoConditionPersistenceCrossingAtomicityAndBrief(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	id := "todo_ask_disk"
	if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: "Disk decision", CreatedAt: now.Add(-time.Hour), UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, "INSERT INTO todo_conditions (todo_id, condition, checked_at) VALUES ($1, $2, $3)", id, json.RawMessage(`{}`), now); err == nil {
		t.Fatal("missing condition kind passed database constraint")
	}
	free := int64(100)
	condition := assistantwire.TodoCondition{Kind: "machine_disk", MachineID: "m-test", Mount: "/data", Comparison: "lt", FreeBytes: &free}
	b, err := d.PutTodoCondition(ctx, id, condition, now)
	if err != nil {
		t.Fatal(err)
	}
	same, err := d.PutTodoCondition(ctx, id, condition, now.Add(time.Second))
	if err != nil || same.Generation != b.Generation || same.Revision != b.Revision {
		t.Fatalf("idempotent binding: %+v %v", same, err)
	}
	read, err := d.GetTodoCondition(ctx, id)
	if err != nil || read.Condition.Mount != "/data" || *read.Condition.FreeBytes != 100 {
		t.Fatalf("read: %+v %v", read, err)
	}
	active := *b
	active.State = "active"
	active.Armed = true
	active.SampleAt = now
	if err := d.CommitTodoCondition(ctx, *b, active, nil, nil); err != nil {
		t.Fatal(err)
	}
	active.Revision++
	clear := active
	clear.State = "cleared"
	clear.Armed = false
	clear.Crossing = 1
	clear.SampleAt = now.Add(time.Second)
	clear.ProposalID = "rcp_disk"
	payload, _ := json.Marshal(map[string]string{"id": "rcp_disk", "todo_id": id, "evidence_kind": "condition_cleared", "summary": "/data: free_bytes=200"})
	p := TodoReconcileProposal{ID: "rcp_disk", TodoID: id, EvidenceFingerprint: strings.Repeat("a", 64), Payload: payload, CreatedAt: now}
	bad := p
	bad.Payload = json.RawMessage("[]")
	if err := d.CommitTodoCondition(ctx, active, clear, nil, &bad); err == nil {
		t.Fatal("invalid proposal committed")
	}
	read, err = d.GetTodoCondition(ctx, id)
	if err != nil || read.State != "active" || read.Revision != active.Revision {
		t.Fatalf("rollback: %+v %v", read, err)
	}
	if err := d.CommitTodoCondition(ctx, active, clear, nil, &p); err != nil {
		t.Fatal(err)
	}
	if err := d.CommitTodoCondition(ctx, active, clear, nil, &p); !errors.Is(err, ErrTodoConditionConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	clear.Revision++
	proposals, err := d.ListTodoReconcileProposals(ctx, id, TodoReconcileProposalProposed)
	if err != nil || len(proposals) != 1 {
		t.Fatalf("proposals: %+v %v", proposals, err)
	}
	brief, err := d.ListClearedTodoConditions(ctx)
	if err != nil || len(brief) != 1 || string(brief[0].TodoID) != id {
		t.Fatalf("brief: %+v %v", brief, err)
	}
	if _, changed, err := d.DecideTodoReconcileProposal(ctx, id, p.ID, TodoReconcileProposalProposed, TodoReconcileProposalDismissed, now); err != nil || !changed {
		t.Fatalf("dismissal: %v %v", changed, err)
	}
	brief, err = d.ListClearedTodoConditions(ctx)
	if err != nil || len(brief) != 0 {
		t.Fatalf("dismissed brief: %+v %v", brief, err)
	}
	row, err := d.GetTodo(ctx, id)
	if err != nil || row.DoneAt != nil {
		t.Fatalf("todo mutated: %+v %v", row, err)
	}
	free = 200
	updated, err := d.PutTodoCondition(ctx, id, condition, now.Add(2*time.Second))
	if err != nil || updated.Generation != b.Generation+1 || updated.Armed || updated.Crossing != 0 || updated.ProposalID != "" {
		t.Fatalf("new binding: %+v %v", updated, err)
	}
	if err := d.CommitTodoCondition(ctx, clear, clear, nil, nil); !errors.Is(err, ErrTodoConditionConflict) {
		t.Fatalf("old evaluator overwrote update: %v", err)
	}
	stored, err := d.TodoReconcileProposalByID(ctx, id, p.ID)
	if err != nil || stored.State != TodoReconcileProposalDismissed {
		t.Fatalf("history changed: %+v %v", stored, err)
	}
	reopened := now.Add(3 * time.Second)
	if _, err := d.pool.Exec(ctx, "UPDATE todos SET reopened_at=$2 WHERE id=$1", id, reopened); err != nil {
		t.Fatal(err)
	}
	if err := d.CommitTodoCondition(ctx, *updated, *updated, nil, nil); !errors.Is(err, ErrTodoConditionConflict) {
		t.Fatalf("reopened round accepted stale write: %v", err)
	}
	if _, err := d.PutTodoCondition(ctx, "missing", condition, now); !errors.Is(err, ErrTodoNotFound) {
		t.Fatal(err)
	}
}
