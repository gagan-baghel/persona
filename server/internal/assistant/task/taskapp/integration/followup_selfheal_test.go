package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	testFollowMachine    = "host-1"
	testOfflineMachine   = "host-offline"
	testFollowSupervisor = "lead-chat"
)

// persistedMark mirrors the on-disk shape of inboxTaskEventMark for inspecting WakeAt persistence.
type persistedMark struct {
	TaskID string     `json:"task_id"`
	Key    string     `json:"key"`
	WakeAt *time.Time `json:"wake_at,omitempty"`
}

type persistedInboxSnapshot struct {
	assistant.InboxItem
	TaskEventMarks []persistedMark `json:"task_event_marks,omitempty"`
}

// memFollowUpStore is an in-memory platform.Store + inboxStore + inboxTaskLinkStateReader
// so full Fix D end-to-end tests run under -race without requiring an external PostgreSQL binary.
type memFollowUpStore struct {
	mu         sync.RWMutex
	inboxHeld  bool
	settings   map[string][]byte
	items      map[string][]byte
	putCounts  map[string]int
	linkStates map[[2]string]string
}

func newMemFollowUpStore(t *testing.T, seed ...assistant.InboxItem) *memFollowUpStore {
	t.Helper()
	st := &memFollowUpStore{
		inboxHeld: len(seed) == 0,
		settings: map[string][]byte{
			"assistant": []byte(`{"tasks_kernel":true,"todos_v2":true,"machine_id":"host-1","main":"main-chat","leaders":["lead-chat"]}`),
		},
		items:      make(map[string][]byte, len(seed)),
		putCounts:  map[string]int{},
		linkStates: map[[2]string]string{},
	}
	for _, it := range seed {
		st.seedItem(t, it)
	}
	return st
}

func (s *memFollowUpStore) unlockInbox() {
	s.mu.Lock()
	s.inboxHeld = false
	s.mu.Unlock()
}

func (s *memFollowUpStore) seedItem(t *testing.T, it assistant.InboxItem) {
	t.Helper()
	raw, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.items[it.ID] = raw
	s.mu.Unlock()
}

func (s *memFollowUpStore) setLinkState(taskID, itemID, state string) {
	s.mu.Lock()
	s.linkStates[[2]string{taskID, itemID}] = state
	s.mu.Unlock()
}

func (s *memFollowUpStore) loadItem(t *testing.T, id string) persistedInboxSnapshot {
	t.Helper()
	s.mu.RLock()
	raw := append([]byte(nil), s.items[id]...)
	s.mu.RUnlock()
	if len(raw) == 0 {
		t.Fatalf("persisted inbox item %q not found", id)
	}
	var out persistedInboxSnapshot
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal persisted item %q: %v", id, err)
	}
	return out
}

func (s *memFollowUpStore) putCount(id string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.putCounts[id]
}

func (s *memFollowUpStore) mutateStoredItem(t *testing.T, id string, fn func(*assistant.InboxItem)) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var it assistant.InboxItem
	if err := json.Unmarshal(s.items[id], &it); err != nil {
		t.Fatal(err)
	}
	fn(&it)
	raw, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	s.items[id] = raw
}

func (s *memFollowUpStore) GetInboxTaskLinkState(_ context.Context, taskID, linkID, inboxItemID string) (db.TaskLinkRow, bool, error) {
	s.mu.RLock()
	state, ok := s.linkStates[[2]string{taskID, inboxItemID}]
	s.mu.RUnlock()
	if !ok {
		return db.TaskLinkRow{}, false, nil
	}
	return db.TaskLinkRow{ID: linkID, TaskID: taskID, State: state}, true, nil
}

func (s *memFollowUpStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.RLock()
	raw, ok := s.settings[key]
	s.mu.RUnlock()
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (s *memFollowUpStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.settings[key] = raw
	s.mu.Unlock()
	return nil
}

func (s *memFollowUpStore) PutPlacement(context.Context, db.PlacementRow) error       { return nil }
func (s *memFollowUpStore) PutModelRouting(context.Context, db.ModelRoutingRow) error { return nil }
func (s *memFollowUpStore) CreateTaskPlan(context.Context, db.TaskPlanRow) error      { return nil }
func (s *memFollowUpStore) TaskPlan(context.Context, string) (*db.TaskPlanRow, error) {
	return nil, db.ErrTaskPlanNotFound
}
func (s *memFollowUpStore) TaskPlansByID(context.Context, []string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (s *memFollowUpStore) TaskPlans(context.Context, string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (s *memFollowUpStore) UpdateTaskPlan(context.Context, string, string, string, json.RawMessage, time.Time) (bool, error) {
	return false, nil
}
func (s *memFollowUpStore) AppendFeed(context.Context, db.FeedRow) error { return nil }
func (s *memFollowUpStore) Feed(context.Context, string, time.Time, int) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *memFollowUpStore) FeedItem(context.Context, string) (*db.FeedRow, error) { return nil, nil }
func (s *memFollowUpStore) MarkFeedSent(context.Context, string, string, time.Time, json.RawMessage) ([]db.FeedRow, error) {
	return nil, nil
}
func (s *memFollowUpStore) FeedByRef(context.Context, string, []string, int) ([]db.FeedRow, error) {
	return nil, nil
}

func (s *memFollowUpStore) PutInboxItem(_ context.Context, id string, data []byte, _ time.Time, _ *time.Time) error {
	cp := make([]byte, len(data))
	copy(cp, data)
	s.mu.Lock()
	s.items[id] = cp
	s.putCounts[id]++
	s.mu.Unlock()
	return nil
}

func (s *memFollowUpStore) InboxItems(_ context.Context, _ time.Time, each func([]byte) error) error {
	s.mu.RLock()
	if s.inboxHeld {
		s.mu.RUnlock()
		return errors.New("test inbox seed not unlocked yet")
	}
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

func (s *memFollowUpStore) StoredInboxSources(context.Context) ([]string, error) { return nil, nil }
func (s *memFollowUpStore) StoredInboxSourceLabels(context.Context) ([]db.InboxSourceLabel, error) {
	return nil, nil
}
func (s *memFollowUpStore) DoneInboxItems(context.Context, db.InboxDoneQuery) ([]db.InboxRow, error) {
	return nil, nil
}
func (s *memFollowUpStore) DoneInboxDays(context.Context, string, bool) ([]db.InboxDay, error) {
	return nil, nil
}
func (s *memFollowUpStore) DoneInboxItemsByID(context.Context, []string) ([][]byte, error) {
	return nil, nil
}
func (s *memFollowUpStore) PurgeInboxItems(context.Context, time.Time) (int64, error) { return 0, nil }
func (s *memFollowUpStore) DeleteInboxSource(context.Context, string, []string) ([]string, error) {
	return nil, nil
}

type followUpTestHub struct {
	handoffTestHub
	machMu       sync.RWMutex
	offline      map[string]bool
	sessionsErrs map[string]error
	cards        map[string]bool
}

func newFollowUpTestHub() *followUpTestHub {
	h := &followUpTestHub{
		offline:      map[string]bool{testOfflineMachine: true},
		sessionsErrs: map[string]error{},
		cards:        map[string]bool{},
	}
	h.setInboxConfig(json.RawMessage(`{"agent":{"enabled":true,"concurrency":4}}`), nil)
	return h
}

func (h *followUpTestHub) Tell(event string, params any) error {
	if event == w.EventFleetInteraction {
		if fi, ok := params.(w.FleetInteraction); ok {
			h.machMu.Lock()
			h.cards[fi.Interaction.ID] = true
			h.machMu.Unlock()
		}
	}
	return nil
}

func (h *followUpTestHub) hasCard(id string) bool {
	h.machMu.RLock()
	defer h.machMu.RUnlock()
	return h.cards[id]
}

func (h *followUpTestHub) Hello(context.Context) (w.Hello, error) {
	return w.Hello{
		Locale:    "en",
		Owner:     "Alex",
		Assistant: w.Placement{MachineID: testFollowMachine},
	}, nil
}

func (h *followUpTestHub) setHostSessions(list ...proto.Session) {
	h.sessMu.Lock()
	h.sessions = append([]proto.Session(nil), list...)
	for i := range h.sessions {
		if h.sessions[i].MachineID == "" {
			h.sessions[i].MachineID = testFollowMachine
		}
	}
	h.sessMu.Unlock()
}

func (h *followUpTestHub) setMachineOffline(machine string, offline bool) {
	h.machMu.Lock()
	h.offline[machine] = offline
	h.machMu.Unlock()
}

func (h *followUpTestHub) isMachineOffline(machine string) bool {
	h.machMu.RLock()
	defer h.machMu.RUnlock()
	return h.offline[machine]
}

func (h *followUpTestHub) setSessionsErr(machine string, err error) {
	h.machMu.Lock()
	if err == nil {
		delete(h.sessionsErrs, machine)
	} else {
		h.sessionsErrs[machine] = err
	}
	h.machMu.Unlock()
}

func (h *followUpTestHub) sessionsForMachine(machine string) []proto.Session {
	h.sessMu.Lock()
	defer h.sessMu.Unlock()
	var out []proto.Session
	for _, s := range h.sessions {
		if s.MachineID == machine {
			out = append(out, s)
		}
	}
	return out
}

func (h *followUpTestHub) DeviceCall(ctx context.Context, call w.DeviceCall) (json.RawMessage, error) {
	if call.Method == w.DeviceDevicesList {
		return json.RawMessage(`{"devices":[{"id":"host-1","name":"Host 1","online":true},{"id":"host-offline","name":"Offline Host","online":false}]}`), nil
	}
	if call.Method == w.DeviceSessionsList {
		h.machMu.RLock()
		err := h.sessionsErrs[call.Device]
		offline := h.offline[call.Device]
		h.machMu.RUnlock()
		if err != nil {
			return nil, err
		}
		if offline {
			return nil, errors.New("machine unreachable")
		}
		return json.Marshal(map[string]any{"sessions": h.sessionsForMachine(call.Device)})
	}
	return h.handoffTestHub.DeviceCall(ctx, call)
}

// followUpTestDevices registers testFollowMachine (online) and testOfflineMachine (offline) on the
// assistant's local fleet so NodeRequest("mcp.call") and Service.localSessions both read live sessions
// directly from followUpTestHub without shadowing hub.setHostSessions.
type followUpTestDevices struct {
	*devices.Devices
	hub *followUpTestHub
}

func (d *followUpTestDevices) knownMachine(id string) bool {
	return id == testFollowMachine || id == testOfflineMachine
}

func (d *followUpTestDevices) Has(id string) bool         { return d.knownMachine(id) }
func (d *followUpTestDevices) Canonical(id string) string { return id }

func (d *followUpTestDevices) Summary(id string) (devices.Summary, bool) {
	if !d.knownMachine(id) {
		return devices.Summary{}, false
	}
	online := !d.hub.isMachineOffline(id)
	return devices.Summary{ID: id, Name: id, Online: online, Reachable: online}, true
}

func (d *followUpTestDevices) List() []devices.Summary {
	var out []devices.Summary
	for _, id := range []string{testFollowMachine, testOfflineMachine} {
		if s, ok := d.Summary(id); ok {
			out = append(out, s)
		}
	}
	return out
}

func (d *followUpTestDevices) ConnectedNodeIDs() []string {
	var out []string
	for _, id := range []string{testFollowMachine, testOfflineMachine} {
		if !d.hub.isMachineOffline(id) {
			out = append(out, id)
		}
	}
	return out
}

func (d *followUpTestDevices) Shown(id string) (devices.Shown, bool) {
	if !d.knownMachine(id) {
		return devices.Shown{}, false
	}
	return devices.Shown{Listed: !d.hub.isMachineOffline(id)}, true
}

func (d *followUpTestDevices) Sessions(id string) ([]proto.Session, bool) {
	if !d.knownMachine(id) {
		return nil, false
	}
	return d.hub.sessionsForMachine(id), true
}

func (d *followUpTestDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	list, ok := d.Sessions(id)
	if !ok {
		return dst, false
	}
	return append(dst, list...), true
}

func (d *followUpTestDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	list, ok := d.Sessions(id)
	if !ok {
		return nil, false
	}
	var out []proto.Session
	for i := range list {
		if keep(&list[i]) {
			out = append(out, list[i])
		}
	}
	return out, true
}

func (d *followUpTestDevices) Session(id, session string) (proto.Session, bool) {
	for _, s := range d.hub.sessionsForMachine(id) {
		if s.SessionID == session {
			return s, true
		}
	}
	return proto.Session{}, false
}

func (d *followUpTestDevices) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	return d.hub.DeviceCall(ctx, w.DeviceCall{Device: id, Method: method, Params: params})
}

func newTestFollowUpService(t *testing.T, hub *followUpTestHub, st assistant.Store) *assistant.Service {
	t.Helper()
	return assistant.New(assistant.Options{
		Hub:     hub,
		Devices: &followUpTestDevices{Devices: devices.New(devices.Options{}), hub: hub},
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
	})
}

func createTestTask(t *testing.T, svc *assistant.Service, title string) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"title":     title,
		"item_type": db.ItemTypeTask,
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{
		MachineID: testFollowMachine,
		SessionID: testFollowSupervisor,
		Name:      "todo_create",
		Arguments: raw,
	}); res.IsError {
		t.Fatalf("todo_create(%q) failed: %+v", title, res.Content)
	}
	list := httpJSON[struct {
		Todos []assistant.Todo `json:"todos"`
	}](t, svc, http.MethodGet, "/api/v1/todos", nil, http.StatusOK)
	for _, td := range list.Todos {
		if td.Title == title {
			return td.ID
		}
	}
	t.Fatalf("created todo %q not found in GET /api/v1/todos", title)
	return ""
}

