package freshness

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func openPostgres(t *testing.T) *db.DB {
	t.Helper()
	if os.Getenv(dbtest.Env) == "" {
		t.Skip(dbtest.Env + " not set")
	}
	database, err := db.Open(context.Background(), os.Getenv(dbtest.Env), db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(context.Background()); err != nil {
		t.Fatal(err)
	}
	return database
}

type ownerFields struct {
	title      string
	notes      string
	priority   string
	dueAt      *time.Time
	doneAt     *time.Time
	updatedAt  time.Time
	doneBy     string
	doneReason string
}

func ownerSnapshot(row *db.TodoRow) ownerFields {
	return ownerFields{title: row.Title, notes: row.Notes, priority: row.Priority, dueAt: row.DueAt, doneAt: row.DoneAt,
		updatedAt: row.UpdatedAt, doneBy: row.DoneBy, doneReason: row.DoneReason}
}

func TestPostgresMachineRecoveryIsJourneyOnlyAndBounded(t *testing.T) {
	database := openPostgres(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	ids := []string{"todo_machine_a", "todo_machine_b", "todo_machine_c"}
	before := map[string]ownerFields{}
	for _, id := range ids {
		row := db.TodoRow{ID: id, Title: "owner " + id, CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
			Responsible: &db.TodoResponsible{Kind: db.ResponsibleSession, Name: "builder", MachineID: "mac-1"}}
		if err := database.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
		stored, err := database.GetTodo(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		before[id] = ownerSnapshot(stored)
	}
	const reconnects = 25
	for i := range reconnects {
		at := now.Add(time.Duration(i) * time.Minute)
		if err := ObserveMachineOnline(ctx, database, "mac-1", at); err != nil {
			t.Fatal(err)
		}
		pending, err := todoruntime.NewOutbox(database).Pending(ctx)
		if err != nil || len(pending) != 0 {
			t.Fatalf("reconnect %d created %d owner-delivery intents, err %v", i, len(pending), err)
		}
	}
	lastConnection := now.Add((reconnects - 1) * time.Minute)
	if err := ObserveMachineOnline(ctx, database, "mac-1", lastConnection); err != nil {
		t.Fatal(err) // duplicate connection: no new material signal and still no delivery.
	}
	for _, id := range ids {
		rows, err := database.ListTodoFreshnessSignals(ctx, id, 20)
		if err != nil || len(rows) != 1 || rows[0].SourceKind != db.TodoFreshnessSourceMachineOnline ||
			!rows[0].MaterialChangedAt.Equal(lastConnection) {
			t.Fatalf("%s stored machine signals = %+v, err %v", id, rows, err)
		}
		var journey assistantwire.TodoJourney
		if err := ProjectJourney(ctx, database, id, &journey); err != nil || len(journey.FreshnessSignals) != 1 {
			t.Fatalf("%s journey = %+v, err %v", id, journey, err)
		}
		stored, err := database.GetTodo(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := ownerSnapshot(stored), before[id]; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s owner fields changed: got %+v want %+v", id, got, want)
		}
	}
	// The root hook has no s.signal path. Three matters and repeated flaps therefore produce zero owner-visible
	// machine-freshness deliveries, while the unique side-table rows remain bounded and available on each journey.
	pending, err := todoruntime.NewOutbox(database).Pending(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("final owner-delivery count = %d, err %v", len(pending), err)
	}
}

func TestPostgresMaterialGateWriteBoundary(t *testing.T) {
	database := openPostgres(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 15, 0, 0, 123000, time.UTC)
	due := now.Add(72 * time.Hour)
	created := now.Add(-72 * time.Hour)
	lastReviewed := now.Add(-3 * time.Hour)
	row := db.TodoRow{ID: "todo_fresh_pg", Title: "owner edited title", Notes: "owner notes\nsecond line", Priority: db.PriorityHigh,
		DueAt: &due, CreatedAt: created, UpdatedAt: created.Add(time.Hour), LastReviewedAt: &lastReviewed}
	if err := database.CreateTodo(ctx, row); err != nil {
		t.Fatal(err)
	}
	first := db.TodoFreshnessSignal{TodoID: row.ID, SourceKind: db.TodoFreshnessSourcePRStatus, SourceRef: "https://example.test/pr/1",
		Fingerprint: "fingerprint-a", Summary: "first", ObservedAt: now.Add(-2 * time.Minute), Payload: json.RawMessage(`{"state":"open"}`)}
	current, changed, err := database.RecordTodoFreshnessSignal(ctx, first)
	if err != nil || !changed || !current.MaterialChangedAt.Equal(first.ObservedAt) {
		t.Fatalf("first record = %+v, changed %v, err %v", current, changed, err)
	}
	beforeNoop, err := database.GetTodo(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if beforeNoop.LastReviewedAt == nil || !beforeNoop.LastReviewedAt.Equal(first.ObservedAt) {
		t.Fatalf("last reviewed = %v", beforeNoop.LastReviewedAt)
	}

	heartbeat := first
	heartbeat.ObservedAt = now
	heartbeat.Summary = "a poller cannot rewrite material facts"
	current, changed, err = database.RecordTodoFreshnessSignal(ctx, heartbeat)
	if err != nil || changed || !current.ObservedAt.Equal(first.ObservedAt) {
		t.Fatalf("heartbeat = %+v, changed %v, err %v", current, changed, err)
	}
	afterNoop, err := database.GetTodo(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeNoop, afterNoop) {
		t.Fatalf("no-op wrote the to-do:\nbefore %+v\nafter  %+v", beforeNoop, afterNoop)
	}
	if pending, err := todoruntime.NewOutbox(database).Pending(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("no-op outbox = %d, err %v", len(pending), err)
	}

	second := first
	second.Fingerprint = "fingerprint-b"
	second.Summary = "head advanced"
	second.ObservedAt = now.Add(time.Minute)
	second.Payload = json.RawMessage(`{"state":"open","head_oid":"b"}`)
	_, changed, err = database.RecordTodoFreshnessSignal(ctx, second)
	if err != nil || !changed {
		t.Fatalf("material record changed %v, err %v", changed, err)
	}
	afterMaterial, err := database.GetTodo(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ownerSnapshot(afterMaterial), ownerSnapshot(beforeNoop); !reflect.DeepEqual(got, want) {
		t.Fatalf("owner fields changed:\n got %+v\nwant %+v", got, want)
	}
	if afterMaterial.LastReviewedAt == nil || !afterMaterial.LastReviewedAt.Equal(second.ObservedAt) {
		t.Fatalf("material last reviewed = %v", afterMaterial.LastReviewedAt)
	}
	pending, err := todoruntime.NewOutbox(database).Pending(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("direct signal unexpectedly created outbox entries = %+v, err %v", pending, err)
	}

	sameTimeAdvance := second
	sameTimeAdvance.Fingerprint = "fingerprint-same-time-advance"
	current, changed, err = database.RecordTodoFreshnessSignal(ctx, sameTimeAdvance)
	if err != nil || !changed || current.Fingerprint != sameTimeAdvance.Fingerprint {
		t.Fatalf("equal-time material advance = %+v, changed %v, err %v", current, changed, err)
	}
	second.Fingerprint = sameTimeAdvance.Fingerprint

	stale := second
	stale.Fingerprint = "fingerprint-stale"
	stale.ObservedAt = now.Add(-time.Minute)
	current, changed, err = database.RecordTodoFreshnessSignal(ctx, stale)
	if err != nil || changed || current.Fingerprint != second.Fingerprint {
		t.Fatalf("stale record = %+v, changed %v, err %v", current, changed, err)
	}

	// A closed row rejects the automatic write path altogether; freshness is never close or completion evidence.
	closedAt := now.Add(2 * time.Minute)
	if err := database.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE todos SET done_at = $2, done_by = 'owner', done_reason = 'owner confirmed' WHERE id = $1`, row.ID, closedAt)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	terminal := second
	terminal.Fingerprint = "fingerprint-terminal"
	terminal.ObservedAt = now.Add(3 * time.Minute)
	_, changed, err = database.RecordTodoFreshnessSignal(ctx, terminal)
	if err != nil || changed {
		t.Fatalf("closed record changed %v, err %v", changed, err)
	}
	closed, err := database.GetTodo(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if closed.DoneAt == nil || !closed.DoneAt.Equal(closedAt) || closed.DoneBy != "owner" || closed.DoneReason != "owner confirmed" {
		t.Fatalf("closed fields changed: %+v", closed)
	}
}
