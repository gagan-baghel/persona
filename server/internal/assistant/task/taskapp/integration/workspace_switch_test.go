package integration_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// Walk the same ledger through both switches. The owner sees both spaces. The
// extension sees only the shared one, even when a search matches a private row.
func TestTaskWorkspaceSwitchesPreserveScopedLedger(t *testing.T) {
	ctx := t.Context()
	database, store := openTerminalTestDB(t)
	const shared, private = "space-project", "space-journal"
	const lead, project, journal = "project-lead", "project-chat", "journal-chat"
	mustSeedSetting(t, database.InsertTrack(ctx, db.Track{Slug: shared, Kind: "orchestration", Template: "space"}))
	mustSeedSetting(t, database.InsertTrack(ctx, db.Track{Slug: private, Kind: "orchestration", Template: "space", DefaultCategories: []string{"health"}}))
	mustSeedSetting(t, database.NoteConversationSpaces(ctx, []db.ConversationSpace{
		{MachineID: "server", SessionID: "conv1"},
		{MachineID: "server", SessionID: lead, Space: shared},
		{MachineID: "server", SessionID: project, Space: shared},
		{MachineID: "server", SessionID: journal, Space: private},
	}))
	seats := supervisionstore.Open(database, "conv1", "", func(_ context.Context, id string) bool { return id != lead })
	mustSeedSetting(t, seats.SetSpaceSupervisor(ctx, shared, lead, nil))

	const source = "todo_source"
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, row := range []db.TodoRow{
		{ID: source, Title: "Prepare agenda", ItemType: db.ItemTypePersonal},
		{ID: "todo_project", Title: "Draft summary", Origin: project, DirectionID: "dir_project", ItemType: db.ItemTypeTask},
		{ID: "todo_journal", Title: "Journal entry", Origin: journal, DirectionID: "dir_journal", ItemType: db.ItemTypeTask},
		{ID: "todo_closed", Title: "Journal archive", Origin: journal, DirectionID: "dir_journal", ItemType: db.ItemTypeTask, DoneAt: &now},
	} {
		row.CreatedAt, row.UpdatedAt = now, now
		mustSeedSetting(t, database.CreateTodo(ctx, row))
	}

	mustSeedSetting(t, database.PutTodoSupervision(ctx, db.TodoSupervisionRow{
		TodoID: "todo_journal", Supervisor: journal, State: "user_check", UpdatedAt: now,
	}))

	const workspace, personal = "task-workspace", modapi.PersonalTodosModule
	service := taskModuleService(t, store, inboxHub{}, workspace, personal)
	const item = modapi.PersonalTodosPath + "/items/" + source
	delegate := func() string {
		t.Helper()
		return request[modapi.PersonalTodoDelegation](t, service, http.MethodPost, item+"/delegate", "full", nil, http.StatusOK).TaskID.String()
	}
	delegated := delegate()
	if delegated == "" || delegated == source || delegate() != delegated {
		t.Fatalf("expected one distinct task on delegation and retry, got %q", delegated)
	}

	const tasks = "/api/v1/tasks"
	for _, step := range []struct {
		name, change        string
		state               w.ModuleSwitchState
		workspace, personal bool
	}{
		{"both on", "", "", true, true},
		{"workspace only", personal, w.ModuleSwitchStateDisabled, true, false},
		{"both off", workspace, w.ModuleSwitchStateDisabled, false, false},
		{"personal only", personal, w.ModuleSwitchStateEnabled, false, true},
		{"both restored", workspace, w.ModuleSwitchStateEnabled, true, true},
	} {
		if step.change != "" {
			switchTaskModule(t, service, step.change, step.state, step.workspace, step.personal)
		}
		t.Run(step.name, func(t *testing.T) {
			// Without the checklist, Core also lists the original personal item.
			visible := []string{"todo_project", delegated}
			if !step.personal {
				visible = append(visible, source)
				request[struct{}](t, service, http.MethodGet, item, "full", nil, http.StatusNotFound)
			} else {
				request[struct{}](t, service, http.MethodGet, item, "full", nil, http.StatusOK)
			}
			owner := w.TaskListCounts{Open: len(visible) + 1, Closed: 1, NeedsYou: 1}
			ext := w.TaskListCounts{Open: len(visible)}
			all := append(slices.Clone(visible), "todo_journal", "todo_closed")
			slices.Sort(visible)
			slices.Sort(all)
			checkScopedList(t, service, "full", "", owner, all...)
			checkScopedList(t, service, "full", "?q=journal&filter=closed&limit=1", owner, "todo_closed")
			checkScopedList(t, service, "full", "?filter=needs_you", owner, "todo_journal")
			checkScopedList(t, service, "extension", "", ext, visible...)
			checkScopedList(t, service, "extension", "?q=journal", ext)
			page := request[w.TaskList](t, service, http.MethodGet, tasks+"?limit=1", "extension", nil, http.StatusOK)
			if len(page.Tasks) != 1 || !slices.Contains(visible, page.Tasks[0].ID.String()) || page.Counts != ext || page.NextCursor == "" {
				t.Fatalf("first extension page = %+v, want one visible row and counts %+v", page, ext)
			}
			for _, suffix := range []string{"", "/timeline"} {
				request[struct{}](t, service, http.MethodGet, tasks+"/todo_project"+suffix, "extension", nil, http.StatusOK)
				request[struct{}](t, service, http.MethodGet, tasks+"/todo_journal"+suffix, "extension", nil, http.StatusNotFound)
				request[struct{}](t, service, http.MethodGet, tasks+"/todo_journal"+suffix, "full", nil, http.StatusOK)
			}

			type seat struct {
				ID    string
				Space string `json:"space_slug"`
			}
			active := request[struct{ Leaders []seat }](t, service, http.MethodGet, "/api/v1/assistant/leaders?scope=space", "full", nil, http.StatusOK)
			if !slices.Equal(active.Leaders, []seat{{ID: lead, Space: shared}}) {
				t.Fatalf("active space supervisors = %+v", active.Leaders)
			}
			if !seats.CanGovern(ctx, lead, supervisionstore.NewTarget(shared, project, "")) ||
				seats.CanGovern(ctx, lead, supervisionstore.NewTarget(private, journal, journal)) {
				t.Fatal("space supervisor lost local authority or gained authority in another space")
			}
			checkWorkspaceReads(t, service, step.workspace, all, owner)
		})
	}
	if got := delegate(); got != delegated {
		t.Fatalf("after restoring both modules, delegation returned %q, want %q", got, delegated)
	}
	rows, err := database.ListTodos(ctx)
	mustSeedSetting(t, err)
	if len(rows) != 5 {
		t.Fatalf("expected four original rows and one delegation, got %d", len(rows))
	}
}

