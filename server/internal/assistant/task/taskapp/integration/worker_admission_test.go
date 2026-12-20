package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

const workerConversation = "box/leader01"

func workerManager(t *testing.T, store assistant.Store) (*assistant.Service, func() int) {
	t.Helper()
	hub := newStaleAcceptHub(t, `{"verdict":"done","reason":"complete"}`)
	hub.setSessions("box", proto.Session{MachineID: "box", SessionID: "leader01", Cwd: "/reports", Agent: "claude", Status: proto.StatusIdle}, proto.Session{MachineID: "box", SessionID: "prior001", Cwd: "/other", Agent: "claude", Status: proto.StatusWorking, State: proto.StateWorking})
	s := assistant.New(assistant.Options{Hub: hub, Devices: &staleAcceptDevices{Devices: devices.New(devices.Options{}), hub: hub}, Store: func() assistant.Store { return store }, Logf: func(string, ...any) {}})
	t.Cleanup(s.Close)
	return s, func() int { hub.mu.Lock(); defer hub.mu.Unlock(); return len(hub.starts) }
}

func TestWorkerAdmissionRejectedRetry(t *testing.T) {
	ctx := t.Context()
	database, store := openTerminalTestDB(t)
	now := time.Now().UTC()
	const title = "Export results and verify every generated output in the current folder"
	for _, v := range []struct{ id, title, session, cwd, source string }{{"todo_parent", "Prepare reports", "leader01", "/reports", "leader"}, {"todo_prior", title, "prior001", "/other", "manual"}} {
		mustSeedSetting(t, store.CreateTodo(ctx, db.TodoRow{ID: v.id, Title: v.title, Origin: "conv1", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}))
		_, err := database.LinkTodoAgentWithSource(ctx, v.id, "box", v.session, v.title, v.cwd, "claude", "", v.source, "", now)
		mustSeedSetting(t, err)
	}
	s, starts := workerManager(t, store)
	task := map[string]any{"title": title, "role": "worker", "cwd": "/reports/december", "permission": "bypassPermissions", "prompt": "Write the December summary to report.txt and verify it.", "done_when": []string{"File verified"}}
	dispatch := func() error {
		_, err := runAgentToolOn(t, s, "box", "leader01", "task_plan", map[string]any{"tasks": []any{task}})
		return err
	}
	rows := func() []db.TaskPlanRow {
		r, err := database.TaskPlans(ctx, workerConversation)
		mustSeedSetting(t, err)
		return r
	}
	task["distinct_from"] = []assistant.TaskDistinctFrom{{TodoID: "todo_prior"}}
	if err := dispatch(); err == nil || !strings.Contains(err.Error(), "nonempty reason") || len(rows()) != 0 {
		t.Fatalf("early rejection: %v, plans=%d", err, len(rows()))
	}
	delete(task, "distinct_from")
	if err := dispatch(); err == nil || !strings.Contains(err.Error(), "distinct_from needs a nonempty reason") || len(rows()) != 1 {
		t.Fatalf("late rejection: %v, plans=%d", err, len(rows()))
	}
	a := rows()[0]
	var failed []assistant.PlanTask
	mustSeedSetting(t, json.Unmarshal(a.Tasks, &failed))
	if a.State != "started" || len(failed) != 1 || failed[0].Error == "" || failed[0].TodoID != "" || !strings.Contains(string(a.Tasks), `"automatic_start_failed": true`) {
		t.Errorf("rejected plan left runnable: %s %s", a.ID, a.State)
	}
	if starts() != 0 {
		t.Fatal("rejection started a worker")
	}
	task["distinct_from"] = []assistant.TaskDistinctFrom{{TodoID: "todo_prior", Reason: "A separate December report in its own directory"}}
	if err := dispatch(); err != nil {
		t.Fatal(err)
	}
	waitWorkspaceCond(t, "one worker", func() bool { return starts() == 1 })
	if len(rows()) != 2 {
		t.Fatal("missing retry")
	}
	// Multiple clients may still hold Start actions for either attempt.
	var clients sync.WaitGroup
	for _, id := range []string{a.ID, rows()[1].ID, a.ID, rows()[1].ID} {
		clients.Go(func() {
			code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+id+"/start", map[string]any{"allow_overlap_indices": []int{0}})
			if code != http.StatusOK {
				t.Errorf("replay %s: %d %.200s", id, code, body)
			}
		})
	}
	clients.Wait()
	// Simulate an upgrade with a pre-fix draft of the same rejected attempt.
	failed[0].Error = ""
	a.ID, a.State = "plan_legacy", "open"
	var err error
	a.Tasks, err = json.Marshal(failed)
	mustSeedSetting(t, err)
	mustSeedSetting(t, database.CreateTaskPlan(ctx, a))
	waitWorkspaceCond(t, "worker linked", func() bool {
		r, err := database.ListAllTodoAgents(ctx)
		if err != nil {
			return false
		}
		for _, todo := range r {
			if todo.Source == "worker" {
				return true
			}
		}
		return false
	})
	cold, coldStarts := workerManager(t, store)
	body := requireCleanupHTTP(t, cold, http.MethodPost, taskPlansPath+a.ID+"/start", map[string]any{})
	if !strings.Contains(string(body), "auto_covered") || coldStarts() != 0 {
		t.Fatalf("upgrade: %.450s", body)
	}
	todos, err := database.ListTodos(ctx)
	mustSeedSetting(t, err)
	for _, todo := range todos {
		if todo.Origin == workerConversation && todo.Title == title {
			t.Fatal("expected an abbreviated to-do title")
		}
	}
	if len(todos) != 3 || starts() != 1 {
		t.Fatalf("duplicate: %d todos, %d starts", len(todos), starts())
	}
}

