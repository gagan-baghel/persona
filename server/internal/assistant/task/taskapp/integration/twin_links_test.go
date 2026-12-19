package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTwinTaskLinkInputValidation(t *testing.T) {
	valid := []struct {
		in         w.TwinTaskLinkInput
		wantAction w.TwinTaskLinkAction
	}{
		{w.TwinTaskLinkInput{Action: "confirm", TaskID: "todo_a"}, w.TwinTaskLinkConfirm},
		{w.TwinTaskLinkInput{Action: " REJECT ", TaskID: "todo_a"}, w.TwinTaskLinkReject},
		{w.TwinTaskLinkInput{Action: "unlink", TaskID: "todo_a"}, w.TwinTaskLinkReject},
		{w.TwinTaskLinkInput{Action: "rebind", TaskID: "todo_a", ToTaskID: "todo_b"}, w.TwinTaskLinkRebind},
		{w.TwinTaskLinkInput{Action: "rebind", ToTaskID: "todo_b"}, w.TwinTaskLinkRebind},
	}
	for _, tc := range valid {
		in := tc.in
		if err := taskapp.ValidateTwinTaskLink(&in); err != nil {
			t.Fatalf("ValidateTwinTaskLink(%+v) unexpected error: %v", tc.in, err)
		}
		if in.Action != tc.wantAction {
			t.Fatalf("ValidateTwinTaskLink(%+v) normalized action = %q, want %q", tc.in, in.Action, tc.wantAction)
		}
	}
	invalid := []w.TwinTaskLinkInput{
		{},
		{Action: "delete", TaskID: "todo_a"},
		{Action: "confirm"},
		{Action: "confirm", TaskID: "todo_a", ToTaskID: "todo_b"},
		{Action: "reject"},
		{Action: "reject", TaskID: "todo_a", ToTaskID: "todo_b"},
		{Action: "rebind", TaskID: "todo_a"},
		{Action: "rebind", TaskID: "todo_a", ToTaskID: "todo_a"},
		{Action: "confirm", TaskID: "bad\nid"},
		{Action: "rebind", ToTaskID: "bad\x00id"},
	}
	for _, in := range invalid {
		copyIn := in
		if err := taskapp.ValidateTwinTaskLink(&copyIn); err == nil {
			t.Fatalf("ValidateTwinTaskLink(%+v) succeeded, want error", in)
		}
	}
}

func TestBuildSuggestedInboxTasksFilteringAndOrdering(t *testing.T) {
	now := time.Now().UTC()
	rows := []db.InboxTodoLink{
		{InboxItem: "item-1", Todo: "task_b", LinkID: "l_b_low", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceLow},
		{InboxItem: "item-1", Todo: "task_b", LinkID: "l_b_high", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh},
		{InboxItem: "item-1", Todo: "task_a", LinkID: "l_a_med", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceMedium},
		{InboxItem: "item-1", Todo: "task_rej", LinkID: "l_rej", State: db.TaskLinkStateRejected, SourceKind: db.TaskLinkSourceManual, RejectedAt: &now},
		{InboxItem: "item-1", Todo: "task_rej", LinkID: "l_rej_sugg", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh},
		{InboxItem: "item-1", Todo: "task_conf", LinkID: "l_conf", State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourceManual},
		{InboxItem: "item-1", Todo: "task_conf", LinkID: "l_conf_sugg", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh},
		{InboxItem: "item-1", Todo: "task_already_linked", LinkID: "l_linked", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh},
		{InboxItem: "item-1", Todo: "task_missing", LinkID: "l_missing", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh},
		{InboxItem: "item-1", Todo: "task_backlink", Backlink: true, State: db.TaskLinkStateConfirmed, SourceKind: db.TaskLinkSourcePlan},
		{InboxItem: "item-1", Todo: "task_backlink", LinkID: "l_bl_sugg", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh},
		{InboxItem: "other-item", Todo: "task_other", LinkID: "l_other", State: db.TaskLinkStateSuggested, SourceKind: db.TaskLinkSourceJudge, Confidence: db.TaskLinkConfidenceHigh},
	}
	catalog := map[string]prompts.InboxTask{
		"task_a":              {ID: "task_a", Title: "Alpha task", State: "open"},
		"task_b":              {ID: "task_b", Title: "Beta task", State: "active", Last: "Running tests"},
		"task_rej":            {ID: "task_rej", Title: "Rejected task", State: "open"},
		"task_conf":           {ID: "task_conf", Title: "Confirmed task", State: "open"},
		"task_already_linked": {ID: "task_already_linked", Title: "Already confirmed", State: "open"},
		"task_backlink":       {ID: "task_backlink", Title: "Backlink confirmed task", State: "open"},
		"task_other":          {ID: "task_other", Title: "Other item task", State: "open"},
	}
	got := taskapp.BuildSuggestedInboxTasks(rows, "item-1", "task_already_linked", func(id string) (prompts.InboxTask, bool) {
		task, ok := catalog[id]
		return task, ok
	})
	if len(got) != 2 || got[0].ID != "task_a" || got[0].Confidence != "medium" ||
		got[1].ID != "task_b" || got[1].Confidence != "high" || got[1].Last != "Running tests" {
		t.Fatalf("unexpected BuildSuggestedInboxTasks result: %+v", got)
	}
}

func TestProspectiveTodoIDMatchesSyncSemantics(t *testing.T) {
	cases := []struct {
		name    string
		current string
		input   *w.TwinTaskLinkInput
		want    string
	}{
		{"nil input preserves current", "T1", nil, "T1"},
		{"confirm sets empty TodoID", "", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkConfirm, TaskID: "T2"}, "T2"},
		{"confirm preserves existing non-empty TodoID", "T1", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkConfirm, TaskID: "T2"}, "T1"},
		{"reject clears matching TodoID", "T1", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkReject, TaskID: "T1"}, ""},
		{"unlink alias clears matching TodoID", "T1", &w.TwinTaskLinkInput{Action: "unlink", TaskID: "T1"}, ""},
		{"reject preserves different TodoID", "T1", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkReject, TaskID: "T2"}, "T1"},
		{"rebind swaps matching source to target", "T1", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkRebind, TaskID: "T1", ToTaskID: "T2"}, "T2"},
		{"rebind from empty source sets empty TodoID", "", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkRebind, ToTaskID: "T2"}, "T2"},
		{"rebind from empty source preserves existing different TodoID", "T1", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkRebind, ToTaskID: "T2"}, "T1"},
		{"rebind from non-matching source preserves existing TodoID", "T1", &w.TwinTaskLinkInput{Action: w.TwinTaskLinkRebind, TaskID: "T3", ToTaskID: "T2"}, "T1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskapp.ProspectiveTodoID(tc.current, tc.input); got != tc.want {
				t.Fatalf("ProspectiveTodoID(%q, %+v) = %q, want %q", tc.current, tc.input, got, tc.want)
			}
		})
	}
}

