package integration_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistant/todohandoff"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

func taskModuleService(test *testing.T, store *repositorystore.Store, hub assistant.Hub, enabled ...string) *assistant.Service {
	test.Helper()
	ctx := test.Context()
	switches := assistant.ModuleSwitch{Enabled: enabled}
	for _, id := range modapi.TasksExperimentModules() {
		if !slices.Contains(enabled, id) {
			switches.Disabled = append(switches.Disabled, id)
		} else if !slices.ContainsFunc(kernel.Builtin(), func(module modapi.Module) bool { return module.Info().ID == id }) {
			test.Skipf("%s is excluded from this build", id)
		}
	}
	mustSeedSetting(test, store.PutSetting(ctx, db.ModulesSettingKey, switches))
	mustSeedSetting(test, store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": true, "main": "conv1", "machine_id": "server"}))
	service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store },
		ModulesOff: assistant.ReadModuleSwitch(ctx, store, test.Logf)})
	for id, path := range map[string]string{modapi.PersonalTodosModule: modapi.PersonalTodosPath + "/items", "task-workspace": modapi.TaskWorkspacePath + "/board"} {
		if slices.Contains(service.Routes(), "GET "+path) != slices.Contains(enabled, id) {
			test.Fatalf("unexpected registration for %s with %v enabled", path, enabled)
		}
	}
	return service
}

func TestCoreTaskLifecycleAcrossModuleSwitches(test *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled []string
	}{
		{"both off", nil},
		{"personal only", []string{modapi.PersonalTodosModule}},
		{"workspace only", []string{"task-workspace"}},
		{"both on", []string{"task-workspace", modapi.PersonalTodosModule}},
	} {
		test.Run(tc.name, func(test *testing.T) {
			database, store := openTerminalTestDB(test)
			hub := &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")}
			service := taskModuleService(test, store, hub, tc.enabled...)
			path := proposeInventoryCleanup(test, service, inventoryCleanupPrompt)
			request[struct{}](test, service, http.MethodPost, path+"/start", "answer", nil, http.StatusForbidden)
			card := request[struct{ Plan assistant.TaskPlan }](test, service, http.MethodGet, path, "full", nil, 200)
			if card.Plan.State != "open" || card.Plan.Start == nil || card.Plan.Start.Reason != assistantwire.PlanStartReasonOwnerStep || hub.cleanupStarts() != 0 {
				test.Fatal("the task did not wait for approval")
			}
			requireCleanupHTTP(test, service, http.MethodPost, path+"/start", nil)
			var taskID string
			waitWorkspaceCond(test, "approved task in the Assistant with its running session", func() bool {
				id, failure, done, agents, found := findTodoByTitle(test, service, "Clean sample cache")
				if failure != "" {
					test.Fatal(failure)
				}
				taskID = id
				return found && done == nil && len(agents) == 1 && hub.cleanupStarts() == 1
			})
			checkTask := func(phase assistantwire.CoreTaskPhase, counts assistantwire.TaskListCounts) {
				test.Helper()
				const tasks = "/api/v1/tasks"
				list := request[assistantwire.TaskList](test, service, http.MethodGet, tasks, "full", nil, http.StatusOK)
				detail := request[struct{ Task assistantwire.TaskSummary }](test, service, http.MethodGet, tasks+"/"+taskID, "full", nil, http.StatusOK)
				if len(list.Tasks) != 1 || list.Counts != counts || list.Tasks[0].ID.String() != taskID ||
					list.Tasks[0].Phase != phase || detail.Task.ID != list.Tasks[0].ID || detail.Task.Phase != phase || hub.cleanupStarts() != 1 {
					test.Fatalf("want one %s task %s, got page %+v, detail %+v, starts %d", phase, taskID, list, detail, hub.cleanupStarts())
				}
			}
			checkTask(assistantwire.CoreTaskPhaseWorking, assistantwire.TaskListCounts{Open: 1})
			// A live switch must not lose or dispatch the running task again.
			if slices.Contains(tc.enabled, "task-workspace") {
				personal := slices.Contains(tc.enabled, modapi.PersonalTodosModule)
				switchTaskModule(test, service, "task-workspace", assistantwire.ModuleSwitchStateDisabled, false, personal)
				checkTask(assistantwire.CoreTaskPhaseWorking, assistantwire.TaskListCounts{Open: 1})
				switchTaskModule(test, service, "task-workspace", assistantwire.ModuleSwitchStateEnabled, true, personal)
			}
			_, err := runToolJSON(test, service, "conv1", "task_review", map[string]any{"todo_id": taskID, "verdict": "cancelled", "note": "No longer needed"})
			mustSeedSetting(test, err)
			checkTask(assistantwire.CoreTaskPhaseCancelled, assistantwire.TaskListCounts{Closed: 1})
			row, err := database.GetTodo(test.Context(), taskID)
			if err != nil || row.DoneAt == nil || row.DoneBy != db.DoneByCancelled {
				test.Fatalf("cancelled task = %+v, %v", row, err)
			}
		})
	}
}

