package db

import (
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestTasksKernelModuleUsage(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	reader, err := AttachReadOnly(ctx, os.Getenv(dbtest.Env), AllSets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)
	assertUsage := func(want TasksKernelModuleUsage) {
		t.Helper()
		if got, err := reader.TasksKernelModuleUsage(ctx); err != nil || got != want {
			t.Fatalf("module usage = %+v, %v, want %+v", got, err, want)
		}
	}
	assertUsage(TasksKernelModuleUsage{})

	// A standalone appointment has its own approval and schedule but no personal projection.
	owner := assistantwire.AppointmentInstallation{StorageID: "slot", InstalledAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todo_appointments
		(installation, installed_at, external_ref, binding, approval_id, todo_id, projected_todo_id, title, due_at, updated_at)
		VALUES ($1, $2, 'visit', 'binding', 'approval', NULL, '', 'Visit', now(), now())`, owner.StorageID, owner.InstalledAt); err != nil {
		t.Fatal(err)
	}
	booking, err := reader.Appointment(ctx, owner, "visit")
	if err != nil || booking.Binding != "binding" || booking.Approval != "approval" || booking.TodoID != "" || booking.DueAt == nil {
		t.Fatalf("standalone appointment = %+v, %v", booking, err)
	}
	assertUsage(TasksKernelModuleUsage{})
	if rows, err := reader.ListTodos(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("unexpected to-dos for a standalone booking = %+v, %v", rows, err)
	}

	// Each row has a distinct reason to be excluded from personal usage.
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO todos (id, title, item_type, kind, origin, plan_id, external_run) VALUES
			('todo_core', 'Core task', 'task', '', '', '', NULL),
			('todo_concern', 'Concern', NULL, 'concern', '', '', NULL),
			('todo_ask_expired', 'Expired ask', NULL, '', '', '', NULL),
			('ask:legacy', 'Legacy ask', NULL, '', '', '', NULL),
			('todo_origin', 'Assistant task', NULL, '', 'conv_task', '', NULL),
			('todo_plan', 'Planned task', NULL, '', '', 'plan_task', NULL),
			('todo_run', 'Workflow task', NULL, '', '', '', '{"source":"workflow","run_id":"run"}'),
			('todo_linked', 'Delegated task', NULL, '', '', '', NULL),
			('todo_released', 'Previously delegated task', NULL, '', '', '', NULL);
		INSERT INTO todo_agents (todo_id, machine_id, session_id, released_at) VALUES
			('todo_linked', 'computer', 'session_active', NULL),
			('todo_released', 'computer', 'session_released', now());`); err != nil {
		t.Fatal(err)
	}
	assertUsage(TasksKernelModuleUsage{})

	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title) VALUES ('todo_checklist', 'Buy stamps')`); err != nil {
		t.Fatal(err)
	}
	assertUsage(TasksKernelModuleUsage{HasPersonalTodos: true})

	// A retained import receipt counts even after the personal item is gone.
	if err := d.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	assertUsage(TasksKernelModuleUsage{})
	if _, err := d.pool.Exec(ctx, `INSERT INTO todo_imports (source, external_id, fingerprint, todo_id, created_at, updated_at)
		VALUES ('reminders', 'removed', 'fingerprint', NULL, now(), now())`); err != nil {
		t.Fatal(err)
	}
	assertUsage(TasksKernelModuleUsage{HasPersonalTodos: true})
	if rows, err := reader.ListTodos(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("unexpected to-dos for a deleted import = %+v, %v", rows, err)
	}
}
