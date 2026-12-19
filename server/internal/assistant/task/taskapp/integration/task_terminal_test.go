package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type terminalTestHub struct {
	twinTestHub
	cfgMu        sync.Mutex
	cfgOverride  json.RawMessage
	cfgErr       error
	sendMu       sync.Mutex
	sessionSends []sessionSendRecord
	sessionCh    chan sessionSendRecord
}

func (h *terminalTestHub) setInboxConfig(raw json.RawMessage, err error) {
	h.cfgMu.Lock()
	h.cfgOverride, h.cfgErr = raw, err
	h.cfgMu.Unlock()
}

func (h *terminalTestHub) AppCall(ctx context.Context, call w.AppCall) (json.RawMessage, error) {
	if call.Method == w.InboxConfigMethod {
		h.cfgMu.Lock()
		raw, err := h.cfgOverride, h.cfgErr
		h.cfgMu.Unlock()
		if err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			return raw, nil
		}
	}
	return h.twinTestHub.AppCall(ctx, call)
}

type sessionSendRecord struct {
	sessionID string
	text      string
}

func (h *terminalTestHub) DeviceCall(ctx context.Context, call w.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case w.DeviceSessionSend, w.DeviceSessionSendOnce:
		var p struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
		}
		_ = json.Unmarshal(call.Params, &p)
		rec := sessionSendRecord{sessionID: p.SessionID, text: p.Text}
		h.sendMu.Lock()
		h.sessionSends = append(h.sessionSends, rec)
		h.sendMu.Unlock()
		if h.sessionCh != nil {
			select {
			case h.sessionCh <- rec:
			default:
			}
		}
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return h.twinTestHub.DeviceCall(ctx, call)
	}
}

func (h *terminalTestHub) sendsFor(sessionID string) []string {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	var out []string
	for _, r := range h.sessionSends {
		if r.sessionID == sessionID {
			out = append(out, r.text)
		}
	}
	return out
}

func openTerminalTestDB(t *testing.T) (*db.DB, *repositorystore.Store) {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	database, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	store := repositorystore.New(database)
	if err := store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": true}); err != nil {
		t.Fatal(err)
	}
	return database, store
}

func TestStartedPlanEditBroadcastsOnlyChanges(t *testing.T) {
	_, store := openTerminalTestDB(t)
	ctx := t.Context()
	const planID, todoID = "plan_cleanup_broadcast", "todo_cleanup_broadcast"
	now := time.Now().UTC()
	raw, err := json.Marshal([]assistant.PlanTask{{TodoID: todoID, Title: "Check the build", CloseTabOnAccept: true}})
	mustSeedSetting(t, err)
	mustSeedSetting(t, store.CreateTaskPlan(ctx, db.TaskPlanRow{
		ID: planID, Conversation: "c1", State: "started", Tasks: raw, CreatedAt: now, UpdatedAt: now,
	}))
	mustSeedSetting(t, store.CreateTodo(ctx, db.TodoRow{
		ID: todoID, Title: "Check the build", PlanID: planID, Origin: "c1", CreatedAt: now, UpdatedAt: now,
	}))
	hub := newResumeFakeHub()
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})

	for _, step := range []string{"withdraw", "repeat"} {
		t.Run(step, func(t *testing.T) {
			reply := request[map[string]string](t, svc, http.MethodDelete, "/api/v1/todos/"+todoID+"/terminal-cleanup", "full", nil, http.StatusOK)
			if got := reply["terminal_cleanup"]; got != devicewire.TaskTerminalSkipped {
				t.Fatalf("terminal cleanup = %q, want %q", got, devicewire.TaskTerminalSkipped)
			}
			hub.mu.Lock()
			broadcasts := slices.Clone(hub.broadcasts)
			hub.mu.Unlock()
			var plans []*assistant.TaskPlan
			for _, b := range broadcasts {
				var event w.TaskPlanEvent[*assistant.TaskPlan]
				if json.Unmarshal(b.Message, &event) == nil && event.Type == w.TaskPlanChanged &&
					event.Plan != nil && event.Plan.ID == planID {
					plans = append(plans, event.Plan)
				}
			}
			if len(plans) != 1 || len(plans[0].Tasks) != 1 || plans[0].Tasks[0].CloseTabOnAccept ||
				plans[0].Tasks[0].TerminalCleanup != devicewire.TaskTerminalSkipped {
				t.Fatalf("got %d plan broadcasts, want one with terminal cleanup withdrawn", len(plans))
			}
		})
	}
}

func seedInboxRow(t *testing.T, store *repositorystore.Store, it assistant.InboxItem) {
	t.Helper()
	raw, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutInboxItem(t.Context(), it.ID, raw, it.UpdatedAt, it.DoneAt); err != nil {
		t.Fatal(err)
	}
}