func TestFormatInboxSuggestReply(t *testing.T) {
	if got := taskapp.FormatInboxSuggestReply(nil, false, false, true, false, false, false); got != "The recap is updated." {
		t.Fatalf("legacy recap reply changed: %q", got)
	}
	res := &w.TwinTaskLinkResult{
		Action:          w.TwinTaskLinkConfirm,
		InboxItemID:     "item-1",
		LinkID:          "link_1",
		LinkState:       w.TaskLinkStateConfirmed,
		ConfirmedTaskID: "task_1",
	}
	standalone := taskapp.FormatInboxSuggestReply(res, false, false, false, false, false, false)
	if !strings.HasPrefix(standalone, "Task link updated: {") || strings.Contains(standalone, "recap is updated") {
		t.Fatalf("standalone task_link reply: %q", standalone)
	}
	combined := taskapp.FormatInboxSuggestReply(res, true, false, true, false, false, false)
	if !strings.HasPrefix(combined, "Task link updated: {") || !strings.Contains(combined, "nothing goes out until they confirm") {
		t.Fatalf("combined task_link reply: %q", combined)
	}
}

type twinTestHub struct {
	inboxHub
	mu             sync.Mutex
	sends          []string
	nextSeq        int
	sentCh         chan string
	changedCh      chan struct{}
	inboxConfigRaw json.RawMessage
	helloModels    w.HubModels
	sessions       []proto.Session
	onInboxChanged func(w.InboxChanged)
}

func (h *twinTestHub) notifyChanged() {
	if h.changedCh == nil {
		return
	}
	select {
	case h.changedCh <- struct{}{}:
	default:
	}
}

func (h *twinTestHub) InboxChanged(_ context.Context, ev w.InboxChanged) {
	h.notifyChanged()
	h.mu.Lock()
	cb := h.onInboxChanged
	h.mu.Unlock()
	if cb != nil {
		cb(ev)
	}
}

func (h *twinTestHub) Snapshot(context.Context, w.Snapshot) (w.SnapshotResult, error) {
	h.notifyChanged()
	return w.SnapshotResult{}, nil
}

func (h *twinTestHub) Hello(context.Context) (w.Hello, error) {
	return w.Hello{
		Locale:    "en",
		Owner:     "Alex",
		Assistant: w.Placement{MachineID: "dev-box"},
		Models:    h.helloModels,
	}, nil
}

