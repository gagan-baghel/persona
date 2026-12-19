package statestore_test

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistant/todo/state"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func TestTodoStateStoreTransitions(t *testing.T) {
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	d, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.UseTodoState(statestore.Machine{})

	const id = "state-store-transitions"
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	if err := d.CreateTodo(ctx, db.TodoRow{ID: id, Title: "Check the change", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.FailTodo(ctx, id, "Launch failed", at); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SeeTodo(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	before, err := d.ReadTodoState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	epochs := domaintest.Ok(t, state.ParseEpochs(0, 1, 0))
	want := domaintest.Ok(t, state.RestoreSnapshot(state.TodoLifecycleOpen(), state.ExecutionStateStartFailed(), epochs))
	snapshot, err := statestore.Restore(before.State, before.Legacy.DoneAt, before.Legacy.SeenAt, before.Legacy.SomedayUntil, before.Legacy.DoneBy,
		before.Legacy.StartError, id, before.SupervisionState, string(before.SupervisionReview), "", "")
	if err != nil || snapshot.Snapshot() != want {
		t.Fatalf("launch failure did not restore as open/start_failed: %v", err)
	}

	legacy := before.Legacy
	legacy.DoneAt, legacy.StartError, legacy.AutoSeenUndone = nil, "", false
	retry := at.Add(time.Minute)
	legacy.ReopenedAt, legacy.UpdatedAt = &retry, retry
	projection := db.TodoStateProjection{Todo: legacy}

	err = d.Transaction(ctx, func(tx pgx.Tx) error {
		next, failure, err := statestore.Transition(snapshot, db.TodoStateRecord{ExecutionState: "queued"}, "")
		if failure != nil {
			t.Fatalf("retry was refused: %s", domaintest.Describe(failure))
		}
		if err != nil {
			return err
		}
		return db.WriteTodoStateTx(ctx, tx, before, next, projection)
	})
	if err != nil {
		t.Fatal(err)
	}
	oldClient, err := d.GetTodo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if oldClient.DoneAt != nil || oldClient.StartError != "" || oldClient.AutoSeenUndone ||
		oldClient.ReopenedAt == nil || !oldClient.ReopenedAt.Equal(retry) {
		t.Fatalf("legacy retry projection = %+v", oldClient)
	}
	after, err := d.ReadTodoState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	epochs = domaintest.Ok(t, state.ParseEpochs(0, 2, 0))
	want = domaintest.Ok(t, state.RestoreSnapshot(state.TodoLifecycleOpen(), state.ExecutionStateQueued(), epochs))
	retried, err := statestore.Restore(after.State, after.Legacy.DoneAt, after.Legacy.SeenAt, after.Legacy.SomedayUntil, after.Legacy.DoneBy,
		after.Legacy.StartError, id, after.SupervisionState, string(after.SupervisionReview), "", "")
	if err != nil || retried.Snapshot() != want {
		t.Fatalf("retry did not persist its new run epoch: %v", err)
	}
	err = d.Transaction(ctx, func(tx pgx.Tx) error {
		next, failure, err := statestore.Transition(snapshot, db.TodoStateRecord{ExecutionState: "running"}, "")
		if failure != nil {
			t.Fatalf("expected a database conflict for a previously legal move, got %s", domaintest.Describe(failure))
		}
		if err != nil {
			return err
		}
		return db.WriteTodoStateTx(ctx, tx, before, next, projection)
	})
	if !errors.Is(err, db.ErrTodoStateConflict) {
		t.Fatalf("late retry = %v, want the optimistic conflict", err)
	}
}

func TestTransitionSettleRunningToIdle(t *testing.T) {
	observed, err := statestore.Restore(statestore.Record{
		Lifecycle: "open", ExecutionState: "running", RunEpoch: 3, RepoRevision: 2,
	}, nil, nil, nil, "", "", "todo-1", "rework", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	next, failure, err := statestore.Transition(observed, statestore.Record{ExecutionState: "idle"}, "")
	if err != nil || failure != nil {
		t.Fatalf("running -> idle failed: err=%v failure=%v", err, failure)
	}
	if next.Lifecycle != "open" || next.ExecutionState != "idle" || next.RunEpoch != 3 || next.RepoRevision != 2 {
		t.Fatalf("settled record = %+v, want open/idle with unchanged run epoch 3", next)
	}
}
