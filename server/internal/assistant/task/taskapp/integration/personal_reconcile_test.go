package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxfollow"
	"github.com/nwverse/persona/server/internal/assistant/inboxfollow/inboxfollowadapt"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestPersonalTaskTerminalCheckGuards(t *testing.T) {
	doneAt := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	makeCheck := func() *inboxfollowadapt.TaskTerminalCheck {
		var chk inboxfollowadapt.TaskTerminalCheck
		chk.Event(inboxfollow.TaskEventKindDone(), w.TaskID("todo_personal_1"), instant.At(doneAt))
		chk.Item(true, false, false, false, false, false, false)
		chk.Reply(false, assistant.KindBot, "gitlab", assistant.TierFYI, false, false)
		chk.PersonalTask(true, instant.At(doneAt.Add(-time.Minute)))
		return &chk
	}

	t.Run("eligible done personal task with no owed reply archives deterministically", func(t *testing.T) {
		dec := makeCheck().Decide()
		if !dec.IsArchiveDeterministic() {
			t.Fatalf("got non-archive decision for eligible personal task")
		}
	})

	t.Run("already replied human DM with watermark before completion archives deterministically", func(t *testing.T) {
		chk := makeCheck()
		chk.Reply(true, assistant.KindDM, "chat", assistant.TierAction, false, true)
		if dec := chk.Decide(); !dec.IsArchiveDeterministic() {
			t.Fatalf("expected deterministic archive for already-replied item")
		}
	})

	t.Run("owed human DM reply blocks archiving and never wakes or surfaces due", func(t *testing.T) {
		chk := makeCheck()
		chk.Reply(true, assistant.KindDM, "chat", assistant.TierAction, false, false)
		chk.Twin(true, true, false)
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop when human DM reply is owed")
		}
	})

	t.Run("group at-me mention with owed reply blocks archiving", func(t *testing.T) {
		chk := makeCheck()
		chk.Reply(true, assistant.KindGroup, "chat", assistant.TierAction, true, false)
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop when group @me reply is owed")
		}
	})

	t.Run("explicit Follow.Next promise blocks archiving", func(t *testing.T) {
		chk := makeCheck()
		chk.Follow(w.FollowTargetTask, w.TaskID("todo_personal_1"), "Reply with the final link")
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop when explicit Follow.Next promise exists")
		}
	})

	t.Run("newer follow-up message after completion watermark blocks archiving", func(t *testing.T) {
		chk := makeCheck()
		chk.PersonalTask(true, instant.At(doneAt.Add(time.Second)))
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop when item.UpdatedAt is after task doneAt")
		}
	})

	t.Run("cancelled personal task never archives", func(t *testing.T) {
		chk := makeCheck()
		chk.Event(inboxfollow.TaskEventKindCancelled(), w.TaskID("todo_personal_1"), instant.At(doneAt))
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop for cancelled personal task")
		}
	})

	t.Run("failed_start personal task never archives", func(t *testing.T) {
		chk := makeCheck()
		chk.Event(inboxfollow.TaskEventKindFailedStart(), w.TaskID("todo_personal_1"), instant.At(doneAt))
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop for failed_start personal task")
		}
	})

	t.Run("other open confirmed task blocks archiving", func(t *testing.T) {
		chk := makeCheck()
		chk.Item(true, false, false, false, true, false, false)
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop when another open confirmed task exists")
		}
	})

	t.Run("previously settled item reopened by owner is not re-closed", func(t *testing.T) {
		chk := makeCheck()
		chk.Settlement("todo:todo_personal_1", "")
		if dec := chk.Decide(); !dec.IsNoop() {
			t.Fatalf("expected Noop for previously settled item after reopen")
		}
	})

	t.Run("in-flight turn defers cleanly", func(t *testing.T) {
		chk := makeCheck()
		chk.Item(true, false, false, false, false, false, true)
		if dec := chk.Decide(); !dec.IsDefer() {
			t.Fatalf("expected Defer when item turn is in-flight")
		}
	})
}