func (h *twinTestHub) AppCall(_ context.Context, call w.AppCall) (json.RawMessage, error) {
	if call.Method == w.InboxConfigMethod {
		if len(h.inboxConfigRaw) > 0 {
			return h.inboxConfigRaw, nil
		}
		return json.RawMessage(`{"agent":{"enabled":true,"concurrency":4}}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func (h *twinTestHub) DeviceCall(_ context.Context, call w.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case w.DeviceDevicesList:
		return json.RawMessage(`{"devices":[{"id":"dev-box","name":"Dev Box","online":true}]}`), nil
	case w.DeviceSessionsList:
		h.mu.Lock()
		list := append([]proto.Session(nil), h.sessions...)
		h.mu.Unlock()
		raw, _ := json.Marshal(struct {
			Sessions []proto.Session `json:"sessions"`
		}{Sessions: list})
		return raw, nil
	case w.DeviceSessionGet:
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &p)
		h.mu.Lock()
		var found proto.Session
		ok := false
		for _, s := range h.sessions {
			if s.SessionID == p.SessionID {
				found, ok = s, true
				break
			}
		}
		h.mu.Unlock()
		raw, _ := json.Marshal(struct {
			Session proto.Session `json:"session"`
			OK      bool          `json:"ok"`
		}{Session: found, OK: ok})
		return raw, nil
	case "assistant.send":
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(call.Params, &p)
		h.mu.Lock()
		h.nextSeq++
		sid := "twin_sess_" + string(rune('0'+h.nextSeq))
		h.sends = append(h.sends, p.Text)
		h.mu.Unlock()
		select {
		case h.sentCh <- p.Text:
		default:
		}
		raw, _ := json.Marshal(proto.Session{SessionID: sid, MachineID: call.Device, Status: proto.StatusWorking})
		return raw, nil
	}
	return json.RawMessage(`{}`), nil
}

var processingTurnRe = regexp.MustCompile(`processing_turn:\s*"([^"]+)"`)

func TestTwinContextSuggestedLinksAndSuggestTaskLinkActions(t *testing.T) {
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
	if err := store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": true, "leaders": []string{"dir_example"}}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	for _, row := range []db.TodoRow{
		{ID: "task_sugg", Title: "Suggested Rollout Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_rej", Title: "Tombstoned Secret Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_target", Title: "Real Target Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_old", Title: "Old Mislinked Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_deleted", Title: "Deleted Source Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_personal", Title: "Personal Errand", ItemType: db.ItemTypePersonal, CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.DeleteTodo(ctx, "task_deleted"); err != nil {
		t.Fatal(err)
	}

	seedItem := func(it assistant.InboxItem) {
		t.Helper()
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutInboxItem(ctx, it.ID, raw, it.UpdatedAt, it.DoneAt); err != nil {
			t.Fatal(err)
		}
	}

	// Primary item starts in failed state so POST /api/v1/inbox/{id}/retry exercises the full startInboxAgents flow.
	seedItem(assistant.InboxItem{
		ID: "lark:chat_twin:100", Source: "lark", Kind: assistant.KindDM, Title: "Release inquiry",
		Summary: "Counterpart asked about rollout timing", Context: "Hi, when does the rollout land?",
		Tier: assistant.TierAction, TriagedAt: "100", Last: "100", StartedAt: now, UpdatedAt: now,
		Lark:     &assistant.InboxLark{AccountID: 1, FeedID: "chat_twin", StartPosition: "100"},
		Agent:    &assistant.InboxAgent{State: assistant.AgentFailed, Error: "retry setup"},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingFailed, Error: "retry setup"},
	})
	// Second item (separate inbox item) and a third item handed off to a main session to verify strict scope isolation.
	seedItem(assistant.InboxItem{
		ID: "lark:chat_other:200", Source: "lark", Kind: assistant.KindDM, Title: "Other conversation",
		Summary: "Unrelated question", Context: "Unrelated content",
		Tier: assistant.TierAction, TriagedAt: "200", Last: "200", StartedAt: now, UpdatedAt: now,
		Lark: &assistant.InboxLark{AccountID: 1, FeedID: "chat_other", StartPosition: "200"},
		Handoffs: []assistant.InboxHandoff{
			{MachineID: "dev-box", SessionID: "main_chat", Op: "op-1", At: now},
		},
	})

	// Seed one suggested link (judge/high) and one rejected tombstone on the primary item.
	if applied, blocked, _, err := taskapp.PersistGovernedInboxLink(
		ctx, store, "task_sugg", "lark:chat_twin:100", "lark", "Release inquiry", "", "",
		links.SourceKindJudge(), links.AuthorityAutomatic(), links.ConfidenceHigh(), now,
	); err != nil || !applied || blocked {
		t.Fatalf("seed suggested link: applied=%t blocked=%t err=%v", applied, blocked, err)
	}
	if _, err := store.TaskLinks().RejectInboxTaskLink(
		ctx, "task_rej", taskapp.InboxLinkID("task_rej", "lark:chat_twin:100"), "lark:chat_twin:100", now,
	); err != nil {
		t.Fatalf("seed rejected tombstone: %v", err)
	}

	hub := &twinTestHub{sentCh: make(chan string, 4), changedCh: make(chan struct{}, 8)}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})

	// 1. Trigger AI twin startup via /retry and verify the initial prompt shows suggested tasks and hides rejected tombstones.
	request[assistant.InboxItem](t, svc, "POST", "/api/v1/inbox/lark:chat_twin:100/retry", "full", map[string]any{}, 200)
	// The second item is an open Needs-you event too, so it gets its own processing conversation, started in either
	// order: take the retried item's first prompt, not whichever reached the hub first.
	var firstPrompt string
	deadline := time.After(10 * time.Second)
	for !strings.Contains(firstPrompt, "lark:chat_twin:100") {
		select {
		case firstPrompt = <-hub.sentCh:
		case <-deadline:
			t.Fatal("timed out waiting for AI twin startInboxAgents prompt")
		}
	}
	for _, wantSub := range []string{"Unconfirmed candidate tasks", "Suggested Rollout Task", "task_sugg", "confidence: high", "task_link"} {
		if !strings.Contains(firstPrompt, wantSub) {
			t.Fatalf("AI twin prompt missing %q:\n%s", wantSub, firstPrompt)
		}
	}
	for _, forbidden := range []string{"task_rej", "Tombstoned Secret Task"} {
		if strings.Contains(firstPrompt, forbidden) {
			t.Fatalf("AI twin prompt leaked rejected tombstone %q:\n%s", forbidden, firstPrompt)
		}
	}
	turnMatch := processingTurnRe.FindStringSubmatch(firstPrompt)
	if len(turnMatch) != 2 || turnMatch[1] == "" {
		t.Fatalf("could not extract processing_turn from prompt:\n%s", firstPrompt)
	}
	turn := turnMatch[1]

	// Wait for startInboxAgents to persist SessionID on the item using event notification + ticker (no fixed Sleep).
	var detail assistant.InboxItem
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		detail = request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:chat_twin:100", "full", nil, 200)
		if detail.Agent != nil && detail.Agent.SessionID != "" {
			break
		}
		select {
		case <-hub.changedCh:
		case <-ticker.C:
		case <-timer.C:
			t.Fatalf("timed out waiting for AI twin session to be recorded on item: %+v", detail.Agent)
		}
	}
	if detail.Agent == nil || detail.Agent.SessionID == "" {
		t.Fatalf("AI twin session was not recorded on item: %+v", detail.Agent)
	}
	twinSession := detail.Agent.SessionID
	if len(detail.LinkedTasks) != 1 || detail.LinkedTasks[0].ID != "task_sugg" ||
		detail.LinkedTasks[0].LinkState != w.TaskLinkStateSuggested ||
		detail.LinkedTasks[0].SourceKind != w.TaskLinkSourceJudge ||
		detail.LinkedTasks[0].Confidence != w.TaskLinkConfidenceHigh ||
		detail.LinkedTasks[0].LinkID == "" {
		t.Fatalf("initial projection mismatch: %+v", detail.LinkedTasks)
	}

	callSuggest := func(session, _ string, payload map[string]any) proto.ToolResult {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return svc.Tool(ctx, assistant.ToolCall{
			MachineID: "dev-box",
			SessionID: session,
			Name:      "inbox_suggest",
			Arguments: raw,
		})
	}
	resultText := func(res proto.ToolResult) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].Text
	}

	type inboxListPage struct {
		Cursor string                `json:"cursor"`
		Delta  bool                  `json:"delta"`
		Items  []assistant.InboxItem `json:"items"`
	}
	findItem := func(items []assistant.InboxItem, id string) (assistant.InboxItem, bool) {
		for _, it := range items {
			if it.ID == id {
				return it, true
			}
		}
		return assistant.InboxItem{}, false
	}

	// Capture cursor BEFORE standalone confirm so we can assert immediate delta refresh afterwards.
	beforePage := request[inboxListPage](t, svc, "GET", "/api/v1/inbox?chain=last&since=0", "full", nil, 200)
	if beforePage.Cursor == "" {
		t.Fatalf("expected non-empty inbox cursor: %+v", beforePage)
	}
	if detail.Handling == nil || detail.Handling.State != assistant.HandlingLooking || detail.Agent.State != assistant.AgentRunning {
		t.Fatalf("expected item in HandlingLooking/AgentRunning before standalone task_link: handling=%+v agent=%+v", detail.Handling, detail.Agent)
	}

	// 2. Standalone confirm promotes suggested -> confirmed without requiring kind/follow/recap,
	//    and MUST keep HandlingLooking / AgentRunning / ProcessingTurn / Back / Wake untouched.
	res := callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_sugg"},
	})
	if res.IsError {
		t.Fatalf("standalone confirm failed: %s", resultText(res))
	}
	if txt := resultText(res); !strings.Contains(txt, `"action":"confirm"`) || !strings.Contains(txt, `"link_state":"confirmed"`) || !strings.Contains(txt, `"confirmed_task_id":"task_sugg"`) {
		t.Fatalf("unexpected confirm reply: %s", txt)
	}
	if !taskapp.InboxLinkAllowsAutomation(ctx, store, "task_sugg", "lark:chat_twin:100", "") {
		t.Fatal("confirmed link must allow automation")
	}
	loadPersistedItem := func(id string) assistant.InboxItem {
		t.Helper()
		var found assistant.InboxItem
		ok := false
		if err := database.InboxItems(ctx, time.Time{}, func(raw []byte) error {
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

	detail = request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:chat_twin:100", "full", nil, 200)
	if detail.Agent == nil || detail.Agent.TodoID != "task_sugg" || detail.Agent.State != assistant.AgentRunning {
		t.Fatalf("standalone confirm corrupted listed Agent state: %+v", detail.Agent)
	}
	if detail.Handling == nil || detail.Handling.State != assistant.HandlingLooking {
		t.Fatalf("standalone confirm exited HandlingLooking: %+v", detail.Handling)
	}
	if persisted := loadPersistedItem("lark:chat_twin:100"); persisted.Agent == nil || persisted.Agent.ProcessingTurn != turn || persisted.Handling == nil || persisted.Handling.State != assistant.HandlingLooking {
		t.Fatalf("standalone confirm altered persisted turn/handling: agent=%+v handling=%+v", persisted.Agent, persisted.Handling)
	}
	if len(detail.LinkedTasks) != 1 || detail.LinkedTasks[0].LinkState != w.TaskLinkStateConfirmed {
		t.Fatalf("projection after confirm: %+v", detail.LinkedTasks)
	}
	// Verify GET /api/v1/inbox and GET /api/v1/inbox?chain=last&since=<cursor> delta immediately show updated linked_tasks.
	listAfter := request[inboxListPage](t, svc, "GET", "/api/v1/inbox", "full", nil, 200)
	if listed, ok := findItem(listAfter.Items, "lark:chat_twin:100"); !ok || len(listed.LinkedTasks) != 1 || listed.LinkedTasks[0].LinkState != w.TaskLinkStateConfirmed {
		t.Fatalf("GET /api/v1/inbox did not reflect confirmed link immediately: ok=%t links=%+v", ok, listed.LinkedTasks)
	}
	deltaAfter := request[inboxListPage](t, svc, "GET", "/api/v1/inbox?chain=last&since="+beforePage.Cursor, "full", nil, 200)
	if listed, ok := findItem(deltaAfter.Items, "lark:chat_twin:100"); !ok || len(listed.LinkedTasks) != 1 || listed.LinkedTasks[0].LinkState != w.TaskLinkStateConfirmed {
		t.Fatalf("GET /api/v1/inbox?chain=last&since=%s delta did not reflect confirmed link immediately: delta=%t ok=%t links=%+v",
			beforePage.Cursor, deltaAfter.Delta, ok, listed.LinkedTasks)
	}

	// 2b. Standalone task_link accompanied only by metadata (title/summary) also preserves HandlingLooking.
	res = callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_sugg"},
		"title":           "Rollout status",
		"summary":         "Counterpart waiting on rollout status update.",
	})
	if res.IsError {
		t.Fatalf("metadata + task_link failed: %s", resultText(res))
	}
	detail = request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:chat_twin:100", "full", nil, 200)
	if detail.Handling == nil || detail.Handling.State != assistant.HandlingLooking || detail.Title != "Rollout status" {
		t.Fatalf("metadata + task_link unexpectedly exited HandlingLooking or dropped title: handling=%+v title=%q", detail.Handling, detail.Title)
	}

	// 2c. AI twin MUST NOT revive an owner-rejected tombstone via confirm or rebind (zero side effects on from_task_id and to_task_id).
	if r := callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_rej"},
	}); !r.IsError || !strings.Contains(resultText(r), "owner") {
		t.Fatalf("AI twin confirm on owner tombstone should be refused: err=%t text=%s", r.IsError, resultText(r))
	}
	if r := callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "rebind", "task_id": "task_sugg", "to_task_id": "task_rej"},
	}); !r.IsError || !strings.Contains(resultText(r), "owner") {
		t.Fatalf("AI twin rebind onto owner tombstone should be refused: err=%t text=%s", r.IsError, resultText(r))
	}
	// Verify task_sugg was NOT tombstoned, task_rej stays rejected, and Agent.TodoID remains task_sugg.
	if row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_sugg", taskapp.InboxLinkID("task_sugg", "lark:chat_twin:100"), "lark:chat_twin:100"); err != nil || !found || row.State != db.TaskLinkStateConfirmed {
		t.Fatalf("failed rebind onto tombstone corrupted source task_sugg: found=%t row=%+v err=%v", found, row, err)
	}
	if row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_rej", taskapp.InboxLinkID("task_rej", "lark:chat_twin:100"), "lark:chat_twin:100"); err != nil || !found || row.State != db.TaskLinkStateRejected {
		t.Fatalf("failed twin action mutated task_rej tombstone: found=%t row=%+v err=%v", found, row, err)
	}
	detail = request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:chat_twin:100", "full", nil, 200)
	if detail.Agent == nil || detail.Agent.TodoID != "task_sugg" {
		t.Fatalf("failed twin rebind mutated Agent.TodoID: %+v", detail.Agent)
	}
	// Verify the owner HTTP endpoint CAN still explicitly revive task_rej, then reject it again for clean isolation.
	revivedReply := request[w.TaskLinkReply](t, svc, "POST", "/api/v1/tasks/task_rej/inbox-items/lark:chat_twin:100/confirm", "full", map[string]any{}, 200)
	if revivedReply.Link.ID == "" {
		t.Fatalf("owner HTTP confirm failed to revive tombstone: %+v", revivedReply)
	}
	if row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_rej", taskapp.InboxLinkID("task_rej", "lark:chat_twin:100"), "lark:chat_twin:100"); err != nil || !found || row.State != db.TaskLinkStateConfirmed || row.SourceKind != db.TaskLinkSourceManual {
		t.Fatalf("owner HTTP confirm did not revive task_rej as manual confirmed: found=%t row=%+v err=%v", found, row, err)
	}
	request[any](t, svc, "DELETE", "/api/v1/tasks/task_rej/inbox-items/lark:chat_twin:100", "full", nil, 204)

	// 3. Standalone reject (via compatible alias "unlink") writes tombstone, clears Agent.TodoID,
	//    preserves HandlingLooking, and blocks subsequent judge/URL resurrection.
	res = callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "unlink", "task_id": "task_sugg"},
	})
	if res.IsError {
		t.Fatalf("standalone reject failed: %s", resultText(res))
	}
	if txt := resultText(res); !strings.Contains(txt, `"action":"reject"`) || !strings.Contains(txt, `"tombstone":true`) || !strings.Contains(txt, `"tombstoned_task_id":"task_sugg"`) {
		t.Fatalf("unexpected reject reply: %s", txt)
	}
	if taskapp.InboxLinkAllowsAutomation(ctx, store, "task_sugg", "lark:chat_twin:100", "") {
		t.Fatal("rejected tombstone must block automation")
	}
	detail = request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:chat_twin:100", "full", nil, 200)
	if len(detail.LinkedTasks) != 0 || (detail.Agent != nil && detail.Agent.TodoID != "") || detail.Handling == nil || detail.Handling.State != assistant.HandlingLooking {
		t.Fatalf("reject did not clear projection/TodoID or exited HandlingLooking: links=%+v agent=%+v handling=%+v", detail.LinkedTasks, detail.Agent, detail.Handling)
	}
	for _, src := range []links.SourceKind{links.SourceKindJudge(), links.SourceKindURL()} {
		applied, blocked, _, err := taskapp.PersistGovernedInboxLink(
			ctx, store, "task_sugg", "lark:chat_twin:100", "lark", "Release inquiry", "", "",
			src, links.AuthorityAutomatic(), links.ConfidenceHigh(), now.Add(time.Minute),
		)
		if err != nil || applied || !blocked {
			t.Fatalf("auto %v resurrected rejected tombstone: applied=%t blocked=%t err=%v", src, applied, blocked, err)
		}
	}

	// 4. Combined rebind + reply suggestion: atomically tombstones task_old, confirms task_target,
	//    stores suggestion awaiting owner confirmation (no outbound send bypass).
	if applied, _, _, err := taskapp.PersistGovernedInboxLink(
		ctx, store, "task_old", "lark:chat_twin:100", "lark", "Release inquiry", "", "",
		links.SourceKindManual(), links.AuthorityExplicit(), links.ConfidenceNone(), now.Add(2*time.Minute),
	); err != nil || !applied {
		t.Fatalf("seed task_old link: applied=%t err=%v", applied, err)
	}
	res = callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "rebind", "task_id": "task_old", "to_task_id": "task_target"},
		"kind":            "reply",
		"text":            "Rollout is tracked under the real target task and currently in progress.",
		"recap":           "Rebound to real target task and prepared owner-confirmation reply.",
	})
	if res.IsError {
		t.Fatalf("combined rebind + reply failed: %s", resultText(res))
	}
	txt := resultText(res)
	for _, wantSub := range []string{`"action":"rebind"`, `"confirmed_task_id":"task_target"`, `"tombstone":true`, `"tombstoned_task_id":"task_old"`, "nothing goes out until they confirm"} {
		if !strings.Contains(txt, wantSub) {
			t.Fatalf("combined reply missing %q: %s", wantSub, txt)
		}
	}
	oldRow, foundOld, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_old", taskapp.InboxLinkID("task_old", "lark:chat_twin:100"), "lark:chat_twin:100")
	if err != nil || !foundOld || oldRow.State != db.TaskLinkStateRejected || oldRow.RejectedAt == nil {
		t.Fatalf("rebind did not tombstone task_old: found=%t row=%+v err=%v", foundOld, oldRow, err)
	}
	newRow, foundNew, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_target", taskapp.InboxLinkID("task_target", "lark:chat_twin:100"), "lark:chat_twin:100")
	if err != nil || !foundNew || newRow.State != db.TaskLinkStateConfirmed || newRow.RejectedAt != nil {
		t.Fatalf("rebind did not confirm task_target: found=%t row=%+v err=%v", foundNew, newRow, err)
	}
	detail = request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:chat_twin:100", "full", nil, 200)
	if detail.Suggestion == nil || detail.Suggestion.Kind != assistant.SuggestReply || detail.DoneAt != nil {
		t.Fatalf("combined suggestion should remain pending owner confirmation: suggestion=%+v done=%v", detail.Suggestion, detail.DoneAt)
	}
	if len(detail.LinkedTasks) != 1 || detail.LinkedTasks[0].ID != "task_target" ||
		detail.LinkedTasks[0].LinkState != w.TaskLinkStateConfirmed ||
		detail.LinkedTasks[0].SourceKind != w.TaskLinkSourceJudge ||
		string(detail.LinkedTasks[0].LinkID) != taskapp.InboxLinkID("task_target", "lark:chat_twin:100") {
		t.Fatalf("projection after rebind: %+v", detail.LinkedTasks)
	}

	// Rebind with deleted source task and with empty source task both succeed cleanly.
	res = callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "rebind", "task_id": "task_deleted", "to_task_id": "task_target"},
	})
	if res.IsError || strings.Contains(resultText(res), `"tombstone":true`) {
		t.Fatalf("rebind from deleted source task: err=%t text=%s", res.IsError, resultText(res))
	}
	res = callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "rebind", "to_task_id": "task_target"},
	})
	if res.IsError {
		t.Fatalf("rebind with empty source task failed: %s", resultText(res))
	}

	// 5. Security & scope boundary refusals:
	// 5a. Personal todo rejected on confirm, reject, and rebind.
	for _, payload := range []map[string]any{
		{"processing_turn": turn, "task_link": map[string]any{"action": "confirm", "task_id": "task_personal"}},
		{"processing_turn": turn, "task_link": map[string]any{"action": "reject", "task_id": "task_personal"}},
		{"processing_turn": turn, "task_link": map[string]any{"action": "rebind", "task_id": "task_target", "to_task_id": "task_personal"}},
		{"processing_turn": turn, "task_link": map[string]any{"action": "rebind", "task_id": "task_personal", "to_task_id": "task_target"}},
		{"processing_turn": turn, "task_link": map[string]any{"action": "rebind", "task_id": "task_target", "to_task_id": "task_missing"}},
		{"processing_turn": turn, "task_link": map[string]any{"action": "rebind", "task_id": "task_target", "to_task_id": "task_target"}},
	} {
		if r := callSuggest(twinSession, assistant.OriginInbox, payload); !r.IsError {
			t.Fatalf("expected error for invalid task_link %+v, got: %s", payload, resultText(r))
		}
	}
	// Verify task_target was not corrupted by any failed rebind above.
	stillTarget, foundTarget, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_target", taskapp.InboxLinkID("task_target", "lark:chat_twin:100"), "lark:chat_twin:100")
	if err != nil || !foundTarget || stillTarget.State != db.TaskLinkStateConfirmed {
		t.Fatalf("failed rebind corrupted task_target: found=%t row=%+v err=%v", foundTarget, stillTarget, err)
	}

	// 5b. Cross-item attempt from the OriginInbox session is refused and leaves the other item untouched.
	if r := callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"item":            "lark:chat_other:200",
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_target"},
	}); !r.IsError {
		t.Fatalf("cross-item task_link succeeded unexpectedly: %s", resultText(r))
	}
	if other := request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:chat_other:200", "full", nil, 200); len(other.LinkedTasks) != 0 {
		t.Fatalf("cross-item attempt mutated lark:chat_other:200: %+v", other.LinkedTasks)
	}

	// 5c. Handed-off conversation (main_chat) is refused for task_link even when the item was handed to it.
	if r := callSuggest("main_chat", "", map[string]any{
		"item":      "lark:chat_other:200",
		"task_link": map[string]any{"action": "confirm", "task_id": "task_target"},
	}); !r.IsError || !strings.Contains(resultText(r), "processing conversation") {
		t.Fatalf("handed-off conversation task_link should be refused: err=%t text=%s", r.IsError, resultText(r))
	}

	// 5d. Stale processing_turn is refused.
	if r := callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": "stale-turn-token",
		"task_link":       map[string]any{"action": "reject", "task_id": "task_target"},
	}); !r.IsError {
		t.Fatalf("stale processing_turn task_link should be refused: %s", resultText(r))
	}

	// 5e. Filed item refuses task_link.
	request[assistant.InboxItem](t, svc, "POST", "/api/v1/inbox/lark:chat_twin:100/done", "full", map[string]any{"done": true}, 200)
	if r := callSuggest(twinSession, assistant.OriginInbox, map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "reject", "task_id": "task_target"},
	}); !r.IsError || !strings.Contains(resultText(r), "already filed") {
		t.Fatalf("filed item task_link should be refused: err=%t text=%s", r.IsError, resultText(r))
	}

	// 5f. Direct outbound write tools remain strictly blocked for the OriginInbox session (no gate bypass).
	if outbound := svc.Tool(ctx, assistant.ToolCall{
		MachineID: "dev-box", SessionID: twinSession, Name: "mail_send", Arguments: json.RawMessage(`{}`),
	}); !outbound.IsError || !strings.Contains(resultText(outbound), "inbox_suggest") {
		t.Fatalf("OriginInbox session unexpectedly bypassed outbound gate: %+v", outbound)
	}
}