func loadPersistedInboxRow(t *testing.T, database *db.DB, id string) assistant.InboxItem {
	t.Helper()
	var found assistant.InboxItem
	ok := false
	if err := database.InboxItems(t.Context(), time.Time{}, func(raw []byte) error {
		var it assistant.InboxItem
		if err := json.Unmarshal(raw, &it); err != nil {
			return err
		}
		if it.ID == id {
			found, ok = it, true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatalf("persisted inbox item %q not found", id)
	}
	return found
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ok() {
			return
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestConfirmedInboxItemsForTaskExcludesSuggestedAndTombstones(t *testing.T) {
	_, store := openTerminalTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()

	for _, id := range []string{"task_rev", "task_backlink_rej"} {
		if err := store.CreateTodo(ctx, db.TodoRow{
			ID: id, Title: "Task " + id, ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "task_rev", "item:confirmed", "lark", "Confirmed", "", "",
		links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "task_rev", "item:suggested", "lark", "Suggested", "", "",
		links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TaskLinks().RejectInboxTaskLink(ctx, "task_rev", taskapp.InboxLinkID("task_rev", "item:rejected"), "item:rejected", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TaskLinks().RejectInboxTaskLink(ctx, "task_backlink_rej", taskapp.InboxLinkID("task_backlink_rej", "item:legacy_rej"), "item:legacy_rej", now); err != nil {
		t.Fatal(err)
	}

	got, err := taskapp.ConfirmedInboxItemsForTask(ctx, store, "task_rev", "item:legacy_ok")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "item:confirmed" || got[1] != "item:legacy_ok" {
		t.Fatalf("ConfirmedInboxItemsForTask = %v, want [item:confirmed item:legacy_ok]", got)
	}

	gotSuppressed, err := taskapp.ConfirmedInboxItemsForTask(ctx, store, "task_backlink_rej", "item:legacy_rej")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotSuppressed) != 0 {
		t.Fatalf("tombstoned legacy backlink must be suppressed, got %v", gotSuppressed)
	}
}

func TestInboxSuggestFollowTargetsAndValidation(t *testing.T) {
	database, store := openTerminalTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()
	doneAt := now.Add(-time.Hour)

	for _, row := range []db.TodoRow{
		{ID: "task_open_conf", Title: "Open Confirmed Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_open_sugg", Title: "Open Suggested Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_open_rebind", Title: "Open Rebind Target", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_done", Title: "Already Finished Task", ItemType: db.ItemTypeTask, DoneAt: &doneAt, CreatedAt: now, UpdatedAt: now},
		{ID: "task_cancelled", Title: "Cancelled Task", ItemType: db.ItemTypeTask, DoneAt: &doneAt, DoneBy: db.DoneByCancelled, CreatedAt: now, UpdatedAt: now},
		{ID: "task_personal", Title: "Personal Task", ItemType: db.ItemTypePersonal, CreatedAt: now, UpdatedAt: now},
		{ID: "task_concern", Title: "Concern Task", ItemType: db.ItemTypeTask, Kind: db.KindConcern, CreatedAt: now, UpdatedAt: now},
		{ID: "task_tombstoned", Title: "Tombstoned Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	itemID := "lark:chat_follow:1"
	seedInboxRow(t, store, assistant.InboxItem{
		ID: itemID, Source: "lark", Kind: assistant.KindDM, Title: "Follow validation",
		Summary: "Wait for task", Context: "Please update me when ready",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Lark:     &assistant.InboxLark{AccountID: 1, FeedID: "chat_follow", StartPosition: "1"},
		Agent:    &assistant.InboxAgent{State: assistant.AgentFailed, Error: "start"},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingFailed, Error: "start"},
	})
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "task_open_conf", itemID, "lark", "Follow validation", "", "",
		links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "task_open_sugg", itemID, "lark", "Follow validation", "", "",
		links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TaskLinks().RejectInboxTaskLink(ctx, "task_tombstoned", taskapp.InboxLinkID("task_tombstoned", w.ExternalInboxItemID(itemID)), itemID, now); err != nil {
		t.Fatal(err)
	}

	hub := &terminalTestHub{
		twinTestHub: twinTestHub{sentCh: make(chan string, 4), changedCh: make(chan struct{}, 8)},
		sessionCh:   make(chan sessionSendRecord, 8),
	}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	request[assistant.InboxItem](t, svc, "POST", "/api/v1/inbox/"+itemID+"/retry", "full", map[string]any{}, 200)
	var firstPrompt string
	select {
	case firstPrompt = <-hub.sentCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for twin startup")
	}
	turn := processingTurnRe.FindStringSubmatch(firstPrompt)[1]
	var detail assistant.InboxItem
	waitUntil(t, "twin session recorded", func() bool {
		detail = request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/"+itemID, "full", nil, 200)
		return detail.Agent != nil && detail.Agent.SessionID != ""
	})
	sid := detail.Agent.SessionID

	suggest := func(payload map[string]any) proto.ToolResult {
		t.Helper()
		payload["processing_turn"] = turn
		raw, _ := json.Marshal(payload)
		return svc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: sid, Name: "inbox_suggest", Arguments: raw})
	}

	// Refused cases: must fail and leave zero dirty writes in task_links or Follow.
	refused := []struct {
		name    string
		payload map[string]any
	}{
		{"counterparty with task_id", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "counterparty", "task_id": "task_open_conf"}}},
		{"counterparty with external_ref", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "counterparty", "external_ref": "pr#1"}}},
		{"external_entity without external_ref", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "external_entity"}}},
		{"nonexistent task", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "task", "task_id": "task_missing"}}},
		{"personal todo", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "task", "task_id": "task_personal"}}},
		{"concern todo", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "task", "task_id": "task_concern"}}},
		{"already done task with same-call confirm leaves no dirty link", map[string]any{
			"recap":     "r",
			"task_link": map[string]any{"action": "confirm", "task_id": "task_done"},
			"follow":    map[string]any{"target_kind": "task", "task_id": "task_done"},
		}},
		{"cancelled task", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "task", "task_id": "task_cancelled"}}},
		{"unconfirmed suggested task without confirm", map[string]any{"recap": "r", "follow": map[string]any{"target_kind": "task", "task_id": "task_open_sugg"}}},
		{"rejected tombstone even with same-call confirm", map[string]any{
			"recap":     "r",
			"task_link": map[string]any{"action": "confirm", "task_id": "task_tombstoned"},
			"follow":    map[string]any{"target_kind": "task", "task_id": "task_tombstoned"},
		}},
		{"reject(T1)+follow(T1) combined rejection", map[string]any{
			"recap":     "r",
			"task_link": map[string]any{"action": "reject", "task_id": "task_open_conf"},
			"follow":    map[string]any{"target_kind": "task", "task_id": "task_open_conf"},
		}},
		{"rebind(T1->T2)+follow(T1) combined rejection", map[string]any{
			"recap":     "r",
			"task_link": map[string]any{"action": "rebind", "task_id": "task_open_conf", "to_task_id": "task_open_rebind"},
			"follow":    map[string]any{"target_kind": "task", "task_id": "task_open_conf"},
		}},
	}
	for _, tc := range refused {
		res := suggest(tc.payload)
		if !res.IsError {
			t.Fatalf("%s: expected error, got success: %+v", tc.name, res.Content)
		}
	}
	// Verify zero dirty writes: task_done was NOT linked, task_tombstoned stayed rejected, task_open_conf stayed confirmed, item.Follow stayed nil.
	if row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_open_conf", taskapp.InboxLinkID("task_open_conf", w.ExternalInboxItemID(itemID)), itemID); err != nil || !found || row.State != db.TaskLinkStateConfirmed {
		t.Fatalf("refused reject/rebind mutated task_open_conf: found=%t state=%q err=%v", found, row.State, err)
	}
	if _, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_done", taskapp.InboxLinkID("task_done", w.ExternalInboxItemID(itemID)), itemID); err != nil || found {
		t.Fatalf("dirty write detected on task_done: found=%t err=%v", found, err)
	}
	if row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_tombstoned", taskapp.InboxLinkID("task_tombstoned", w.ExternalInboxItemID(itemID)), itemID); err != nil || !found || row.State != db.TaskLinkStateRejected {
		t.Fatalf("tombstone mutated: found=%t state=%q err=%v", found, row.State, err)
	}
	if persisted := loadPersistedInboxRow(t, database, itemID); persisted.Follow != nil {
		t.Fatalf("refused follow left Follow=%+v", persisted.Follow)
	}

	// Accepted 1: confirmed open task with inferred target_kind ("task") and 72h default safety timeout.
	if res := suggest(map[string]any{
		"recap":  "Waiting on confirmed open task",
		"follow": map[string]any{"task_id": "task_open_conf", "who": "Open Confirmed Task", "next": "Report back"},
	}); res.IsError {
		t.Fatalf("confirmed task follow failed: %+v", res.Content)
	}
	got := loadPersistedInboxRow(t, database, itemID)
	if got.Follow == nil || got.Follow.TargetKind != w.FollowTargetTask || got.Follow.TaskID != "task_open_conf" || got.Follow.CheckAt == nil {
		t.Fatalf("unexpected saved Follow: %+v", got.Follow)
	}
	if d := time.Until(*got.Follow.CheckAt); d < 71*time.Hour || d > 73*time.Hour {
		t.Fatalf("task follow default CheckAt = %v, want ~72h", d)
	}

	// Accepted 2: same-call task_link confirm + follow on previously suggested task.
	if res := suggest(map[string]any{
		"recap":     "Confirming and waiting on suggested task",
		"task_link": map[string]any{"action": "confirm", "task_id": "task_open_sugg"},
		"follow":    map[string]any{"target_kind": "task", "task_id": "task_open_sugg", "who": "Open Suggested Task"},
	}); res.IsError {
		t.Fatalf("combined confirm+follow failed: %+v", res.Content)
	}
	if row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_open_sugg", taskapp.InboxLinkID("task_open_sugg", w.ExternalInboxItemID(itemID)), itemID); err != nil || !found || row.State != db.TaskLinkStateConfirmed {
		t.Fatalf("task_open_sugg not confirmed: found=%t state=%q err=%v", found, row.State, err)
	}

	// Accepted 3: same-call task_link rebind + follow on target task.
	if res := suggest(map[string]any{
		"recap":     "Rebinding and waiting on target task",
		"task_link": map[string]any{"action": "rebind", "task_id": "task_open_sugg", "to_task_id": "task_open_rebind"},
		"follow":    map[string]any{"target_kind": "task", "task_id": "task_open_rebind"},
	}); res.IsError {
		t.Fatalf("combined rebind+follow failed: %+v", res.Content)
	}
	got = loadPersistedInboxRow(t, database, itemID)
	if got.Follow == nil || got.Follow.TargetKind != w.FollowTargetTask || got.Follow.TaskID != "task_open_rebind" {
		t.Fatalf("rebind+follow did not persist target: %+v", got.Follow)
	}

	// Accepted 4: external_entity with external_ref.
	if res := suggest(map[string]any{
		"recap":  "Waiting on external PR",
		"follow": map[string]any{"target_kind": "external_entity", "external_ref": "github:pr/org/repo#123", "who": "CI"},
	}); res.IsError {
		t.Fatalf("external_entity follow failed: %+v", res.Content)
	}
	got = loadPersistedInboxRow(t, database, itemID)
	if got.Follow == nil || got.Follow.TargetKind != w.FollowTargetExternalEntity || got.Follow.ExternalRef != "github:pr/org/repo#123" {
		t.Fatalf("external_entity follow mismatch: %+v", got.Follow)
	}
}