func TestPersonalTodoIndependentDelegations(test *testing.T) {
	ctx := test.Context()
	database, _ := openTerminalTestDB(test)
	now := time.Now().UTC().Truncate(time.Microsecond)
	const sourceID = "todo_calendar"
	scope := todohandoff.NewDelegationScope(db.PersonalTodoLinkKind, sourceID, "")
	const material = "https://github.com/example/project/issues/42"
	source := db.TodoRow{ID: sourceID, Title: "Check the itinerary", Notes: material, ItemType: db.ItemTypePersonal,
		CreatedAt: now, UpdatedAt: now, RemindAt: &now, DueAt: &now, OwnerRequested: true}
	receipts := func(version string) json.RawMessage {
		raw, err := taskapp.PersonalTodoMaterialsEdit([]modapi.PersonalTodoMaterialReceipt{{URL: material + "?from=chat", ReadRevision: version, DigestID: modapi.PersonalTodoDigestID("digest-" + version)}})
		mustSeedSetting(test, err)
		return raw
	}
	mustSeedSetting(test, database.CreatePersonalTodo(ctx, source, db.PersonalTodoFieldsEdit{MaterialReceipts: receipts("r1")}))
	type attempt struct {
		result  modapi.PersonalTodoDelegation
		created bool
		err     error
	}
	delegate := func(version string, wantCreated int) (db.TaskLinkRow, string) {
		test.Helper()
		start := make(chan struct{})
		results := make(chan attempt, 8)
		for index := range cap(results) {
			go func() {
				candidate := source
				candidate.ID = fmt.Sprintf("todo_candidate_%d", index)
				candidate.Title = "Stale title"
				var outcome attempt
				<-start
				outcome.err = database.Transaction(ctx, func(tx pgx.Tx) error {
					var err error
					outcome.result, outcome.created, err = taskapp.DelegatePersonalTodo(ctx, tx, sourceID, scope, &candidate)
					return err
				})
				results <- outcome
			}()
		}
		close(start)
		var first modapi.PersonalTodoDelegation
		created := 0
		for range cap(results) {
			outcome := <-results
			mustSeedSetting(test, outcome.err)
			if outcome.created {
				created++
			}
			if first.TaskID == "" {
				first = outcome.result
			}
			if !reflect.DeepEqual(outcome.result, first) {
				test.Fatalf("inconsistent delegations: %+v / %+v", first, outcome.result)
			}
		}
		links, err := database.TaskLinks().ListForExternalRef(ctx, db.PersonalTodoLinkKind, sourceID, nil)
		if err != nil || created != wantCreated || len(links) != 1 || links[0].TaskID != first.TaskID.String() || links[0].Role != db.TaskLinkReference() {
			test.Fatalf("created %d, links %+v, result %+v, error %v", created, links, first, err)
		}
		var meta struct {
			Revision string                               `json:"source_revision"`
			Receipts []modapi.PersonalTodoMaterialReceipt `json:"material_receipts"`
		}
		mustSeedSetting(test, json.Unmarshal(links[0].MetaJSON, &meta))
		if !strings.HasPrefix(meta.Revision, "v1:") || !reflect.DeepEqual(meta.Receipts, first.MaterialReceipts) || len(meta.Receipts) != 1 ||
			meta.Receipts[0].CanonicalRef != material || string(meta.Receipts[0].DigestID) != "digest-"+version {
			test.Fatalf("missing revision or evidence: %s", links[0].MetaJSON)
		}
		return links[0], meta.Revision
	}
	first, revision := delegate("r1", 1)
	_, err := database.EditTodo(ctx, sourceID, db.TodoEdit{PersonalFields: &db.PersonalTodoFieldsEdit{MaterialReceipts: receipts("r2")}}, now)
	mustSeedSetting(test, err)
	// A selection made before the edit cannot authorize the new materials.
	stale := todohandoff.NewDelegationScope(db.PersonalTodoLinkKind, sourceID, revision)
	err = database.Transaction(ctx, func(tx pgx.Tx) error {
		_, _, err := taskapp.DelegatePersonalTodo(ctx, tx, sourceID, stale, &db.TodoRow{ID: "unused"})
		return err
	})
	if !errors.Is(err, modapi.ErrPersonalTodoConflict) {
		test.Fatalf("delegation with stale material revision returned %v", err)
	}
	refreshed, nextRevision := delegate("r2", 0)
	replay, _ := delegate("r2", 0)
	if refreshed.ID != first.ID || refreshed.TaskID != first.TaskID || nextRevision == revision || !reflect.DeepEqual(refreshed, replay) {
		test.Fatalf("refresh changed identity, reused the old revision, or rewrote an unchanged link: %+v / %+v", first, refreshed)
	}
	task, err := database.GetTodo(ctx, first.TaskID)
	if err != nil || task.ItemType != db.ItemTypeTask || task.RemindAt != nil || task.DueAt != nil || !task.OwnerRequested || task.Title != source.Title || task.Notes != source.Notes {
		test.Fatalf("unexpected delegated task: %+v, %v", task, err)
	}
	rows, err := database.ListTodos(ctx)
	if err != nil || len(rows) != 2 {
		test.Fatalf("concurrent delegation duplicated work: %+v, %v", rows, err)
	}
}