func TestPersonalTaskTerminalReconcileFiltering(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	// Eligibility truth table.
	if !taskapp.TerminalReconcileEligible(db.ItemTypePersonal, &now, false, "", false, false) {
		t.Fatal("completed personal task must be eligible")
	}
	if taskapp.TerminalReconcileEligible(db.ItemTypePersonal, &now, true, "", false, false) {
		t.Fatal("cancelled personal task must not be eligible")
	}
	if taskapp.TerminalReconcileEligible(db.ItemTypePersonal, &now, false, "boom", false, false) {
		t.Fatal("failed_start personal task must not be eligible")
	}
	if taskapp.TerminalReconcileEligible(db.ItemTypePersonal, &now, false, "", true, false) {
		t.Fatal("concern must never be eligible")
	}
	if taskapp.TerminalReconcileEligible(db.ItemTypePersonal, &now, false, "", false, true) {
		t.Fatal("ask_todo must never be eligible")
	}
	if taskapp.TerminalReconcileEligible(db.ItemTypePersonal, nil, false, "", false, false) {
		t.Fatal("open personal task must not be eligible")
	}
	if !taskapp.TerminalReconcileEligible(db.ItemTypeTask, &now, true, "", false, false) {
		t.Fatal("cancelled regular task must remain eligible for non-archive notification paths")
	}

	// ReconcileTaskTerminal: legacy todos.inbox_item backlink alone is ignored for personal tasks,
	// whereas explicit bindings (extraItemIDs) are collected.
	personalEv := taskapp.NewTerminalEvent("todo_p_legacy", "Personal", "done", "item:legacy_only", now, false, "").WithPersonal(true)
	var gotLegacy []string
	taskapp.ReconcileTaskTerminal(t.Context(), nil, nil, nil, personalEv, nil,
		func(string) bool { return false }, nil,
		func(_ taskapp.TerminalEvent, _ inboxfollowadapt.Record, ids []string, _ map[string]bool) {
			gotLegacy = append(gotLegacy, ids...)
		})
	if len(gotLegacy) != 0 {
		t.Fatalf("legacy backlink-only personal task reconciled %v, want empty", gotLegacy)
	}

	var gotExplicit []string
	taskapp.ReconcileTaskTerminal(t.Context(), nil, nil, nil, personalEv, []string{"item:explicit_1"},
		func(string) bool { return false }, nil,
		func(_ taskapp.TerminalEvent, _ inboxfollowadapt.Record, ids []string, _ map[string]bool) {
			gotExplicit = append(gotExplicit, ids...)
		})
	if len(gotExplicit) != 1 || gotExplicit[0] != "item:explicit_1" {
		t.Fatalf("explicitly bound personal task reconciled %v, want [item:explicit_1]", gotExplicit)
	}

	// ReconcileAllTerminalTasks: reader returns backlink + confirmed/suggested/rejected governed links.
	reader := func(_ context.Context, _ []string) ([]db.InboxTodoLink, error) {
		return []db.InboxTodoLink{
			{InboxItem: "item:p_backlink", Todo: "todo_p_done", Backlink: true, State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourcePlan},
			{InboxItem: "item:p_confirmed", Todo: "todo_p_done", Backlink: false, State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourceManual},
			{InboxItem: "item:p_suggested", Todo: "todo_p_done", Backlink: false, State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge},
			{InboxItem: "item:p_rejected", Todo: "todo_p_done", Backlink: false, State: db.TaskLinkStateRejected, SourceKind: db.TaskLinkSourceManual},
			{InboxItem: "item:p_cancelled", Todo: "todo_p_cancel", Backlink: false, State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourceManual},
			{InboxItem: "item:t_backlink", Todo: "todo_t_done", Backlink: true, State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourcePlan},
		}, nil
	}
	events := map[string]taskapp.TerminalEvent{
		"todo_p_done":   taskapp.NewTerminalEvent("todo_p_done", "Personal done", "ok", "item:p_backlink", now, false, "").WithPersonal(true),
		"todo_p_cancel": taskapp.NewTerminalEvent("todo_p_cancel", "Personal cancel", "no", "", now, true, "").WithPersonal(true),
		"todo_t_done":   taskapp.NewTerminalEvent("todo_t_done", "Regular done", "ok", "item:t_backlink", now, false, ""),
	}
	gotByTask := map[string][]string{}
	taskapp.ReconcileAllTerminalTasks(t.Context(), nil, reader, nil,
		[]string{"item:p_backlink", "item:p_confirmed", "item:p_suggested", "item:p_rejected", "item:p_cancelled", "item:t_backlink"},
		nil, events,
		func(string) (func(string) bool, map[string][]string) { return func(string) bool { return false }, nil },
		func(ev taskapp.TerminalEvent, _ inboxfollowadapt.Record, ids []string, _ map[string]bool) {
			gotByTask[ev.TaskID()] = append([]string(nil), ids...)
		})

	if ids := gotByTask["todo_p_done"]; len(ids) != 1 || ids[0] != "item:p_confirmed" {
		t.Fatalf("todo_p_done reconciled %v, want [item:p_confirmed]", ids)
	}
	if ids := gotByTask["todo_p_cancel"]; len(ids) != 0 {
		t.Fatalf("todo_p_cancel reconciled %v, want empty", ids)
	}
	if ids := gotByTask["todo_t_done"]; len(ids) != 1 || ids[0] != "item:t_backlink" {
		t.Fatalf("todo_t_done reconciled %v, want [item:t_backlink]", ids)
	}
}

