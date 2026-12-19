package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPromptToolDefinition(t *testing.T) {
	tool := prompts.Tool(inboxreconcile.ToolName)
	if tool.Name != inboxreconcile.ToolName || strings.TrimSpace(tool.Description) == "" {
		t.Fatalf("unexpected prompt tool metadata: %+v", tool)
	}
	var schema map[string]any
	if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
		t.Fatalf("invalid input schema JSON: %v", err)
	}
	if schema["type"] != "object" {
		t.Fatalf("schema type = %v, want object", schema["type"])
	}
}

func TestParseAndValidateRequest(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	validDone := `{
		"item_id": "gh:pr:42",
		"version": "0123456789abcdef",
		"reason": "Pull request merged cleanly",
		"evidence_url": "https://github.com/example/repo/pull/42",
		"resolved_at": "2026-12-06T11:55:00Z"
	}`
	req, err := inboxreconcile.ParseAndValidateRequest(json.RawMessage(validDone), now)
	if err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if req.Action() != w.InboxReconcileDone || req.ItemID() != "gh:pr:42" || req.PrimaryEvidence() != "https://github.com/example/repo/pull/42" {
		t.Fatalf("unexpected parsed request: action=%q id=%q ev=%q", req.Action(), req.ItemID(), req.PrimaryEvidence())
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty body", ``, "arguments are required"},
		{"unknown field", `{"item_id":"a","extra":1}`, "invalid arguments"},
		{"invalid action", `{"action":"delete","item_id":"a"}`, `must be "done" or "undo"`},
		{"missing item_id", `{"version":"v1","reason":"ok","evidence_ref":"PR#1","resolved_at":"2026-12-06T11:00:00Z"}`, "item_id"},
		{"whitespace item_id", `{"item_id":"a b","action":"undo"}`, "item_id"},
		{"missing version", `{"item_id":"a","reason":"ok","evidence_ref":"PR#1","resolved_at":"2026-12-06T11:00:00Z"}`, "version"},
		{"missing reason", `{"item_id":"a","version":"v1","evidence_ref":"PR#1","resolved_at":"2026-12-06T11:00:00Z"}`, "reason"},
		{"multiline reason", `{"item_id":"a","version":"v1","reason":"line1\nline2","evidence_ref":"PR#1","resolved_at":"2026-12-06T11:00:00Z"}`, "reason"},
		{"missing evidence", `{"item_id":"a","version":"v1","reason":"merged","resolved_at":"2026-12-06T11:00:00Z"}`, "auditable evidence"},
		{"bad evidence scheme", `{"item_id":"a","version":"v1","reason":"merged","evidence_url":"javascript:alert(1)","resolved_at":"2026-12-06T11:00:00Z"}`, "evidence_url"},
		{"userinfo evidence url", `{"item_id":"a","version":"v1","reason":"merged","evidence_url":"https://user:pass@example.com/pr/1","resolved_at":"2026-12-06T11:00:00Z"}`, "evidence_url"},
		{"missing resolved_at", `{"item_id":"a","version":"v1","reason":"merged","evidence_ref":"PR#1"}`, "resolved_at"},
		{"bad resolved_at", `{"item_id":"a","version":"v1","reason":"merged","evidence_ref":"PR#1","resolved_at":"not-a-time"}`, "RFC 3339"},
		{"future resolved_at", `{"item_id":"a","version":"v1","reason":"merged","evidence_ref":"PR#1","resolved_at":"2026-12-06T13:00:00Z"}`, "future"},
		{"bad undo reconcile_id", `{"action":"undo","item_id":"a","reconcile_id":"c1\nbad"}`, "reconcile_id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := inboxreconcile.ParseAndValidateRequest(json.RawMessage(tc.raw), now); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestEvaluateDoneGuardMatrix(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	ver := inboxreconcile.ItemVersion("item1", "msg2")
	makeReq := func(version string, resolvedAt time.Time) inboxreconcile.ParsedRequest {
		raw, _ := json.Marshal(w.InboxReconcileRequest{
			Action:      w.InboxReconcileDone,
			ItemID:      "item1",
			Version:     version,
			Reason:      "Resolved in tracker",
			EvidenceRef: "ticket#42",
			ResolvedAt:  resolvedAt.Format(time.RFC3339),
		})
		req, err := inboxreconcile.ParseAndValidateRequest(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}

	baseTime := now.Add(-10 * time.Minute)
	baseReq := makeReq(ver, now.Add(-5*time.Minute))

	baseSnap := func() inboxreconcile.ItemSnapshot {
		return inboxreconcile.NewItemSnapshot(true, false, false, false, false, ver, baseTime, "").
			WithReply(false, "bot", "github", "action", false, false, false, false, "")
	}

	if err := inboxreconcile.EvaluateDoneGuard(baseReq, baseSnap()); err != nil {
		t.Fatalf("eligible bot item rejected: %v", err)
	}
	// Exact watermark equality is permitted.
	if err := inboxreconcile.EvaluateDoneGuard(makeReq(ver, baseTime), baseSnap()); err != nil {
		t.Fatalf("exact watermark equality rejected: %v", err)
	}

	// Watermark lock: newer follow-up arrived after resolved_at -> fail closed.
	staleWatermark := makeReq(ver, baseTime.Add(-time.Second))
	if err := inboxreconcile.EvaluateDoneGuard(staleWatermark, baseSnap()); err == nil || !strings.Contains(err.Error(), "watermark") {
		t.Fatalf("stale watermark got %v, want watermark guard error", err)
	}

	// Optimistic lock: version mismatch -> fail closed.
	if err := inboxreconcile.EvaluateDoneGuard(makeReq("deadbeef00000000", now), baseSnap()); err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("version mismatch got %v, want version mismatch error", err)
	}

	// Owed-reply guard matrix: human DM / @me group / Follow.Next must fail closed unless reply obligation is satisfied.
	owedCases := []struct {
		name string
		snap inboxreconcile.ItemSnapshot
		want string
	}{
		{
			name: "human DM without reply",
			snap: baseSnap().WithReply(true, "dm", "lark", "action", false, false, false, false, ""),
			want: "owed-reply",
		},
		{
			name: "at-me group without reply",
			snap: baseSnap().WithReply(true, "group", "lark", "action", true, false, false, false, ""),
			want: "owed-reply",
		},
		{
			name: "explicit follow next promise",
			snap: baseSnap().WithReply(false, "bot", "github", "fyi", false, true, false, true, "Send summary"),
			want: "owed-reply",
		},
		{
			name: "in-flight handling turn",
			snap: baseSnap().WithWorkflow(true, false, false),
			want: "in flight",
		},
		{
			name: "pending suggestion",
			snap: baseSnap().WithWorkflow(false, true, false),
			want: "pending suggestion",
		},
		{
			name: "unjudged owner response",
			snap: baseSnap().WithWorkflow(false, false, true),
			want: "owner response",
		},
		{
			name: "visibility excluded",
			snap: inboxreconcile.NewItemSnapshot(true, true, false, false, false, ver, baseTime, ""),
			want: "not found",
		},
		{
			name: "merged member",
			snap: inboxreconcile.NewItemSnapshot(true, false, true, false, false, ver, baseTime, ""),
			want: "merged",
		},
		{
			name: "externally routed",
			snap: inboxreconcile.NewItemSnapshot(true, false, false, true, false, ver, baseTime, ""),
			want: "externally routed",
		},
	}
	for _, tc := range owedCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := inboxreconcile.EvaluateDoneGuard(baseReq, tc.snap); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want containing %q", err, tc.want)
			}
		})
	}

	// Human DM where owner already replied passes owed-reply guard.
	repliedDM := baseSnap().WithReply(true, "dm", "lark", "action", false, true, false, false, "")
	if err := inboxreconcile.EvaluateDoneGuard(baseReq, repliedDM); err != nil {
		t.Fatalf("already-replied DM rejected: %v", err)
	}
	// FYI / noise tiers pass owed-reply guard even when canReply is true.
	fyiItem := baseSnap().WithReply(true, "dm", "mail", "fyi", false, false, false, false, "")
	if err := inboxreconcile.EvaluateDoneGuard(baseReq, fyiItem); err != nil {
		t.Fatalf("FYI item rejected: %v", err)
	}
}