func bindTestWorker(t *testing.T, svc *assistant.Service, todoID, workerSID string) {
	t.Helper()
	bindTestWorkerOn(t, svc, todoID, testFollowMachine, workerSID)
}

func bindTestWorkerOn(t *testing.T, svc *assistant.Service, todoID, machineID, workerSID string) {
	t.Helper()
	_ = httpJSON[map[string]any](t, svc, http.MethodPut,
		"/api/v1/todos/"+todoID+"/agents/"+machineID+"/"+workerSID,
		map[string]any{"title": "Worker", "cwd": "/repo", "tool": "claude"}, http.StatusOK)
}

func raisePendingCard(t *testing.T, svc *assistant.Service, hub *followUpTestHub, machine, sessionID, cardID string) {
	t.Helper()
	cardCtx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
	})
	raw, _ := json.Marshal(map[string]any{
		"interaction": proto.Interaction{
			ID: cardID, MachineID: machine, SessionID: sessionID,
			Kind: proto.IxPermission, ToolName: "Bash", Summary: "Run command",
			CreatedAt: time.Now().UTC(),
		},
	})
	go func() {
		defer close(done)
		_, _, _ = svc.NodeRequest(cardCtx, machine, "interaction.create", raw)
	}()
	waitUntil(t, "pending interaction placed for "+sessionID, func() bool {
		return hub.hasCard(cardID)
	})
}

func recapTwinTurn(t *testing.T, svc *assistant.Service, sessionID, wakePayload string) {
	t.Helper()
	m := processingTurnRe.FindStringSubmatch(wakePayload)
	if len(m) < 2 {
		t.Fatalf("missing processing_turn in wake payload:\n%s", wakePayload)
	}
	raw, _ := json.Marshal(map[string]any{"processing_turn": m[1], "recap": "Noted update; continuing to wait"})
	if res := svc.Tool(t.Context(), assistant.ToolCall{
		MachineID: testFollowMachine,
		SessionID: sessionID,
		Name:      "inbox_suggest",
		Arguments: raw,
	}); res.IsError {
		t.Fatalf("recap-only inbox_suggest failed: %+v", res.Content)
	}
}

func newFollowUpAskItem(id, taskID, sessionID string, updatedAt, handlingSince time.Time) assistant.InboxItem {
	return assistant.InboxItem{
		ID: id, Source: "github", Kind: assistant.KindDM, Title: "Customer thread " + id,
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: updatedAt, UpdatedAt: updatedAt,
		Connector: &assistant.InboxConnector{Thread: "org/repo#" + id, CanReply: true},
		Agent: &assistant.InboxAgent{
			State: assistant.AgentSkipped, MachineID: testFollowMachine, SessionID: sessionID, Of: "1", TodoID: taskID,
		},
		Handling: &assistant.InboxHandling{
			Owner: assistant.HandlingOwner, State: assistant.HandlingDone, Since: &handlingSince,
		},
		Follow: &assistant.InboxFollow{
			TargetKind: w.FollowTargetTask, TaskID: w.TaskID(taskID), Who: "Linked task", Next: "Reply to reporter", Checks: 3, CheckAt: nil,
		},
	}
}

func assertSelfHealed(t *testing.T, svc *assistant.Service, st *memFollowUpStore, itemID, taskID string, origUpdatedAt time.Time) {
	t.Helper()
	snap := st.loadItem(t, itemID)
	if snap.Handling == nil || snap.Handling.State != assistant.HandlingWaiting {
		t.Fatalf("%s: Handling = %+v, want HandlingWaiting", itemID, snap.Handling)
	}
	if snap.Follow == nil || snap.Follow.Checks != 0 || snap.Follow.Due || snap.Follow.CheckAt == nil {
		t.Fatalf("%s: Follow = %+v, want Checks=0 Due=false fresh CheckAt", itemID, snap.Follow)
	}
	if !snap.UpdatedAt.Equal(origUpdatedAt) {
		t.Fatalf("%s: UpdatedAt mutated from %v to %v", itemID, origUpdatedAt, snap.UpdatedAt)
	}
	for _, m := range snap.TaskEventMarks {
		if m.TaskID == taskID {
			t.Fatalf("%s: TaskEventMarks for %s was not cleared: %+v", itemID, taskID, snap.TaskEventMarks)
		}
	}
	foundResumed := false
	for _, e := range snap.Chain {
		if e.Kind == assistant.ChainWaiting && e.Via == assistant.ViaAssistant &&
			e.Link != nil && e.Link.Type == assistant.LinkTodo && e.Link.ID == taskID &&
			strings.Contains(e.Text, "resumed") {
			foundResumed = true
		}
	}
	if !foundResumed {
		t.Fatalf("%s: missing ChainWaiting task_event_resumed entry for %s: %+v", itemID, taskID, snap.Chain)
	}
	got := httpJSON[assistant.InboxItem](t, svc, http.MethodGet, "/api/v1/inbox/"+itemID, nil, http.StatusOK)
	if got.Now != assistant.NowWaiting {
		t.Fatalf("%s: projected Now = %q, want %q", itemID, got.Now, assistant.NowWaiting)
	}
}