// memPersonalInboxStore is an in-memory platform.Store + inboxStore so end-to-end HTTP
// personal-task completion tests run under -race without requiring an external PostgreSQL binary.
type memPersonalInboxStore struct {
	mu    sync.RWMutex
	items map[string][]byte
}

func newMemPersonalInboxStore(t *testing.T, seed ...assistant.InboxItem) *memPersonalInboxStore {
	t.Helper()
	st := &memPersonalInboxStore{items: make(map[string][]byte, len(seed))}
	for _, it := range seed {
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		st.items[it.ID] = raw
	}
	return st
}

func (s *memPersonalInboxStore) Setting(_ context.Context, key string, out any) (bool, error) {
	if key == "assistant" {
		return true, json.Unmarshal([]byte(`{"todos_v2":true}`), out)
	}
	return false, nil
}
func (s *memPersonalInboxStore) PutSetting(context.Context, string, any) error { return nil }
func (s *memPersonalInboxStore) PutPlacement(context.Context, db.PlacementRow) error {
	return nil
}
func (s *memPersonalInboxStore) PutModelRouting(context.Context, db.ModelRoutingRow) error {
	return nil
}
func (s *memPersonalInboxStore) CreateTaskPlan(context.Context, db.TaskPlanRow) error { return nil }
func (s *memPersonalInboxStore) TaskPlan(context.Context, string) (*db.TaskPlanRow, error) {
	return nil, db.ErrTaskPlanNotFound
}
func (s *memPersonalInboxStore) TaskPlansByID(context.Context, []string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) TaskPlans(context.Context, string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) UpdateTaskPlan(context.Context, string, string, string, json.RawMessage, time.Time) (bool, error) {
	return false, nil
}
func (s *memPersonalInboxStore) AppendFeed(context.Context, db.FeedRow) error { return nil }
func (s *memPersonalInboxStore) Feed(context.Context, string, time.Time, int) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) FeedItem(context.Context, string) (*db.FeedRow, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) MarkFeedSent(context.Context, string, string, time.Time, json.RawMessage) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) FeedByRef(context.Context, string, []string, int) ([]db.FeedRow, error) {
	return nil, nil
}

func (s *memPersonalInboxStore) PutInboxItem(_ context.Context, id string, data []byte, _ time.Time, _ *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]byte, len(data))
	copy(cp, data)
	s.items[id] = cp
	return nil
}