func TestPersonalTodoAndWorkspaceShareMixedHistory(test *testing.T) {
	ctx := test.Context()
	database, store := openTerminalTestDB(test)
	now := time.Now().UTC().Truncate(time.Microsecond)
	const mixedID = "todo_historical"
	mustSeedSetting(test, database.CreateTodo(ctx, db.TodoRow{ID: mixedID, Title: "Existing work", ItemType: db.ItemTypePersonal, RemindAt: &now, CreatedAt: now, UpdatedAt: now}))
	_, err := database.TaskLinks().CreateLink(ctx, db.TaskLinkRow{ID: "existing", TaskID: mixedID, Kind: "issue", ExternalRef: "https://github.com/example/project/issues/42",
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkDelivery()}, CreatedAt: now, UpdatedAt: now})
	mustSeedSetting(test, err)
	seedTaskModuleRows(test, store, `INSERT INTO todos (id,title,item_type) VALUES ('todo_brief','Older brief','personal');
		INSERT INTO task_briefs (id, brief) VALUES ('brief','{}');
		INSERT INTO task_brief_todos (todo_id,brief_id) VALUES ('todo_brief','brief')`)
	service := taskModuleService(test, store, inboxHub{}, modapi.TasksExperimentModules()...)
	for _, id := range []string{mixedID, "todo_brief"} {
		path := modapi.PersonalTodosPath + "/items/" + id
		request[struct{}](test, service, http.MethodGet, path+"/handoff", "full", nil, 409)
		for range 2 {
			got := request[modapi.PersonalTodoDelegation](test, service, http.MethodPost, path+"/delegate", "full", nil, 200)
			if got.TaskID.String() != id {
				test.Fatalf("%s delegated to a second task %s", id, got.TaskID)
			}
		}
	}
	for _, wantClaim := range []bool{true, false} {
		claimed, err := database.ClaimTodoReminder(ctx, mixedID, now, now)
		if err != nil || claimed != wantClaim {
			test.Fatalf("reminder claim = %t, %v", claimed, err)
		}
	}
	rows, err := database.ListTodos(ctx)
	if err != nil || len(rows) != 2 {
		test.Fatalf("delegation duplicated rows: %+v, %v", rows, err)
	}
}