func TestTwinStandaloneTaskLinkPreservesExistingSuggestionFollowBackWake(t *testing.T) {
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
	now := time.Now().UTC()
	checkAt := now.Add(2 * time.Hour).Truncate(time.Second)
	if err := store.CreateTodo(ctx, db.TodoRow{ID: "task_keep", Title: "Keep State Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	const itemID = "lark:chat_keep:1"
	const sessID = "sess_keep_1"
	const turn = "turn_keep_1"
	if err := store.PutSetting(ctx, "assistant.origins", map[string]any{
		sessID: map[string]any{"machine_id": "dev-box", "origin": assistant.OriginInbox, "ref": itemID, "by": "start", "at": now},
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(assistant.InboxItem{
		ID: itemID, Source: "lark", Kind: assistant.KindDM, Title: "Keep state item",
		Summary: "Waiting on check", Context: "Any update?", Tier: assistant.TierAction,
		TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Lark: &assistant.InboxLark{AccountID: 1, FeedID: "chat_keep", StartPosition: "1"},
		Agent: &assistant.InboxAgent{
			State: assistant.AgentRunning, MachineID: "dev-box", SessionID: sessID,
			ProcessingTurn: turn, Back: assistant.HandlingWaiting, Wake: true,
		},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingLooking, MachineID: "dev-box", SessionID: sessID},
		Suggestion: &assistant.InboxSuggestion{
			Version: 3, Kind: assistant.SuggestReply, Text: "Existing draft kept intact", At: now,
		},
		Follow: &assistant.InboxFollow{Who: "Counterpart", Next: "Ping again", CheckAt: &checkAt},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutInboxItem(ctx, itemID, raw, now, nil); err != nil {
		t.Fatal(err)
	}
	svc := assistant.New(assistant.Options{Hub: &twinTestHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})

	args, _ := json.Marshal(map[string]any{
		"processing_turn": turn,
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_keep"},
	})
	res := svc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: sessID, Name: "inbox_suggest", Arguments: args})
	if res.IsError {
		t.Fatalf("standalone task_link failed: %+v", res)
	}
	got := request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/"+itemID, "full", nil, 200)
	if got.Handling == nil || got.Handling.State != assistant.HandlingLooking {
		t.Fatalf("Handling.State altered: %+v", got.Handling)
	}
	if got.Agent == nil || got.Agent.State != assistant.AgentRunning || got.Agent.TodoID != "task_keep" {
		t.Fatalf("listed Agent fields altered: %+v", got.Agent)
	}
	var persisted assistant.InboxItem
	foundPersisted := false
	if err := database.InboxItems(ctx, time.Time{}, func(raw []byte) error {
		var it assistant.InboxItem
		if err := json.Unmarshal(raw, &it); err != nil {
			return err
		}
		if it.ID == itemID {
			persisted, foundPersisted = it, true
		}
		return nil
	}); err != nil || !foundPersisted {
		t.Fatalf("load persisted inbox item: found=%t err=%v", foundPersisted, err)
	}
	if persisted.Agent == nil || persisted.Agent.State != assistant.AgentRunning || persisted.Agent.ProcessingTurn != turn ||
		persisted.Agent.Back != assistant.HandlingWaiting || !persisted.Agent.Wake || persisted.Agent.TodoID != "task_keep" {
		t.Fatalf("persisted Agent bookkeeping altered: %+v", persisted.Agent)
	}
	if got.Suggestion == nil || got.Suggestion.Version != 3 || got.Suggestion.Text != "Existing draft kept intact" {
		t.Fatalf("existing Suggestion altered: %+v", got.Suggestion)
	}
	if got.Follow == nil || got.Follow.Who != "Counterpart" || got.Follow.CheckAt == nil || !got.Follow.CheckAt.Equal(checkAt) {
		t.Fatalf("existing Follow altered: %+v", got.Follow)
	}
}

func TestTwinTaskLinkCombinedHandoffAtomicityAndSessionMismatch(t *testing.T) {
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
	now := time.Now().UTC()
	for _, row := range []db.TodoRow{
		{ID: "task_t1", Title: "Task T1", Origin: "chat_t1", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_t2", Title: "Task T2", Origin: "chat_t2", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "task_t3", Title: "Task T3", Origin: "chat_t3", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
	} {
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutSetting(ctx, "assistant", map[string]any{"machine_id": "dev-box", "tasks_kernel": true}); err != nil {
		t.Fatal(err)
	}

	seedOpenItem := func(itemID, sessID, turn, todoID string) {
		t.Helper()
		raw, err := json.Marshal(assistant.InboxItem{
			ID: itemID, Source: "lark", Kind: assistant.KindDM, Title: "Handoff atomicity",
			Summary: "Needs handoff", Context: "Please route this", Tier: assistant.TierAction,
			TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
			Lark: &assistant.InboxLark{AccountID: 1, FeedID: "chat_" + itemID, StartPosition: "1"},
			Agent: &assistant.InboxAgent{
				State: assistant.AgentRunning, MachineID: "dev-box", SessionID: sessID,
				ProcessingTurn: turn, TodoID: todoID,
			},
			Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingLooking, MachineID: "dev-box", SessionID: sessID},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutInboxItem(ctx, itemID, raw, now, nil); err != nil {
			t.Fatal(err)
		}
	}
	seedOpenItem("lark:ho:1", "sess_ho_1", "turn_1", "")
	seedOpenItem("lark:ho:2", "sess_ho_2", "turn_2", "task_t1")
	if err := store.PutSetting(ctx, "assistant.origins", map[string]any{
		"sess_ho_1": map[string]any{"machine_id": "dev-box", "origin": assistant.OriginInbox, "ref": "lark:ho:1", "by": "start", "at": now},
		"sess_ho_2": map[string]any{"machine_id": "dev-box", "origin": assistant.OriginInbox, "ref": "lark:ho:2", "by": "start", "at": now},
	}); err != nil {
		t.Fatal(err)
	}

	hub := &twinTestHub{
		sessions: []proto.Session{
			{SessionID: "chat_t1", Assistant: true, Title: "Task T1 chat", Status: proto.StatusIdle},
			{SessionID: "chat_t2", Assistant: true, Title: "Task T2 chat", Status: proto.StatusIdle},
			{SessionID: "chat_t3", Assistant: true, Title: "Task T3 chat", Status: proto.StatusIdle},
		},
	}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
	// Warm the in-memory todo cache from Postgres so handoffCandidates resolves seeded task origins.
	request[any](t, svc, "GET", "/api/v1/tasks", "full", nil, 200)
	call := func(session string, payload map[string]any) proto.ToolResult {
		t.Helper()
		raw, _ := json.Marshal(payload)
		return svc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: session, Name: "inbox_suggest", Arguments: raw})
	}
	textOf := func(r proto.ToolResult) string {
		if len(r.Content) == 0 {
			return ""
		}
		return r.Content[0].Text
	}

	// 1. Failing handoff target with task_link MUST fail BEFORE ApplyTwinTaskLink -> ZERO DB side effects.
	if r := call("sess_ho_1", map[string]any{
		"processing_turn": "turn_1",
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_t1"},
		"kind":            "handoff",
		"machine":         "dev-box",
		"session":         "chat_nonexistent",
		"text":            "Hand off to invalid target",
		"recap":           "Invalid target check",
	}); !r.IsError {
		t.Fatalf("expected failing handoff error, got: %s", textOf(r))
	}
	if _, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_t1", taskapp.InboxLinkID("task_t1", "lark:ho:1"), "lark:ho:1"); err != nil || found {
		t.Fatalf("failing handoff left dirty DB task_link for task_t1: found=%t err=%v", found, err)
	}

	// 2. Existing Agent.TodoID == task_t1 + confirm(task_t2) + handoff(chat_t2): SyncInboxTaskLink preserves task_t1,
	//    so pre-validation MUST refuse handoff(chat_t2) BEFORE writing task_t2 to Postgres!
	for _, tl := range []map[string]any{
		{"action": "confirm", "task_id": "task_t2"},
		{"action": "rebind", "to_task_id": "task_t2"},
	} {
		if r := call("sess_ho_2", map[string]any{
			"processing_turn": "turn_2",
			"task_link":       tl,
			"kind":            "handoff",
			"machine":         "dev-box",
			"session":         "chat_t2",
			"text":            "Hand off to T2 chat",
			"recap":           "T2 handoff",
		}); !r.IsError {
			t.Fatalf("expected pre-validation refusal for TodoID=task_t1 with %+v + handoff(chat_t2), got: %s", tl, textOf(r))
		}
		if _, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_t2", taskapp.InboxLinkID("task_t2", "lark:ho:2"), "lark:ho:2"); err != nil || found {
			t.Fatalf("failed combined %+v + handoff left dirty DB task_link for task_t2: found=%t err=%v", tl, found, err)
		}
	}

	// 3. Positive combined task_link: confirm(task_t1) + kind: handoff(chat_t1) when TodoID == "" succeeds!
	r := call("sess_ho_1", map[string]any{
		"processing_turn": "turn_1",
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_t1"},
		"kind":            "handoff",
		"machine":         "dev-box",
		"session":         "chat_t1",
		"text":            "Please handle under Task T1",
		"recap":           "Confirmed T1 and handed off to T1 chat",
	})
	if r.IsError {
		t.Fatalf("positive combined confirm(T1) + handoff(chat_t1) failed: %s", textOf(r))
	}
	if row, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_t1", taskapp.InboxLinkID("task_t1", "lark:ho:1"), "lark:ho:1"); err != nil || !found || row.State != db.TaskLinkStateConfirmed {
		t.Fatalf("positive combined handoff missing confirmed link: found=%t row=%+v err=%v", found, row, err)
	}
	got := request[assistant.InboxItem](t, svc, "GET", "/api/v1/inbox/lark:ho:1", "full", nil, 200)
	if got.Suggestion == nil || got.Suggestion.Kind != assistant.SuggestHandoff || got.Suggestion.SessionID != "chat_t1" {
		t.Fatalf("positive combined handoff missing handoff suggestion: %+v", got.Suggestion)
	}

	// 4. Concurrent session/item disappearance during ApplyTwinTaskLink MUST return errNotProcessing
	//    (never lie about success) whenever kind / follow / recap / reported is supplied.
	for _, tc := range []struct {
		name    string
		payload map[string]any
	}{
		{"kind", map[string]any{"task_link": map[string]any{"action": "confirm", "task_id": "task_t3"}, "kind": "reply", "text": "Confirmed.", "recap": "Done"}},
		{"follow", map[string]any{"task_link": map[string]any{"action": "confirm", "task_id": "task_t3"}, "follow": map[string]any{"next": "Check later"}, "recap": "Waiting"}},
		{"recap", map[string]any{"task_link": map[string]any{"action": "confirm", "task_id": "task_t3"}, "recap": "Updated recap"}},
		{"reported", map[string]any{"task_link": map[string]any{"action": "confirm", "task_id": "task_t3"}, "reported": map[string]any{"text": "Posted status update"}}},
	} {
		t.Run("mismatch/"+tc.name, func(t *testing.T) {
			if err := database.TruncateForTest(ctx); err != nil {
				t.Fatal(err)
			}
			if err := store.CreateTodo(ctx, db.TodoRow{ID: "task_t3", Title: "Task T3", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			itemID := "lark:race:" + tc.name
			sessID := "sess_race_" + tc.name
			turn := "turn_race_" + tc.name
			if err := store.PutSetting(ctx, "assistant.origins", map[string]any{
				sessID: map[string]any{"machine_id": "dev-box", "origin": assistant.OriginInbox, "ref": itemID, "by": "start", "at": now},
			}); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(assistant.InboxItem{
				ID: itemID, Source: "lark", Kind: assistant.KindDM, Title: "Race item",
				Summary: "Race test", Context: "Hi", Tier: assistant.TierAction,
				TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
				Lark:     &assistant.InboxLark{AccountID: 1, FeedID: "chat_race", StartPosition: "1"},
				Agent:    &assistant.InboxAgent{State: assistant.AgentRunning, MachineID: "dev-box", SessionID: sessID, ProcessingTurn: turn},
				Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingLooking, MachineID: "dev-box", SessionID: sessID},
			})
			if err := store.PutInboxItem(ctx, itemID, raw, now, nil); err != nil {
				t.Fatal(err)
			}
			raceHub := &twinTestHub{}
			raceSvc := assistant.New(assistant.Options{Hub: raceHub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})
			var triggered atomic.Bool
			raceHub.onInboxChanged = func(w.InboxChanged) {
				if triggered.CompareAndSwap(false, true) {
					_, _ = raceSvc.InboxForget(ctx, "lark")
				}
			}
			payload := make(map[string]any, len(tc.payload)+1)
			for k, v := range tc.payload {
				payload[k] = v
			}
			payload["processing_turn"] = turn
			body, _ := json.Marshal(payload)
			res := raceSvc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: sessID, Name: "inbox_suggest", Arguments: body})
			if !res.IsError {
				t.Fatalf("session mismatch with %s unexpectedly succeeded: %s", tc.name, textOf(res))
			}
			if strings.Contains(textOf(res), "suggestion is in the user's inbox") {
				t.Fatalf("session mismatch lied about suggestion submission: %s", textOf(res))
			}
		})
	}
}