func switchTaskModule(t *testing.T, service http.Handler, id string, state w.ModuleSwitchState, workspace, personal bool) {
	t.Helper()
	view := request[w.ModuleSwitchView](t, service, http.MethodPut, w.ModulesPath+"?manager="+w.AssistantID, "full",
		w.ModuleSwitchUpdate{Module: id, State: state}, http.StatusOK)
	if view.RestartRequired || slices.Contains(view.Loaded, "task-workspace") != workspace || slices.Contains(view.Loaded, modapi.PersonalTodosModule) != personal {
		t.Fatalf("after %s %s: live modules = %+v", id, state, view)
	}
}

func checkScopedList(t *testing.T, service http.Handler, role, query string, counts w.TaskListCounts, want ...string) {
	t.Helper()
	page := request[w.TaskList](t, service, http.MethodGet, "/api/v1/tasks"+query, role, nil, http.StatusOK)
	var ids []string
	for _, task := range page.Tasks {
		ids = append(ids, task.ID.String())
	}
	slices.Sort(ids)
	if page.Counts != counts || page.NextCursor != "" || !slices.Equal(ids, want) {
		t.Fatalf("%s %q = %+v, want %v and global counts %+v", role, query, page, want, counts)
	}
}

func checkWorkspaceReads(t *testing.T, service http.Handler, enabled bool, all []string, owner w.TaskListCounts) {
	t.Helper()
	const board = modapi.TaskWorkspacePath + "/board"
	const history = modapi.TaskWorkspacePath + "/history"
	paths := []string{board, history, modapi.TaskWorkspacePath + "/triage/window"}
	if !enabled {
		for _, path := range paths {
			request[struct{}](t, service, http.MethodGet, path, "full", nil, http.StatusNotFound)
		}
		return
	}
	for _, path := range paths {
		request[struct{}](t, service, http.MethodGet, path, "extension", nil, http.StatusForbidden)
	}
	unfiltered := request[modapi.WorkspaceBoard](t, service, http.MethodGet, board, "full", nil, http.StatusOK)
	var boardIDs []string
	for _, group := range unfiltered.StatusGroups {
		for _, entry := range group.Entries {
			boardIDs = append(boardIDs, string(entry.TodoID))
		}
	}
	slices.Sort(boardIDs)
	if !slices.Equal(boardIDs, all) || unfiltered.Counts.OpenTotal != owner.Open || unfiltered.Counts.Done != owner.Closed {
		t.Fatalf("workspace IDs %v, counts %+v, want Core IDs %v and counts %+v", boardIDs, unfiltered.Counts, all, owner)
	}
	got := request[modapi.WorkspaceBoard](t, service, http.MethodGet, board+"?direction=dir_project", "full", nil, http.StatusOK)
	if len(got.DirectionGroups) != 1 || got.DirectionGroups[0].DirectionID != "dir_project" ||
		got.DirectionGroups[0].Counts.Total != 1 || len(got.DirectionGroups[0].TodoIds) != 1 || got.DirectionGroups[0].TodoIds[0] != "todo_project" {
		t.Fatalf("project board = %+v", got.DirectionGroups)
	}
	done := request[modapi.WorkspaceHistoryPage](t, service, http.MethodGet, history+"?direction=dir_journal", "full", nil, http.StatusOK)
	if done.TotalCount != 1 || len(done.Items) != 1 || done.Items[0].ID != "todo_closed" {
		t.Fatalf("journal history = %+v", done)
	}
}
