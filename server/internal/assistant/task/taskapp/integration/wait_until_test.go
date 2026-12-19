package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type waitUntilDevices struct {
	*devices.Devices
	hub *waitUntilIntegrationHub
}

func newWaitUntilDevices(hub *waitUntilIntegrationHub) *waitUntilDevices {
	return &waitUntilDevices{Devices: devices.New(devices.Options{}), hub: hub}
}

func (d *waitUntilDevices) Has(id string) bool {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	for _, m := range d.hub.devices {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (d *waitUntilDevices) List() []devices.Summary {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	out := make([]devices.Summary, 0, len(d.hub.devices))
	for _, m := range d.hub.devices {
		out = append(out, devices.Summary{ID: m.ID, Name: m.Name, Online: m.Online, Reachable: m.Reachable})
	}
	return out
}

func (d *waitUntilDevices) Summary(id string) (devices.Summary, bool) {
	for _, s := range d.List() {
		if s.ID == id {
			return s, true
		}
	}
	return devices.Summary{}, false
}

func (d *waitUntilDevices) Canonical(id string) string { return id }

func (d *waitUntilDevices) CallNode(ctx context.Context, device, method string, params json.RawMessage) (json.RawMessage, error) {
	return d.hub.DeviceCall(ctx, assistant.DeviceCall{Device: device, Method: method, Params: params})
}

func (d *waitUntilDevices) Sessions(id string) ([]proto.Session, bool) {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	s, ok := d.hub.sessions[id]
	return slices.Clone(s), ok
}

type waitUntilIntegrationStore struct {
	*larkGrantStore
	watchMu   sync.Mutex
	watches   map[string]db.ParkWatchRow
	granted   map[string]string
	supCh     chan db.TodoSupervisionRow
	settingCh chan string
}

func newWaitUntilIntegrationStore() *waitUntilIntegrationStore {
	return &waitUntilIntegrationStore{
		larkGrantStore: newLarkGrantStore(),
		watches:        map[string]db.ParkWatchRow{},
		granted:        map[string]string{},
		supCh:          make(chan db.TodoSupervisionRow, 32),
		settingCh:      make(chan string, 64),
	}
}

func (s *waitUntilIntegrationStore) PutSetting(ctx context.Context, key string, v any) error {
	if err := s.larkGrantStore.PutSetting(ctx, key, v); err != nil {
		return err
	}
	if raw, ok := s.Raw(key); ok {
		select {
		case s.settingCh <- string(raw):
		default:
		}
	}
	return nil
}

func (s *waitUntilIntegrationStore) hasLinkedSupervisorNotice(substr string) bool {
	for _, raw := range s.RawPrefix("") {
		body := string(raw)
		if strings.Contains(body, "agent-wait-linked@") && strings.Contains(body, substr) {
			return true
		}
	}
	return false
}

func (s *waitUntilIntegrationStore) PutTodoSupervision(ctx context.Context, r db.TodoSupervisionRow) error {
	if err := s.larkGrantStore.PutTodoSupervision(ctx, r); err != nil {
		return err
	}
	select {
	case s.supCh <- r:
	default:
	}
	return nil
}

func (s *waitUntilIntegrationStore) LinkTodoAgentWithSource(_ context.Context, todoID, machineID, sessionID, title, cwd, agent, startError, source, via string, linkedAt time.Time, _ ...*db.TodoRun) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var released []string
	for i := range s.agents {
		if s.agents[i].MachineID == machineID && s.agents[i].SessionID == sessionID && s.agents[i].TodoID != todoID && s.agents[i].ReleasedAt == nil && s.agents[i].DismissedAt == nil {
			at := linkedAt
			s.agents[i].ReleasedAt = &at
			released = append(released, s.agents[i].TodoID)
		}
	}
	s.agents = append(s.agents, db.TodoAgentRow{
		TodoID: todoID, MachineID: machineID, SessionID: sessionID,
		Title: title, Cwd: cwd, Agent: agent, StartError: startError,
		Source: source, Via: via, LinkedAt: linkedAt,
	})
	return released, nil
}

func (s *waitUntilIntegrationStore) ReleaseTodoAgent(_ context.Context, todoID, machineID, sessionID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.agents {
		if s.agents[i].TodoID == todoID && s.agents[i].MachineID == machineID && s.agents[i].SessionID == sessionID && s.agents[i].ReleasedAt == nil {
			t := at
			s.agents[i].ReleasedAt = &t
		}
	}
	return nil
}

func waitWatchKey(todoID string, parkAt time.Time) string {
	return todoID + "\n" + parkAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
}

func (s *waitUntilIntegrationStore) PutParkWatch(_ context.Context, r db.ParkWatchRow) error {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	r.Condition = slices.Clone(r.Condition)
	r.Observation = slices.Clone(r.Observation)
	s.watches[waitWatchKey(r.TodoID, r.ParkAt)] = r
	return nil
}

func (s *waitUntilIntegrationStore) ClaimParkWatches(context.Context, time.Time) ([]db.ParkWatchRow, error) {
	return nil, nil
}

func (s *waitUntilIntegrationStore) FinishParkWatch(_ context.Context, r db.ParkWatchRow) (bool, error) {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	s.watches[waitWatchKey(r.TodoID, r.ParkAt)] = r
	return true, nil
}

func (s *waitUntilIntegrationStore) ParkWatchApproved(_ context.Context, machine, command string) (bool, error) {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	return s.granted[machine+"\n"+command] != "", nil
}

func (s *waitUntilIntegrationStore) ApproveParkWatch(_ context.Context, machine, command, id string, _ time.Time) error {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	s.granted[machine+"\n"+command] = id
	return nil
}

func (s *waitUntilIntegrationStore) ControlParkWatch(_ context.Context, todoID string, parkAt time.Time, stop bool, now time.Time) (bool, error) {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	k := waitWatchKey(todoID, parkAt)
	row, ok := s.watches[k]
	if !ok {
		return false, nil
	}
	row.Stopped = stop
	row.NextAt = now
	s.watches[k] = row
	return true, nil
}

type waitUntilIntegrationHub struct {
	*resumeFakeHub
	sendCh chan map[string]any
}

func newWaitUntilIntegrationHub() *waitUntilIntegrationHub {
	return &waitUntilIntegrationHub{
		resumeFakeHub: newResumeFakeHub(),
		sendCh:        make(chan map[string]any, 32),
	}
}

func (h *waitUntilIntegrationHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	if p.Method == assistantwire.DeviceSessionSend || p.Method == assistantwire.DeviceSessionSendOnce {
		var m map[string]any
		b, _ := json.Marshal(p.Params)
		_ = json.Unmarshal(b, &m)
		h.mu.Lock()
		h.sends = append(h.sends, m)
		h.mu.Unlock()
		select {
		case h.sendCh <- m:
		default:
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
	return h.resumeFakeHub.DeviceCall(ctx, p)
}

type storedReview struct {
	At           time.Time `json:"at"`
	Verdict      string    `json:"verdict"`
	Until        time.Time `json:"until"`
	Reason       string    `json:"reason"`
	WatchStopped bool      `json:"watch_stopped,omitempty"`
	ParkEndedAt  time.Time `json:"park_ended_at,omitzero"`
	AgentWait    *struct {
		ID               string    `json:"id"`
		Machine          string    `json:"machine"`
		Session          string    `json:"session"`
		Outcome          string    `json:"outcome,omitempty"`
		WakeSentAt       time.Time `json:"wake_sent_at,omitzero"`
		NotifySupervisor bool      `json:"notify_supervisor,omitempty"`
	} `json:"agent_wait,omitempty"`
}

func readStoredSupervision(t *testing.T, st *waitUntilIntegrationStore, todoID string) (db.TodoSupervisionRow, []storedReview) {
	t.Helper()
	st.mu.Lock()
	row := st.sups[todoID]
	st.mu.Unlock()
	var reviews []storedReview
	if len(row.Reviews) > 0 {
		if err := json.Unmarshal(row.Reviews, &reviews); err != nil {
			t.Fatalf("unmarshal reviews: %v (%s)", err, row.Reviews)
		}
	}
	return row, reviews
}

func setupWaitUntilEnv(t *testing.T) (*assistant.Service, *waitUntilIntegrationHub, *waitUntilIntegrationStore, string) {
	t.Helper()
	hub := newWaitUntilIntegrationHub()
	st := newWaitUntilIntegrationStore()
	if err := st.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id":              "server",
		"main":                    "main0001",
		"leaders":                 []string{"lead0001"},
		"wait_until":              true,
		"orchestration_policy":    settings.OrchestrationAutonomous,
		"park_watch_auto_approve": false,
	}); err != nil {
		t.Fatal(err)
	}
	hub.setSessions("server",
		proto.Session{SessionID: "main0001", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/u/.persona/assistant"},
		proto.Session{SessionID: "lead0001", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/u/.persona/assistant"},
	)
	hub.setSessions("box",
		proto.Session{SessionID: "wrk00001", MachineID: "box", Agent: "claude", Status: proto.StatusIdle, State: proto.StateIdle, PaneID: "%1", Cwd: "/code/app"},
		proto.Session{SessionID: "wrk00002", MachineID: "box", Agent: "claude", Status: proto.StatusIdle, State: proto.StateIdle, PaneID: "%2", Cwd: "/code/app"},
	)
	svc := assistant.New(assistant.Options{Hub: hub, Devices: newWaitUntilDevices(hub), Store: func() assistant.Store { return st }, Logf: func(string, ...any) {}})
	res, err := runToolJSON(t, svc, "lead0001", "agent_send", map[string]any{
		"machine": "box", "session_id": "wrk00001", "text": "Finish PR checks",
		"task": map[string]any{"title": "Finish PR checks", "done_when": []string{"PR merged"}},
	})
	if err != nil {
		t.Fatalf("assign worker: %v (%s)", err, res)
	}
	code, body := resumeHTTPJSON(t, svc, http.MethodGet, "/api/v1/todos", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos = %d: %s", code, body)
	}
	var list struct {
		Todos []struct {
			ID string `json:"id"`
		} `json:"todos"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list.Todos) != 1 {
		t.Fatalf("expected 1 todo, got %d (%s)", len(list.Todos), body)
	}
	return svc, hub, st, list.Todos[0].ID
}

func TestWaitUntilExpiredBeforeSweepRegistersNewRound(t *testing.T) {
	svc, hub, st, todoID := setupWaitUntilEnv(t)
	waitArgs := json.RawMessage(`{"reason":"Hub deploys target commit","until":"1h","deploy_contains":{"environment":"local_hub","repository":"nwverse/persona","commit":"0123456789abcdef0123456789abcdef01234567"}}`)
	res := callAgentTool(t, svc, "box", "wrk00001", "wait_until", waitArgs)
	if res.IsError {
		t.Fatalf("initial wait_until failed: %+v", res)
	}
	// Simulate the deadline passing before sweepAgentWaits has recorded Outcome="timeout".
	st.mu.Lock()
	row := st.sups[todoID]
	var rawReviews []map[string]any
	if err := json.Unmarshal(row.Reviews, &rawReviews); err != nil || len(rawReviews) == 0 {
		st.mu.Unlock()
		t.Fatalf("unmarshal stored reviews: %v (%s)", err, row.Reviews)
	}
	rawReviews[len(rawReviews)-1]["until"] = time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	row.Reviews, _ = json.Marshal(rawReviews)
	st.sups[todoID] = row
	st.mu.Unlock()

	reloaded := assistant.New(assistant.Options{Hub: hub, Devices: newWaitUntilDevices(hub), Store: func() assistant.Store { return st }, Logf: func(string, ...any) {}})
	nextArgs := json.RawMessage(`{"reason":"Hub deploys target commit (round 2)","until":"2h","deploy_contains":{"environment":"local_hub","repository":"nwverse/persona","commit":"0123456789abcdef0123456789abcdef01234567"}}`)
	res = callAgentTool(t, reloaded, "box", "wrk00001", "wait_until", nextArgs)
	if res.IsError {
		t.Fatalf("wait_until after expired deadline failed: %+v", res)
	}
	text := res.Content[0].Text
	if strings.Contains(text, `"already_waiting"`) || !strings.Contains(text, `"state":"waiting"`) {
		t.Fatalf("expired wait returned already_waiting instead of registering a new round: %s", text)
	}
	_, reviews := readStoredSupervision(t, st, todoID)
	if len(reviews) < 2 {
		t.Fatalf("expected 2 review rounds, got %d", len(reviews))
	}
	first, second := reviews[len(reviews)-2], reviews[len(reviews)-1]
	if first.AgentWait == nil || first.AgentWait.Outcome != "timeout" || first.AgentWait.WakeSentAt.IsZero() || !first.WatchStopped || first.ParkEndedAt.IsZero() {
		t.Fatalf("expired round was not fenced cleanly: %+v (wait=%+v)", first, first.AgentWait)
	}
	if second.AgentWait == nil || second.AgentWait.Outcome != "" || !second.AgentWait.WakeSentAt.IsZero() || second.AgentWait.ID == first.AgentWait.ID {
		t.Fatalf("new round was not cleanly registered: %+v (wait=%+v)", second, second.AgentWait)
	}
}

func TestWaitUntilRetiredWorkerDoesNotBlockReplacementWorker(t *testing.T) {
	svc, _, st, todoID := setupWaitUntilEnv(t)
	parkArgs, _ := json.Marshal(map[string]any{
		"todo_id":    todoID,
		"verdict":    "parked",
		"waiting_on": "external_event",
		"until":      time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"reason":     "Waiting for PR 42",
		"evidence":   map[string]any{"kind": "external_event", "target": "Hub deploy", "wake": "Hub deploys commit", "next_actor": "external", "deploy_contains": map[string]any{"environment": "local_hub", "repository": "nwverse/persona", "commit": "0123456789abcdef0123456789abcdef01234567"}},
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{MachineID: "server", SessionID: "lead0001", Name: "task_review", Arguments: parkArgs}); res.IsError {
		t.Fatalf("supervisor task_review(parked): %+v", res)
	}
	waitArgs := json.RawMessage(`{"reason":"Hub deploys target commit","until":"1h","deploy_contains":{"environment":"local_hub","repository":"nwverse/persona","commit":"0123456789abcdef0123456789abcdef01234567"}}`)
	if res := callAgentTool(t, svc, "box", "wrk00001", "wait_until", waitArgs); res.IsError {
		t.Fatalf("wrk00001 adopt park: %+v", res)
	}
	if code, body := resumeHTTPJSON(t, svc, http.MethodPut, "/api/v1/todos/"+todoID+"/agents/box/wrk00002", map[string]any{}); code != http.StatusOK {
		t.Fatalf("link wrk00002 = %d: %s", code, body)
	}
	if res := callAgentTool(t, svc, "box", "wrk00002", "wait_until", waitArgs); !res.IsError {
		t.Fatalf("second active worker should be refused while wrk00001 wait is active: %+v", res)
	}
	// Retire wrk00001 by moving it to another to-do, releasing its active link on todoID.
	code, body := resumeHTTPJSON(t, svc, http.MethodPost, "/api/v1/todos", map[string]any{"title": "Other work"})
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create tangent todo = %d: %s", code, body)
	}
	var created struct {
		Todo struct {
			ID string `json:"id"`
		} `json:"todo"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.Todo.ID == "" {
		t.Fatalf("decode tangent todo: %v (%s)", err, body)
	}
	if code, body := resumeHTTPJSON(t, svc, http.MethodPut, "/api/v1/todos/"+created.Todo.ID+"/agents/box/wrk00001", map[string]any{}); code != http.StatusOK {
		t.Fatalf("reassign wrk00001 = %d: %s", code, body)
	}
	res := callAgentTool(t, svc, "box", "wrk00002", "wait_until", waitArgs)
	if res.IsError {
		t.Fatalf("replacement worker wrk00002 refused after wrk00001 retired: %+v", res)
	}
	_, reviews := readStoredSupervision(t, st, todoID)
	cur := reviews[len(reviews)-1]
	if cur.AgentWait == nil || cur.AgentWait.Session != "wrk00002" || !cur.AgentWait.NotifySupervisor {
		t.Fatalf("replacement wait = %+v (wait=%+v)", cur, cur.AgentWait)
	}
}

func TestWaitUntilWatchStopCancelsWaitAndNotifiesSupervisor(t *testing.T) {
	svc, hub, st, todoID := setupWaitUntilEnv(t)
	parkArgs, _ := json.Marshal(map[string]any{
		"todo_id":    todoID,
		"verdict":    "parked",
		"waiting_on": "external_event",
		"until":      time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"reason":     "Waiting for build 101",
		"evidence":   map[string]any{"kind": "external_event", "target": "Build 101", "wake": "Hub deploys commit", "next_actor": "external", "deploy_contains": map[string]any{"environment": "local_hub", "repository": "nwverse/persona", "commit": "0123456789abcdef0123456789abcdef01234567"}},
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{MachineID: "server", SessionID: "lead0001", Name: "task_review", Arguments: parkArgs}); res.IsError {
		t.Fatalf("supervisor task_review(parked): %+v", res)
	}
	watchArgs := json.RawMessage(`{"reason":"Build 101 finishes","until":"1h","target":"Build 101","watch":{"machine":"box","command":"custom-cli build status 101","trigger":"changed","interval_s":60,"timeout_s":10}}`)
	res := callAgentTool(t, svc, "box", "wrk00001", "wait_until", watchArgs)
	if res.IsError {
		t.Fatalf("wait_until watch failed: %+v", res)
	}
	_, reviews := readStoredSupervision(t, st, todoID)
	parkAt := reviews[len(reviews)-1].At
	code, body := resumeHTTPJSON(t, svc, http.MethodPost, "/api/v1/todos/"+todoID+"/watch/stop", map[string]any{"park_at": parkAt.Format(time.RFC3339Nano)})
	if code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("watch/stop = %d: %s", code, body)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	gotCancelWake := false
	for !gotCancelWake {
		select {
		case msg := <-hub.sendCh:
			text, _ := msg["text"].(string)
			if msg["session_id"] == "wrk00001" && strings.Contains(text, "ended (cancelled)") {
				gotCancelWake = true
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for cancellation wake after watch/stop")
		}
	}
	for !st.hasLinkedSupervisorNotice("ended (cancelled)") {
		select {
		case <-st.settingCh:
		case <-ctx.Done():
			t.Fatal("linked supervisor was not notified when adopted watch was cancelled via watch/stop")
		}
	}
	nextArgs := json.RawMessage(`{"reason":"Hub deploys target commit","until":"2h","deploy_contains":{"environment":"local_hub","repository":"nwverse/persona","commit":"0123456789abcdef0123456789abcdef01234567"}}`)
	res = callAgentTool(t, svc, "box", "wrk00001", "wait_until", nextArgs)
	if res.IsError || strings.Contains(res.Content[0].Text, `"already_waiting"`) || !strings.Contains(res.Content[0].Text, `"state":"waiting"`) {
		t.Fatalf("wait_until after watch/stop = %+v", res)
	}
}

func TestWaitUntilTaskReviewSupersedingActiveWaitFencesIt(t *testing.T) {
	svc, _, st, todoID := setupWaitUntilEnv(t)
	waitArgs := json.RawMessage(`{"reason":"Hub deploys target commit","until":"1h","deploy_contains":{"environment":"local_hub","repository":"nwverse/persona","commit":"0123456789abcdef0123456789abcdef01234567"}}`)
	if res := callAgentTool(t, svc, "box", "wrk00001", "wait_until", waitArgs); res.IsError {
		t.Fatalf("wait_until failed: %+v", res)
	}
	reworkArgs, _ := json.Marshal(map[string]any{
		"todo_id":     todoID,
		"verdict":     "rework",
		"rework_kind": "external_input",
		"note":        "Rebase onto latest main before waiting",
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{MachineID: "server", SessionID: "lead0001", Name: "task_review", Arguments: reworkArgs}); res.IsError {
		t.Fatalf("task_review(rework) failed: %+v", res)
	}
	_, reviews := readStoredSupervision(t, st, todoID)
	if len(reviews) < 2 {
		t.Fatalf("expected 2 reviews, got %d", len(reviews))
	}
	old := reviews[len(reviews)-2]
	if old.AgentWait == nil || old.AgentWait.Outcome != "cancelled" || old.AgentWait.WakeSentAt.IsZero() || !old.WatchStopped || old.ParkEndedAt.IsZero() {
		t.Fatalf("superseded active AgentWait was not fenced by task_review: %+v (wait=%+v)", old, old.AgentWait)
	}
}

func TestWaitUntilSupervisorParkWithoutLiveAgentStaysSupervisorOwned(t *testing.T) {
	hub := newWaitUntilIntegrationHub()
	st := newWaitUntilIntegrationStore()
	if err := st.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id": "server",
		"main":       "main0001",
		"leaders":    []string{"lead0001"},
		"wait_until": true,
	}); err != nil {
		t.Fatal(err)
	}
	hub.setSessions("server",
		proto.Session{SessionID: "main0001", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/u/.persona/assistant"},
		proto.Session{SessionID: "lead0001", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/u/.persona/assistant"},
	)
	now := time.Now().UTC()
	const todoID = "todo_no_agent_park"
	if err := st.CreateTodo(t.Context(), db.TodoRow{
		ID: todoID, Title: "Wait on upstream release", ItemType: db.ItemTypeTask,
		Origin: "lead0001", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutTodoSupervision(t.Context(), db.TodoSupervisionRow{
		TodoID: todoID, Supervisor: "lead0001", SupervisorSource: "manual",
		DoneWhen: []string{"Upstream released"}, Reviews: json.RawMessage(`[]`), UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	svc := assistant.New(assistant.Options{Hub: hub, Devices: newWaitUntilDevices(hub), Store: func() assistant.Store { return st }, Logf: func(string, ...any) {}})
	parkArgs, _ := json.Marshal(map[string]any{
		"todo_id":    todoID,
		"verdict":    "parked",
		"waiting_on": "external_event",
		"until":      now.Add(time.Hour).Format(time.RFC3339),
		"reason":     "Waiting for upstream deployment",
		"evidence":   map[string]any{"kind": "external_event", "target": "Hub deploy", "wake": "Hub deploys commit", "next_actor": "external", "deploy_contains": map[string]any{"environment": "local_hub", "repository": "nwverse/persona", "commit": "0123456789abcdef0123456789abcdef01234567"}},
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{MachineID: "server", SessionID: "lead0001", Name: "task_review", Arguments: parkArgs}); res.IsError {
		t.Fatalf("supervisor park without live agent failed: %+v", res)
	}
	row, reviews := readStoredSupervision(t, st, todoID)
	if row.State != "parked" || len(reviews) != 1 || reviews[0].AgentWait != nil {
		t.Fatalf("no-agent supervisor park changed behavior: state=%q reviews=%+v", row.State, reviews)
	}
}

func TestWaitUntilSessionRetirementSweepClearsWaitWithoutWakingRetiredSession(t *testing.T) {
	svc, hub, st, todoID := setupWaitUntilEnv(t)
	parkArgs, _ := json.Marshal(map[string]any{
		"todo_id":    todoID,
		"verdict":    "parked",
		"waiting_on": "external_event",
		"until":      time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"reason":     "Waiting for build 202",
		"evidence":   map[string]any{"kind": "external_event", "target": "Build 202", "wake": "Build 202 finishes", "next_actor": "external", "deploy_contains": map[string]any{"environment": "local_hub", "repository": "nwverse/persona", "commit": "0123456789abcdef0123456789abcdef01234567"}},
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{MachineID: "server", SessionID: "lead0001", Name: "task_review", Arguments: parkArgs}); res.IsError {
		t.Fatalf("supervisor task_review(parked): %+v", res)
	}
	watchArgs := json.RawMessage(`{"reason":"Build 202 finishes","until":"1h","target":"Build 202","watch":{"machine":"box","command":"custom-cli build status 202","trigger":"changed","interval_s":60,"timeout_s":10}}`)
	if res := callAgentTool(t, svc, "box", "wrk00001", "wait_until", watchArgs); res.IsError {
		t.Fatalf("wrk00001 wait_until watch: %+v", res)
	}
	// Create a second task so retiring wrk00001 releases its active link on todoID, and use a watch/stop on todoID2 to trigger sweepAgentWaits deterministically.
	res, err := runToolJSON(t, svc, "lead0001", "agent_send", map[string]any{
		"machine": "box", "session_id": "wrk00002", "text": "Secondary task",
		"task": map[string]any{"title": "Secondary task", "done_when": []string{"Done"}},
	})
	if err != nil {
		t.Fatalf("assign wrk00002: %v (%s)", err, res)
	}
	code, body := resumeHTTPJSON(t, svc, http.MethodGet, "/api/v1/todos", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos = %d: %s", code, body)
	}
	var list struct {
		Todos []struct {
			ID string `json:"id"`
		} `json:"todos"`
	}
	_ = json.Unmarshal(body, &list)
	var todoID2 string
	for _, td := range list.Todos {
		if td.ID != todoID {
			todoID2 = td.ID
		}
	}
	if todoID2 == "" {
		t.Fatal("missing secondary todo")
	}
	if res := callAgentTool(t, svc, "box", "wrk00002", "wait_until", json.RawMessage(`{"reason":"Helper watch","until":"1h","target":"Helper","watch":{"machine":"box","command":"custom-cli helper status","trigger":"changed","interval_s":60,"timeout_s":10}}`)); res.IsError {
		t.Fatalf("wrk00002 watch: %+v", res)
	}
	_, rev2 := readStoredSupervision(t, st, todoID2)
	parkAt2 := rev2[len(rev2)-1].At
	// Retire wrk00001 from todoID by reassigning it to todoID2.
	if code, body := resumeHTTPJSON(t, svc, http.MethodPut, "/api/v1/todos/"+todoID2+"/agents/box/wrk00001", map[string]any{}); code != http.StatusOK {
		t.Fatalf("reassign wrk00001 = %d: %s", code, body)
	}
	// Drain any earlier supervision updates, then stop todoID2's watch to trigger startAgentWaitSweep.
	for len(st.supCh) > 0 {
		<-st.supCh
	}
	if code, body := resumeHTTPJSON(t, svc, http.MethodPost, "/api/v1/todos/"+todoID2+"/watch/stop", map[string]any{"park_at": parkAt2.Format(time.RFC3339Nano)}); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("watch/stop todoID2 = %d: %s", code, body)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		row, reviews := readStoredSupervision(t, st, todoID)
		last := reviews[len(reviews)-1]
		if row.State == "" && last.WatchStopped && last.AgentWait != nil && last.AgentWait.Outcome == "cancelled" && !last.AgentWait.WakeSentAt.IsZero() {
			break
		}
		select {
		case <-st.supCh:
		case <-ctx.Done():
			t.Fatalf("retired session wait was not cleared on sweep: state=%q last=%+v wait=%+v", row.State, last, last.AgentWait)
		}
	}
	for !st.hasLinkedSupervisorNotice("ended (cancelled)") {
		select {
		case <-st.settingCh:
		case <-ctx.Done():
			t.Fatal("linked supervisor was not notified when adopted wait ended on session retirement")
		}
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, s := range hub.sends {
		text, _ := s["text"].(string)
		if s["session_id"] == "wrk00001" && strings.Contains(text, "wait_until") {
			t.Fatalf("retired session wrk00001 was woken after retirement: %+v", s)
		}
	}
}