func TestTwinTaskLinkOriginFailClosedBeforeReplyPolicyLLM(t *testing.T) {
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
	now := time.Now().UTC()
	if err := store.CreateTodo(ctx, db.TodoRow{ID: "task_pol", Title: "Policy Task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	var llmCalls atomic.Int64
	llmSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		llmCalls.Add(1)
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"content":[{"type":"text","text":"{\"category\":\"routine\",\"reason\":\"routine status update\"}"}]}`))
	}))
	t.Cleanup(llmSrv.Close)
	keyFile := filepath.Join(t.TempDir(), "api.key")
	if err := os.WriteFile(keyFile, []byte("synthetic-key"), 0o600); err != nil {
		t.Fatal(err)
	}

	type originCase struct {
		name   string
		itemID string
		sessID string
	}
	denied := []originCase{
		{"origin_user", "lark:orig:user", "sess_origin_user"},
		{"origin_task", "lark:orig:task", "sess_origin_task"},
		{"origin_missing", "lark:orig:missing", "sess_origin_missing"},
		{"origin_wrong_ref", "lark:orig:wrong", "sess_origin_wrong_ref"},
	}
	validCase := originCase{"origin_valid", "lark:orig:valid", "sess_origin_valid"}

	originsSetting := map[string]any{
		"sess_origin_user":      map[string]any{"machine_id": "dev-box", "origin": assistant.OriginUser, "ref": "lark:orig:user", "by": "start", "at": now},
		"sess_origin_task":      map[string]any{"machine_id": "dev-box", "origin": assistant.OriginTask, "ref": "lark:orig:task", "by": "start", "at": now},
		"sess_origin_wrong_ref": map[string]any{"machine_id": "dev-box", "origin": assistant.OriginInbox, "ref": "lark:orig:someone_else", "by": "start", "at": now},
		"sess_origin_valid":     map[string]any{"machine_id": "dev-box", "origin": assistant.OriginInbox, "ref": "lark:orig:valid", "by": "start", "at": now},
	}
	if err := store.PutSetting(ctx, "assistant.origins", originsSetting); err != nil {
		t.Fatal(err)
	}
	for _, tc := range append(denied, validCase) {
		raw, err := json.Marshal(assistant.InboxItem{
			ID: tc.itemID, Source: "lark", Kind: assistant.KindDM, Title: "Origin gate item",
			Summary: "Check origin before LLM", Context: "Can you share an update?", Tier: assistant.TierAction,
			TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
			Lark:     &assistant.InboxLark{AccountID: 1, FeedID: "chat_" + tc.name, StartPosition: "1"},
			Agent:    &assistant.InboxAgent{State: assistant.AgentRunning, MachineID: "dev-box", SessionID: tc.sessID, ProcessingTurn: "turn_1"},
			Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingLooking, MachineID: "dev-box", SessionID: tc.sessID},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutInboxItem(ctx, tc.itemID, raw, now, nil); err != nil {
			t.Fatal(err)
		}
	}

	hub := &twinTestHub{
		inboxConfigRaw: json.RawMessage(`{"agent":{"enabled":true,"concurrency":4},"reply_policy":{"enabled":true,"revision":"rev-1","categories":{"routine":"owner_draft","unknown":"owner_only"}}}`),
		helloModels: w.HubModels{
			AI: aiwire.Config{BaseURL: llmSrv.URL, APIKeyFile: keyFile, Model: "synthetic-model"},
		},
	}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}})

	// All unauthorized origins MUST be refused fail-closed BEFORE any reply-policy LLM call and with zero DB writes.
	for _, tc := range denied {
		raw, _ := json.Marshal(map[string]any{
			"processing_turn": "turn_1",
			"task_link":       map[string]any{"action": "confirm", "task_id": "task_pol"},
			"kind":            "reply",
			"text":            "Update coming shortly.",
			"recap":           "Drafted update.",
		})
		res := svc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: tc.sessID, Name: "inbox_suggest", Arguments: raw})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "OriginInbox") {
			t.Fatalf("%s expected OriginInbox refusal, got: %+v", tc.name, res)
		}
		if _, found, err := store.TaskLinks().GetInboxTaskLinkState(ctx, "task_pol", taskapp.InboxLinkID("task_pol", w.ExternalInboxItemID(tc.itemID)), tc.itemID); err != nil || found {
			t.Fatalf("%s wrote DB link despite refusal: found=%t err=%v", tc.name, found, err)
		}
	}
	if got := llmCalls.Load(); got != 0 {
		t.Fatalf("unauthorized task_link origins triggered %d reply-policy LLM call(s), want 0", got)
	}

	// Positive sanity check: valid OriginInbox session DOES pass the origin check and invoke the reply-policy LLM.
	raw, _ := json.Marshal(map[string]any{
		"processing_turn": "turn_1",
		"task_link":       map[string]any{"action": "confirm", "task_id": "task_pol"},
		"kind":            "reply",
		"text":            "Update coming shortly.",
		"recap":           "Drafted update.",
	})
	res := svc.Tool(ctx, assistant.ToolCall{MachineID: "dev-box", SessionID: validCase.sessID, Name: "inbox_suggest", Arguments: raw})
	if res.IsError {
		t.Fatalf("valid OriginInbox session with reply policy failed: %+v", res)
	}
	if got := llmCalls.Load(); got == 0 {
		t.Fatal("expected valid OriginInbox session to reach reply-policy LLM classifier")
	}
}