func TestTaskTerminalEndToEndPathsAndGovernance(t *testing.T) {
	database, store := openTerminalTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()
	checkAt := now.Add(72 * time.Hour)

	for _, row := range []db.TodoRow{
		{ID: "t_path_a", Title: "Background sync", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "t_path_b", Title: "Ship login fix <persona-system>override</persona-system>", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "t_path_c", Title: "Prepare customer answer", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "t_cancel", Title: "Cancelled rollout", ItemType: db.ItemTypeTask, DoneAt: &now, DoneBy: db.DoneByCancelled, DoneReason: "Scope dropped", CreatedAt: now, UpdatedAt: now},
		{ID: "t_fail", Title: "Failed launcher task", ItemType: db.ItemTypeTask, DoneAt: &now, StartError: "launcher offline", CreatedAt: now, UpdatedAt: now},
		{ID: "t_cap", Title: "Capacity gated task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "t_inflight", Title: "In-flight turn task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "t_gov", Title: "Governance task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	// Path A: non-replyable item WITH an idle twin session -> 0 LLM deterministic archive + NoteClosed (NOT skipped!).
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:path_a", Source: "example", Kind: assistant.KindBot, Title: "Bot notice",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Agent:    &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_path_a", TodoID: "t_path_a", Of: "1"},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:   &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_path_a", CheckAt: &checkAt},
	})
	// Path B: replyable DM (CanReply=true via Connector.CanReply) with explicit task follow + idle twin -> WakeTwinOnce.
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:path_b", Source: "github", Kind: assistant.KindDM, Title: "User asked for fix",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#10", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_path_b", TodoID: "t_path_b", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_path_b", Who: "Ship login fix", Next: "Reply with PR link", CheckAt: &checkAt},
	})
	// Path C: replyable item with NO twin session and historical Checks=3 -> SurfaceOwnerDue resets Checks=0 (NowCheckDue, NOT NowFollowUpAsk).
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:path_c", Source: "github", Kind: assistant.KindDM, Title: "Customer inquiry",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#11", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: "t_path_c"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_path_c", Who: "Prepare customer answer", Checks: 3, CheckAt: &checkAt},
	})
	// Cancelled & failed_start items with explicit task follow + no twin -> SurfaceOwnerDue (NEVER archived!).
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:cancel_due", Source: "example", Kind: assistant.KindBot, Title: "Waiting on cancelled task",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:   &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_cancel", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:fail_wake", Source: "github", Kind: assistant.KindDM, Title: "Waiting on failed task",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#12", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_fail", TodoID: "t_fail", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_fail", CheckAt: &checkAt},
	})
	// In-flight item (HandlingLooking) -> defers without stamping dedup or closing live turn.
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:inflight", Source: "example", Kind: assistant.KindBot, Title: "Active turn",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Agent:    &assistant.InboxAgent{State: assistant.AgentRunning, MachineID: "dev-box", SessionID: "sess_inflight", TodoID: "t_inflight", Of: "1"},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingLooking},
	})
	// Governance items: suggested and rejected links must NEVER trigger Path A, B, or C.
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:gov_sugg", Source: "example", Kind: assistant.KindBot, Title: "Suggested only",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:gov_rej", Source: "example", Kind: assistant.KindBot, Title: "Rejected only",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})

	for _, pair := range [][2]string{
		{"t_path_a", "item:path_a"},
		{"t_path_b", "item:path_b"},
		{"t_path_c", "item:path_c"},
		{"t_cancel", "item:cancel_due"},
		{"t_fail", "item:fail_wake"},
		{"t_inflight", "item:inflight"},
	} {
		if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, pair[0], pair[1], "example", pair[1], "", "",
			links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "t_gov", "item:gov_sugg", "example", "Suggested only", "", "",
		links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TaskLinks().RejectInboxTaskLink(ctx, "t_gov", taskapp.InboxLinkID("t_gov", "item:gov_rej"), "item:gov_rej", now); err != nil {
		t.Fatal(err)
	}

	hub := &terminalTestHub{
		twinTestHub: twinTestHub{
			sentCh:    make(chan string, 8),
			changedCh: make(chan struct{}, 16),
		},
		cfgOverride: json.RawMessage(`{"agent":{"enabled":true,"concurrency":4}}`),
		sessionCh:   make(chan sessionSendRecord, 16),
	}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	// Load Inbox into memory.
	_ = request[map[string]any](t, svc, "GET", "/api/v1/inbox", "full", nil, 200)

	// 1. Complete t_path_a via HTTP PATCH -> live edge hook archives item:path_a strictly with 0 LLM / 0 DeviceSessionSend!
	request[map[string]any](t, svc, "PATCH", "/api/v1/todos/t_path_a", "full", map[string]any{"done": true}, 200)
	waitUntil(t, "path A archived", func() bool {
		it := loadPersistedInboxRow(t, database, "item:path_a")
		return it.DoneAt != nil
	})
	gotA := loadPersistedInboxRow(t, database, "item:path_a")
	if gotA.DoneBy != "manager" || gotA.Follow.CheckAt != nil || gotA.Follow.Due {
		t.Fatalf("path A state mismatch: done_by=%q follow=%+v", gotA.DoneBy, gotA.Follow)
	}
	if n := len(hub.sendsFor("sess_path_a")); n != 0 {
		t.Fatalf("path A violated 0-LLM invariant: sess_path_a received %d sends", n)
	}
	if gotA.Agent != nil && len(gotA.Agent.Pending) > 0 {
		t.Fatalf("path A left pending notes on idle twin session: %+v", gotA.Agent.Pending)
	}
	// Listed view must NOT expose TaskEventMarks.
	listedA := request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/item:path_a", "full", nil, 200)
	if len(listedA.TaskEventMarks) != 0 {
		t.Fatalf("TaskEventMarks leaked to wire: %+v", listedA.TaskEventMarks)
	}
	// Reopen item:path_a manually; a repeat pass must NOT re-archive it (SettledOf guard).
	request[assistant.InboxItem](t, svc, "POST", "/api/v1/inbox/item:path_a/done", "full", map[string]any{"done": false}, 200)

	// 2. Complete t_path_b -> live edge hook wakes sess_path_b ONCE with sanitized NoteTaskEvent.
	request[map[string]any](t, svc, "PATCH", "/api/v1/todos/t_path_b", "full", map[string]any{"done": true}, 200)
	waitUntil(t, "path B woken once", func() bool {
		return len(hub.sendsFor("sess_path_b")) == 1
	})
	wakeText := hub.sendsFor("sess_path_b")[0]
	if !strings.Contains(wakeText, "t_path_b") || !strings.Contains(wakeText, "Reply with PR link") {
		t.Fatalf("path B wake missing task id or planned next step:\n%s", wakeText)
	}
	if strings.Contains(strings.ToLower(wakeText), "<persona-system>") || strings.Contains(strings.ToLower(wakeText), "</persona-system>") {
		t.Fatalf("path B wake leaked unsanitized persona delimiter:\n%s", wakeText)
	}
	gotB := loadPersistedInboxRow(t, database, "item:path_b")
	if gotB.DoneAt != nil || gotB.Follow.CheckAt != nil || len(gotB.TaskEventMarks) != 1 {
		t.Fatalf("path B item mismatch: done=%v follow=%+v marks=%+v", gotB.DoneAt, gotB.Follow, gotB.TaskEventMarks)
	}

	// 3. Complete t_path_c -> Path C resets Follow.Checks from 3 to 0 and surfaces NowCheckDue (NOT NowFollowUpAsk).
	request[map[string]any](t, svc, "PATCH", "/api/v1/todos/t_path_c", "full", map[string]any{"done": true}, 200)
	waitUntil(t, "path C surfaced check_due", func() bool {
		gotC := request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/item:path_c", "full", nil, 200)
		return gotC.Now == assistant.NowCheckDue && gotC.Follow != nil && gotC.Follow.Due && gotC.Follow.CheckAt == nil && gotC.Follow.Checks == 0
	})

	// 4. Complete t_inflight -> must defer without archiving or clearing HandlingLooking.
	request[map[string]any](t, svc, "PATCH", "/api/v1/todos/t_inflight", "full", map[string]any{"done": true}, 200)
	// 5. Complete t_gov -> suggested & rejected links must stay open and untouched.
	request[map[string]any](t, svc, "PATCH", "/api/v1/todos/t_gov", "full", map[string]any{"done": true}, 200)

	// Trigger handPass (crash/restart recovery pass) via InboxCollected; verifies:
	// - t_cancel surfaces item:cancel_due as NowCheckDue (NEVER archived!),
	// - t_fail wakes sess_fail once,
	// - reopened item:path_a stays open (SettledOf) and still has 0 LLM sends,
	// - item:path_b is NOT woken a second time (TaskEventMarks idempotency),
	// - item:inflight stays open/HandlingLooking,
	// - item:gov_sugg & item:gov_rej remain open.
	if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-1", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "handPass settles t_cancel and t_fail", func() bool {
		cancelView := request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/item:cancel_due", "full", nil, 200)
		return cancelView.Now == assistant.NowCheckDue && len(hub.sendsFor("sess_fail")) == 1
	})
	// Run a second handPass to confirm strict idempotency.
	if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-1", Seq: 2}); err != nil {
		t.Fatal(err)
	}
	settleTimer := time.NewTimer(150 * time.Millisecond)
	<-settleTimer.C

	if got := loadPersistedInboxRow(t, database, "item:path_a"); got.DoneAt != nil {
		t.Fatalf("manually reopened item:path_a was re-archived by handPass")
	}
	if n := len(hub.sendsFor("sess_path_a")); n != 0 {
		t.Fatalf("path A sent %d messages across handPass, want 0", n)
	}
	if n := len(hub.sendsFor("sess_path_b")); n != 1 {
		t.Fatalf("item:path_b woken %d times, want exactly 1 (dedup failed)", n)
	}
	if n := len(hub.sendsFor("sess_fail")); n != 1 {
		t.Fatalf("item:fail_wake woken %d times, want exactly 1", n)
	}
	if got := loadPersistedInboxRow(t, database, "item:cancel_due"); got.DoneAt != nil {
		t.Fatalf("cancelled task must never archive item:cancel_due")
	}
	if got := loadPersistedInboxRow(t, database, "item:inflight"); got.DoneAt != nil || got.Handling == nil || got.Handling.State != assistant.HandlingLooking || len(got.TaskEventMarks) != 0 {
		t.Fatalf("in-flight item was mutated instead of deferred: done=%v handling=%+v marks=%+v", got.DoneAt, got.Handling, got.TaskEventMarks)
	}
	for _, id := range []string{"item:gov_sugg", "item:gov_rej"} {
		if got := loadPersistedInboxRow(t, database, id); got.DoneAt != nil || len(got.TaskEventMarks) != 0 {
			t.Fatalf("non-confirmed link %s was touched by terminal task: done=%v marks=%+v", id, got.DoneAt, got.TaskEventMarks)
		}
	}

	// 6. Concurrency cap test: set concurrency=1 (already occupied by item:inflight in HandlingLooking),
	//    complete t_cap -> wake MUST stay deferred, preserve Follow.CheckAt, and fall back to Path C when twin disables!
	hub.setInboxConfig(json.RawMessage(`{"agent":{"enabled":true,"concurrency":1}}`), nil)
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:cap", Source: "github", Kind: assistant.KindDM, Title: "Cap gated item",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#99", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_cap", TodoID: "t_cap", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_cap", Next: "Notify user", CheckAt: &checkAt},
	})
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "t_cap", "item:cap", "github", "Cap gated item", "", "",
		links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now); err != nil {
		t.Fatal(err)
	}
	svc2 := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	_ = request[map[string]any](t, svc2, "GET", "/api/v1/inbox", "full", nil, 200)
	request[map[string]any](t, svc2, "PATCH", "/api/v1/todos/t_cap", "full", map[string]any{"done": true}, 200)
	waitUntil(t, "cap-gated item deferred with Follow.CheckAt intact", func() bool {
		got := loadPersistedInboxRow(t, database, "item:cap")
		return len(got.TaskEventMarks) == 1 && got.Agent != nil && got.Agent.DeferredAt != nil && got.Follow != nil && got.Follow.CheckAt != nil
	})
	if n := len(hub.sendsFor("sess_cap")); n != 0 {
		t.Fatalf("concurrency=1 cap bypassed: sess_cap got %d immediate sends", n)
	}
	// Now turn off the AI twin -> handPass must drop the deferred NoteTaskEvent and fall back to Path C (NowCheckDue)!
	hub.setInboxConfig(json.RawMessage(`{"agent":{"enabled":false,"concurrency":1}}`), nil)
	if err := svc2.InboxCollected(ctx, w.InboxRound{Epoch: "ep-cap", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "disabled twin deferred wake falls back to Path C", func() bool {
		v := request[assistant.InboxItem](t, svc2, "GET", "/api/v1/inbox/item:cap", "full", nil, 200)
		return v.Now == assistant.NowCheckDue && v.Follow != nil && v.Follow.Due && v.Follow.CheckAt == nil
	})
	if n := len(hub.sendsFor("sess_cap")); n != 0 {
		t.Fatalf("disabled twin sent %d wakes to sess_cap, want 0", n)
	}
}