func TestFixD1BurstyProgressEventsAndScheduledChecks(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	checkAt := now.Add(72 * time.Hour)

	st := newMemFollowUpStore(t)
	hub := newFollowUpTestHub()
	svc := newTestFollowUpService(t, hub, st)

	burstTask := createTestTask(t, svc, "Investigate checkout latency")
	schedTask := createTestTask(t, svc, "Wait on vendor confirmation")
	bindTestWorker(t, svc, burstTask, "worker-burst")
	hub.setHostSessions(proto.Session{SessionID: "worker-burst", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now})

	st.seedItem(t, assistant.InboxItem{
		ID: "item:burst", Source: "github", Kind: assistant.KindDM, Title: "Checkout latency report",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#101", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: testFollowMachine, SessionID: "sess_burst", Of: "1", TodoID: burstTask},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: w.TaskID(burstTask), Who: "Investigate checkout latency", Next: "Update reporter", CheckAt: &checkAt},
	})
	st.unlockInbox()
	_ = httpJSON[map[string]any](t, svc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)

	// Event #1: blocked -> wakes twin ONCE, Checks stays 0, WakeAt stamped on admission!
	b1, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Waiting for staging credentials"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-burst", "report_to_supervisor", b1); res.IsError {
		t.Fatalf("blocked #1 failed: %+v", res.Content)
	}
	waitUntil(t, "first blocked event wakes sess_burst", func() bool {
		return len(hub.sendsFor("sess_burst")) == 1
	})
	recapTwinTurn(t, svc, "sess_burst", hub.sendsFor("sess_burst")[0])
	after1 := st.loadItem(t, "item:burst")
	if after1.Handling == nil || after1.Handling.State != assistant.HandlingWaiting ||
		after1.Follow == nil || after1.Follow.Checks != 0 || after1.Follow.CheckAt == nil {
		t.Fatalf("after burst #1: unexpected state handling=%+v follow=%+v", after1.Handling, after1.Follow)
	}
	if len(after1.TaskEventMarks) != 1 || after1.TaskEventMarks[0].WakeAt == nil {
		t.Fatalf("after burst #1: expected WakeAt stamped on TaskEventMarks, got %+v", after1.TaskEventMarks)
	}
	firstWakeAt := *after1.TaskEventMarks[0].WakeAt
	firstKey := after1.TaskEventMarks[0].Key

	// Event #2: distinct blocked reason within 30m -> cooled down (RecordChainOnly), 0 extra wakes, WakeAt preserved!
	b2, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Waiting for database replica sync"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-burst", "report_to_supervisor", b2); res.IsError {
		t.Fatalf("blocked #2 failed: %+v", res.Content)
	}
	waitUntil(t, "second blocked recorded chain only", func() bool {
		r := st.loadItem(t, "item:burst")
		return len(r.TaskEventMarks) == 1 && r.TaskEventMarks[0].Key != firstKey
	})
	secondKey := st.loadItem(t, "item:burst").TaskEventMarks[0].Key

	// Event #3: third distinct blocked reason within 30m -> cooled down (RecordChainOnly)!
	b3, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Waiting for vendor TLS certificate"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-burst", "report_to_supervisor", b3); res.IsError {
		t.Fatalf("blocked #3 failed: %+v", res.Content)
	}
	waitUntil(t, "third blocked recorded chain only", func() bool {
		r := st.loadItem(t, "item:burst")
		return len(r.TaskEventMarks) == 1 && r.TaskEventMarks[0].Key != secondKey
	})
	thirdKey := st.loadItem(t, "item:burst").TaskEventMarks[0].Key

	// Event #4: supervision needs_user within 30m -> cooled down (RecordChainOnly)!
	needsArgs, _ := json.Marshal(map[string]any{
		"todo_id": burstTask, "verdict": "needs_user",
		"why_owner": "priority", "reason": "Pick rollout window", "recommend": "Tonight", "cost_of_waiting": "Delayed fix", "prior_decision": "none", "new_context": "the fix is ready",
		"options": []map[string]string{{"label": "Tonight", "leads_to": "Deploy tonight"}, {"label": "Tomorrow", "leads_to": "Deploy tomorrow"}},
	})
	if res := svc.Tool(ctx, assistant.ToolCall{MachineID: testFollowMachine, SessionID: testFollowSupervisor, Name: "task_review", Arguments: needsArgs}); res.IsError {
		t.Fatalf("task_review(needs_user) failed: %+v", res.Content)
	}
	waitUntil(t, "needs_user recorded chain only", func() bool {
		r := st.loadItem(t, "item:burst")
		return len(r.TaskEventMarks) == 1 && r.TaskEventMarks[0].Key != thirdKey
	})

	afterBurst := st.loadItem(t, "item:burst")
	if gotSends := len(hub.sendsFor("sess_burst")); gotSends != 1 {
		t.Fatalf("4 bursty progress events woke sess_burst %d times, want 1", gotSends)
	}
	if afterBurst.Follow == nil || afterBurst.Follow.Checks != 0 || afterBurst.Follow.CheckAt == nil {
		t.Fatalf("bursty progress events corrupted Follow: %+v", afterBurst.Follow)
	}
	if afterBurst.Handling == nil || afterBurst.Handling.State != assistant.HandlingWaiting {
		t.Fatalf("bursty progress events left HandlingWaiting: %+v", afterBurst.Handling)
	}
	if afterBurst.TaskEventMarks[0].WakeAt == nil || !afterBurst.TaskEventMarks[0].WakeAt.Equal(firstWakeAt) {
		t.Fatalf("chainOnly did not preserve WakeAt: got %v want %v", afterBurst.TaskEventMarks[0].WakeAt, firstWakeAt)
	}
	if got := httpJSON[assistant.InboxItem](t, svc, http.MethodGet, "/api/v1/inbox/item:burst", nil, http.StatusOK); got.Now != assistant.NowWaiting {
		t.Fatalf("burst item projected Now = %q, want %q", got.Now, assistant.NowWaiting)
	}

	// Verify 3 real scheduled NoteCheck expirations STILL reach follow_up_ask cleanly.
	past := now.Add(-time.Minute)
	stSched := newMemFollowUpStore(t, assistant.InboxItem{
		ID: "item:sched", Source: "github", Kind: assistant.KindDM, Title: "Scheduled checks thread",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#102", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: testFollowMachine, SessionID: "sess_sched", Of: "1", TodoID: schedTask},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: w.TaskID(schedTask), Who: "Vendor wait", Next: "Reply", CheckAt: &past, Checks: 0},
	})
	hubSched := newFollowUpTestHub()
	for round := 1; round <= 3; round++ {
		if round > 1 {
			stSched.mutateStoredItem(t, "item:sched", func(it *assistant.InboxItem) {
				p := time.Now().UTC().Add(-time.Minute)
				it.Follow.CheckAt = &p
			})
		}
		roundSvc := newTestFollowUpService(t, hubSched, stSched)
		_ = httpJSON[map[string]any](t, roundSvc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)
		if err := roundSvc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-sched", Seq: uint64(round)}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "scheduled check wake delivered", func() bool {
			return len(hubSched.sendsFor("sess_sched")) == round
		})
		recapTwinTurn(t, roundSvc, "sess_sched", hubSched.sendsFor("sess_sched")[round-1])
		snap := stSched.loadItem(t, "item:sched")
		if snap.Follow == nil || snap.Follow.Checks != round {
			t.Fatalf("after scheduled check #%d: Checks = %+v, want %d", round, snap.Follow, round)
		}
	}
	// 4th expiry with Checks == 3 hands back to owner as follow_up_ask.
	stSched.mutateStoredItem(t, "item:sched", func(it *assistant.InboxItem) {
		p := time.Now().UTC().Add(-time.Minute)
		it.Follow.CheckAt = &p
	})
	finalSvc := newTestFollowUpService(t, hubSched, stSched)
	_ = httpJSON[map[string]any](t, finalSvc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)
	if err := finalSvc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-sched", Seq: 4}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "4th due check hands back to follow_up_ask", func() bool {
		r := stSched.loadItem(t, "item:sched")
		return r.Handling != nil && r.Handling.State == assistant.HandlingDone && r.Follow != nil && r.Follow.CheckAt == nil
	})
	finalGot := httpJSON[assistant.InboxItem](t, finalSvc, http.MethodGet, "/api/v1/inbox/item:sched", nil, http.StatusOK)
	if finalGot.Now != assistant.NowFollowUpAsk || finalGot.Handling == nil || finalGot.Handling.State != assistant.HandlingDone ||
		finalGot.Follow == nil || finalGot.Follow.Checks != 3 || finalGot.Follow.CheckAt != nil {
		t.Fatalf("after 3 real NoteCheck passes: got Now=%q handling=%+v follow=%+v", finalGot.Now, finalGot.Handling, finalGot.Follow)
	}
}

