package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type personalDelegationResponse struct {
	TaskID assistantwire.TaskID `json:"task_id"`
}

func TestPersonalTodoDelegationCreatesOneCoreTask(t *testing.T) {
	if !personalModuleCompiled() {
		t.Skip("personal-todos is excluded from this build")
	}
	d := todoTestDB(t)
	st := repositorystore.New(d)
	setPersonalModule(t, st, true, ModuleSwitch{Enabled: []string{personalModuleID}})
	if err := st.PutSetting(t.Context(), settingsKey, Settings{Main: "owner", TasksKernel: labsPreference{state: labsOn}}); err != nil {
		t.Fatal(err)
	}
	e := personalTodoEnv(t, st)
	item := personalRequest[personalItemResponse](t, e, "POST", personalItems,
		`{"title":"Find a recipe","notes":"Use the apples","due_date":"2026-12-06","priority":"high"}`, http.StatusCreated).Item
	path := personalItems + "/" + string(item.ID)
	delegate := path + "/delegate"

	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for range cap(responses) {
		go func() {
			<-start
			responses <- e.doAsContext(t.Context(), roleFull, "POST", delegate, "")
		}()
	}
	close(start)
	var taskID assistantwire.TaskID
	for range cap(responses) {
		w := <-responses
		if w.Code != http.StatusOK {
			t.Fatalf("delegate: %d %s", w.Code, w.Body)
		}
		var result personalDelegationResponse
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.TaskID == "" || result.TaskID.String() == string(item.ID) || taskID != "" && result.TaskID != taskID {
			t.Fatalf("delegation task = %q, prior task = %q, personal item = %q", result.TaskID, taskID, item.ID)
		}
		taskID = result.TaskID
	}
	if got := e.get(taskID.String()); got.Title != item.Title || got.Notes != item.Notes || got.DoneAt != nil || got.DueDate != "" || got.Priority != "" || got.PartOf != "" {
		t.Fatalf("delegated task = %+v", got)
	}
	if _, err := e.s.reusableTodo(t.Context(), "owner", taskID.String(), false); err != nil {
		t.Fatalf("the main Assistant cannot plan on the delegated task: %v", err)
	}
	rows, err := d.ListTodos(t.Context())
	if err != nil || len(rows) != 2 {
		t.Fatalf("ledger contains %d rows after delegation: %v", len(rows), err)
	}
	row, err := d.GetTodo(t.Context(), taskID.String())
	if err != nil || row.ItemType != db.ItemTypeTask {
		t.Fatalf("delegation did not create a Core Task: %+v, %v", row, err)
	}
	links := d.TaskLinks()
	forward, err := links.ListForTask(t.Context(), taskID.String(), nil)
	if err != nil || len(forward) != 1 || forward[0].Kind != "personal_todo" || forward[0].ExternalRef != string(item.ID) ||
		forward[0].Role != db.TaskLinkReference() || forward[0].DeliveryState != "" {
		t.Fatalf("task links = %+v, %v", forward, err)
	}
	reverse, err := links.ListForExternalRef(t.Context(), "personal_todo", string(item.ID), nil)
	if err != nil || len(reverse) != 1 || reverse[0].ID != forward[0].ID || reverse[0].TaskID != taskID.String() {
		t.Fatalf("personal to-do links = %+v, %v", reverse, err)
	}
	delivery := db.TaskLinkDelivery()
	if gated, err := links.ListForTask(t.Context(), taskID.String(), &delivery); err != nil || len(gated) != 0 {
		t.Fatalf("personal to-do contributed delivery links: %+v, %v", gated, err)
	}

	e.must("PATCH", "/api/v1/todos/"+taskID.String(), `{"title":"Find an apple recipe","done":true}`)
	restarted := personalTodoEnv(t, st)
	if got := personalRequest[personalDelegationResponse](t, restarted, "POST", delegate, "", http.StatusOK); got.TaskID != taskID {
		t.Fatalf("repeated delegation after restart = %q, want %q", got.TaskID, taskID)
	}
	if got := personalRequest[personalItemResponse](t, restarted, "GET", path, "", http.StatusOK).Item; got.Title != item.Title ||
		!got.DoneAt.IsZero() || got.ScheduleOnly || got.DueDate != item.DueDate || got.Priority != item.Priority {
		t.Fatalf("task changes affected the personal item: %+v", got)
	}
}

func TestPersonalTodoDelegationRollsBackWithItsReference(t *testing.T) {
	if !personalModuleCompiled() {
		t.Skip("personal-todos is excluded from this build")
	}
	d := todoTestDB(t)
	st := repositorystore.New(d)
	setPersonalModule(t, st, true, ModuleSwitch{Enabled: []string{personalModuleID}})
	e := personalTodoEnv(t, st)
	item := personalRequest[personalItemResponse](t, e, "POST", personalItems, `{"title":"Book an appointment"}`, 201).Item
	path := personalItems + "/" + string(item.ID) + "/delegate"

	setConstraint := func(query string) {
		t.Helper()
		if err := d.Transaction(t.Context(), func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), query)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	setConstraint(`ALTER TABLE task_links ADD CONSTRAINT test_reject_reference CHECK (kind <> 'personal_todo')`)
	w := e.do("POST", path, "")
	setConstraint(`ALTER TABLE task_links DROP CONSTRAINT test_reject_reference`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("failed reference insert returned %d %s", w.Code, w.Body)
	}
	if rows, err := d.ListTodos(t.Context()); err != nil || len(rows) != 1 || rows[0].ID != string(item.ID) {
		t.Fatalf("failed reference insert left a task: %v, %v", rows, err)
	}
	if got := personalRequest[personalDelegationResponse](t, e, "POST", path, "", 200); got.TaskID == "" {
		t.Fatal("the retry did not create a task")
	}
}

func TestPersonalTodoDelegationPreservesHistoricalExecutionIDs(t *testing.T) {
	if !personalModuleCompiled() {
		t.Skip("personal-todos is excluded from this build")
	}
	d := todoTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()
	ids := []string{"todo_with_agent", "todo_with_brief"}
	for _, id := range ids {
		if err := d.CreateTodo(ctx, db.TodoRow{ID: id, Title: "Existing work", ItemType: db.ItemTypePersonal,
			RemindAt: new(now.Add(time.Hour)), CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.LinkTodoAgent(ctx, ids[0], "macbook", "test-agent", "Existing agent", "", "", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateTaskBrief(ctx, db.TaskBriefRow{ID: "brief_example", Brief: json.RawMessage(`{"goal":"Existing work"}`), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.LinkTaskBriefTodo(ctx, db.TaskBriefTodoRow{TodoID: ids[1], BriefID: "brief_example", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	st := repositorystore.New(d)
	setPersonalModule(t, st, true, ModuleSwitch{Enabled: []string{personalModuleID}})
	e := personalTodoEnv(t, st)
	for _, id := range ids {
		if got := personalRequest[personalDelegationResponse](t, e, "POST", personalItems+"/"+id+"/delegate", "", 200); got.TaskID.String() != id {
			t.Fatalf("historical item %s was split into a new task: %+v", id, got)
		}
	}
	if rows, err := d.ListTodos(ctx); err != nil || len(rows) != len(ids) {
		t.Fatalf("delegating historical work wrote to the ledger: %v, %v", rows, err)
	}
}