type testHub struct {
	mu       sync.Mutex
	settings map[string]any
}

func (*testHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{
		Locale:    "en",
		Assistant: w.Placement{MachineID: "server", Machines: []string{"server"}},
	}, nil
}
func (*testHub) AppCall(_ context.Context, call assistant.AppCall) (json.RawMessage, error) {
	switch call.Method {
	case w.InboxConfigMethod:
		return json.RawMessage(`{}`), nil
	case w.PhoneTools:
		return json.RawMessage(`{"tools":[]}`), nil
	}
	return nil, fmt.Errorf("unexpected app call %s", call.Method)
}
func (*testHub) Tell(string, any) error                                  { return nil }
func (*testHub) Broadcast(context.Context, assistant.Broadcast)          {}
func (*testHub) InboxChanged(context.Context, w.InboxChanged)            {}
func (*testHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*testHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return nil, errors.New("no devices")
}
func (*testHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*testHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}

func TestServiceInboxReconcileEndToEndAndConcurrentRace(t *testing.T) {
	ctx := t.Context()
	svc := assistant.New(assistant.Options{Hub: &testHub{}, Modules: []modapi.Module{}})

	// Discovery: owner conversation lists inbox_reconcile; empty session does not.
	ownerTools := svc.ToolsFor(ctx, "server", "main")
	if !slices.ContainsFunc(ownerTools, func(tl proto.Tool) bool { return tl.Name == inboxreconcile.ToolName }) {
		t.Fatal("owner conversation did not discover inbox_reconcile")
	}
	if slices.ContainsFunc(svc.ToolsFor(ctx, "", ""), func(tl proto.Tool) bool { return tl.Name == inboxreconcile.ToolName }) {
		t.Fatal("empty caller should not discover inbox_reconcile")
	}

	now := time.Now().UTC().Truncate(time.Second)
	updatedAt := now.Add(-2 * time.Minute)
	round := w.InboxRound{
		Epoch: "ep1",
		Seq:   1,
		Round: w.RoundFull,
		Sources: []w.InboxSource{{
			ID: "github", Name: "GitHub",
			Things: []connector.InboxThing{
				{
					Thread: "org/repo#101", Kind: assistant.KindBot, Title: "PR #101 merged",
					Sender: "bot", Preview: "Merged cleanly", Last: "evt-1", At: updatedAt,
				},
				{
					Thread: "org/repo#102", Kind: assistant.KindDM, Title: "Please reply to question",
					Sender: "alice", Preview: "Can you confirm?", Last: "evt-2", At: updatedAt,
					CanReply: true,
				},
			},
		}},
	}
	if err := svc.InboxCollected(ctx, round); err != nil {
		t.Fatalf("InboxCollected: %v", err)
	}

	// Read listed items via HTTP to get exact IDs and optimistic-lock versions.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/inbox?sources=all", nil)
	req.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/inbox: %d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []assistant.InboxItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode inbox list: %v", err)
	}
	byThread := map[string]assistant.InboxItem{}
	for _, it := range list.Items {
		if it.Connector != nil {
			byThread[it.Connector.Thread] = it
		}
	}
	botItem, okBot := byThread["org/repo#101"]
	dmItem, okDM := byThread["org/repo#102"]
	if !okBot || !okDM {
		t.Fatalf("missing seeded items: %+v", byThread)
	}

	callTool := func(session string, payload any) proto.ToolResult {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return svc.Tool(ctx, assistant.ToolCall{
			MachineID: "server",
			SessionID: session,
			Name:      inboxreconcile.ToolName,
			Arguments: raw,
		})
	}

	// 1. Owed-reply item MUST be refused fail-closed.
	dmRes := callTool("main", w.InboxReconcileRequest{
		Action:      w.InboxReconcileDone,
		ItemID:      w.ExternalInboxItemID(dmItem.ID),
		Version:     dmItem.Version,
		Reason:      "Resolved externally",
		EvidenceURL: "https://github.com/org/repo/pull/102",
		ResolvedAt:  now.Format(time.RFC3339),
	})
	if !dmRes.IsError || !strings.Contains(dmRes.Content[0].Text, "owed-reply") {
		t.Fatalf("owed-reply DM was not refused: %+v", dmRes)
	}

	// 2. Stale watermark MUST be refused fail-closed.
	staleRes := callTool("main", w.InboxReconcileRequest{
		Action:      w.InboxReconcileDone,
		ItemID:      w.ExternalInboxItemID(botItem.ID),
		Version:     botItem.Version,
		Reason:      "PR merged",
		EvidenceURL: "https://github.com/org/repo/pull/101",
		ResolvedAt:  updatedAt.Add(-time.Minute).Format(time.RFC3339),
	})
	if !staleRes.IsError || !strings.Contains(staleRes.Content[0].Text, "watermark") {
		t.Fatalf("stale watermark was not refused: %+v", staleRes)
	}

	// 3. Concurrent reconciliation under -race: exactly one wins changed=true, others either see idempotent changed=false or fail-closed pending-filing conflict.
	const workers = 6
	type workerOutcome struct {
		res     w.InboxReconcileResult
		pending bool
	}
	results := make([]workerOutcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res := callTool("main", w.InboxReconcileRequest{
				Action:      w.InboxReconcileDone,
				ItemID:      w.ExternalInboxItemID(botItem.ID),
				Version:     botItem.Version,
				Reason:      "Pull request merged",
				EvidenceURL: "https://github.com/org/repo/pull/101",
				ResolvedAt:  now.Format(time.RFC3339),
			})
			if res.IsError {
				if strings.Contains(res.Content[0].Text, "pending filing write") {
					results[idx].pending = true
					return
				}
				t.Errorf("worker %d failed unexpectedly: %s", idx, res.Content[0].Text)
				return
			}
			if err := json.Unmarshal([]byte(res.Content[0].Text), &results[idx].res); err != nil {
				t.Errorf("worker %d decode: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	changedCount := 0
	var undoHandle *w.InboxReconcileUndoHandle
	for _, o := range results {
		if o.pending {
			continue
		}
		if !o.res.Done {
			t.Fatalf("expected Done=true, got %+v", o.res)
		}
		if o.res.Changed {
			changedCount++
			undoHandle = o.res.Undo
		}
	}
	if changedCount != 1 || undoHandle == nil || undoHandle.ReconcileID == "" {
		t.Fatalf("expected exactly 1 changed winner with undo handle, got changed=%d undo=%+v", changedCount, undoHandle)
	}

	// Sequential replay after filing settles returns idempotent changed=false, done=true.
	replayRes := callTool("main", w.InboxReconcileRequest{
		Action:      w.InboxReconcileDone,
		ItemID:      w.ExternalInboxItemID(botItem.ID),
		Version:     botItem.Version,
		Reason:      "Pull request merged",
		EvidenceURL: "https://github.com/org/repo/pull/101",
		ResolvedAt:  now.Format(time.RFC3339),
	})
	if replayRes.IsError {
		t.Fatalf("idempotent replay failed: %s", replayRes.Content[0].Text)
	}
	var replayed w.InboxReconcileResult
	if err := json.Unmarshal([]byte(replayRes.Content[0].Text), &replayed); err != nil {
		t.Fatalf("decode replay: %v", err)
	}
	if replayed.Changed || !replayed.Done {
		t.Fatalf("expected changed=false done=true on replay, got %+v", replayed)
	}

	// Verify auditable evidence persisted on the Inbox item's ChainDone entry.
	getRec := httptest.NewRecorder()
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/inbox/"+botItem.ID, nil)
	getReq.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(getRec, getReq)
	var detail assistant.InboxItem
	if err := json.Unmarshal(getRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode item detail: %v", err)
	}
	if detail.DoneAt == nil || detail.DoneBy != "manager" {
		t.Fatalf("item not reconciled as expected: done_at=%v done_by=%q", detail.DoneAt, detail.DoneBy)
	}
	if len(detail.Chain) == 0 || !strings.Contains(detail.Chain[len(detail.Chain)-1].Detail, "https://github.com/org/repo/pull/101") {
		t.Fatalf("missing auditable evidence in chain: %+v", detail.Chain)
	}

	// 4. Undo with wrong reconcile_id fails closed.
	badUndo := callTool("main", w.InboxReconcileRequest{
		Action:      w.InboxReconcileUndo,
		ItemID:      w.ExternalInboxItemID(botItem.ID),
		ReconcileID: "c999",
	})
	if !badUndo.IsError || !strings.Contains(badUndo.Content[0].Text, "reconcile_id") {
		t.Fatalf("mismatched reconcile_id was not refused: %+v", badUndo)
	}

	// 5. Undo with exact handle reopens the item cleanly.
	undoRes := callTool("main", w.InboxReconcileRequest{
		Action:      undoHandle.Action,
		ItemID:      undoHandle.ItemID,
		ReconcileID: undoHandle.ReconcileID,
	})
	if undoRes.IsError {
		t.Fatalf("undo failed: %s", undoRes.Content[0].Text)
	}
	var undone w.InboxReconcileResult
	if err := json.Unmarshal([]byte(undoRes.Content[0].Text), &undone); err != nil {
		t.Fatalf("decode undo: %v", err)
	}
	if !undone.Changed || undone.Done {
		t.Fatalf("unexpected undo result: %+v", undone)
	}

	// 6. Re-reconcile and verify standard HTTP POST /api/v1/inbox/{id}/done {"done":false} also undoes cleanly.
	reDone := callTool("main", w.InboxReconcileRequest{
		Action:      w.InboxReconcileDone,
		ItemID:      w.ExternalInboxItemID(botItem.ID),
		Version:     botItem.Version,
		Reason:      "Pull request merged",
		EvidenceRef: "org/repo#101",
		ResolvedAt:  now.Format(time.RFC3339),
	})
	if reDone.IsError {
		t.Fatalf("re-reconcile failed: %s", reDone.Content[0].Text)
	}
	httpUndoRec := httptest.NewRecorder()
	httpUndoReq := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+botItem.ID+"/done", strings.NewReader(`{"done":false}`))
	httpUndoReq.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(httpUndoRec, httpUndoReq)
	if httpUndoRec.Code != http.StatusOK {
		t.Fatalf("HTTP undo failed: %d %s", httpUndoRec.Code, httpUndoRec.Body.String())
	}
	var reopened assistant.InboxItem
	if err := json.Unmarshal(httpUndoRec.Body.Bytes(), &reopened); err != nil {
		t.Fatalf("decode HTTP undo: %v", err)
	}
	if reopened.DoneAt != nil {
		t.Fatalf("item still done after HTTP undo: %+v", reopened.DoneAt)
	}
}

type failingReconcileStore struct {
	mu       sync.RWMutex
	items    map[string][]byte
	settings map[string][]byte
	failPut  error
}

func (s *failingReconcileStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.RLock()
	raw, ok := s.settings[key]
	s.mu.RUnlock()
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}
func (s *failingReconcileStore) PutSetting(_ context.Context, key string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.settings == nil {
		s.settings = map[string][]byte{}
	}
	s.settings[key] = raw
	s.mu.Unlock()
	return nil
}
func (s *failingReconcileStore) PutPlacement(context.Context, db.PlacementRow) error {
	return nil
}
func (s *failingReconcileStore) PutModelRouting(context.Context, db.ModelRoutingRow) error {
	return nil
}
func (s *failingReconcileStore) CreateTaskPlan(context.Context, db.TaskPlanRow) error { return nil }
func (s *failingReconcileStore) TaskPlan(context.Context, string) (*db.TaskPlanRow, error) {
	return nil, db.ErrTaskPlanNotFound
}
func (s *failingReconcileStore) TaskPlansByID(context.Context, []string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (s *failingReconcileStore) TaskPlans(context.Context, string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (s *failingReconcileStore) UpdateTaskPlan(context.Context, string, string, string, json.RawMessage, time.Time) (bool, error) {
	return false, nil
}
func (s *failingReconcileStore) AppendFeed(context.Context, db.FeedRow) error { return nil }
func (s *failingReconcileStore) Feed(context.Context, string, time.Time, int) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *failingReconcileStore) FeedItem(context.Context, string) (*db.FeedRow, error) {
	return nil, nil
}
func (s *failingReconcileStore) MarkFeedSent(context.Context, string, string, time.Time, json.RawMessage) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *failingReconcileStore) FeedByRef(context.Context, string, []string, int) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *failingReconcileStore) PutInboxItem(_ context.Context, id string, data []byte, _ time.Time, _ *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failPut != nil {
		return s.failPut
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	s.items[id] = cp
	return nil
}
func (s *failingReconcileStore) InboxItems(_ context.Context, _ time.Time, each func([]byte) error) error {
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
func (s *failingReconcileStore) StoredInboxSources(context.Context) ([]string, error) {
	return nil, nil
}

func (s *failingReconcileStore) StoredInboxSourceLabels(context.Context) ([]db.InboxSourceLabel, error) {
	return nil, nil
}
func (s *failingReconcileStore) DoneInboxItems(context.Context, db.InboxDoneQuery) ([]db.InboxRow, error) {
	return nil, nil
}
func (s *failingReconcileStore) DoneInboxDays(context.Context, string, bool) ([]db.InboxDay, error) {
	return nil, nil
}
func (s *failingReconcileStore) DoneInboxItemsByID(context.Context, []string) ([][]byte, error) {
	return nil, nil
}
func (s *failingReconcileStore) PurgeInboxItems(context.Context, time.Time) (int64, error) {
	return 0, nil
}
func (s *failingReconcileStore) DeleteInboxSource(context.Context, string, []string) ([]string, error) {
	return nil, nil
}

func TestInboxReconcileFailedSaveRestoresFollow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	updatedAt := now.Add(-10 * time.Minute)
	checkAt := now.Add(4 * time.Hour)

	seeded := assistant.InboxItem{
		ID:        "gh:follow:77",
		Source:    "github",
		Kind:      assistant.KindBot,
		Title:     "PR #77 waiting for checks",
		Tier:      assistant.TierFYI,
		TriagedAt: "1",
		Last:      "1",
		StartedAt: updatedAt,
		UpdatedAt: updatedAt,
		Follow: &assistant.InboxFollow{
			Who:     "CI",
			CheckAt: &checkAt,
			Due:     true,
		},
	}
	raw, err := json.Marshal(seeded)
	if err != nil {
		t.Fatal(err)
	}
	st := &failingReconcileStore{
		items:   map[string][]byte{seeded.ID: raw},
		failPut: errors.New("simulated storage outage"),
	}
	svc := assistant.New(assistant.Options{
		Hub:     &testHub{},
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
	})

	getDetail := func() assistant.InboxItem {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/inbox/"+seeded.ID, nil)
		req.Header.Set(assistant.RoleHeader, "full")
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET item: status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out assistant.InboxItem
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode item: %v", err)
		}
		return out
	}

	before := getDetail()
	if before.Follow == nil || before.Follow.CheckAt == nil || !before.Follow.CheckAt.Equal(checkAt) || !before.Follow.Due {
		t.Fatalf("seeded item missing follow schedule: %+v", before.Follow)
	}

	args, _ := json.Marshal(w.InboxReconcileRequest{
		Action:      w.InboxReconcileDone,
		ItemID:      w.ExternalInboxItemID(before.ID),
		Version:     before.Version,
		Reason:      "Pull request merged",
		EvidenceURL: "https://github.com/org/repo/pull/77",
		ResolvedAt:  now.Format(time.RFC3339),
	})

	// When persistence fails, the tool must return an error and restore DoneAt, Follow.CheckAt, Follow.Due, and Chain.
	failRes := svc.Tool(t.Context(), assistant.ToolCall{
		SessionID: "main",
		Name:      inboxreconcile.ToolName,
		Arguments: args,
	})
	if !failRes.IsError {
		t.Fatalf("expected error on failed save, got success: %+v", failRes)
	}
	if strings.Contains(failRes.Content[0].Text, "guard") || strings.Contains(failRes.Content[0].Text, "suggestion") || strings.Contains(failRes.Content[0].Text, "watermark") {
		t.Fatalf("expected persistence error, got guard error: %s", failRes.Content[0].Text)
	}
	afterFail := getDetail()
	if afterFail.DoneAt != nil || afterFail.DoneBy != "" {
		t.Fatalf("failed save left done marker: done_at=%v done_by=%q", afterFail.DoneAt, afterFail.DoneBy)
	}
	if afterFail.Follow == nil || afterFail.Follow.CheckAt == nil || !afterFail.Follow.CheckAt.Equal(checkAt) || !afterFail.Follow.Due {
		t.Fatalf("failed save did not restore Follow schedule: %+v", afterFail.Follow)
	}
	if len(afterFail.Chain) != len(before.Chain) {
		t.Fatalf("failed save left chain mutation: before=%d after=%d", len(before.Chain), len(afterFail.Chain))
	}

	// Once storage recovers, retrying the same reconcile call succeeds and clears Follow.CheckAt/Due.
	st.mu.Lock()
	st.failPut = nil
	st.mu.Unlock()
	okRes := svc.Tool(t.Context(), assistant.ToolCall{
		SessionID: "main",
		Name:      inboxreconcile.ToolName,
		Arguments: args,
	})
	if okRes.IsError {
		t.Fatalf("retry after storage recovery failed: %s", okRes.Content[0].Text)
	}
	afterOK := getDetail()
	if afterOK.DoneAt == nil || afterOK.Follow == nil || afterOK.Follow.CheckAt != nil || afterOK.Follow.Due {
		t.Fatalf("reconcile after recovery did not settle cleanly: done=%v follow=%+v", afterOK.DoneAt, afterOK.Follow)
	}
}

