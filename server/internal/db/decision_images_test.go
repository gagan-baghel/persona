package db

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestDecisionImagesCommitReadAndCascade(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, id := range []string{"todo_dec_images", "todo_dec_other"} {
		if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: id, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	const todoID = "todo_dec_images"
	askKey := now.Format(time.RFC3339Nano)
	reviews, _ := json.Marshal([]map[string]any{{"at": askKey, "verdict": "needs_user"}})
	row := TodoSupervisionRow{TodoID: todoID, Supervisor: "conv1", State: "needs_user", Reviews: reviews,
		UpdatedAt: now, DecisionAskKey: askKey, DecisionImages: []DecisionImageInput{{Position: 0, Mime: "image/png", Name: "shot.png", Data: []byte("png-bytes")}}}
	if err := d.PutTodoSupervision(ctx, row); err != nil {
		t.Fatal(err)
	}
	im, err := d.DecisionImageContent(ctx, todoID, askKey, 0)
	if err != nil || string(im.Data) != "png-bytes" || im.Mime != "image/png" {
		t.Fatalf("committed image = %+v, %v", im, err)
	}
	if _, err := d.DecisionImageContent(ctx, todoID, askKey, 1); !errors.Is(err, ErrTodoImageNotFound) {
		t.Fatalf("missing slot error = %v", err)
	}

	// A pending import stays pending and is readable only by its own task.
	pending := DecisionImage{TodoID: todoID, EvidenceID: "ev_pending", Mime: "image/png", Data: []byte("pending")}
	if err := d.PutPendingDecisionImage(ctx, pending); err != nil {
		t.Fatal(err)
	}
	if _, err := d.PendingDecisionImageContent(ctx, "todo_dec_other", pending.EvidenceID); !errors.Is(err, ErrTodoImageNotFound) {
		t.Fatalf("cross-task pending read = %v", err)
	}
	got, err := d.PendingDecisionImageContent(ctx, todoID, pending.EvidenceID)
	if err != nil || string(got.Data) != "pending" {
		t.Fatalf("pending = %+v, %v", got, err)
	}
	// The assistant reader always supplies the review's own task id; a copied evidence id on
	// another task therefore resolves to not_found and is refused before commit.
	if _, err := d.PendingDecisionImageContent(ctx, "todo_dec_other", pending.EvidenceID); !errors.Is(err, ErrTodoImageNotFound) {
		t.Fatalf("evidence id crossed tasks: %v", err)
	}

	if err := d.DeleteTodo(ctx, todoID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM decision_images WHERE todo_id=$1`, todoID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("cascade left %d rows, err=%v", n, err)
	}
}

func TestDecisionImagesRollBackWithLedgerConflict(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	const todoID = "todo_dec_conflict"
	if err := d.CreateTodo(ctx, TodoRow{ID: todoID, Title: "Conflict", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	askKey := now.Format(time.RFC3339Nano)
	row := TodoSupervisionRow{TodoID: todoID, Supervisor: "conv1", State: "needs_user", UpdatedAt: now,
		StateGuard:     TodoSupervisionGuard{PriorAt: new(now.Add(time.Hour))},
		DecisionAskKey: askKey, DecisionImages: []DecisionImageInput{{Position: 0, Mime: "image/png", Data: []byte("must-rollback")}}}
	if err := d.PutTodoSupervision(ctx, row); !errors.Is(err, ErrTodoSupervisionChanged) {
		t.Fatalf("guard error = %v, want ErrTodoSupervisionChanged", err)
	}
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM decision_images WHERE todo_id=$1`, todoID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("failed ledger transaction left %d images, err=%v", n, err)
	}
}