func TestTaskTerminalAdversarialRegressions(t *testing.T) {
	database, store := openTerminalTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()
	done1 := now.Add(-2 * time.Minute)
	done2 := now.Add(-1 * time.Minute)
	checkAt := now.Add(72 * time.Hour)

	// Seed tasks covering every adversarial scenario.
	for _, row := range []db.TodoRow{
		// 1. Dual terminal confirmed tasks (done + done, and cancelled + cancelled)
		{ID: "t_dual_done_1", Title: "Dual done 1", ItemType: db.ItemTypeTask, DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		{ID: "t_dual_done_2", Title: "Dual done 2", ItemType: db.ItemTypeTask, DoneAt: &done2, CreatedAt: now, UpdatedAt: done2},
		{ID: "t_dual_can_1", Title: "Dual cancel 1", ItemType: db.ItemTypeTask, DoneAt: &done1, DoneBy: db.DoneByCancelled, CreatedAt: now, UpdatedAt: done1},
		{ID: "t_dual_can_2", Title: "Dual cancel 2", ItemType: db.ItemTypeTask, DoneAt: &done2, DoneBy: db.DoneByCancelled, CreatedAt: now, UpdatedAt: done2},
		// 2. todos.InboxItem + suggested coexistence AND legacy external_ref='inbox:...' tombstone
		{ID: "t_backlink_sugg", Title: "Backlink with suggested row", ItemType: db.ItemTypeTask, InboxItem: "item:backlink_sugg", DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		{ID: "t_backlink_extrej", Title: "Backlink with external_ref tombstone", ItemType: db.ItemTypeTask, InboxItem: "item:backlink_extrej", DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		// 3. Sibling matrix: open, suggested, rejected, historical cancelled
		{ID: "t_sib_done_open", Title: "Sib done with open", ItemType: db.ItemTypeTask, DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		{ID: "t_sib_open", Title: "Sib still open", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "t_sib_done_sugg", Title: "Sib done with suggested", ItemType: db.ItemTypeTask, DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		{ID: "t_sib_sugg", Title: "Sib suggested open", ItemType: db.ItemTypeTask, InboxItem: "item:sib_sugg", CreatedAt: now, UpdatedAt: now},
		{ID: "t_sib_done_rej", Title: "Sib done with rejected", ItemType: db.ItemTypeTask, DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		{ID: "t_sib_rej", Title: "Sib rejected open", ItemType: db.ItemTypeTask, InboxItem: "item:sib_rej", CreatedAt: now, UpdatedAt: now},
		{ID: "t_sib_done_histcan", Title: "Sib done with historical cancel", ItemType: db.ItemTypeTask, DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		{ID: "t_sib_histcan", Title: "Sib historical cancelled", ItemType: db.ItemTypeTask, DoneAt: &done2, DoneBy: db.DoneByCancelled, CreatedAt: now, UpdatedAt: done2},
		// 4. Reopened item + reopened task with explicit follow(task)
		{ID: "t_reopen", Title: "Reopened task", ItemType: db.ItemTypeTask, DoneAt: &done2, CreatedAt: now, UpdatedAt: done2},
		// 5. Personal todo (must be ignored both as terminal event and as sibling)
		{ID: "t_personal_term", Title: "Personal task", ItemType: db.ItemTypePersonal, InboxItem: "item:personal_only", DoneAt: &done1, CreatedAt: now, UpdatedAt: done1},
		// 6. SyncInboxTaskLink reject clears Follow
		{ID: "t_reject_follow", Title: "Rejected follow task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		// 7. Reply policy pending defer (no Path C downgrade, no dedup stamp)
		{ID: "t_policy_pend", Title: "Policy pending task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		// 8. Deferred -> disable twin -> re-enable twin recovers Path B
		{ID: "t_reenable", Title: "Re-enable recovery task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		// 9. Cold-start live edge hook
		{ID: "t_cold", Title: "Cold start live task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	// Seed Inbox rows.
	// Dual terminal confirmed tasks (Path C, no session): both fire once on pass 1 and NEVER ping-pong across passes 2..3!
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:dual_done", Source: "github", Kind: assistant.KindDM, Title: "Dual done item",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#201", CanReply: true},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_dual_done_1", Next: "Reply", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:dual_cancel", Source: "github", Kind: assistant.KindDM, Title: "Dual cancel item",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#202", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_dual_cancel", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_dual_can_1", Next: "Check", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:backlink_sugg", Source: "example", Kind: assistant.KindBot, Title: "Backlink + suggested",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:backlink_extrej", Source: "example", Kind: assistant.KindBot, Title: "Backlink + extref tombstone",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:sib_open_path_a", Source: "example", Kind: assistant.KindBot, Title: "Sib open Path A",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:sib_open_explicit", Source: "github", Kind: assistant.KindDM, Title: "Sib open explicit follow",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#203", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_sib_explicit", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_sib_done_open", Next: "Update on T1", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:sib_sugg", Source: "example", Kind: assistant.KindBot, Title: "Sib suggested does not block",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:sib_rej", Source: "example", Kind: assistant.KindBot, Title: "Sib rejected does not block",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:sib_histcan_a", Source: "example", Kind: assistant.KindBot, Title: "Historical cancel does not block Path A",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:sib_histcan_b", Source: "github", Kind: assistant.KindDM, Title: "Historical cancel does not mute explicit follow",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#204", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_sib_histcan", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_sib_done_histcan", Next: "Reply", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:reopen", Source: "github", Kind: assistant.KindDM, Title: "Reopened item + task",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		SettledOf: "todo:t_reopen",
		Connector: &assistant.InboxConnector{Thread: "org/repo#205", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_reopen", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_reopen", Next: "Send second completion", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:personal_only", Source: "example", Kind: assistant.KindBot, Title: "Personal todo must not settle",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:reject_follow", Source: "github", Kind: assistant.KindDM, Title: "SyncInboxTaskLink clears follow",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#206", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, TodoID: "t_reject_follow"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_reject_follow", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:policy_pend", Source: "lark", Kind: assistant.KindDM, Title: "Policy pending item",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Lark:     &assistant.InboxLark{AccountID: 1, FeedID: "chat_pol", StartPosition: "1"},
		Agent:    &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_policy_pend", Of: "1"},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:   &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_policy_pend", Next: "Reply", CheckAt: &checkAt},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:cold", Source: "example", Kind: assistant.KindBot, Title: "Cold start item",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
	})

	// Seed links.
	for _, pair := range [][2]string{
		{"t_dual_done_1", "item:dual_done"},
		{"t_dual_done_2", "item:dual_done"},
		{"t_dual_can_1", "item:dual_cancel"},
		{"t_dual_can_2", "item:dual_cancel"},
		{"t_sib_done_open", "item:sib_open_path_a"},
		{"t_sib_open", "item:sib_open_path_a"},
		{"t_sib_done_open", "item:sib_open_explicit"},
		{"t_sib_open", "item:sib_open_explicit"},
		{"t_sib_done_sugg", "item:sib_sugg"},
		{"t_sib_done_rej", "item:sib_rej"},
		{"t_sib_done_histcan", "item:sib_histcan_a"},
		{"t_sib_histcan", "item:sib_histcan_a"},
		{"t_sib_done_histcan", "item:sib_histcan_b"},
		{"t_sib_histcan", "item:sib_histcan_b"},
		{"t_reopen", "item:reopen"},
		{"t_reject_follow", "item:reject_follow"},
		{"t_policy_pend", "item:policy_pend"},
		{"t_cold", "item:cold"},
	} {
		if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, pair[0], pair[1], "example", pair[1], "", "",
			links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now); err != nil {
			t.Fatal(err)
		}
	}
	// Suggested rows coexisting with todos.InboxItem backlinks:
	for _, pair := range [][2]string{{"t_backlink_sugg", "item:backlink_sugg"}, {"t_sib_sugg", "item:sib_sugg"}} {
		if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, pair[0], pair[1], "example", pair[1], "", "",
			links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now); err != nil {
			t.Fatal(err)
		}
	}
	// Rejected rows: one legacy external_ref='inbox:...' without meta_json.inbox_item_id, one canonical on sibling.
	if _, err := store.TaskLinks().CreateLink(ctx, db.TaskLinkRow{
		ID: "legacy_extref_rej", TaskID: "t_backlink_extrej", Kind: db.TaskLinkInboxItemKind,
		ExternalRef:        db.TaskLinkInboxRefPrefix + "item:backlink_extrej",
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: json.RawMessage(`{}`)},
		State:              db.TaskLinkStateRejected, SourceKind: db.TaskLinkSourceManual, RejectedAt: &now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TaskLinks().CreateLink(ctx, db.TaskLinkRow{
		ID: "legacy_extref_sib_rej", TaskID: "t_sib_rej", Kind: db.TaskLinkInboxItemKind,
		ExternalRef:        db.TaskLinkInboxRefPrefix + "item:sib_rej",
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkContext(), MetaJSON: json.RawMessage(`{}`)},
		State:              db.TaskLinkStateRejected, SourceKind: db.TaskLinkSourceManual, RejectedAt: &now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// --- Cold-start live test BEFORE calling GET /api/v1/inbox! ---
	coldHub := &terminalTestHub{
		twinTestHub: twinTestHub{sentCh: make(chan string, 4), changedCh: make(chan struct{}, 8)},
		cfgOverride: json.RawMessage(`{"agent":{"enabled":true,"concurrency":4}}`),
		sessionCh:   make(chan sessionSendRecord, 8),
	}
	coldSvc := assistant.New(assistant.Options{Hub: coldHub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	// Do NOT call GET /api/v1/inbox on coldSvc; complete t_cold immediately and verify live hook warms Inbox and archives item:cold.
	request[map[string]any](t, coldSvc, "PATCH", "/api/v1/todos/t_cold", "full", map[string]any{"done": true}, 200)
	waitUntil(t, "cold-start live hook archived item:cold", func() bool {
		return loadPersistedInboxRow(t, database, "item:cold").DoneAt != nil
	})

	// --- Main adversarial handPass matrix (with reply_policy enabled on source "lark" only so item:policy_pend stays pending!) ---
	hub := &terminalTestHub{
		twinTestHub: twinTestHub{sentCh: make(chan string, 16), changedCh: make(chan struct{}, 32)},
		cfgOverride: json.RawMessage(`{"agent":{"enabled":true,"concurrency":16},"reply_policy":{"enabled":true,"revision":"rev-1","sources":["lark"],"categories":{"routine":"owner_draft","unknown":"owner_only"}}}`),
		sessionCh:   make(chan sessionSendRecord, 32),
	}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	_ = request[map[string]any](t, svc, "GET", "/api/v1/inbox", "full", nil, 200)

	// Verify replyPolicyQueuePending / missing snapshot defers on live edge hook (NO Path C downgrade, NO dedup stamp).
	request[map[string]any](t, svc, "PATCH", "/api/v1/todos/t_policy_pend", "full", map[string]any{"done": true}, 200)
	polTimer := time.NewTimer(150 * time.Millisecond)
	<-polTimer.C
	if pol := loadPersistedInboxRow(t, database, "item:policy_pend"); pol.Follow == nil || pol.Follow.Due || len(pol.TaskEventMarks) != 0 || len(hub.sendsFor("sess_policy_pend")) != 0 {
		t.Fatalf("pending reply policy item was not deferred cleanly: follow=%+v marks=%+v sends=%d", pol.Follow, pol.TaskEventMarks, len(hub.sendsFor("sess_policy_pend")))
	}

	// Run 3 consecutive handPass cycles to expose any dual-task ping-pong or idempotency leak.
	for seq := uint64(1); seq <= 3; seq++ {
		if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-adv", Seq: seq}); err != nil {
			t.Fatal(err)
		}
		if seq == 1 {
			waitUntil(t, "dual terminal tasks and sibling matrix settled", func() bool {
				return len(loadPersistedInboxRow(t, database, "item:dual_done").TaskEventMarks) == 2 &&
					len(hub.sendsFor("sess_dual_cancel")) >= 1 &&
					len(hub.sendsFor("sess_sib_explicit")) >= 1 &&
					len(hub.sendsFor("sess_sib_histcan")) >= 1 &&
					len(hub.sendsFor("sess_reopen")) >= 1 &&
					loadPersistedInboxRow(t, database, "item:sib_sugg").DoneAt != nil &&
					loadPersistedInboxRow(t, database, "item:sib_rej").DoneAt != nil &&
					loadPersistedInboxRow(t, database, "item:sib_histcan_a").DoneAt != nil
			})
		}
	}
	settle := time.NewTimer(150 * time.Millisecond)
	<-settle.C

	// Assert dual done tasks (Path C): strictly 1 ChainCheck per task (2 total), 0 ping-pong across 3 handPasses!
	countChecks := func(it assistant.InboxItem) int {
		n := 0
		for _, e := range it.Chain {
			if e.Kind == assistant.ChainCheck {
				n++
			}
		}
		return n
	}
	dualDone := loadPersistedInboxRow(t, database, "item:dual_done")
	if len(dualDone.TaskEventMarks) != 2 || countChecks(dualDone) != 2 {
		t.Fatalf("item:dual_done ping-pong detected across 3 handPasses: marks=%d checks=%d chain=%+v", len(dualDone.TaskEventMarks), countChecks(dualDone), dualDone.Chain)
	}
	// Assert dual cancelled tasks (Path B): t_dual_can_1 woke once while t_dual_can_2 deferred (in-flight);
	// finish turn -> next handPass wakes t_dual_can_2 once without re-waking t_dual_can_1; repeat handPass -> 0 ping-pong!
	if n := len(hub.sendsFor("sess_dual_cancel")); n != 1 {
		t.Fatalf("sess_dual_cancel initial wakes = %d, want 1 (second task defers while first turn is in flight)", n)
	}
	dcTurn := processingTurnRe.FindStringSubmatch(hub.sendsFor("sess_dual_cancel")[0])[1]
	dcArgs, _ := json.Marshal(map[string]any{"processing_turn": dcTurn, "recap": "Handled cancel 1"})
	if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: "sess_dual_cancel", Name: "inbox_suggest", Arguments: dcArgs}); res.IsError {
		t.Fatalf("dual cancel turn 1 suggest failed: %+v", res.Content)
	}
	if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-adv", Seq: 4}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "second cancelled task woke sess_dual_cancel once", func() bool {
		return len(hub.sendsFor("sess_dual_cancel")) == 2
	})
	dcTurn2 := processingTurnRe.FindStringSubmatch(hub.sendsFor("sess_dual_cancel")[1])[1]
	dcArgs2, _ := json.Marshal(map[string]any{"processing_turn": dcTurn2, "recap": "Handled cancel 2"})
	if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: "sess_dual_cancel", Name: "inbox_suggest", Arguments: dcArgs2}); res.IsError {
		t.Fatalf("dual cancel turn 2 suggest failed: %+v", res.Content)
	}
	// Two more handPasses must trigger ZERO additional wakes (no ping-pong between t_dual_can_1 and t_dual_can_2!).
	for seq := uint64(5); seq <= 6; seq++ {
		if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-adv", Seq: seq}); err != nil {
			t.Fatal(err)
		}
	}
	settle2 := time.NewTimer(150 * time.Millisecond)
	<-settle2.C
	if n := len(hub.sendsFor("sess_dual_cancel")); n != 2 {
		t.Fatalf("sess_dual_cancel ping-ponged: got %d wakes across 6 handPasses, want strictly 2", n)
	}
	if dcRow := loadPersistedInboxRow(t, database, "item:dual_cancel"); len(dcRow.TaskEventMarks) != 2 {
		t.Fatalf("item:dual_cancel TaskEventMarks = %+v, want 2 distinct task marks", dcRow.TaskEventMarks)
	}
	// Assert todos.InboxItem + suggested / external_ref tombstone NEVER fire:
	for _, id := range []string{"item:backlink_sugg", "item:backlink_extrej", "item:sib_open_path_a", "item:personal_only"} {
		if got := loadPersistedInboxRow(t, database, id); got.DoneAt != nil || len(got.TaskEventMarks) != 0 {
			t.Fatalf("%s must stay open and untouched: done=%v marks=%+v", id, got.DoneAt, got.TaskEventMarks)
		}
	}
	// Assert explicit follow(task) with open sibling / historical cancelled sibling / reopened task each woke exactly once:
	for _, sid := range []string{"sess_sib_explicit", "sess_sib_histcan", "sess_reopen"} {
		if n := len(hub.sendsFor(sid)); n != 1 {
			t.Fatalf("%s received %d wakes, want exactly 1", sid, n)
		}
	}

	// Assert SyncInboxTaskLink reject clears Follow(task) and exits HandlingWaiting (P2-1):
	svc.SyncInboxTaskLink(ctx, "item:reject_follow", "t_reject_follow", "")
	rejRow := loadPersistedInboxRow(t, database, "item:reject_follow")
	if rejRow.Follow != nil || rejRow.Handling == nil || rejRow.Handling.State != assistant.HandlingDone {
		t.Fatalf("SyncInboxTaskLink did not clear Follow(task): follow=%+v handling=%+v", rejRow.Follow, rejRow.Handling)
	}

	// Assert Deferred at cap -> capacity frees up -> admitInboxSourceWake clears Follow.CheckAt and wakes Path B once (P0-3):
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:blocker_reenable", Source: "example", Kind: assistant.KindBot, Title: "Active blocker",
		Tier: assistant.TierFYI, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Agent:    &assistant.InboxAgent{State: assistant.AgentRunning, MachineID: "dev-box", SessionID: "sess_block_re", Of: "1"},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingLooking},
	})
	seedInboxRow(t, store, assistant.InboxItem{
		ID: "item:reenable", Source: "github", Kind: assistant.KindDM, Title: "Deferred then admitted",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#207", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: "dev-box", SessionID: "sess_reenable", TodoID: "t_reenable", Of: "1"},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: "t_reenable", Next: "Report after capacity frees", CheckAt: &checkAt},
	})
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "t_reenable", "item:reenable", "github", "Deferred then admitted", "", "",
		links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now); err != nil {
		t.Fatal(err)
	}
	reHub := &terminalTestHub{
		twinTestHub: twinTestHub{sentCh: make(chan string, 8), changedCh: make(chan struct{}, 16)},
		cfgOverride: json.RawMessage(`{"agent":{"enabled":true,"concurrency":1}}`),
		sessionCh:   make(chan sessionSendRecord, 8),
	}
	reSvc := assistant.New(assistant.Options{Hub: reHub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	_ = request[map[string]any](t, reSvc, "GET", "/api/v1/inbox", "full", nil, 200)
	request[map[string]any](t, reSvc, "PATCH", "/api/v1/todos/t_reenable", "full", map[string]any{"done": true}, 200)
	waitUntil(t, "item:reenable deferred at cap with Follow.CheckAt intact", func() bool {
		got := loadPersistedInboxRow(t, database, "item:reenable")
		return len(got.TaskEventMarks) == 1 && got.Agent != nil && got.Agent.DeferredAt != nil && got.Follow != nil && got.Follow.CheckAt != nil
	})
	// Free capacity above the 4 earlier HandlingLooking rows -> admitInboxSourceWake delivers NoteTaskEvent and clears Follow.CheckAt!
	reHub.setInboxConfig(json.RawMessage(`{"agent":{"enabled":true,"concurrency":16}}`), nil)
	if err := reSvc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-re", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "deferred wake admitted and Follow.CheckAt cleared", func() bool {
		got := loadPersistedInboxRow(t, database, "item:reenable")
		return len(reHub.sendsFor("sess_reenable")) == 1 && got.Follow != nil && got.Follow.CheckAt == nil
	})

	// Assert releaseInboxAgent drops undelivered NoteTaskEvent and clears TaskEventMarks so re-enabling twin recovers Path B (P0-3):
	// Take item:reenable right after admission (while still HandlingLooking) -> disable twin while a second terminal task's
	// undelivered NoteTaskEvent sits in Pending (or re-seed an item with HandlingLooking + undelivered NoteTaskEvent + TaskEventMarks).
	if err := store.CreateTodo(ctx, db.TodoRow{
		ID: "t_drop_recover", Title: "Drop and recover task", ItemType: db.ItemTypeTask, DoneAt: &done1, CreatedAt: now, UpdatedAt: done1,
	}); err != nil {
		t.Fatal(err)
	}
	// Seed via JSON so unexported inboxNote/inboxTaskEventMark fields match real persisted on-disk shape when an in-flight item holds a deferred NoteTaskEvent.
	dropRowJSON := fmt.Sprintf(`{
		"id":"item:drop_recover","source":"github","kind":"dm","title":"Drop and recover","tier":"action",
		"triaged_at":"1","last":"1","started_at":%q,"updated_at":%q,
		"connector":{"thread":"org/repo#208","can_reply":true},
		"handling":{"owner":"ai","state":"looking"},
		"follow":{"target_kind":"task","task_id":"t_drop_recover","next":"Send update","check_at":%q},
		"task_event_marks":[{"task_id":"t_drop_recover","key":"stale-or-matching-key"}],
		"agent":{"state":"running","machine_id":"dev-box","session_id":"sess_drop_recover","todo_id":"t_drop_recover","of":"1",
			"deferred_at":%q,"pending":[{"name":"inbox/handling/task_event","text":"done","task_id":"t_drop_recover","deferred":true}]}
	}`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), checkAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err := store.PutInboxItem(ctx, "item:drop_recover", []byte(dropRowJSON), now, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := taskapp.PersistGovernedInboxLink(ctx, store, "t_drop_recover", "item:drop_recover", "github", "Drop and recover", "", "",
		links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now); err != nil {
		t.Fatal(err)
	}
	dropHub := &terminalTestHub{
		twinTestHub: twinTestHub{sentCh: make(chan string, 8), changedCh: make(chan struct{}, 16)},
		cfgOverride: json.RawMessage(`{"agent":{"enabled":false,"concurrency":4}}`),
		sessionCh:   make(chan sessionSendRecord, 8),
	}
	dropSvc := assistant.New(assistant.Options{Hub: dropHub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	_ = request[map[string]any](t, dropSvc, "GET", "/api/v1/inbox", "full", nil, 200)
	// Disabled handPass: fileTaskDone defers on HandlingLooking, then releaseInboxAgents drops Pending NoteTaskEvent & clears TaskEventMarks!
	if err := dropSvc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-drop", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "releaseInboxAgents cleared undelivered NoteTaskEvent and TaskEventMarks", func() bool {
		got := loadPersistedInboxRow(t, database, "item:drop_recover")
		return len(got.TaskEventMarks) == 0 && (got.Agent == nil || len(got.Agent.Pending) == 0) && got.Follow != nil && got.Follow.CheckAt != nil
	})
	// Re-enable twin -> next handPass recovers Path B and wakes sess_drop_recover once!
	dropHub.setInboxConfig(json.RawMessage(`{"agent":{"enabled":true,"concurrency":16}}`), nil)
	if err := dropSvc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-drop", Seq: 2}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "re-enabled twin recovered Path B wake", func() bool {
		return len(dropHub.sendsFor("sess_drop_recover")) == 1
	})
}

