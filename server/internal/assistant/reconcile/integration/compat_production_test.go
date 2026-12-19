package integration_test

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/lifecycle"
	"github.com/nwverse/persona/server/internal/assistant/reconcile"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/wireids"
)

type productionHub struct{ assistant.Hub }

func (productionHub) Hello(context.Context) (assistant.Hello, error) { return assistant.Hello{}, nil }
func (productionHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (productionHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (productionHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (productionHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (productionHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (productionHub) Tell(string, any) error                                   { return nil }
func (productionHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (productionHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}

func namedTestURL(t *testing.T, name string) string {
	t.Helper()
	u, err := url.Parse(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("application_name", name)
	u.RawQuery = q.Encode()
	return u.String()
}

func newProductionClose(t *testing.T) (*db.DB, *assistant.Service, reconcile.ExternalAttestation) {
	t.Helper()
	database, err := db.Open(context.Background(), namedTestURL(t, "production-close"), db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(context.Background()); err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	if err := database.CreateTodo(context.Background(), db.TodoRow{ID: "todo_parent", Title: "Parent", CreatedAt: created, UpdatedAt: created}); err != nil {
		t.Fatal(err)
	}
	if err := database.PutSetting(context.Background(), lifecycle.SettingsKey, map[string]any{"enabled": true, "mode": lifecycle.ModeRepair}); err != nil {
		t.Fatal(err)
	}
	store := repositorystore.New(database)
	service := assistant.New(assistant.Options{Hub: productionHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	evidence := reconcile.ExternalAttestation{
		TodoID: wireids.TodoID("todo_parent"), Source: "workflow", ExternalRef: "run-1", ProofURL: "https://proof.example/run-1",
		Grade: reconcile.GradeA, Summary: "The workflow completed", ObservedAt: time.Now().UTC().Add(-time.Minute),
	}
	if proposal, err := service.ReconcileExternalAttestation(context.Background(), evidence); err != nil || proposal == nil {
		t.Fatalf("repair proposal=%+v err=%v", proposal, err)
	}
	if err := database.PutSetting(context.Background(), lifecycle.SettingsKey, map[string]any{
		"enabled": true, "mode": lifecycle.ModeAuto, "auto_close_grade_a": true,
	}); err != nil {
		t.Fatal(err)
	}
	return database, service, evidence
}

func TestPostgresProductionAutoDoneRechecksChildAfterParentLock(t *testing.T) {
	database, service, evidence := newProductionClose(t)
	conn, err := pgx.Connect(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	otherManager, err := conn.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer otherManager.Rollback(context.Background())
	if _, err := db.LockTodoTx(context.Background(), otherManager, "todo_parent"); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := service.ReconcileExternalAttestation(context.Background(), evidence)
		result <- err
	}()
	// The proposal CAS is after the pre-guard but before AutoDoneTodo can acquire the parent row held by otherManager.
	waitForProductionConfirmation(t, database, result)
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	if err := db.CreateTodoTx(context.Background(), otherManager, db.TodoRow{
		ID: "todo_child_committed_at_boundary", Title: "Child", PartOf: "todo_parent", CreatedAt: created, UpdatedAt: created,
	}); err != nil {
		t.Fatal(err)
	}
	if err := otherManager.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	parent, err := database.GetTodo(context.Background(), "todo_parent")
	if err != nil || parent.DoneAt != nil {
		t.Fatalf("parent closed after another manager committed a child: %+v err=%v", parent, err)
	}
	child, err := database.GetTodo(context.Background(), "todo_child_committed_at_boundary")
	if err != nil || child.DoneAt != nil || child.PartOf != "todo_parent" {
		t.Fatalf("child=%+v err=%v", child, err)
	}
}

func TestPostgresProductionCloseFirstKeepsLaterPendingVerifyAndHistory(t *testing.T) {
	database, service, evidence := newProductionClose(t)
	var raw json.RawMessage
	if found, err := database.Setting(context.Background(), "assistant.acceptance", &raw); err != nil || found {
		t.Fatalf("acceptance row exists before first write: found=%v err=%v", found, err)
	}
	if _, err := service.ReconcileExternalAttestation(context.Background(), evidence); err != nil {
		t.Fatal(err)
	}
	parent, err := database.GetTodo(context.Background(), "todo_parent")
	if err != nil || parent.DoneAt == nil {
		t.Fatalf("production close did not commit: %+v err=%v", parent, err)
	}
	pendingAt, acceptedAt := time.Now().UTC(), time.Now().UTC().Add(-time.Minute)
	if err := repositorystore.New(database).PutAcceptanceSettings(context.Background(), map[string]any{
		"todo_parent":  map[string]any{"asked_at": pendingAt},
		"todo_history": map[string]any{"asked_at": pendingAt, "accepted_at": acceptedAt},
	}, map[string]any{"outside_history": map[string]any{"ask_todo_id": "todo_history"}}); err != nil {
		t.Fatal(err)
	}
	stored := map[string]json.RawMessage{}
	if found, err := database.Setting(context.Background(), "assistant.acceptance", &stored); err != nil || !found || len(stored) != 2 {
		t.Fatalf("acceptance entries after close: found=%v entries=%+v err=%v", found, stored, err)
	}
	var pending struct {
		AskedAt    time.Time `json:"asked_at"`
		AcceptedAt time.Time `json:"accepted_at"`
	}
	if err := json.Unmarshal(stored["todo_parent"], &pending); err != nil || pending.AskedAt.IsZero() || !pending.AcceptedAt.IsZero() {
		t.Fatalf("pending verify was not preserved: %+v err=%v", pending, err)
	}
	outside := map[string]json.RawMessage{}
	if found, err := database.Setting(context.Background(), "assistant.outside_decisions", &outside); err != nil || !found || len(outside) != 1 {
		t.Fatalf("outside history was deleted: found=%v entries=%+v err=%v", found, outside, err)
	}
}

func TestPostgresProductionPendingFirstPreventsClose(t *testing.T) {
	database, service, evidence := newProductionClose(t)
	conn, err := pgx.Connect(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	writer, err := conn.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(context.Background())
	// Hold the shared acceptance transaction lock with the pending write ready but not yet committed.
	if err := database.PutAcceptanceSettingsTx(context.Background(), writer, map[string]any{
		"todo_parent": map[string]any{"asked_at": time.Now().UTC()},
	}, nil); err != nil {
		t.Fatal(err)
	}
	closeResult := make(chan error, 1)
	go func() {
		_, err := service.ReconcileExternalAttestation(context.Background(), evidence)
		closeResult <- err
	}()
	waitDeadline := time.NewTimer(5 * time.Second)
	waitTick := time.NewTicker(10 * time.Millisecond)
	for {
		var waiting bool
		if err := database.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND application_name = 'production-close'
			  AND wait_event_type = 'Lock' AND state = 'active')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-closeResult:
			t.Fatalf("close did not wait for pending acceptance write: %v", err)
		case <-waitDeadline.C:
			t.Fatal("close never reached the acceptance lock")
		case <-waitTick.C:
		}
	}
	waitDeadline.Stop()
	waitTick.Stop()
	if err := writer.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-closeResult; err != nil {
		t.Fatal(err)
	}
	parent, err := database.GetTodo(context.Background(), "todo_parent")
	if err != nil || parent.DoneAt != nil {
		t.Fatalf("pending acceptance did not protect the parent: %+v err=%v", parent, err)
	}
	proposal, err := database.ListTodoReconcileProposals(context.Background(), "todo_parent", db.TodoReconcileProposalConfirmed)
	if err != nil || len(proposal) != 1 {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	stored := map[string]json.RawMessage{}
	if found, err := database.Setting(context.Background(), "assistant.acceptance", &stored); err != nil || !found || len(stored) != 1 {
		t.Fatalf("pending acceptance entry missing: found=%v entries=%+v err=%v", found, stored, err)
	}
}

func waitForProductionConfirmation(t *testing.T, database *db.DB, result <-chan error) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		rows, err := database.ListTodoReconcileProposals(context.Background(), "todo_parent", db.TodoReconcileProposalConfirmed)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 {
			return
		}
		select {
		case err := <-result:
			t.Fatalf("auto close returned before confirmation: %v", err)
		case <-deadline.C:
			t.Fatal("production auto close did not reach its proposal CAS")
		case <-tick.C:
		}
	}
}

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	return dsn
}