type mcpTestDevices struct {
	assistant.Devices
	machine string
}

func (d mcpTestDevices) Has(id string) bool         { return id == d.machine }
func (d mcpTestDevices) Canonical(id string) string { return id }
func (d mcpTestDevices) List() []devices.Summary    { return []devices.Summary{{ID: d.machine}} }
func (d mcpTestDevices) ConnectedNodeIDs() []string { return []string{d.machine} }
func (d mcpTestDevices) Summary(id string) (devices.Summary, bool) {
	return devices.Summary{ID: id}, id == d.machine
}
func (d mcpTestDevices) Session(string, string) (proto.Session, bool) { return proto.Session{}, false }
func (d mcpTestDevices) Sessions(string) ([]proto.Session, bool)      { return nil, true }

func TestInboxReconcileMCPCallDispatchAndAuthorizationRace(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	updatedAt := now.Add(-5 * time.Minute)
	const machine = "server"

	seeded := assistant.InboxItem{
		ID:        "gh:mcp:24643",
		Source:    "github",
		Kind:      assistant.KindBot,
		Title:     "PR #24643 merged",
		Tier:      assistant.TierFYI,
		TriagedAt: "1",
		Last:      "1",
		StartedAt: updatedAt,
		UpdatedAt: updatedAt,
	}
	itemRaw, err := json.Marshal(seeded)
	if err != nil {
		t.Fatal(err)
	}
	guestRaw, err := json.Marshal(map[string]any{
		"guest-conv": map[string]any{
			"machine_id": machine,
			"tools":      []string{inboxreconcile.ToolName},
			"at":         now.Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tasksRaw, err := json.Marshal([]map[string]any{{
		"id":             "rt-page-1",
		"page_id":        "page-1",
		"run_machine_id": machine,
		"run_session_id": "page-routine-1",
	}})
	if err != nil {
		t.Fatal(err)
	}

	st := &failingReconcileStore{
		items: map[string][]byte{seeded.ID: itemRaw},
		settings: map[string][]byte{
			"assistant":        []byte(`{"machine_id":"server"}`),
			"assistant.guests": guestRaw,
			"assistant.tasks":  tasksRaw,
		},
	}
	svc := assistant.New(assistant.Options{
		Hub:     &testHub{},
		Store:   func() assistant.Store { return st },
		Devices: mcpTestDevices{machine: machine},
		Modules: []modapi.Module{},
	})

	getDetail := func() assistant.InboxItem {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/inbox/"+seeded.ID, nil)
		req.Header.Set(assistant.RoleHeader, "full")
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET item: status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out assistant.InboxItem
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode item: %v", err)
		}
		return out
	}

	mcpTools := func(session string, isAssistant, guest bool) []proto.Tool {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			"session_id": session,
			"assistant":  isAssistant,
			"guest":      guest,
		})
		if err != nil {
			t.Fatal(err)
		}
		out, handled, err := svc.NodeRequest(ctx, machine, "mcp.tools", raw)
		if err != nil || !handled {
			t.Fatalf("mcp.tools(%s): handled=%v err=%v", session, handled, err)
		}
		tools, ok := out.(map[string]any)["tools"].([]proto.Tool)
		if !ok {
			t.Fatalf("mcp.tools(%s): unexpected payload %T", session, out)
		}
		return tools
	}

	mcpCall := func(payload map[string]any) (proto.ToolResult, error) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return proto.ToolResult{}, err
		}
		out, handled, err := svc.NodeRequest(ctx, machine, "mcp.call", raw)
		if err != nil {
			return proto.ToolResult{}, err
		}
		if !handled {
			return proto.ToolResult{}, errors.New("mcp.call was not handled")
		}
		res, ok := out.(proto.ToolResult)
		if !ok {
			return proto.ToolResult{}, fmt.Errorf("unexpected mcp.call output type %T", out)
		}
		return res, nil
	}

	// Discovery via mcp.tools: owner assistant conversation sees inbox_reconcile; unauthorized callers do not.
	if !slices.ContainsFunc(mcpTools("conv-owner", true, false), func(tl proto.Tool) bool { return tl.Name == inboxreconcile.ToolName }) {
		t.Fatal("owner assistant conversation did not discover inbox_reconcile via mcp.tools")
	}
	if slices.ContainsFunc(mcpTools("page-routine-1", true, false), func(tl proto.Tool) bool { return tl.Name == inboxreconcile.ToolName }) {
		t.Fatal("page routine conversation should not discover inbox_reconcile via mcp.tools")
	}
	if slices.ContainsFunc(mcpTools("agent-1", false, false), func(tl proto.Tool) bool { return tl.Name == inboxreconcile.ToolName }) {
		t.Fatal("non-assistant coding agent should not discover inbox_reconcile via mcp.tools")
	}

	before := getDetail()
	doneArgs, err := json.Marshal(w.InboxReconcileRequest{
		Action:      w.InboxReconcileDone,
		ItemID:      w.ExternalInboxItemID(before.ID),
		Version:     before.Version,
		Reason:      "Pull request merged",
		EvidenceURL: "https://github.com/org/repo/pull/24643",
		ResolvedAt:  now.Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Unauthorized callers via real mcp.call (mcpCallWithOrigin) must all be refused without mutating the item.
	denied := []struct {
		name    string
		payload map[string]any
		wantSub string
	}{
		{
			name: "non-assistant agent",
			payload: map[string]any{
				"session_id": "agent-1", "assistant": false,
				"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
			},
			wantSub: "unknown tool",
		},
		{
			name: "registered guest conversation",
			payload: map[string]any{
				"session_id": "guest-conv", "assistant": true,
				"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
			},
			wantSub: "unknown tool",
		},
		{
			name: "guest hint conversation",
			payload: map[string]any{
				"session_id": "guest-hint", "assistant": true, "guest": true,
				"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
			},
			wantSub: "unknown tool",
		},
		{
			name: "page routine conversation",
			payload: map[string]any{
				"session_id": "page-routine-1", "assistant": true,
				"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
			},
			wantSub: "owner's own assistant conversations",
		},
		{
			name: "inbox model call",
			payload: map[string]any{
				"session_id": "inbox-model-1", "assistant": true, "origin": assistant.OriginInbox,
				"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
			},
		},
		{
			name: "empty session",
			payload: map[string]any{
				"session_id": "", "assistant": true,
				"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
			},
			wantSub: "owner's own assistant conversations",
		},
	}
	for _, tc := range denied {
		res, callErr := mcpCall(tc.payload)
		if callErr != nil {
			t.Fatalf("%s: NodeRequest err=%v", tc.name, callErr)
		}
		if !res.IsError {
			t.Fatalf("%s: expected error refusal, got success: %+v", tc.name, res)
		}
		if tc.wantSub != "" && (len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, tc.wantSub)) {
			t.Fatalf("%s: got %+v, want text containing %q", tc.name, res.Content, tc.wantSub)
		}
	}
	if cur := getDetail(); cur.DoneAt != nil {
		t.Fatalf("unauthorized mcp.call mutated inbox item: done_at=%v", cur.DoneAt)
	}

	// Eligible owner assistant conversation invoking mcp.call executes inbox_reconcile end-to-end (done -> undo),
	// racing alongside unauthorized callers under -race.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, callErr := mcpCall(map[string]any{
				"session_id": "agent-race", "assistant": false,
				"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
			})
			if callErr != nil || !res.IsError {
				t.Errorf("concurrent non-assistant call should fail: err=%v res=%+v", callErr, res)
			}
		}()
	}

	doneRes, err := mcpCall(map[string]any{
		"session_id": "conv-owner", "assistant": true,
		"name": inboxreconcile.ToolName, "args": json.RawMessage(doneArgs),
	})
	wg.Wait()
	if err != nil {
		t.Fatalf("owner mcp.call done err=%v", err)
	}
	if doneRes.IsError {
		t.Fatalf("owner mcp.call done failed: %+v", doneRes.Content)
	}
	var doneOut w.InboxReconcileResult
	if err := json.Unmarshal([]byte(doneRes.Content[0].Text), &doneOut); err != nil {
		t.Fatalf("decode done result: %v (%s)", err, doneRes.Content[0].Text)
	}
	if !doneOut.Changed || doneOut.Action != w.InboxReconcileDone || doneOut.ReconcileID == "" || doneOut.Undo == nil {
		t.Fatalf("unexpected done result: %+v", doneOut)
	}
	if cur := getDetail(); cur.DoneAt == nil {
		t.Fatal("item not marked done after owner mcp.call")
	}

	// Undo via real mcp.call restores the item to open.
	undoArgs, err := json.Marshal(w.InboxReconcileRequest{
		Action:      w.InboxReconcileUndo,
		ItemID:      w.ExternalInboxItemID(before.ID),
		Version:     doneOut.Version,
		ReconcileID: doneOut.ReconcileID,
		Reason:      "Reopen after follow-up",
	})
	if err != nil {
		t.Fatal(err)
	}
	undoRes, err := mcpCall(map[string]any{
		"session_id": "conv-owner", "assistant": true,
		"name": inboxreconcile.ToolName, "args": json.RawMessage(undoArgs),
	})
	if err != nil {
		t.Fatalf("owner mcp.call undo err=%v", err)
	}
	if undoRes.IsError {
		t.Fatalf("owner mcp.call undo failed: %+v", undoRes.Content)
	}
	if cur := getDetail(); cur.DoneAt != nil {
		t.Fatalf("item still done after owner mcp.call undo: %+v", cur.DoneAt)
	}
}