func TestCoreTasksWithoutPersonalTodos(test *testing.T) {
	ctx := test.Context()
	database, store := openTerminalTestDB(test)
	seedTaskModuleRows(test, store, `INSERT INTO todos (id,title,item_type) VALUES ('todo_source','Visit','personal'),('todo_core','Plan a visit','task');
		INSERT INTO todo_appointments (installation,installed_at,external_ref,binding,approval_id,todo_id,title,due_at,updated_at)
		VALUES ('installation','2026-11-01T00:00:00Z','visit','binding','approved','todo_source','Visit','2026-12-01T00:00:00Z',now());
		INSERT INTO urgent_calls (id,machine_id,conversation,matter,title,why,state) VALUES ('call','box','owner','visit','Visit','owner_asked','ended');
		INSERT INTO appointment_call_receipts (binding,due_at,approval_id,outcome,receipt,call_id)
		VALUES ('binding','2026-12-01T00:00:00Z','ring','accepted','receipt','call')`)
	service := taskModuleService(test, store, inboxHub{}, modapi.TasksExperimentModules()...)
	delegated := request[modapi.PersonalTodoDelegation](test, service, http.MethodPost, modapi.PersonalTodosPath+"/items/todo_source/delegate", "full", nil, 200)
	service = taskModuleService(test, store, inboxHub{}, "task-workspace")
	var visible []string
	for _, row := range listTodosHTTP(test, service).Todos {
		visible = append(visible, row.ID)
	}
	for _, id := range []string{"todo_core", delegated.TaskID.String()} {
		if !slices.Contains(visible, id) {
			test.Fatalf("missing Core Task %s", id)
		}
	}
	owner := assistantwire.AppointmentInstallation{StorageID: "installation", InstalledAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	appointment, err := database.Appointment(ctx, owner, "visit")
	if err != nil || appointment.Approval != "approved" || appointment.Binding != "binding" || appointment.Done || appointment.DueAt == nil {
		test.Fatalf("lost approved appointment: %+v, %v", appointment, err)
	}
	var receipt string
	mustSeedSetting(test, database.QueryRow(ctx, `SELECT receipt FROM appointment_call_receipts WHERE binding=$1 AND due_at=$2 AND approval_id='ring' AND outcome='accepted' AND call_id='call'`, appointment.Binding, appointment.DueAt).Scan(&receipt))
	if receipt != "receipt" {
		test.Fatalf("lost appointment receipt: %q", receipt)
	}
}

// These are the original v1 fingerprint and operation UUID for client "read-once".
// A restart must resolve both even when the caller proposes a new destination.
func TestPersonalTodoDelegationReusesLegacyLinkAndReceipt(t *testing.T) {
	ctx := t.Context()
	database, store := openTerminalTestDB(t)
	const op = "f3d0eada-458a-5d12-9d8c-95beaa9d23c5"
	seedTaskModuleRows(t, store, `
		INSERT INTO todos (id, title, item_type) VALUES
			('source', 'Read the report', 'personal'), ('target', 'Existing work', 'task');
		INSERT INTO pt_handoff_receipts (todo_id, op, machine_id, session_id, kind, title, recorded_at)
			VALUES ('source', '`+op+`', 'box', 'original', 'agent', 'Read', '2026-01-01T00:00:00Z');
		INSERT INTO task_links (id, task_id, kind, external_ref, meta_json, created_at, updated_at)
			VALUES ('legacy', 'target', 'personal_todo', 'source',
				'{"source_revision":"v1:5f5894b03e9b99100188a0aa7543454a1a583c3705e4d5f7d44b65311a686886","other":true}', now(), now())`)
	link, err := database.TaskLinks().GetLink(ctx, "legacy")
	mustSeedSetting(t, err)
	receipt, err := database.PersonalTodoHandoffReceipt(ctx, "source", op)
	mustSeedSetting(t, err)
	const items = modapi.PersonalTodosPath + "/items/"
	for range 2 {
		service := taskModuleService(t, store, inboxHub{}, modapi.PersonalTodosModule)
		request[struct{}](t, service, http.MethodPost, items+"source/delegate", "answer", nil, http.StatusForbidden)
		request[struct{}](t, service, http.MethodPost, items+"target/delegate", "full", nil, http.StatusNotFound)
		got := request[modapi.PersonalTodoDelegation](t, service, http.MethodPost, items+"source/delegate", "full", nil, http.StatusOK)
		if got.TaskID != "target" {
			t.Fatalf("delegated to %q instead of the original task", got.TaskID)
		}
		retry := request[modapi.PersonalTodoHandoffResult](t, service, http.MethodPost, items+"source/handoff", "full",
			map[string]any{"client_id": "read-once", "kind": "agent", "session": map[string]string{"machine_id": "box", "session_id": "other"}}, http.StatusOK)
		if !retry.Reused || retry.Session.SessionID != "original" || retry.Item.ID != "source" {
			t.Fatalf("replayed handoff = %+v", retry)
		}
	}
	if got, err := database.PersonalTodoHandoffReceipt(ctx, "source", op); err != nil || !reflect.DeepEqual(got, receipt) {
		t.Fatalf("changed operation receipt: %+v, %v", got, err)
	}
	if got, err := database.TaskLinks().ListForExternalRef(ctx, db.PersonalTodoLinkKind, "source", nil); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], link) {
		t.Fatalf("changed legacy reference: %+v, %v", got, err)
	}
	if rows, err := database.ListTodos(ctx); err != nil || len(rows) != 2 {
		t.Fatalf("unexpected task creation: %+v, %v", rows, err)
	}
}