func (s *memPersonalInboxStore) InboxItems(_ context.Context, _ time.Time, each func([]byte) error) error {
	s.mu.RLock()
	rows := make([][]byte, 0, len(s.items))
	for _, raw := range s.items {
		cp := make([]byte, len(raw))
		copy(cp, raw)
		rows = append(rows, cp)
	}
	s.mu.RUnlock()
	for _, raw := range rows {
		if err := each(raw); err != nil {
			return err
		}
	}
	return nil
}

func (s *memPersonalInboxStore) StoredInboxSources(context.Context) ([]string, error) {
	return nil, nil
}

func (s *memPersonalInboxStore) StoredInboxSourceLabels(context.Context) ([]db.InboxSourceLabel, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) DoneInboxItems(context.Context, db.InboxDoneQuery) ([]db.InboxRow, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) DoneInboxDays(context.Context, string, bool) ([]db.InboxDay, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) DoneInboxItemsByID(context.Context, []string) ([][]byte, error) {
	return nil, nil
}
func (s *memPersonalInboxStore) PurgeInboxItems(context.Context, time.Time) (int64, error) {
	return 0, nil
}
func (s *memPersonalInboxStore) DeleteInboxSource(context.Context, string, []string) ([]string, error) {
	return nil, nil
}

func httpJSON[T any](t *testing.T, svc *assistant.Service, method, path string, body any, wantCode int) T {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != wantCode {
		t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, rec.Code, wantCode, rec.Body.String())
	}
	var out T
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s decode: %v body=%s", method, path, err, rec.Body.String())
		}
	}
	return out
}