func TestWorkerAdmissionLegacy(t *testing.T) {
	ctx := t.Context()
	database, store := openTerminalTestDB(t)
	now := time.Now().UTC()
	a := assistant.PlanTask{Title: "Export results", Prompt: "Write a report", Parent: "todo_parent", Role: "worker", Machine: "box", Cwd: "/reports", Model: "model", DoneWhen: []string{"File verified"}}
	seed := func(id, state string, tasks ...assistant.PlanTask) {
		raw, err := json.Marshal(tasks)
		mustSeedSetting(t, err)
		mustSeedSetting(t, database.CreateTaskPlan(ctx, db.TaskPlanRow{ID: id, State: state, Conversation: workerConversation, Tasks: raw, CreatedAt: now, UpdatedAt: now}))
	}
	seed("plan_old", "open", a)
	hold := a
	hold.ReuseTodo = "todo_existing"
	hold.StandingConfirmedScopes = []string{"/reports"}
	seed("plan_hold", "open", hold)
	mustSeedSetting(t, store.CreateTodo(ctx, db.TodoRow{ID: hold.ReuseTodo, Title: a.Title, Origin: workerConversation, ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}))
	s, starts := workerManager(t, store)
	for _, p := range []string{"/api/v1/task-plans", "/api/v1/task-plans?conversation=box%2Fleader01"} {
		list := string(requireCleanupHTTP(t, s, http.MethodGet, p, nil))
		if !strings.Contains(list, "plan_hold") {
			t.Errorf("missing standing hold at %s", p)
		}
		if strings.Contains(list, "plan_old") {
			t.Errorf("internal plan visible at %s", p)
		}
	}
	code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+"plan_old/start", map[string]any{"allow_overlap_indices": []int{0}, "tasks": []map[string]any{{"cwd": "/changed"}}})
	if code != 409 || !strings.Contains(string(body), "worker_plan_rejected") || starts() != 0 {
		t.Fatalf("legacy Start: %d %.300s", code, body)
	}
	requireCleanupHTTP(t, s, http.MethodPost, taskPlansPath+"plan_hold/start", map[string]any{})
	waitWorkspaceCond(t, "standing confirmation reuses the original to-do", func() bool { return starts() == 1 })
	todos, err := database.ListTodos(ctx)
	mustSeedSetting(t, err)
	if len(todos) != 1 || todos[0].ID != hold.ReuseTodo {
		t.Fatal("standing confirmation duplicated work")
	}
}