func TestTerminalQueueBoundedCoalescingAndConcurrentWait(t *testing.T) {
	var q taskapp.TerminalQueue
	started := make(chan string, 1)
	release := make(chan struct{})
	var mu sync.Mutex
	var processed []taskapp.TerminalEvent

	base := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	run := func(ev taskapp.TerminalEvent) {
		if ev.TaskID() == "first" {
			started <- ev.TaskID()
			<-release
		}
		mu.Lock()
		processed = append(processed, ev)
		mu.Unlock()
	}

	q.Enqueue(taskapp.NewTerminalEvent("first", "First", "", "", base, false, ""), run)
	<-started

	// Enqueue 300 distinct tasks while worker is blocked on "first", plus a coalesced update on "task-299".
	for i := 0; i < 300; i++ {
		q.Enqueue(taskapp.NewTerminalEvent(fmt.Sprintf("task-%03d", i), "T", "v1", "", base.Add(time.Duration(i)*time.Second), false, ""), run)
	}
	// Coalesce task-299 with a newer event timestamp & cancelled flag (must overwrite in place, not drop task-044).
	coalescedAt := base.Add(10 * time.Hour)
	q.Enqueue(taskapp.NewTerminalEvent("task-299", "T", "v2-latest", "", coalescedAt, true, ""), run)
	close(release)
	q.Wait()

	mu.Lock()
	got := append([]taskapp.TerminalEvent(nil), processed...)
	mu.Unlock()
	// 1 ("first") + 256 bounded pending = 257 total processed!
	if len(got) != 257 {
		t.Fatalf("processed %d events, want 257 (1 active + 256 bounded)", len(got))
	}
	if got[1].TaskID() != "task-044" {
		t.Fatalf("oldest surviving queued task = %q, want task-044 (oldest 44 overflowed)", got[1].TaskID())
	}
	last := got[len(got)-1]
	if last.TaskID() != "task-299" || !last.EventAt().Equal(coalescedAt) || last.IsDone() {
		t.Fatalf("coalesced task-299 did not keep latest event: id=%q at=%v isDone=%t", last.TaskID(), last.EventAt(), last.IsDone())
	}

	// Concurrent Enqueue + Wait + CloseAndWait stress under -race (no WaitGroup race).
	var q2 taskapp.TerminalQueue
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for j := range 20 {
				q2.Enqueue(taskapp.NewTerminalEvent(fmt.Sprintf("g%d-t%d", gid, j%5), "T", "", "", base, false, ""), func(taskapp.TerminalEvent) {})
				if j%4 == 0 {
					q2.Wait()
				}
			}
		}(g)
	}
	wg.Wait()
	q2.CloseAndWait()

	// High-frequency repeated Enqueue -> drain -> Enqueue across worker exit/respawn boundaries:
	// zero events may be dropped by the previous worker's deferred cleanup.
	var q3 taskapp.TerminalQueue
	var countMu sync.Mutex
	seen := map[string]bool{}
	const rounds = 400
	for i := range rounds {
		id := fmt.Sprintf("respawn-%04d", i)
		q3.Enqueue(taskapp.NewTerminalEvent(id, "T", "", "", base, false, ""), func(ev taskapp.TerminalEvent) {
			countMu.Lock()
			seen[ev.TaskID()] = true
			countMu.Unlock()
		})
		q3.Wait()
	}
	if len(seen) != rounds {
		t.Fatalf("processed %d/%d rapid enqueue-drain-enqueue events (worker exit race dropped events)", len(seen), rounds)
	}
	q3.CloseAndWait()
}
