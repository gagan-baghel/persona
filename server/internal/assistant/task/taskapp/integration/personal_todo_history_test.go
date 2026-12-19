package integration_test

import (
	"os"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
)

// The personal list classifies individual rows. Startup probes the entire database
// for saved module usage. Give each probe its own history so another row cannot
// mask a difference. Neither answer alone establishes ownership for a migration.
func TestPersonalTodoHistoricalClassification(t *testing.T) {
	fixtures := taskModulePostgresStore(t)
	reader, err := db.AttachReadOnly(t.Context(), os.Getenv(dbtest.Env), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)

	type projection struct{ personal, task bool }
	system := projection{}
	personal := projection{personal: true}
	task := projection{task: true}
	both := projection{personal: true, task: true}
	unused := db.TasksKernelModuleUsage{}
	used := db.TasksKernelModuleUsage{HasPersonalTodos: true}
	const legacy = `INSERT INTO todos (id, title) VALUES ('item', 'Review notes');`
	const agent = `INSERT INTO todo_agents (todo_id, machine_id, session_id) VALUES ('item', 'box', 'session')`
	const checklist = `INSERT INTO pt_items (todo_id, section, checklist)
		VALUES ('item', 'Reading', '[{"id":"step","title":"Read"}]');`
	const brief = `INSERT INTO task_briefs (id, brief) VALUES ('brief', '{}');
		INSERT INTO task_brief_todos (todo_id, brief_id) VALUES ('item', 'brief')`
	const link = `INSERT INTO task_links (id, task_id, kind, external_ref, created_at, updated_at, state, rejected_at) VALUES `

	for _, tc := range []struct {
		name  string
		rows  string
		want  projection
		usage db.TasksKernelModuleUsage
	}{
		{"current ask", `INSERT INTO todos (id, title, item_type) VALUES ('todo_ask_item', 'Question', 'personal')`, system, unused},
		{"legacy ask", `INSERT INTO todos (id, title, due_at) VALUES ('ask:item', 'Question', now())`, system, unused},
		{"concern", `INSERT INTO todos (id, title, kind) VALUES ('item', 'Concern', 'concern')`, system, unused},
		// A capture counts at startup even when the system row itself is excluded.
		{"captured concern", `INSERT INTO todos (id, title, kind) VALUES ('item', 'Concern', 'concern');
			INSERT INTO pt_items (todo_id) VALUES ('item')`, system, used},
		{"undated checklist", legacy, personal, used},
		{"grouped checklist", legacy + checklist, personal, used},
		{"reminder", `INSERT INTO todos (id, title, due_date, remind_at) VALUES ('item', 'Pack', current_date, now())`, personal, used},
		{"Phase A appointment projection", `INSERT INTO todos (id, title, item_type, due_at, updated_at)
			VALUES ('item', 'Visit', 'personal', now(), now());
			INSERT INTO todo_appointments (installation, installed_at, external_ref, binding, approval_id, todo_id, projected_todo_id, title, due_at, updated_at)
			VALUES ('slot', now(), 'visit', 'binding', 'approval', 'item', 'item', 'Visit', now(), now())`, personal, used},

		{"active agent", legacy + agent, task, unused},
		{"released agent", legacy + `INSERT INTO todo_agents (todo_id, machine_id, session_id, released_at) VALUES ('item', 'box', 'session', now())`, task, unused},
		// These signals establish execution but do not exclude an untyped row from startup's personal fallback.
		{"repository", legacy + `INSERT INTO todo_repository_sets (todo_id, revision, repositories) VALUES ('item', 1, '[{"repo_id":"repo_example"}]')`, task, used},
		{"brief", legacy + brief, task, used},
		{"supervisor", legacy + `INSERT INTO todo_supervision (todo_id, supervisor) VALUES ('item', 'main')`, task, used},
		{"completion criteria", legacy + `INSERT INTO todo_supervision (todo_id, supervisor, done_when) VALUES ('item', '', '["Report sent"]')`, task, used},
		{"confirmed material", legacy + link + `('link', 'item', 'issue', 'issue-1', now(), now(), 'confirmed', NULL)`, task, used},
		{"non-personal self reference", legacy + link + `('self', 'item', 'issue', 'item', now(), now(), 'confirmed', NULL)`, task, used},
		{"waiting", `INSERT INTO todos (id, title, waiting_kind) VALUES ('item', 'Wait', 'external')`, task, used},
		{"dependency", `INSERT INTO todos (id, title, after_ids) VALUES ('item', 'Review', '{other}')`, task, used},
		{"child", `INSERT INTO todos (id, title, part_of) VALUES ('item', 'Review', 'parent')`, task,
			db.TasksKernelModuleUsage{HasPersonalTodos: true, HasTaskWorkspace: true}},

		{"empty execution records", legacy + `INSERT INTO todo_repository_sets (todo_id, revision) VALUES ('item', 1);
			INSERT INTO todo_supervision (todo_id, supervisor) VALUES ('item', '  ')`, personal, used},
		{"unconfirmed materials", legacy + link + `
			('offer', 'item', 'issue', 'issue-1', now(), now(), 'suggested', NULL),
			('declined', 'item', 'issue', 'issue-2', now(), now(), 'rejected', now())`, personal, used},
		{"personal self reference", legacy + link + `('self', 'item', 'personal_todo', 'item', now(), now(), 'confirmed', NULL)`, personal, used},

		// Schedule-only projection does not imply that startup found a saved personal item.
		{"task deadline", `INSERT INTO todos (id, title, item_type, due_at) VALUES ('item', 'Review', 'task', now())`, both, unused},
		{"agent reminder", `INSERT INTO todos (id, title, remind_at) VALUES ('item', 'Review', now());` + agent, both, unused},
		{"captured task", `INSERT INTO todos (id, title, item_type) VALUES ('item', 'Review', 'task');
			INSERT INTO pt_items (todo_id, section) VALUES ('item', 'Reading')`, both, used},
		{"scheduled checklist with a brief", `INSERT INTO todos (id, title, due_date) VALUES ('item', 'Read', current_date);` + checklist + brief, both, used},
		{"personal with execution", `INSERT INTO todos (id, title, item_type) VALUES ('item', 'Review', 'personal');` + agent, both, used},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			mustSeedSetting(t, fixtures.TruncateForTest(ctx))
			seedTaskModuleRows(t, fixtures, tc.rows)
			rows, err := reader.ListTodos(ctx)
			if err != nil || len(rows) != 1 {
				t.Fatalf("expected one historical row, got %d, err %v", len(rows), err)
			}
			class, item := historicalProjection(t, reader, rows[0])
			got := projection{personal: class.HasPersonal(), task: class.HasTask()}
			if got != tc.want {
				t.Errorf("classification = %+v, want %+v", got, tc.want)
			}
			if tc.want.personal && item.ScheduleOnly != tc.want.task {
				t.Errorf("ScheduleOnly = %t, want %t", item.ScheduleOnly, tc.want.task)
			}
			if got, err := reader.TasksKernelModuleUsage(ctx); err != nil || got != tc.usage {
				t.Errorf("startup usage = %+v, %v, want %+v", got, err, tc.usage)
			}
		})
	}

	t.Run("delegated checklist and execution target", func(t *testing.T) {
		ctx := t.Context()
		mustSeedSetting(t, fixtures.TruncateForTest(ctx))
		seedTaskModuleRows(t, fixtures, `
			INSERT INTO todos (id, title, item_type, remind_at) VALUES
				('source', 'Read the report', 'personal', now()), ('target', 'Prepare summary', 'task', NULL);
			INSERT INTO pt_items (todo_id, section, checklist, handoffs, material_receipts) VALUES
				('source', 'Reading', '[{"id":"step","title":"Read"}]',
				 '[{"kind":"agent","machine_id":"box","session_id":"session","at":"2026-01-01T00:00:00Z"}]',
				 '{"https://example.com/report":{"url":"https://example.com/report","digest_id":"digest"}}');
			INSERT INTO pt_handoff_receipts (todo_id, op, machine_id, session_id, kind, title, recorded_at)
				VALUES ('source', '00000000-0000-4000-8000-000000000001', 'box', 'session', 'agent', 'Read', '2026-01-01T00:00:00Z');
			INSERT INTO task_links (id, task_id, kind, external_ref, created_at, updated_at)
				VALUES ('link', 'target', 'personal_todo', 'source', now(), now())`)

		source, err := reader.GetTodo(ctx, "source")
		if err != nil {
			t.Fatal(err)
		}
		class, item := historicalProjection(t, reader, *source)
		if got, err := reader.TasksKernelModuleUsage(ctx); err != nil || got != used {
			t.Errorf("startup usage = %+v, %v, want %+v", got, err, used)
		}
		if !class.HasPersonal() || class.HasTask() || item.ScheduleOnly ||
			item.Section != "Reading" || len(item.Checklist) != 1 || item.Checklist[0].ID != "step" ||
			len(item.MaterialReceipts) != 1 || item.MaterialReceipts[0].DigestID != "digest" {
			t.Fatalf("delegated source = %+v, item = %+v", class, item)
		}
		receipt, err := reader.PersonalTodoHandoffReceipt(ctx, source.ID, "00000000-0000-4000-8000-000000000001")
		if err != nil || receipt == nil || receipt.At == nil || len(item.Handoffs) != 1 ||
			item.Handoffs[0].Kind != modapi.PersonalTodoHandoffAgent || item.Handoffs[0].MachineID != receipt.MachineID ||
			item.Handoffs[0].SessionID != receipt.SessionID || !item.Handoffs[0].At.Equal(*receipt.At) {
			t.Fatalf("handoffs = %+v, receipt = %+v, %v", item.Handoffs, receipt, err)
		}
		ids := []string{"source", "target"}
		links, err := reader.PersonalTodoTaskIDs(ctx, ids)
		if err != nil || len(links) != 1 || !slices.Equal(links["source"], []string{"target"}) {
			t.Fatalf("linked tasks = %v, %v", links, err)
		}
		work, err := taskapp.PersonalTodoExecution(ctx, reader, ids)
		if err != nil || work["source"] || !work["target"] {
			t.Fatalf("execution should belong only to the linked task, got %v, %v", work, err)
		}
		target, err := reader.GetTodo(ctx, "target")
		if err != nil {
			t.Fatal(err)
		}
		targetClass, _ := historicalProjection(t, reader, *target)
		if targetClass.HasPersonal() || !targetClass.HasTask() {
			t.Errorf("delegation target = %+v, want task only", targetClass)
		}
	})
}

func historicalProjection(t *testing.T, reader *db.DB, row db.TodoRow) (taskapp.TodoClass, modapi.PersonalTodo) {
	t.Helper()
	ctx := t.Context()
	ids := []string{row.ID}
	details, err := reader.PersonalTodoDetails(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	work, err := taskapp.PersonalTodoExecution(ctx, reader, ids)
	if err != nil {
		t.Fatal(err)
	}
	fields, captured := details[row.ID]
	class := taskapp.ClassifyTodo(row, captured, work[row.ID])
	if !class.HasPersonal() {
		return class, modapi.PersonalTodo{}
	}
	item, err := class.Project(modapi.PersonalTodo{Title: row.Title, Notes: row.Notes}, fields)
	if err != nil {
		t.Fatal(err)
	}
	return class, item
}