func TestWorkerAdmissionCoverage(t *testing.T) {
	for _, mode := range []string{"working", "queued", "review", "different", "partial", "ambiguous", "completed", "other parent", "read failure"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			database, store := openTerminalTestDB(t)
			now := time.Now().UTC()
			seed := func(id, state string, tasks ...assistant.PlanTask) {
				raw, err := json.Marshal(tasks)
				mustSeedSetting(t, err)
				mustSeedSetting(t, database.CreateTaskPlan(ctx, db.TaskPlanRow{ID: id, State: state, Conversation: workerConversation, Tasks: raw, CreatedAt: now, UpdatedAt: now}))
			}
			a := assistant.PlanTask{Title: "Export", Prompt: "Produce a report", Role: "worker", Parent: "todo_parent", Machine: "box", Cwd: "/reports"}
			other := a
			other.Prompt = "Produce a separate index"
			if mode == "partial" {
				seed("plan_a", "open", a, other)
			} else {
				seed("plan_a", "open", a)
			}
			seedLive := func(suffix string, b assistant.PlanTask) {
				id := "todo_" + suffix
				b.TodoID = id
				if mode == "queued" {
					b.Queue = &assistant.TaskQueue{QueuedAt: now, Attempt: 1}
				}
				seed("plan_"+suffix, "started", b)
				row := db.TodoRow{ID: id, Title: b.Title, PlanID: "plan_" + suffix, Origin: workerConversation, ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}
				if mode == "completed" {
					row.DoneAt = &now
				}
				mustSeedSetting(t, store.CreateTodo(ctx, row))
				switch mode {
				case "review":
					mustSeedSetting(t, database.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: id, Supervisor: workerConversation, State: "pending_review", PendingSince: &now}))
				case "queued", "completed":
				default:
					_, err := database.LinkTodoAgentWithSource(ctx, id, "box", "prior00"+suffix, b.Title, b.Cwd, "claude", "", "worker", b.Parent, now)
					mustSeedSetting(t, err)
				}
			}
			b := a
			switch mode {
			case "different":
				b = other
			case "other parent":
				b.Parent = "todo_other"
			case "ambiguous":
				seedLive("c", b)
			}
			seedLive("b", b)
			s, starts := workerManager(t, &workerAdmissionStore{Store: store, failRead: mode == "read failure"})
			code, body := resumeHTTPJSON(t, s, http.MethodPost, taskPlansPath+"plan_a/start", map[string]any{"skip_indices": []int{0}})
			row, err := database.TaskPlan(ctx, "plan_a")
			mustSeedSetting(t, err)
			if starts() != 0 {
				t.Fatal("legacy Start reached launcher")
			}
			switch mode {
			case "working", "queued", "review":
				var response struct {
					Plan    assistant.TaskPlan
					Message string
				}
				mustSeedSetting(t, json.Unmarshal(body, &response))
				if code != 200 || row.State != "dismissed" || response.Plan.Resolution != "covered" || response.Message == "" || len(response.Plan.Tasks) != 1 {
					t.Fatalf("covered: %d %.450s", code, body)
				}
				link := response.Plan.Tasks[0].CoveredBy
				if link == nil || !link.Auto || link.TodoID != "todo_b" || link.TodoURL == "" {
					t.Fatalf("missing link: %+v", link)
				}
				replay := requireCleanupHTTP(t, s, http.MethodPost, taskPlansPath+"plan_a/start", map[string]any{})
				if !strings.Contains(string(replay), "todo_b") {
					t.Fatal("lost coverage on replay")
				}
			default:
				if code != 409 || row.State != "open" || strings.Contains(string(row.Tasks), "covered_by") {
					t.Fatalf("unexpected settlement: %d %.300s", code, body)
				}
			}
		})
	}
}

type workerAdmissionStore struct {
	*repositorystore.Store
	failRead  bool
	afterSave func(context.Context, db.TaskPlanRow) error
}

func (s *workerAdmissionStore) TaskPlans(ctx context.Context, conversation string) ([]db.TaskPlanRow, error) {
	if s.failRead {
		return nil, context.DeadlineExceeded
	}
	return s.Store.TaskPlans(ctx, conversation)
}

func (s *workerAdmissionStore) CreateTaskPlan(ctx context.Context, p db.TaskPlanRow) error {
	if err := s.Store.CreateTaskPlan(ctx, p); err != nil {
		return err
	}
	if s.afterSave != nil {
		return s.afterSave(ctx, p)
	}
	return nil
}

func TestWorkerAdmissionInterrupted(t *testing.T) {
	for _, state := range []string{"cancelled", "changed", "started"} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			database, store := openTerminalTestDB(t)
			now := time.Now().UTC()
			mustSeedSetting(t, store.CreateTodo(ctx, db.TodoRow{ID: "todo_parent", Title: "Prepare reports", Origin: "conv1", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}))
			_, err := database.LinkTodoAgentWithSource(ctx, "todo_parent", "box", "leader01", "Prepare reports", "/reports", "claude", "", "leader", "", now)
			mustSeedSetting(t, err)
			s, starts := workerManager(t, &workerAdmissionStore{Store: store, afterSave: func(ctx context.Context, p db.TaskPlanRow) error {
				if state != "cancelled" {
					next := "open"
					if state == "started" {
						next = "started"
					}
					moved, err := database.UpdateTaskPlan(ctx, p.ID, "open", next, p.Tasks, p.UpdatedAt.Add(time.Second))
					if err != nil || !moved {
						t.Fatalf("concurrent admission: %v, %v", moved, err)
					}
				}
				cancel()
				return nil
			}})
			raw, err := json.Marshal(map[string]any{"session_id": "leader01", "name": "task_plan", "assistant": false, "args": map[string]any{"tasks": []map[string]any{{"title": "Export", "prompt": "Produce a report", "role": "worker", "machine": "box", "cwd": "/reports", "done_when": []string{"File verified"}}}}})
			mustSeedSetting(t, err)
			_, handled, _ := s.NodeRequest(ctx, "box", "mcp.call", raw)
			rows, err := database.TaskPlans(t.Context(), workerConversation)
			mustSeedSetting(t, err)
			if !handled || ctx.Err() == nil || len(rows) != 1 || starts() != 0 {
				t.Fatalf("interruption: handled=%v, cancelled=%v, rows=%d", handled, ctx.Err(), len(rows))
			}
			want := "started"
			if state == "changed" {
				want = "open"
			}
			if rows[0].State != want || strings.Contains(string(rows[0].Tasks), "automatic_start_failed") != (state == "cancelled") {
				t.Fatalf("unexpected failure writeback: %s %.350s", rows[0].State, rows[0].Tasks)
			}
		})
	}
}