func TestPersonalTaskEndToEndReconcileRace(t *testing.T) {
	now := time.Now().UTC()
	past := now.Add(-5 * time.Minute)
	future := now.Add(5 * time.Minute)

	// Step 1: Create todos first so we know their exact IDs before binding Inbox rows.
	st := newMemPersonalInboxStore(t)
	svc := assistant.New(assistant.Options{
		Hub:     inboxHub{},
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
	})

	createPersonalTodo := func(title string) string {
		t.Helper()
		resp := httpJSON[struct {
			Todo assistant.Todo `json:"todo"`
		}](t, svc, http.MethodPost, "/api/v1/todos", map[string]any{
			"title":     title,
			"item_type": db.ItemTypePersonal,
		}, http.StatusOK)
		if resp.Todo.ID == "" {
			t.Fatalf("empty todo ID for %q", title)
		}
		detail := httpJSON[struct {
			Todo map[string]any `json:"todo"`
		}](t, svc, http.MethodGet, "/api/v1/todos/"+resp.Todo.ID, nil, http.StatusOK)
		if got, _ := detail.Todo["item_type"].(string); got != db.ItemTypePersonal {
			t.Fatalf("GET /api/v1/todos/%s item_type = %q, want %q", resp.Todo.ID, got, db.ItemTypePersonal)
		}
		return resp.Todo.ID
	}

	idBoundEligible := createPersonalTodo("Verify GitLab MR build")
	idBoundOwedDM := createPersonalTodo("Answer teammate question")
	idBoundNewerMsg := createPersonalTodo("Check deployment alert")
	idBoundCancel := createPersonalTodo("Cancelled personal errand")
	idBoundSentinel := createPersonalTodo("Sentinel personal task")

	// Seed Inbox items explicitly bound to each personal todo.
	seed := []assistant.InboxItem{
		{
			ID: "item:p_eligible", Source: "gitlab", Kind: assistant.KindBot, Title: "MR !42 ready",
			Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: past, UpdatedAt: past,
			Agent: &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: idBoundEligible},
		},
		{
			ID: "item:p_owed_dm", Source: "chat", Kind: assistant.KindDM, Title: "Please confirm ETA",
			Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: past, UpdatedAt: past,
			Connector: &assistant.InboxConnector{Thread: "dm-1", CanReply: true},
			Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: idBoundOwedDM},
		},
		{
			ID: "item:p_newer", Source: "gitlab", Kind: assistant.KindBot, Title: "Follow-up alert",
			Tier: assistant.TierFYI, TriagedAt: "1", Last: "2", StartedAt: past, UpdatedAt: future,
			Agent: &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: idBoundNewerMsg},
		},
		{
			ID: "item:p_cancel", Source: "gitlab", Kind: assistant.KindBot, Title: "Cancelled task item",
			Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: past, UpdatedAt: past,
			Agent: &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: idBoundCancel},
		},
		{
			ID: "item:p_sentinel", Source: "gitlab", Kind: assistant.KindBot, Title: "Sentinel item",
			Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: past, UpdatedAt: past,
			Agent: &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: idBoundSentinel},
		},
	}
	for _, it := range seed {
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.PutInboxItem(t.Context(), it.ID, raw, it.UpdatedAt, it.DoneAt); err != nil {
			t.Fatal(err)
		}
	}

	// Trigger initial Inbox load so the seeded items are in memory.
	_ = httpJSON[map[string]any](t, svc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)

	// Concurrently complete / cancel the todos under -race.
	var wg sync.WaitGroup
	patch := func(id string, body map[string]any) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = httpJSON[map[string]any](t, svc, http.MethodPatch, "/api/v1/todos/"+id, body, http.StatusOK)
		}()
	}
	patch(idBoundEligible, map[string]any{"done": true})
	patch(idBoundOwedDM, map[string]any{"done": true})
	patch(idBoundNewerMsg, map[string]any{"done": true})
	patch(idBoundCancel, map[string]any{"cancelled": true})
	wg.Wait()

	// Wait for the eligible item to be auto-reconciled asynchronously.
	waitUntil(t, "explicitly bound personal task reconciles item:p_eligible", func() bool {
		got := httpJSON[assistant.InboxItem](t, svc, http.MethodGet, "/api/v1/inbox/item:p_eligible", nil, http.StatusOK)
		return got.DoneAt != nil
	})
	st.mu.RLock()
	rawEligible := st.items["item:p_eligible"]
	st.mu.RUnlock()
	var persistedEligible assistant.InboxItem
	if err := json.Unmarshal(rawEligible, &persistedEligible); err != nil {
		t.Fatal(err)
	}
	if persistedEligible.SettledOf != "todo:"+idBoundEligible {
		t.Fatalf("persisted item:p_eligible SettledOf = %q, want %q", persistedEligible.SettledOf, "todo:"+idBoundEligible)
	}

	// Verify one-click reopen/undo restores the reconciled item cleanly.
	undone := httpJSON[assistant.InboxItem](t, svc, http.MethodPost, "/api/v1/inbox/item:p_eligible/done", map[string]any{"done": false}, http.StatusOK)
	if undone.DoneAt != nil {
		t.Fatalf("item:p_eligible remained closed after undo: DoneAt=%v", undone.DoneAt)
	}

	// Complete a FIFO sentinel personal task strictly after the concurrent batch so all earlier
	// queued terminal events have finished processing before checking the guarded items.
	_ = httpJSON[map[string]any](t, svc, http.MethodPatch, "/api/v1/todos/"+idBoundSentinel, map[string]any{"done": true}, http.StatusOK)
	waitUntil(t, "FIFO sentinel personal task settles", func() bool {
		got := httpJSON[assistant.InboxItem](t, svc, http.MethodGet, "/api/v1/inbox/item:p_sentinel", nil, http.StatusOK)
		return got.DoneAt != nil
	})
	for _, id := range []string{"item:p_owed_dm", "item:p_newer", "item:p_cancel"} {
		it := httpJSON[assistant.InboxItem](t, svc, http.MethodGet, "/api/v1/inbox/"+id, nil, http.StatusOK)
		if it.DoneAt != nil {
			t.Fatalf("%s was unexpectedly closed (DoneAt=%v, DoneBy=%q)", id, it.DoneAt, it.DoneBy)
		}
	}
}