func TestFixD1DeferredCoalescingWithCooldown(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	checkAt := now.Add(72 * time.Hour)

	st := newMemFollowUpStore(t)
	hub := newFollowUpTestHub()
	hub.setInboxConfig(json.RawMessage(`{"agent":{"enabled":true,"concurrency":1}}`), nil)
	svc := newTestFollowUpService(t, hub, st)

	taskID := createTestTask(t, svc, "Coalesced blocker task")
	bindTestWorker(t, svc, taskID, "worker-defer")
	hub.setHostSessions(proto.Session{SessionID: "worker-defer", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now})

	// Occupy the single concurrency slot with an active item.
	st.seedItem(t, assistant.InboxItem{
		ID: "item:busy", Source: "github", Kind: assistant.KindDM, Title: "Busy item",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Agent:    &assistant.InboxAgent{State: assistant.AgentRunning, MachineID: testFollowMachine, SessionID: "sess_busy", Of: "1"},
		Handling: &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingLooking},
	})
	st.seedItem(t, assistant.InboxItem{
		ID: "item:defer", Source: "github", Kind: assistant.KindDM, Title: "Deferred thread",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: now, UpdatedAt: now,
		Connector: &assistant.InboxConnector{Thread: "org/repo#201", CanReply: true},
		Agent:     &assistant.InboxAgent{State: assistant.AgentSkipped, MachineID: testFollowMachine, SessionID: "sess_defer", Of: "1", TodoID: taskID},
		Handling:  &assistant.InboxHandling{Owner: assistant.HandlingOwner, State: assistant.HandlingWaiting},
		Follow:    &assistant.InboxFollow{TargetKind: w.FollowTargetTask, TaskID: w.TaskID(taskID), Who: "Coalesced blocker task", Next: "Reply", CheckAt: &checkAt},
	})
	st.unlockInbox()
	_ = httpJSON[map[string]any](t, svc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)

	// Block #1 while concurrency=1 -> deferred; WakeAt MUST remain nil until admission!
	b1, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Blocker reason one"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-defer", "report_to_supervisor", b1); res.IsError {
		t.Fatalf("blocked #1 failed: %+v", res.Content)
	}
	waitUntil(t, "first blocked deferred", func() bool {
		r := st.loadItem(t, "item:defer")
		return len(r.TaskEventMarks) == 1 && r.Agent != nil && r.Agent.DeferredAt != nil
	})
	firstSnap := st.loadItem(t, "item:defer")
	if firstSnap.TaskEventMarks[0].WakeAt != nil {
		t.Fatalf("deferred block stamped WakeAt before admission: %+v", firstSnap.TaskEventMarks[0])
	}
	firstDeferredAt := *firstSnap.Agent.DeferredAt
	firstKey := firstSnap.TaskEventMarks[0].Key

	// Block #2 while still deferred -> coalesces latest reason in place without triggering cooldown!
	b2, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Blocker reason two"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-defer", "report_to_supervisor", b2); res.IsError {
		t.Fatalf("blocked #2 failed: %+v", res.Content)
	}
	waitUntil(t, "second blocked coalesced in place", func() bool {
		r := st.loadItem(t, "item:defer")
		return len(r.TaskEventMarks) == 1 && r.TaskEventMarks[0].Key != firstKey
	})
	secondSnap := st.loadItem(t, "item:defer")
	if secondSnap.Agent == nil || secondSnap.Agent.DeferredAt == nil || !secondSnap.Agent.DeferredAt.Equal(firstDeferredAt) {
		t.Fatalf("coalescing changed DeferredAt: got %v want %v", secondSnap.Agent.DeferredAt, firstDeferredAt)
	}
	if secondSnap.TaskEventMarks[0].WakeAt != nil {
		t.Fatalf("coalesced deferred block stamped WakeAt before admission: %+v", secondSnap.TaskEventMarks[0])
	}

	// Lift concurrency and admit -> wakes ONCE with latest reason, Checks==0, WakeAt now stamped!
	hub.setInboxConfig(json.RawMessage(`{"agent":{"enabled":true,"concurrency":4}}`), nil)
	if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-admit-defer", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "coalesced deferred wake admitted", func() bool {
		return len(hub.sendsFor("sess_defer")) == 1
	})
	if !strings.Contains(hub.sendsFor("sess_defer")[0], "Blocker reason two") {
		t.Fatalf("admitted wake missing latest coalesced reason:\n%s", hub.sendsFor("sess_defer")[0])
	}
	admitted := st.loadItem(t, "item:defer")
	if admitted.Follow == nil || admitted.Follow.Checks != 0 {
		t.Fatalf("admitted deferred wake burned Checks: %+v", admitted.Follow)
	}
	if len(admitted.TaskEventMarks) != 1 || admitted.TaskEventMarks[0].WakeAt == nil {
		t.Fatalf("admitted deferred wake did not stamp WakeAt: %+v", admitted.TaskEventMarks)
	}
	admittedKey := admitted.TaskEventMarks[0].Key

	// Return to waiting, then send Block #3 -> cooldown suppresses wake (RecordChainOnly)!
	recapTwinTurn(t, svc, "sess_defer", hub.sendsFor("sess_defer")[0])
	b3, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Blocker reason three"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-defer", "report_to_supervisor", b3); res.IsError {
		t.Fatalf("blocked #3 failed: %+v", res.Content)
	}
	waitUntil(t, "post-admission block recorded chain only", func() bool {
		r := st.loadItem(t, "item:defer")
		return len(r.TaskEventMarks) == 1 && r.TaskEventMarks[0].Key != admittedKey
	})
	if n := len(hub.sendsFor("sess_defer")); n != 1 {
		t.Fatalf("post-admission block within cooldown woke twin again: sends=%d, want 1", n)
	}
	finalSnap := st.loadItem(t, "item:defer")
	if finalSnap.Follow == nil || finalSnap.Follow.Checks != 0 || finalSnap.Handling == nil || finalSnap.Handling.State != assistant.HandlingWaiting {
		t.Fatalf("post-cooldown state unexpected: handling=%+v follow=%+v", finalSnap.Handling, finalSnap.Follow)
	}
}

func TestFixD2RealtimeSelfHealOnTaskRecovery(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	origUpdatedAt := now.Add(-2 * time.Hour).Truncate(time.Second)
	handlingSince := now.Add(-time.Hour).Truncate(time.Second)

	st := newMemFollowUpStore(t)
	hub := newFollowUpTestHub()
	svc := newTestFollowUpService(t, hub, st)

	tDecide := createTestTask(t, svc, "Decision recovery task")
	tWork := createTestTask(t, svc, "Working recovery task")
	tDate := createTestTask(t, svc, "WaitDate recovery task")
	tObsPR := createTestTask(t, svc, "Observed PR recovery task")

	bindTestWorker(t, svc, tWork, "worker-work")
	bindTestWorker(t, svc, tDate, "worker-date")
	bindTestWorker(t, svc, tObsPR, "worker-pr")
	hub.setHostSessions(
		proto.Session{SessionID: "worker-work", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
		proto.Session{SessionID: "worker-date", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
		proto.Session{SessionID: "worker-pr", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
	)

	// Seed 4 follow_up_ask cards linked to the 4 tasks before putting the tasks into blocked/needs_user.
	// (Progress events on cards already in HandlingDone/follow_up_ask are no-ops.)
	st.seedItem(t, newFollowUpAskItem("item:heal_decide", tDecide, "sess_heal_decide", origUpdatedAt, handlingSince))
	st.seedItem(t, newFollowUpAskItem("item:heal_work", tWork, "sess_heal_work", origUpdatedAt, handlingSince))
	st.seedItem(t, newFollowUpAskItem("item:heal_date", tDate, "sess_heal_date", origUpdatedAt, handlingSince))
	st.seedItem(t, newFollowUpAskItem("item:heal_pr", tObsPR, "sess_heal_pr", origUpdatedAt, handlingSince))
	st.unlockInbox()
	_ = httpJSON[map[string]any](t, svc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)

	// Put all 4 tasks into their unhealthy/blocked initial states so the subsequent healthy updates trigger recovery edges.
	needsArgs, _ := json.Marshal(map[string]any{
		"todo_id": tDecide, "verdict": "needs_user",
		"why_owner": "priority", "reason": "Approve rollout path", "recommend": "Option A", "cost_of_waiting": "Delayed rollout", "prior_decision": "none", "new_context": "two paths are ready",
		"options": []map[string]string{{"label": "Option A", "leads_to": "Proceed with A"}, {"label": "Option B", "leads_to": "Proceed with B"}},
	})
	if res := svc.Tool(ctx, assistant.ToolCall{MachineID: testFollowMachine, SessionID: testFollowSupervisor, Name: "task_review", Arguments: needsArgs}); res.IsError {
		t.Fatalf("task_review(needs_user) failed: %+v", res.Content)
	}
	blockPayload, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Blocked awaiting dependency"})
	for _, wsid := range []string{"worker-work", "worker-date", "worker-pr"} {
		if res := callAgentTool(t, svc, testFollowMachine, wsid, "report_to_supervisor", blockPayload); res.IsError {
			t.Fatalf("initial block on %s failed: %+v", wsid, res.Content)
		}
	}

	// 1) Owner resolves needs_user decision -> userDecided -> real-time recovery!
	todoDetail := httpJSON[struct {
		Todo struct {
			Supervision *struct {
				Reviews []struct {
					At string `json:"at"`
				} `json:"reviews"`
			} `json:"supervision"`
		} `json:"todo"`
	}](t, svc, http.MethodGet, "/api/v1/todos/"+tDecide, nil, http.StatusOK)
	if todoDetail.Todo.Supervision == nil || len(todoDetail.Todo.Supervision.Reviews) == 0 {
		t.Fatalf("missing needs_user review on %s", tDecide)
	}
	askedAt := todoDetail.Todo.Supervision.Reviews[len(todoDetail.Todo.Supervision.Reviews)-1].At
	_ = request[map[string]any](t, svc, http.MethodPost, "/api/v1/todos/"+tDecide+"/accept", "full", map[string]any{
		"asked_at": askedAt,
		"option":   "Option A",
	}, http.StatusOK)
	waitUntil(t, "item:heal_decide self-healed on decision resolution", func() bool {
		r := st.loadItem(t, "item:heal_decide")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	assertSelfHealed(t, svc, st, "item:heal_decide", tDecide, origUpdatedAt)

	// 2) Agent resumes working -> real-time recovery!
	workArgs, _ := json.Marshal(map[string]any{"kind": "progress", "phase": "working", "text": "Resumed implementation"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-work", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("report_to_supervisor(working) failed: %+v", res.Content)
	}
	waitUntil(t, "item:heal_work self-healed on working progress", func() bool {
		r := st.loadItem(t, "item:heal_work")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	assertSelfHealed(t, svc, st, "item:heal_work", tWork, origUpdatedAt)

	// 3) Blocked -> healthy WaitDate -> real-time recovery!
	dateArgs, _ := json.Marshal(map[string]any{
		"kind": "progress", "phase": "waiting", "text": "Waiting for release window",
		"wait_state": map[string]any{
			"waiting_on": "date",
			"until":      now.Add(6 * time.Hour).Format(time.RFC3339),
			"reason":     "Release window opens in 6h",
			"target":     map[string]any{"kind": "time", "ref": "Release window"},
		},
	})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-date", "report_to_supervisor", dateArgs); res.IsError {
		t.Fatalf("report_to_supervisor(WaitDate) failed: %+v", res.Content)
	}
	waitUntil(t, "item:heal_date self-healed on WaitDate", func() bool {
		r := st.loadItem(t, "item:heal_date")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	assertSelfHealed(t, svc, st, "item:heal_date", tDate, origUpdatedAt)

	// 4) Blocked -> observed external wait (provider-tracked GitHub issue) -> real-time recovery!
	issueURL := "https://github.com/org/repo/issues/777"
	prArgs, _ := json.Marshal(map[string]any{
		"kind": "blocked", "phase": "waiting", "text": "Tracking upstream provider issue",
		"wait_state": map[string]any{
			"waiting_on":  "external",
			"reason":      "Waiting for upstream issue resolution",
			"wait_target": map[string]any{"kind": "issue", "ref": issueURL},
		},
	})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-pr", "report_to_supervisor", prArgs); res.IsError {
		t.Fatalf("report_to_supervisor(observed PR wait) failed: %+v", res.Content)
	}
	waitUntil(t, "item:heal_pr self-healed on observed external PR wait", func() bool {
		r := st.loadItem(t, "item:heal_pr")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	assertSelfHealed(t, svc, st, "item:heal_pr", tObsPR, origUpdatedAt)

	// 5) finishExternalRunForReview: parked supervised task -> external run done -> pending_review -> real-time recovery!
	stExt := newMemFollowUpStore(t)
	hubExt := newFollowUpTestHub()
	svcExt := newTestFollowUpService(t, hubExt, stExt)
	tExt := createTestTask(t, svcExt, "External run parked task")
	stExt.seedItem(t, newFollowUpAskItem("item:heal_extrun", tExt, "sess_heal_extrun", origUpdatedAt, handlingSince))
	stExt.unlockInbox()
	_ = httpJSON[map[string]any](t, svcExt, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)
	// Link running external run, park supervision, then mark external run done -> finishExternalRunForReview emits recovery!
	_ = request[map[string]any](t, svcExt, http.MethodPut, "/api/v1/todos/"+tExt+"/external-run", "full", map[string]any{
		"source": "workflow", "run_id": "run-heal-1", "status": "running", "updated_at": now.Add(-5 * time.Minute).Format(time.RFC3339),
	}, http.StatusOK)
	parkArgs, _ := json.Marshal(map[string]any{
		"todo_id": tExt, "verdict": "parked", "reason": "Waiting on workflow run", "waiting_on": "external_event",
		"until": now.Add(2 * time.Hour).Format(time.RFC3339),
		"evidence": map[string]any{
			"kind":       "external_event",
			"next_actor": "external",
			"target":     "workflow run",
			"url":        "https://example.com/runs/run-heal-1",
			"wake":       "The workflow run completes",
		},
	})
	if res := svcExt.Tool(ctx, assistant.ToolCall{MachineID: testFollowMachine, SessionID: testFollowSupervisor, Name: "task_review", Arguments: parkArgs}); res.IsError {
		t.Fatalf("task_review(parked) failed: %+v", res.Content)
	}
	_ = request[map[string]any](t, svcExt, http.MethodPut, "/api/v1/todos/"+tExt+"/external-run", "full", map[string]any{
		"source": "workflow", "run_id": "run-heal-1", "status": "done", "updated_at": now.Format(time.RFC3339),
	}, http.StatusOK)
	waitUntil(t, "item:heal_extrun self-healed via finishExternalRunForReview", func() bool {
		r := stExt.loadItem(t, "item:heal_extrun")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	assertSelfHealed(t, svcExt, stExt, "item:heal_extrun", tExt, origUpdatedAt)

	// 6) Live recovery fail-closed: StateNeedsYou, PendingInteractions > 0, and unreachable agent machine MUST block live recovery!
	stLiveGuard := newMemFollowUpStore(t)
	hubLiveGuard := newFollowUpTestHub()
	svcLiveGuard := newTestFollowUpService(t, hubLiveGuard, stLiveGuard)
	tLiveNY := createTestTask(t, svcLiveGuard, "Live recovery needs_you guard")
	tLivePI := createTestTask(t, svcLiveGuard, "Live recovery pending_interactions guard")
	tLiveOff := createTestTask(t, svcLiveGuard, "Live recovery offline machine guard")
	tLiveSentinel := createTestTask(t, svcLiveGuard, "Live recovery sentinel")
	bindTestWorker(t, svcLiveGuard, tLiveNY, "worker-live-ny")
	bindTestWorker(t, svcLiveGuard, tLivePI, "worker-live-pi")
	bindTestWorkerOn(t, svcLiveGuard, tLiveOff, testOfflineMachine, "worker-live-off")
	bindTestWorker(t, svcLiveGuard, tLiveSentinel, "worker-live-sentinel")
	hubLiveGuard.setHostSessions(
		proto.Session{SessionID: "worker-live-ny", Status: proto.StatusBlocked, State: proto.StateNeedsYou, UpdatedAt: now},
		proto.Session{SessionID: "worker-live-pi", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
		proto.Session{SessionID: "worker-live-sentinel", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now},
	)
	raisePendingCard(t, svcLiveGuard, hubLiveGuard, testFollowMachine, "worker-live-pi", "ix-live-pi")
	for _, pair := range [][2]string{
		{"item:live_guard_ny", tLiveNY},
		{"item:live_guard_pi", tLivePI},
		{"item:live_guard_off", tLiveOff},
		{"item:live_guard_sentinel", tLiveSentinel},
	} {
		stLiveGuard.seedItem(t, newFollowUpAskItem(pair[0], pair[1], "sess_"+pair[0], origUpdatedAt, handlingSince))
	}
	stLiveGuard.unlockInbox()
	_ = httpJSON[map[string]any](t, svcLiveGuard, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)
	for _, wsid := range []string{"worker-live-ny", "worker-live-pi", "worker-live-sentinel"} {
		if res := callAgentTool(t, svcLiveGuard, testFollowMachine, wsid, "report_to_supervisor", blockPayload); res.IsError {
			t.Fatalf("live guard block on %s failed: %+v", wsid, res.Content)
		}
	}
	if res := callAgentTool(t, svcLiveGuard, testOfflineMachine, "worker-live-off", "report_to_supervisor", blockPayload); res.IsError {
		t.Fatalf("live guard block on offline worker failed: %+v", res.Content)
	}
	// Fire real-time recovery events on all 3 guarded tasks, then on the healthy sentinel (FIFO barrier).
	for _, wsid := range []string{"worker-live-ny", "worker-live-pi"} {
		if res := callAgentTool(t, svcLiveGuard, testFollowMachine, wsid, "report_to_supervisor", workArgs); res.IsError {
			t.Fatalf("live guard working on %s failed: %+v", wsid, res.Content)
		}
	}
	if res := callAgentTool(t, svcLiveGuard, testOfflineMachine, "worker-live-off", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("live guard working on offline worker failed: %+v", res.Content)
	}
	if res := callAgentTool(t, svcLiveGuard, testFollowMachine, "worker-live-sentinel", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("live guard working on sentinel failed: %+v", res.Content)
	}
	waitUntil(t, "live guard FIFO sentinel recovered", func() bool {
		r := stLiveGuard.loadItem(t, "item:live_guard_sentinel")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	for _, id := range []string{"item:live_guard_ny", "item:live_guard_pi", "item:live_guard_off"} {
		snap := stLiveGuard.loadItem(t, id)
		if snap.Handling == nil || snap.Handling.State != assistant.HandlingDone || snap.Follow == nil || snap.Follow.Checks != 3 || snap.Follow.CheckAt != nil {
			t.Fatalf("%s unexpectedly self-healed on live recovery: handling=%+v follow=%+v", id, snap.Handling, snap.Follow)
		}
	}
}

func TestFixD2HandPassCatchUpAndIdempotency(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	origUpdatedAt := now.Add(-2 * time.Hour).Truncate(time.Second)
	handlingSince := now.Add(-time.Hour).Truncate(time.Second)

	st := newMemFollowUpStore(t)
	hub := newFollowUpTestHub()
	svc := newTestFollowUpService(t, hub, st)

	tActivePhase := createTestTask(t, svc, "Resumed active phase task")
	tRound2Sentinel := createTestTask(t, svc, "Round 2 barrier task")
	bindTestWorker(t, svc, tActivePhase, "worker-phase")
	bindTestWorker(t, svc, tRound2Sentinel, "worker-r2")
	actPhase := now.Add(-2 * time.Minute)
	hub.setHostSessions(
		proto.Session{SessionID: "worker-phase", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actPhase, UpdatedAt: actPhase},
		proto.Session{SessionID: "worker-r2", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: origUpdatedAt},
	)

	// Advance tActivePhase to healthy working phase BEFORE seeding the stuck card (simulates missed event / restart).
	// Keep tRound2Sentinel idle during round 1 so it serves as a deterministic barrier proving round 2 handPass completed.
	workArgs, _ := json.Marshal(map[string]any{"kind": "progress", "phase": "working", "text": "Actively implementing fix"})
	if res := callAgentTool(t, svc, testFollowMachine, "worker-phase", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("report_to_supervisor(working) failed: %+v", res.Content)
	}

	// Seed pre-existing stuck follow_up_ask cards with confirmed task links, then load Inbox.
	st.seedItem(t, newFollowUpAskItem("item:catchup_phase", tActivePhase, "sess_c_phase", origUpdatedAt, handlingSince))
	st.seedItem(t, newFollowUpAskItem("item:catchup_r2", tRound2Sentinel, "sess_c_r2", origUpdatedAt, handlingSince))
	st.setLinkState(tActivePhase, "item:catchup_phase", db.TaskLinkStateConfirmed)
	st.setLinkState(tRound2Sentinel, "item:catchup_r2", db.TaskLinkStateConfirmed)
	st.unlockInbox()
	_ = httpJSON[map[string]any](t, svc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)

	// First handPass self-heals item:catchup_phase cleanly while item:catchup_r2 stays untouched (idle).
	if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-catchup", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "catchup_phase self-healed by handPass", func() bool {
		p := st.loadItem(t, "item:catchup_phase")
		return p.Handling != nil && p.Handling.State == assistant.HandlingWaiting
	})
	assertSelfHealed(t, svc, st, "item:catchup_phase", tActivePhase, origUpdatedAt)

	writesPhase1 := st.putCount("item:catchup_phase")
	chainPhase1 := len(st.loadItem(t, "item:catchup_phase").Chain)

	// Activate tRound2Sentinel and run second handPass: wait for item:catchup_r2 to heal (proving round 2 finished),
	// then assert item:catchup_phase had strictly 0 extra writes and 0 duplicate chain entries!
	hub.setHostSessions(
		proto.Session{SessionID: "worker-phase", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actPhase, UpdatedAt: actPhase},
		proto.Session{SessionID: "worker-r2", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actPhase, UpdatedAt: actPhase},
	)
	if res := callAgentTool(t, svc, testFollowMachine, "worker-r2", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("report_to_supervisor(working) on barrier failed: %+v", res.Content)
	}
	if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-catchup", Seq: 2}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "round 2 barrier self-healed", func() bool {
		r := st.loadItem(t, "item:catchup_r2")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	if st.putCount("item:catchup_phase") != writesPhase1 {
		t.Fatalf("second handPass performed extra writes: phase %d->%d", writesPhase1, st.putCount("item:catchup_phase"))
	}
	if len(st.loadItem(t, "item:catchup_phase").Chain) != chainPhase1 {
		t.Fatalf("second handPass appended duplicate chain entries")
	}

	// Also test active non-stalled live agent session recovery (hub-routed session list without local fleet Devices).
	stAgent := newMemFollowUpStore(t)
	hubAgent := newFollowUpTestHub()
	svcAgent := assistant.New(assistant.Options{
		Hub:     hubAgent,
		Store:   func() assistant.Store { return stAgent },
		Modules: []modapi.Module{},
	})
	tActiveAgent := createTestTask(t, svcAgent, "Resumed active agent task")
	tAgentBarrier := createTestTask(t, svcAgent, "Active agent round 2 barrier")
	bindTestWorker(t, svcAgent, tActiveAgent, "worker-agent")
	bindTestWorker(t, svcAgent, tAgentBarrier, "worker-agent-r2")
	actAt := now.Add(-2 * time.Minute)
	hubAgent.setHostSessions(
		proto.Session{SessionID: "worker-agent", State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-agent-r2", State: proto.StateIdle, UpdatedAt: origUpdatedAt},
	)
	stAgent.seedItem(t, newFollowUpAskItem("item:catchup_agent", tActiveAgent, "sess_c_agent", origUpdatedAt, handlingSince))
	stAgent.seedItem(t, newFollowUpAskItem("item:catchup_agent_r2", tAgentBarrier, "sess_c_agent_r2", origUpdatedAt, handlingSince))
	stAgent.setLinkState(tActiveAgent, "item:catchup_agent", db.TaskLinkStateConfirmed)
	stAgent.setLinkState(tAgentBarrier, "item:catchup_agent_r2", db.TaskLinkStateConfirmed)
	stAgent.unlockInbox()
	_ = httpJSON[map[string]any](t, svcAgent, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)
	if err := svcAgent.InboxCollected(ctx, w.InboxRound{Epoch: "ep-catchup-agent", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "catchup_agent self-healed by handPass via live active agent", func() bool {
		a := stAgent.loadItem(t, "item:catchup_agent")
		return a.Handling != nil && a.Handling.State == assistant.HandlingWaiting
	})
	assertSelfHealed(t, svcAgent, stAgent, "item:catchup_agent", tActiveAgent, origUpdatedAt)
	writesAgent1 := stAgent.putCount("item:catchup_agent")
	chainAgent1 := len(stAgent.loadItem(t, "item:catchup_agent").Chain)
	hubAgent.setHostSessions(
		proto.Session{SessionID: "worker-agent", State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-agent-r2", State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
	)
	if err := svcAgent.InboxCollected(ctx, w.InboxRound{Epoch: "ep-catchup-agent", Seq: 2}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "active agent round 2 barrier healed", func() bool {
		a := stAgent.loadItem(t, "item:catchup_agent_r2")
		return a.Handling != nil && a.Handling.State == assistant.HandlingWaiting
	})
	if stAgent.putCount("item:catchup_agent") != writesAgent1 || len(stAgent.loadItem(t, "item:catchup_agent").Chain) != chainAgent1 {
		t.Fatalf("second handPass on active-agent item was not idempotent: writes %d->%d", writesAgent1, stAgent.putCount("item:catchup_agent"))
	}
}

func TestFixD2NegativeSafetyMatrixNeverSelfHeals(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	origUpdatedAt := now.Add(-2 * time.Hour).Truncate(time.Second)
	handlingSince := now.Add(-time.Hour).Truncate(time.Second)
	futureSince := now.Add(time.Hour).Truncate(time.Second)
	doneAt := now.Add(-30 * time.Minute)
	actAt := now.Add(-2 * time.Minute)
	stalledAt := now.Add(-4 * time.Hour)

	st := newMemFollowUpStore(t)
	hub := newFollowUpTestHub()
	svc := newTestFollowUpService(t, hub, st)

	// Tasks for negative matrix:
	// 1) tHealthy: genuinely healthy & active (working) — tests item-level and link-level guards!
	// 2) tBlocked: still blocked by runtimeBlock.
	// 3) tNeedsYouAgent: Phase=working, live agent in StateNeedsYou.
	// 4) tPendingIntAgent: Phase=working, live agent has PendingInteractions > 0.
	// 5) tStoppedAgent: Phase=working, live agent stopped (StateIdle) with recent UpdatedAt.
	// 6) tErroredAgent: Phase=working, live agent crashed (TurnError != "") with recent UpdatedAt.
	// 7) tStalledAgent: Phase=working, live agent stalled past stallLimit.
	// 8) tUnreachable: Phase=working, active bound agent on unreachable/offline machine.
	// 9) tAbandoned: genuinely abandoned idle/not_started task even after metadata UpdatedAt bump.
	// 10) tStale: healthy working phase, but Handling.Since is AFTER progressAt.
	// + tSentinel (FIFO barrier for real-time recovery) & tHandPassBarrier (barrier proving async handPass ran!).
	tHealthy := createTestTask(t, svc, "Healthy active task")
	tBlocked := createTestTask(t, svc, "Still blocked task")
	tNeedsYouAgent := createTestTask(t, svc, "Agent needs you task")
	tPendingIntAgent := createTestTask(t, svc, "Agent pending interaction task")
	tStoppedAgent := createTestTask(t, svc, "Stopped agent with working phase")
	tErroredAgent := createTestTask(t, svc, "Errored agent with working phase")
	tStalledAgent := createTestTask(t, svc, "Stalled agent with working phase")
	tUnreachable := createTestTask(t, svc, "Unreachable machine task")
	tAbandoned := createTestTask(t, svc, "Abandoned idle task")
	tStale := createTestTask(t, svc, "Stale progress task")
	tSentinel := createTestTask(t, svc, "Sentinel recovery task")
	tHandPassBarrier := createTestTask(t, svc, "HandPass completion barrier task")

	bindTestWorker(t, svc, tHealthy, "worker-healthy")
	bindTestWorker(t, svc, tBlocked, "worker-blocked")
	bindTestWorker(t, svc, tNeedsYouAgent, "worker-needs-you")
	bindTestWorker(t, svc, tPendingIntAgent, "worker-pending-int")
	bindTestWorker(t, svc, tStoppedAgent, "worker-stopped")
	bindTestWorker(t, svc, tErroredAgent, "worker-errored")
	bindTestWorker(t, svc, tStalledAgent, "worker-stalled")
	bindTestWorkerOn(t, svc, tUnreachable, testOfflineMachine, "worker-unreachable")
	bindTestWorker(t, svc, tStale, "worker-stale")
	bindTestWorker(t, svc, tSentinel, "worker-sentinel")
	bindTestWorker(t, svc, tHandPassBarrier, "worker-hp-barrier")

	// 1. Closed / dismissed item targeting tHealthy
	closedItem := newFollowUpAskItem("item:neg_closed", tHealthy, "sess_neg_closed", origUpdatedAt, handlingSince)
	closedItem.DoneAt = &doneAt
	closedItem.DoneBy = "user"

	// 2. Merged item targeting tHealthy (with a real target item so followMerged preserves MergedInto)
	otherItem := assistant.InboxItem{
		ID: "item:other", Source: "github", Kind: assistant.KindDM, Title: "Target thread",
		Tier: assistant.TierAction, TriagedAt: "1", Last: "1", StartedAt: origUpdatedAt, UpdatedAt: origUpdatedAt,
	}
	mergedItem := newFollowUpAskItem("item:neg_merged", tHealthy, "sess_neg_merged", origUpdatedAt, handlingSince)
	mergedItem.MergedInto = "item:other"

	// 3. Item with pending suggestion targeting tHealthy
	suggItem := newFollowUpAskItem("item:neg_sugg", tHealthy, "sess_neg_sugg", origUpdatedAt, handlingSince)
	suggItem.Suggestion = &assistant.InboxSuggestion{Kind: assistant.SuggestReply, Text: "Draft reply", At: now, Version: 1}

	// 4. Item with legacy AgentDrafted targeting tHealthy
	draftItem := newFollowUpAskItem("item:neg_draft", tHealthy, "sess_neg_draft", origUpdatedAt, handlingSince)
	draftItem.Agent.State = assistant.AgentDrafted
	draftItem.Agent.Draft = "Legacy draft reply"

	// 5. Item with unread external message targeting tHealthy (no twin session so handPass will not escalate it either).
	unreadItem := newFollowUpAskItem("item:neg_unread", tHealthy, "", origUpdatedAt, handlingSince)
	unreadItem.Last = "2" // Agent.Of is "1"

	// 5b. Twin-backed item with unread external message targeting tHealthy (checked before handPass escalation).
	unreadTwinItem := newFollowUpAskItem("item:neg_unread_twin", tHealthy, "sess_neg_unread", origUpdatedAt, handlingSince)
	unreadTwinItem.Last = "2" // Agent.Of is "1"

	// 6. Item with rejected task link tombstone targeting tHealthy
	rejItem := newFollowUpAskItem("item:neg_rejected", tHealthy, "sess_neg_rej", origUpdatedAt, handlingSince)
	st.setLinkState(tHealthy, rejItem.ID, db.TaskLinkStateRejected)

	// 7. Item with suggested-only task link targeting tHealthy
	suggLinkItem := newFollowUpAskItem("item:neg_sugg_link", tHealthy, "sess_neg_sugg_link", origUpdatedAt, handlingSince)
	st.setLinkState(tHealthy, suggLinkItem.ID, db.TaskLinkStateSuggested)

	// 8-15. Task/agent health & progress proof negative items
	blockedTaskItem := newFollowUpAskItem("item:neg_still_blocked", tBlocked, "sess_neg_blocked", origUpdatedAt, handlingSince)
	needsYouItem := newFollowUpAskItem("item:neg_agent_needs_you", tNeedsYouAgent, "sess_neg_ny", origUpdatedAt, handlingSince)
	pendingIntItem := newFollowUpAskItem("item:neg_agent_pending_int", tPendingIntAgent, "sess_neg_pi", origUpdatedAt, handlingSince)
	stoppedAgentItem := newFollowUpAskItem("item:neg_agent_stopped", tStoppedAgent, "sess_neg_stopped", origUpdatedAt, handlingSince)
	erroredAgentItem := newFollowUpAskItem("item:neg_agent_errored", tErroredAgent, "sess_neg_errored", origUpdatedAt, handlingSince)
	stalledAgentItem := newFollowUpAskItem("item:neg_agent_stalled", tStalledAgent, "sess_neg_stalled", origUpdatedAt, handlingSince)
	unreachableItem := newFollowUpAskItem("item:neg_unreachable_machine", tUnreachable, "sess_neg_unreach", origUpdatedAt, handlingSince)
	abandonedItem := newFollowUpAskItem("item:neg_abandoned", tAbandoned, "sess_neg_abandoned", origUpdatedAt, handlingSince)
	staleItem := newFollowUpAskItem("item:neg_stale", tStale, "sess_neg_stale", origUpdatedAt, futureSince)

	// Positive barriers:
	// - item:pos_sentinel proves real-time recovery FIFO queue drained.
	// - item:pos_handpass_barrier has NO real-time recovery edge and proves async handPass completed!
	sentinelItem := newFollowUpAskItem("item:pos_sentinel", tSentinel, "sess_pos_sentinel", origUpdatedAt, handlingSince)
	hpBarrierItem := newFollowUpAskItem("item:pos_handpass_barrier", tHandPassBarrier, "sess_pos_hp_barrier", origUpdatedAt, handlingSince)

	for _, it := range []assistant.InboxItem{
		otherItem, closedItem, mergedItem, suggItem, draftItem, unreadItem, unreadTwinItem, rejItem, suggLinkItem,
		blockedTaskItem, needsYouItem, pendingIntItem, stoppedAgentItem, erroredAgentItem, stalledAgentItem,
		unreachableItem, abandonedItem, staleItem, sentinelItem, hpBarrierItem,
	} {
		st.seedItem(t, it)
	}
	st.unlockInbox()
	_ = httpJSON[map[string]any](t, svc, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)

	// Start tHealthy, tBlocked, tSentinel as blocked so we can fire real-time recovery on tHealthy & tSentinel.
	blockArgs, _ := json.Marshal(map[string]any{"kind": "blocked", "text": "Initial block"})
	for _, wsid := range []string{"worker-healthy", "worker-blocked", "worker-sentinel"} {
		if res := callAgentTool(t, svc, testFollowMachine, wsid, "report_to_supervisor", blockArgs); res.IsError {
			t.Fatalf("block on %s failed: %+v", wsid, res.Content)
		}
	}
	// Put the Phase=working tasks (including tHandPassBarrier) directly into Phase=working without triggering recovery edges.
	workArgs, _ := json.Marshal(map[string]any{"kind": "progress", "phase": "working", "text": "Working"})
	for _, wsid := range []string{"worker-needs-you", "worker-pending-int", "worker-stopped", "worker-errored", "worker-stalled", "worker-stale", "worker-hp-barrier"} {
		if res := callAgentTool(t, svc, testFollowMachine, wsid, "report_to_supervisor", workArgs); res.IsError {
			t.Fatalf("working on %s failed: %+v", wsid, res.Content)
		}
	}
	if res := callAgentTool(t, svc, testOfflineMachine, "worker-unreachable", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("working on offline worker failed: %+v", res.Content)
	}
	// Bump tAbandoned metadata UpdatedAt via PATCH title/notes (must NOT count as task progress!).
	_ = request[map[string]any](t, svc, http.MethodPatch, "/api/v1/todos/"+tAbandoned, "full", map[string]any{
		"notes": "Metadata edit only",
	}, http.StatusOK)

	hub.setHostSessions(
		proto.Session{SessionID: "worker-healthy", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-blocked", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
		proto.Session{SessionID: "worker-needs-you", Status: proto.StatusBlocked, State: proto.StateNeedsYou, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-pending-int", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-stopped", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now},
		proto.Session{SessionID: "worker-errored", Status: proto.StatusIdle, State: proto.StateIdle, TurnError: "rate_limit", UpdatedAt: now},
		proto.Session{SessionID: "worker-stalled", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: stalledAt},
		proto.Session{SessionID: "worker-stale", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-sentinel", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-hp-barrier", Status: proto.StatusWorking, State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
	)
	raisePendingCard(t, svc, hub, testFollowMachine, "worker-pending-int", "ix-neg-pi")

	// Fire real-time recovery on tHealthy, then on tSentinel (FIFO barrier).
	if res := callAgentTool(t, svc, testFollowMachine, "worker-healthy", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("healthy recovery report failed: %+v", res.Content)
	}
	if res := callAgentTool(t, svc, testFollowMachine, "worker-sentinel", "report_to_supervisor", workArgs); res.IsError {
		t.Fatalf("sentinel recovery report failed: %+v", res.Content)
	}
	waitUntil(t, "FIFO sentinel recovered", func() bool {
		r := st.loadItem(t, "item:pos_sentinel")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	if snap := st.loadItem(t, "item:neg_unread_twin"); snap.Handling == nil || snap.Handling.State != assistant.HandlingDone || snap.Follow == nil || snap.Follow.Checks != 3 {
		t.Fatalf("item:neg_unread_twin was unexpectedly self-healed on real-time recovery: handling=%+v follow=%+v", snap.Handling, snap.Follow)
	}

	// Run periodic handPass reconciliation and WAIT until item:pos_handpass_barrier heals so we KNOW handPass completed!
	if err := svc.InboxCollected(ctx, w.InboxRound{Epoch: "ep-neg-matrix", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "handPass barrier healed proving async handPass completed", func() bool {
		r := st.loadItem(t, "item:pos_handpass_barrier")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	if snap := st.loadItem(t, "item:neg_unread_twin"); snap.Follow == nil || snap.Follow.Checks != 3 || snap.Follow.CheckAt != nil {
		t.Fatalf("item:neg_unread_twin Follow mutated during handPass: %+v", snap.Follow)
	}

	// Assert EVERY negative guard kept its item untouched in HandlingDone with Checks==3 and 0 resumed chain entries!
	guardedIDs := []string{
		"item:neg_closed", "item:neg_merged", "item:neg_sugg", "item:neg_draft",
		"item:neg_unread", "item:neg_rejected", "item:neg_sugg_link",
		"item:neg_still_blocked", "item:neg_agent_needs_you", "item:neg_agent_pending_int",
		"item:neg_agent_stopped", "item:neg_agent_errored", "item:neg_agent_stalled",
		"item:neg_unreachable_machine", "item:neg_abandoned", "item:neg_stale",
	}
	for _, id := range guardedIDs {
		snap := st.loadItem(t, id)
		if snap.Handling == nil || snap.Handling.State != assistant.HandlingDone {
			t.Fatalf("%s unexpectedly changed handling state to %+v", id, snap.Handling)
		}
		if snap.Follow == nil || snap.Follow.Checks != 3 || snap.Follow.CheckAt != nil {
			t.Fatalf("%s unexpectedly mutated Follow: %+v", id, snap.Follow)
		}
		for _, e := range snap.Chain {
			if e.Kind == assistant.ChainWaiting && strings.Contains(e.Text, "resumed") {
				t.Fatalf("%s unexpectedly appended resumed chain entry: %+v", id, snap.Chain)
			}
		}
	}
	if got := st.loadItem(t, "item:neg_closed"); got.DoneAt == nil {
		t.Fatalf("closed item was resurrected")
	}
	if got := st.loadItem(t, "item:neg_merged"); got.MergedInto != "item:other" {
		t.Fatalf("merged item lost MergedInto: %q", got.MergedInto)
	}
	if got := st.loadItem(t, "item:neg_sugg"); got.Suggestion == nil || got.Suggestion.Text != "Draft reply" {
		t.Fatalf("pending suggestion was clobbered: %+v", got.Suggestion)
	}

	// Verify hub-routed (Devices == nil) periodic catch-up fails closed on BOTH StateNeedsYou AND RPC session lookup error!
	stHub := newMemFollowUpStore(t)
	hubOnly := newFollowUpTestHub()
	hubOnly.setSessionsErr(testOfflineMachine, errors.New("rpc timeout"))
	svcHub := assistant.New(assistant.Options{
		Hub:     hubOnly,
		Store:   func() assistant.Store { return stHub },
		Modules: []modapi.Module{},
	})
	tHubNY := createTestTask(t, svcHub, "Hub-routed NeedsYou task")
	tHubErr := createTestTask(t, svcHub, "Hub-routed unreachable machine task")
	tHubBarrier := createTestTask(t, svcHub, "Hub-routed healthy barrier")
	bindTestWorker(t, svcHub, tHubNY, "worker-hub-ny")
	bindTestWorkerOn(t, svcHub, tHubErr, testOfflineMachine, "worker-hub-err")
	bindTestWorker(t, svcHub, tHubBarrier, "worker-hub-barrier")
	hubOnly.setHostSessions(
		proto.Session{SessionID: "worker-hub-ny", State: proto.StateNeedsYou, ActivityAt: &actAt, UpdatedAt: actAt},
		proto.Session{SessionID: "worker-hub-barrier", State: proto.StateWorking, ActivityAt: &actAt, UpdatedAt: actAt},
	)
	stHub.seedItem(t, newFollowUpAskItem("item:neg_hub_ny", tHubNY, "sess_neg_hub_ny", origUpdatedAt, handlingSince))
	stHub.seedItem(t, newFollowUpAskItem("item:neg_hub_err", tHubErr, "sess_neg_hub_err", origUpdatedAt, handlingSince))
	stHub.seedItem(t, newFollowUpAskItem("item:pos_hub_barrier", tHubBarrier, "sess_pos_hub_barrier", origUpdatedAt, handlingSince))
	stHub.setLinkState(tHubNY, "item:neg_hub_ny", db.TaskLinkStateConfirmed)
	stHub.setLinkState(tHubErr, "item:neg_hub_err", db.TaskLinkStateConfirmed)
	stHub.setLinkState(tHubBarrier, "item:pos_hub_barrier", db.TaskLinkStateConfirmed)
	stHub.unlockInbox()
	_ = httpJSON[map[string]any](t, svcHub, http.MethodGet, "/api/v1/inbox", nil, http.StatusOK)
	if err := svcHub.InboxCollected(ctx, w.InboxRound{Epoch: "ep-hub-guard", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "hub-routed handPass barrier healed", func() bool {
		r := stHub.loadItem(t, "item:pos_hub_barrier")
		return r.Handling != nil && r.Handling.State == assistant.HandlingWaiting
	})
	for _, id := range []string{"item:neg_hub_ny", "item:neg_hub_err"} {
		if snap := stHub.loadItem(t, id); snap.Handling == nil || snap.Handling.State != assistant.HandlingDone || snap.Follow == nil || snap.Follow.Checks != 3 {
			t.Fatalf("%s unexpectedly self-healed on hub-routed catch-up: handling=%+v follow=%+v", id, snap.Handling, snap.Follow)
		}
	}
}
