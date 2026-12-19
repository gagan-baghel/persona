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

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/execpoolhost"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/link"
	_ "github.com/nwverse/persona/server/internal/modules/all"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func requireExecutionPoolsModule(t *testing.T) {
	t.Helper()
	if !execpoolhost.InBuild(moduleswitch.Set{}) {
		t.Skip("execution pools module not in build")
	}
}

type poolScopeStart struct {
	machine  string
	launcher string
}

type poolScopeHub struct {
	mu          sync.Mutex
	devices     []assistant.Device
	sessions    map[string][]proto.Session
	starts      chan poolScopeStart
	seq         int
	pauseOn     map[string]chan struct{}
	pausedNotif map[string]chan struct{}
}

func newPoolScopeHub() *poolScopeHub {
	return &poolScopeHub{
		devices: []assistant.Device{
			{ID: "machine-a", Name: "host-a", SSHHost: "host-a", Home: "/home/dev", Online: true, Reachable: true},
			{ID: "machine-b", Name: "host-b", SSHHost: "host-b", Home: "/home/dev", Online: true, Reachable: true},
		},
		sessions: map[string][]proto.Session{
			"machine-a": {{SessionID: "main-sess", MachineID: "machine-a", Assistant: true, Cwd: "/home/dev/.persona/assistant", Status: proto.StatusIdle, State: proto.StateIdle, PermissionMode: "default"}},
			"machine-b": {},
		},
		starts:      make(chan poolScopeStart, 32),
		pauseOn:     map[string]chan struct{}{},
		pausedNotif: map[string]chan struct{}{},
	}
}

func (h *poolScopeHub) pauseMachine(machine string) (entered <-chan struct{}, release func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ent := make(chan struct{}, 4)
	rel := make(chan struct{})
	h.pausedNotif[machine] = ent
	h.pauseOn[machine] = rel
	var once sync.Once
	return ent, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.pauseOn, machine)
			delete(h.pausedNotif, machine)
			h.mu.Unlock()
			close(rel)
		})
	}
}

func (h *poolScopeHub) recordStart(machine string, params json.RawMessage) (json.RawMessage, error) {
	var req struct {
		Launcher string `json:"launcher"`
	}
	_ = json.Unmarshal(params, &req)

	h.mu.Lock()
	h.seq++
	sid := fmt.Sprintf("started-%d", h.seq)
	ent := h.pausedNotif[machine]
	rel := h.pauseOn[machine]
	h.mu.Unlock()

	if ent != nil {
		select {
		case ent <- struct{}{}:
		default:
		}
	}
	if rel != nil {
		<-rel
	}
	h.starts <- poolScopeStart{machine: machine, launcher: req.Launcher}
	return json.Marshal(map[string]any{"session_id": sid, "ok": true})
}

func (*poolScopeHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Owner: "owner", Locale: "en", Assistant: assistant.Placement{MachineID: "machine-a"}}, nil
}

func (h *poolScopeHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case assistant.DeviceDevicesList:
		h.mu.Lock()
		devs := slices.Clone(h.devices)
		h.mu.Unlock()
		return json.Marshal(map[string]any{"devices": devs, "complete": true})
	case assistant.DeviceSessionsList:
		h.mu.Lock()
		list := slices.Clone(h.sessions[call.Device])
		h.mu.Unlock()
		return json.Marshal(map[string]any{"sessions": list})
	case assistant.DeviceSessionGet:
		var args struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &args)
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, sess := range h.sessions[call.Device] {
			if sess.SessionID == args.SessionID {
				return json.Marshal(map[string]any{"session": sess, "ok": true})
			}
		}
		return json.RawMessage(`{"ok":false}`), nil
	case "session.create", "session.start":
		return h.recordStart(call.Device, call.Params)
	case "fs.stat":
		return statDirsResponse(call.Params)
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (*poolScopeHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*poolScopeHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*poolScopeHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*poolScopeHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (*poolScopeHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (*poolScopeHub) Tell(string, any) error                                   { return nil }
func (*poolScopeHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}

type poolScopeDevices struct {
	hub      *poolScopeHub
	mu       sync.Mutex
	machines map[string]*proto.Machine
	samples  map[string]*proto.MetricSample
}

var _ assistant.Devices = (*poolScopeDevices)(nil)

func newPoolScopeDevices(hub *poolScopeHub) *poolScopeDevices {
	makeSample := func() *proto.MetricSample {
		procs := 0
		load := 0.2
		return &proto.MetricSample{
			T:           time.Now().Unix(),
			Load:        &load,
			MemTotal:    64 * diskGiB,
			MemUsed:     8 * diskGiB,
			ClaudeProcs: &procs,
			Disks:       []proto.DiskSpace{diskOf("/", proto.DiskHoldsSystem, 200)},
		}
	}
	return &poolScopeDevices{
		hub: hub,
		machines: map[string]*proto.Machine{
			"machine-a": {ID: "machine-a", Name: "host-a", OS: "linux", Online: true, System: &proto.System{OS: "linux", Cores: 16, Memory: 64 * diskGiB}},
			"machine-b": {ID: "machine-b", Name: "host-b", OS: "linux", Online: true, System: &proto.System{OS: "linux", Cores: 16, Memory: 64 * diskGiB}},
		},
		samples: map[string]*proto.MetricSample{
			"machine-a": makeSample(),
			"machine-b": makeSample(),
		},
	}
}

func (d *poolScopeDevices) Hello(json.RawMessage)                  {}
func (d *poolScopeDevices) BusUp()                                 {}
func (d *poolScopeDevices) SetKeep(map[string][]string)            {}
func (d *poolScopeDevices) Event(string, json.RawMessage) bool     { return false }
func (d *poolScopeDevices) Handler(next http.Handler) http.Handler { return next }
func (d *poolScopeDevices) Has(id string) bool {
	c := d.Canonical(id)
	return c == "machine-a" || c == "machine-b"
}
func (d *poolScopeDevices) Canonical(id string) string {
	// Keep display names ("host-a"/"host-b") resolved ONLY via Device.Name/machineByName, and resolve
	// absorbed/legacy machine IDs ("legacy-a"/"legacy-b") ONLY via Canonical so integration tests cover both paths independently.
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "legacy-a", "machine-a":
		return "machine-a"
	case "legacy-b", "machine-b":
		return "machine-b"
	default:
		return strings.TrimSpace(id)
	}
}
func (d *poolScopeDevices) ConnectedNodeIDs() []string        { return []string{"machine-a", "machine-b"} }
func (d *poolScopeDevices) ConnectedAt(string) time.Time      { return time.Time{} }
func (d *poolScopeDevices) Watched(string, string) bool       { return false }
func (d *poolScopeDevices) Usage() assistantwire.UsageSummary { return assistantwire.UsageSummary{} }
func (d *poolScopeDevices) CapacitySnapshot(context.Context) proto.CapacitySnapshot {
	return proto.CapacitySnapshot{}
}
func (d *poolScopeDevices) UsageAccounts(context.Context) []proto.UsageAccount { return nil }
func (d *poolScopeDevices) UsageGatewayAccounts() proto.GatewayAccounts {
	return proto.GatewayAccounts{}
}
func (d *poolScopeDevices) UsageGatewaySourceForURL(string) (string, bool)     { return "", false }
func (d *poolScopeDevices) GatewayRetryAt(string, string, time.Time) time.Time { return time.Time{} }
func (d *poolScopeDevices) Follow(context.Context, string, string, bool) error { return nil }
func (d *poolScopeDevices) SetAttention(link.Attention)                        {}
func (d *poolScopeDevices) LinkRang(context.Context, string, time.Duration) bool {
	return false
}
func (d *poolScopeDevices) HeldMessages(string, i18n.Lang) map[string][]proto.UndeliveredMessage {
	return nil
}
func (d *poolScopeDevices) HeldRetry(context.Context, string, string) (bool, error) {
	return false, nil
}
func (d *poolScopeDevices) HeldDelete(context.Context, string, string) (bool, error) {
	return false, nil
}
func (d *poolScopeDevices) AgentTransfer(context.Context, devices.AgentTransfer) (devices.AgentTransferResult, error) {
	return devices.AgentTransferResult{}, errors.New("unused")
}
func (d *poolScopeDevices) Shown(string) (devices.Shown, bool) { return devices.Shown{}, false }
func (d *poolScopeDevices) List() []devices.Summary {
	return []devices.Summary{
		{ID: "machine-a", Name: "host-a", SSHHost: "host-a", Home: "/home/dev", Online: true, Reachable: true},
		{ID: "machine-b", Name: "host-b", SSHHost: "host-b", Home: "/home/dev", Online: true, Reachable: true},
	}
}
func (d *poolScopeDevices) Summary(id string) (devices.Summary, bool) {
	c := d.Canonical(id)
	for _, s := range d.List() {
		if s.ID == c {
			return s, true
		}
	}
	return devices.Summary{}, false
}
func (d *poolScopeDevices) MachineResources(id string) (*proto.Machine, *proto.MetricSample, *bool) {
	c := d.Canonical(id)
	d.mu.Lock()
	defer d.mu.Unlock()
	m := d.machines[c]
	s := d.samples[c]
	if m == nil || s == nil {
		return nil, nil, nil
	}
	cpM, cpS := *m, *s
	cpS.Disks = slices.Clone(s.Disks)
	return &cpM, &cpS, nil
}
func (d *poolScopeDevices) Sessions(id string) ([]proto.Session, bool) {
	c := d.Canonical(id)
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	return slices.Clone(d.hub.sessions[c]), true
}
func (d *poolScopeDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return append(dst, rows...), ok
}
func (d *poolScopeDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	out := rows[:0]
	for i := range rows {
		if keep(&rows[i]) {
			out = append(out, rows[i])
		}
	}
	return out, ok
}
func (d *poolScopeDevices) Session(id, session string) (proto.Session, bool) {
	c := d.Canonical(id)
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	for _, row := range d.hub.sessions[c] {
		if row.SessionID == session {
			return row, true
		}
	}
	return proto.Session{}, false
}
func (d *poolScopeDevices) CallNode(_ context.Context, machine, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case "session.create", "session.start":
		return d.hub.recordStart(d.Canonical(machine), params)
	case "fs.stat":
		return statDirsResponse(params)
	default:
		return json.RawMessage(`{}`), nil
	}
}
func (d *poolScopeDevices) Request(ctx context.Context, method string, params json.RawMessage) (any, bool, error) {
	if method != devicewire.MethodCall {
		return nil, false, nil
	}
	var p devicewire.NodeCall
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, true, err
	}
	out, err := d.CallNode(ctx, p.MachineID, p.Method, p.Params)
	return out, true, err
}

type poolScopeStore struct {
	*platformtest.MemStore
	mu          sync.Mutex
	plans       map[string]db.TaskPlanRow
	planUpdated chan db.TaskPlanRow
	blockers    map[string][]db.TodoBlockerRow
}

var _ topology.Edges = (*poolScopeStore)(nil)

func (st *poolScopeStore) CreateTaskPlan(_ context.Context, p db.TaskPlanRow) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.plans == nil {
		st.plans = map[string]db.TaskPlanRow{}
	}
	p.Tasks = slices.Clone(p.Tasks)
	st.plans[p.ID] = p
	return nil
}

func (st *poolScopeStore) TaskPlan(_ context.Context, id string) (*db.TaskPlanRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	p, ok := st.plans[id]
	if !ok {
		return nil, db.ErrTaskPlanNotFound
	}
	p.Tasks = slices.Clone(p.Tasks)
	return &p, nil
}

func (st *poolScopeStore) TaskPlansByID(_ context.Context, ids []string) ([]db.TaskPlanRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []db.TaskPlanRow
	for _, id := range ids {
		if p, ok := st.plans[id]; ok {
			p.Tasks = slices.Clone(p.Tasks)
			out = append(out, p)
		}
	}
	return out, nil
}

func (st *poolScopeStore) TaskPlans(_ context.Context, conversation string) ([]db.TaskPlanRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []db.TaskPlanRow
	for _, p := range st.plans {
		if p.Conversation == conversation {
			p.Tasks = slices.Clone(p.Tasks)
			out = append(out, p)
		}
	}
	return out, nil
}

func (st *poolScopeStore) UpdateTaskPlan(_ context.Context, id, from, to string, tasks json.RawMessage, at time.Time) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	p, ok := st.plans[id]
	if !ok || p.State != from {
		return false, nil
	}
	p.State = to
	p.Tasks = slices.Clone(tasks)
	p.UpdatedAt = at
	st.plans[id] = p
	if st.planUpdated != nil {
		select {
		case st.planUpdated <- p:
		default:
		}
	}
	return true, nil
}

func (st *poolScopeStore) TaskPlansQueued(_ context.Context, _ time.Time) ([]db.TaskPlanRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []db.TaskPlanRow
	for _, p := range st.plans {
		p.Tasks = slices.Clone(p.Tasks)
		out = append(out, p)
	}
	return out, nil
}

func (st *poolScopeStore) Blockers(_ context.Context, todoID string) ([]db.TodoBlockerRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.blockers[todoID]), nil
}

func (st *poolScopeStore) Bind(_ context.Context, row db.TodoBlockerRow) (*db.TodoBlockerRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.blockers == nil {
		st.blockers = map[string][]db.TodoBlockerRow{}
	}
	row.State = db.TodoBlockerStateActive
	st.blockers[row.TodoID] = append(st.blockers[row.TodoID], row)
	cp := row
	return &cp, nil
}

func (st *poolScopeStore) Remove(_ context.Context, row db.TodoBlockerRow, _ bool) (*db.TodoBlockerRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	rows := st.blockers[row.TodoID]
	for i := range rows {
		if rows[i].ID == row.ID {
			removed := rows[i]
			removed.State = db.TodoBlockerStateCancelled
			st.blockers[row.TodoID] = slices.Delete(rows, i, i+1)
			return &removed, nil
		}
	}
	return nil, nil
}

type poolScopeEnv struct {
	t    *testing.T
	svc  *assistant.Service
	hub  *poolScopeHub
	devs *poolScopeDevices
	st   *poolScopeStore
}

func newPoolScopeEnv(t *testing.T, adm map[string]any, assistantExtra map[string]any) *poolScopeEnv {
	t.Helper()
	requireExecutionPoolsModule(t)
	ctx := context.Background()
	st := &poolScopeStore{
		MemStore:    &platformtest.MemStore{},
		planUpdated: make(chan db.TaskPlanRow, 32),
	}
	asstCfg := map[string]any{
		"machine_id":           "machine-a",
		"main":                 "main-sess",
		"orchestration_policy": settings.OrchestrationAutonomous,
	}
	for k, v := range assistantExtra {
		asstCfg[k] = v
	}
	if err := st.PutSetting(ctx, "assistant", asstCfg); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"machine-a": {{Name: "agy", Agent: "agy"}, {Name: "claude", Agent: "claude"}},
		"machine-b": {{Name: "agy", Agent: "agy"}, {Name: "claude", Agent: "claude"}},
	}); err != nil {
		t.Fatal(err)
	}
	if adm == nil {
		adm = map[string]any{"enabled": true, "max_claude_procs": 40, "hub_max_claude_procs": 40}
	}
	if err := st.PutSetting(ctx, "assistant.admission", adm); err != nil {
		t.Fatal(err)
	}
	hub := newPoolScopeHub()
	devs := newPoolScopeDevices(hub)
	svc := assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     hub,
		Devices: devs,
		Store:   func() assistant.Store { return st },
		Logf:    func(string, ...any) {},
	})
	return &poolScopeEnv{t: t, svc: svc, hub: hub, devs: devs, st: st}
}

func (e *poolScopeEnv) callHTTP(method, path, body string) (int, string) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	e.svc.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func (e *poolScopeEnv) putPool(id, body string) {
	e.t.Helper()
	if code, raw := e.callHTTP(http.MethodPut, "/api/v1/execution/pools/"+id, body); code != http.StatusOK {
		e.t.Fatalf("PUT /api/v1/execution/pools/%s = %d %s", id, code, raw)
	}
}

func (e *poolScopeEnv) poolView(id string) proto.ExecutionPoolView {
	e.t.Helper()
	code, raw := e.callHTTP(http.MethodGet, "/api/v1/execution/pools", "")
	if code != http.StatusOK {
		e.t.Fatalf("GET /api/v1/execution/pools = %d %s", code, raw)
	}
	var cat proto.ExecutionPoolCatalogView
	if err := json.Unmarshal([]byte(raw), &cat); err != nil {
		e.t.Fatalf("decode pools catalog: %v (%s)", err, raw)
	}
	for _, p := range cat.Pools {
		if p.ID.String() == id {
			return p
		}
	}
	e.t.Fatalf("pool %q not found in catalog: %+v", id, cat.Pools)
	return proto.ExecutionPoolView{}
}

func (e *poolScopeEnv) addTodo(title string, extra map[string]any) string {
	e.t.Helper()
	args := map[string]any{"title": title}
	for k, v := range extra {
		args[k] = v
	}
	raw, _ := json.Marshal(args)
	res := e.svc.Tool(context.Background(), assistant.ToolCall{
		Name:      "todo_create",
		MachineID: "machine-a",
		SessionID: "main-sess",
		Arguments: raw,
	})
	if res.IsError || len(res.Content) == 0 {
		e.t.Fatalf("todo_create(%q) failed: %+v", title, res)
	}
	text := res.Content[0].Text
	for _, field := range strings.Fields(text) {
		trimmed := strings.Trim(field, "()[],.:;")
		if strings.HasPrefix(trimmed, "todo_") || strings.HasPrefix(trimmed, "t_") {
			return trimmed
		}
	}
	// Fallback: inspect GET /api/v1/todos.
	code, body := e.callHTTP(http.MethodGet, "/api/v1/todos", "")
	if code != http.StatusOK {
		e.t.Fatalf("GET /api/v1/todos = %d %s (from todo_create text %q)", code, body, text)
	}
	var list struct {
		Todos []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"todos"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		e.t.Fatalf("decode todos: %v (%s)", err, body)
	}
	for i := len(list.Todos) - 1; i >= 0; i-- {
		if list.Todos[i].Title == title {
			return list.Todos[i].ID
		}
	}
	e.t.Fatalf("could not find created todo %q (todo_create=%q, list=%s)", title, text, body)
	return ""
}

func (e *poolScopeEnv) setMachineSessions(machine string, sessions ...proto.Session) {
	e.t.Helper()
	canon := e.devs.Canonical(machine)
	e.hub.mu.Lock()
	var list []proto.Session
	if canon == "machine-a" {
		// Preserve main-sess unless caller already included it.
		hasMain := false
		for _, s := range sessions {
			if s.SessionID == "main-sess" {
				hasMain = true
				break
			}
		}
		if !hasMain {
			list = append(list, proto.Session{
				SessionID: "main-sess", MachineID: "machine-a", Assistant: true,
				Cwd: "/home/dev/.persona/assistant", Status: proto.StatusIdle, State: proto.StateIdle,
				PermissionMode: "default",
			})
		}
	}
	for _, s := range sessions {
		if s.MachineID == "" {
			s.MachineID = canon
		}
		list = append(list, s)
	}
	e.hub.sessions[canon] = list
	e.hub.mu.Unlock()
	e.svc.NodeEvent(canon, "sessions.changed", nil)
}

func (e *poolScopeEnv) addWorkingTodo(title, linkMachine, sessionMachine, sessionID, launcher string) string {
	e.t.Helper()
	todoID := e.addTodo(title, nil)
	if _, err := e.svc.TodoLink(context.Background(), assistant.TodoLinkParams{
		TodoID:    todoID,
		MachineID: linkMachine,
		SessionID: sessionID,
		Title:     title,
		Cwd:       "/tmp/work",
		Agent:     launcher,
	}); err != nil {
		e.t.Fatalf("TodoLink(%s, %s/%s): %v", todoID, linkMachine, sessionID, err)
	}
	canon := e.devs.Canonical(sessionMachine)
	e.hub.mu.Lock()
	cur := slices.Clone(e.hub.sessions[canon])
	e.hub.mu.Unlock()
	cur = append(cur, proto.Session{
		SessionID: sessionID,
		MachineID: canon,
		Launcher:  launcher,
		Agent:     launcher,
		Status:    proto.StatusWorking,
		State:     proto.StateWorking,
		Cwd:       "/tmp/work",
	})
	e.setMachineSessions(canon, cur...)
	return todoID
}

func (e *poolScopeEnv) markSessionIdle(machine, sessionID string) {
	e.t.Helper()
	canon := e.devs.Canonical(machine)
	e.hub.mu.Lock()
	cur := slices.Clone(e.hub.sessions[canon])
	e.hub.mu.Unlock()
	found := false
	for i := range cur {
		if cur[i].SessionID == sessionID {
			cur[i].Status = proto.StatusIdle
			cur[i].State = proto.StateIdle
			found = true
		}
	}
	if !found {
		e.t.Fatalf("session %s/%s not found", canon, sessionID)
	}
	e.setMachineSessions(canon, cur...)
}

func (e *poolScopeEnv) triggerAdmissionSweep(helperTodoID string) {
	e.t.Helper()
	code, raw := e.callHTTP(http.MethodPost, "/api/v1/todos/"+helperTodoID+"/blockers", `{"kind":"manual_wait","target_ref":"sweep-tick"}`)
	if code != http.StatusOK {
		e.t.Fatalf("add sweep blocker = %d %s", code, raw)
	}
	var added struct {
		Blocker struct {
			ID string `json:"id"`
		} `json:"blocker"`
	}
	if err := json.Unmarshal([]byte(raw), &added); err != nil || added.Blocker.ID == "" {
		e.t.Fatalf("decode added blocker = %v (%s)", err, raw)
	}
	if code, body := e.callHTTP(http.MethodDelete, "/api/v1/todos/"+helperTodoID+"/blockers/"+added.Blocker.ID, ""); code != http.StatusOK {
		e.t.Fatalf("remove sweep blocker = %d %s", code, body)
	}
}

func (e *poolScopeEnv) agentStart(args map[string]any) proto.ToolResult {
	e.t.Helper()
	raw, _ := json.Marshal(args)
	return e.svc.Tool(context.Background(), assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "machine-a",
		SessionID: "main-sess",
		Arguments: raw,
	})
}

func (e *poolScopeEnv) drainStart(timeout time.Duration) (poolScopeStart, bool) {
	select {
	case st := <-e.hub.starts:
		return st, true
	case <-time.After(timeout):
		return poolScopeStart{}, false
	}
}

func TestExecPoolExplicitMachineScopeDoesNotStarveOnOtherMachine(t *testing.T) {
	e := newPoolScopeEnv(t, nil, nil)
	e.putPool("pool-beta", `{
		"name": "Pool Beta",
		"kind": "node",
		"member_mode": "explicit",
		"machines": ["machine-b"],
		"spec": {"runtime": "agy", "channel": "native:agy"},
		"launcher": "agy",
		"max_concurrent_tasks": 2
	}`)

	// 8 working agy tasks on machine-a must NOT count against explicit pool-beta (machines: ["machine-b"]).
	for i := range 8 {
		e.addWorkingTodo(fmt.Sprintf("alpha-work-%d", i), "machine-a", "machine-a", fmt.Sprintf("sa-%d", i), "agy")
	}
	if view := e.poolView("pool-beta"); view.ActiveTasks != 0 || view.AvailableSlots != 2 {
		t.Fatalf("GET /api/v1/execution/pools pool-beta = active=%d avail=%d, want active=0 avail=2", view.ActiveTasks, view.AvailableSlots)
	}

	// Starting on pool-beta succeeds despite 8 working agy tasks on machine-a.
	res := e.agentStart(map[string]any{"pool": "pool-beta", "cwd": "/tmp/work", "prompt": "Run task 1"})
	if res.IsError {
		t.Fatalf("pool-beta start was starved by machine-a tasks: %+v", res)
	}
	if st, ok := e.drainStart(3 * time.Second); !ok || st.machine != "machine-b" || st.launcher != "agy" {
		t.Fatalf("start 1 = (%+v, %v), want machine-b/agy", st, ok)
	}

	// Fill pool-beta to cap (2 working agy tasks on machine-b).
	e.addWorkingTodo("beta-work-1", "machine-b", "machine-b", "sb-1", "agy")
	e.addWorkingTodo("beta-work-2", "machine-b", "machine-b", "sb-2", "agy")
	if view := e.poolView("pool-beta"); view.ActiveTasks != 2 || view.AvailableSlots != 0 {
		t.Fatalf("pool-beta view at cap = active=%d avail=%d, want active=2 avail=0", view.ActiveTasks, view.AvailableSlots)
	}

	// 3rd start on pool-beta is refused naming pool:pool-beta and never reaches machine-b.
	res3 := e.agentStart(map[string]any{"pool": "pool-beta", "cwd": "/tmp/work", "prompt": "Run task 3"})
	if !res3.IsError || len(res3.Content) == 0 || !strings.Contains(res3.Content[0].Text, "pool:pool-beta") {
		t.Fatalf("3rd pool-beta start at cap = %+v, want refusal naming pool:pool-beta", res3)
	}
	if st, ok := e.drainStart(100 * time.Millisecond); ok {
		t.Fatalf("refused 3rd pool-beta start unexpectedly reached node: %+v", st)
	}
}

func TestExecPoolTaskQueueWakeupRespectsExplicitMachineScope(t *testing.T) {
	e := newPoolScopeEnv(t, nil, nil)
	e.putPool("pool-beta", `{
		"name": "Pool Beta",
		"kind": "node",
		"member_mode": "explicit",
		"machines": ["machine-b"],
		"spec": {"runtime": "agy", "channel": "native:agy"},
		"launcher": "agy",
		"max_concurrent_tasks": 2
	}`)

	// 2 working tasks on machine-a and 2 working tasks on machine-b (pool-beta is at 2/2).
	e.addWorkingTodo("a-1", "machine-a", "machine-a", "sa-1", "agy")
	e.addWorkingTodo("a-2", "machine-a", "machine-a", "sa-2", "agy")
	e.addWorkingTodo("b-1", "machine-b", "machine-b", "sb-1", "agy")
	e.addWorkingTodo("b-2", "machine-b", "machine-b", "sb-2", "agy")
	helperTodo := e.addTodo("sweep-helper", nil)

	// Plan a task targeting pool-beta: it must queue on admission_launcher_group_full.
	res := e.svc.Tool(context.Background(), assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "machine-a",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Queued beta task","prompt":"Run beta work","role":"worker","goal":"Finish beta work","done_when":["Done"],"pool":"pool-beta","cwd":"/tmp/work"}]}`),
	})
	if res.IsError {
		t.Fatalf("task_plan failed: %+v", res)
	}

	type planTaskSnap struct {
		Queue *struct {
			Key     string    `json:"key"`
			Reason  string    `json:"reason"`
			Attempt int       `json:"attempt"`
			NextAt  time.Time `json:"next_at"`
		} `json:"queue"`
	}
	readQueued := func(p db.TaskPlanRow) (planTaskSnap, bool) {
		var tasks []json.RawMessage
		if err := json.Unmarshal(p.Tasks, &tasks); err != nil || len(tasks) == 0 {
			return planTaskSnap{}, false
		}
		var snap planTaskSnap
		if err := json.Unmarshal(tasks[0], &snap); err != nil {
			return planTaskSnap{}, false
		}
		return snap, snap.Queue != nil
	}

	var planID string
	deadline := time.After(3 * time.Second)
	for planID == "" {
		select {
		case p := <-e.st.planUpdated:
			if snap, ok := readQueued(p); ok {
				if snap.Queue.Key != "assistant-tasks.admission_launcher_group_full" || !strings.Contains(snap.Queue.Reason, "pool:pool-beta") {
					t.Fatalf("unexpected queue entry: %+v", snap.Queue)
				}
				planID = p.ID
			}
		case <-deadline:
			t.Fatal("timed out waiting for pool-beta task to queue")
		}
	}

	// Finishing tasks on machine-a must NOT prematurely clear/wake the queued pool-beta task.
	e.markSessionIdle("machine-a", "sa-1")
	e.markSessionIdle("machine-a", "sa-2")
	e.triggerAdmissionSweep(helperTodo)
	if st, ok := e.drainStart(200 * time.Millisecond); ok {
		t.Fatalf("finishing machine-a tasks prematurely woke queued pool-beta task: %+v", st)
	}
	row, err := e.st.TaskPlan(context.Background(), planID)
	if err != nil {
		t.Fatal(err)
	}
	if snap, ok := readQueued(*row); !ok || snap.Queue.Attempt != 1 {
		t.Fatalf("queued task state mutated on unrelated machine-a idle: %+v", snap.Queue)
	}

	// Finishing a task on machine-b frees a pool-beta slot and wakes the queued task immediately (before NextAt).
	e.markSessionIdle("machine-b", "sb-1")
	e.triggerAdmissionSweep(helperTodo)
	if st, ok := e.drainStart(3 * time.Second); !ok || st.machine != "machine-b" || st.launcher != "agy" {
		t.Fatalf("queued pool-beta task failed to wake after machine-b slot freed: (%+v, %v)", st, ok)
	}
}

func TestExecPoolAndGlobalLauncherGroupStackingAndReserveParity(t *testing.T) {
	requireExecutionPoolsModule(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// Stand up a real BusHub websocket peer so we can invoke execution.pool_reserve / execution.pool_release directly.
	peerReady := make(chan *rpc.Peer, 1)
	hub := newPoolScopeHub()
	devs := newPoolScopeDevices(hub)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn := bus.NewConn(r.Context(), ws)
		peer := rpc.New("hub", conn)
		peer.OnRequest = func(reqCtx context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case assistantwire.MethodHello:
				select {
				case peerReady <- peer:
				default:
				}
				return assistant.Hello{Owner: "owner", Locale: "en", Assistant: assistant.Placement{MachineID: "machine-a"}}, nil
			case assistantwire.MethodDevice:
				var call assistant.DeviceCall
				if err := json.Unmarshal(params, &call); err != nil {
					return nil, err
				}
				return hub.DeviceCall(reqCtx, call)
			default:
				return map[string]any{"ok": true}, nil
			}
		}
		_ = peer.Serve(r.Context(), conn)
	}))
	defer wsSrv.Close()

	st := &poolScopeStore{MemStore: &platformtest.MemStore{}, planUpdated: make(chan db.TaskPlanRow, 16)}
	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":           "machine-a",
		"main":                 "main-sess",
		"orchestration_policy": settings.OrchestrationAutonomous,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, models.LaunchersZshrcKey, map[string][]proto.Launcher{
		"machine-a": {{Name: "agy", Agent: "agy"}},
		"machine-b": {{Name: "agy", Agent: "agy"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.admission", map[string]any{
		"enabled":              true,
		"max_claude_procs":     40,
		"hub_max_claude_procs": 40,
		"launcher_groups": []map[string]any{
			{"name": "global-agy", "launchers": []string{"agy"}, "cap": 10},
		},
	}); err != nil {
		t.Fatal(err)
	}

	bh := assistant.NewBusHub(assistant.BusOptions{
		ID:      "assistant",
		Hub:     wsSrv.URL,
		Token:   "test-token",
		Devices: devs,
		Logf:    func(string, ...any) {},
	})
	svc := assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     bh,
		Devices: devs,
		Store:   func() assistant.Store { return st },
		Logf:    func(string, ...any) {},
	})
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = bh.Serve(ctx, svc)
	}()
	defer func() { cancel(); <-serveDone }()

	var peer *rpc.Peer
	select {
	case peer = <-peerReady:
	case <-ctx.Done():
		t.Fatal("timed out waiting for BusHub peer")
	}

	e := &poolScopeEnv{t: t, svc: svc, hub: hub, devs: devs, st: st}
	// Wait until BusHub finishes hello and answers execution.pool_resolve with the expected pool-not-found error.
	ready := false
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		var res proto.ExecutionPoolResolveResult
		err := peer.Call(ctx, assistantwire.MethodExecutionPoolResolve, assistantwire.ExecutionPoolResolveParams{
			Request: proto.ExecutionPoolResolveRequest{Pool: "nonexistent"},
			Lang:    "en",
		}, &res)
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "no such") {
			ready = true
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("context cancelled waiting for BusHub execution.pool_resolve readiness")
		}
	}
	if !ready {
		t.Fatal("timed out waiting for BusHub execution.pool_resolve readiness")
	}
	e.putPool("pool-beta", `{
		"name": "Pool Beta",
		"kind": "node",
		"member_mode": "explicit",
		"machines": ["machine-b"],
		"spec": {"runtime": "agy", "channel": "native:agy"},
		"launcher": "agy",
		"max_concurrent_tasks": 2
	}`)
	if view := e.poolView("pool-beta"); !slices.Equal(view.ReadyMachines, []string{"machine-b"}) {
		t.Fatalf("pool-beta ReadyMachines = %v, want [machine-b]", view.ReadyMachines)
	}

	reservePool := func(pool string) assistantwire.ExecutionPoolReserveResult {
		t.Helper()
		var out assistantwire.ExecutionPoolReserveResult
		if err := peer.Call(ctx, assistantwire.MethodExecutionPoolReserve, assistantwire.ExecutionPoolResolveParams{
			Request: proto.ExecutionPoolResolveRequest{Pool: pool},
			Lang:    "en",
		}, &out); err != nil {
			t.Fatalf("execution.pool_reserve(%q): %v", pool, err)
		}
		return out
	}
	releasePool := func(id assistantwire.ExecutionPoolReservationID) bool {
		t.Helper()
		var out assistantwire.ExecutionPoolReleaseResult
		if err := peer.Call(ctx, assistantwire.MethodExecutionPoolRelease, assistantwire.ExecutionPoolReleaseParams{
			ReservationID: id,
		}, &out); err != nil {
			t.Fatalf("execution.pool_release(%q): %v", id, err)
		}
		return out.Released
	}

	// Sub-case A: 5 working on machine-a + 2 working on machine-b -> global (7/10) has room, pool-beta (2/2) blocks.
	for i := range 5 {
		e.addWorkingTodo(fmt.Sprintf("a-%d", i), "machine-a", "machine-a", fmt.Sprintf("sa-%d", i), "agy")
	}
	e.addWorkingTodo("b-0", "machine-b", "machine-b", "sb-0", "agy")
	e.addWorkingTodo("b-1", "machine-b", "machine-b", "sb-1", "agy")

	blockedByPool := e.agentStart(map[string]any{"pool": "pool-beta", "cwd": "/tmp/work", "prompt": "Should hit pool cap"})
	if !blockedByPool.IsError || len(blockedByPool.Content) == 0 || !strings.Contains(blockedByPool.Content[0].Text, "pool:pool-beta") {
		t.Fatalf("expected pool:pool-beta refusal (not shadowed by global-agy), got %+v", blockedByPool)
	}
	// Verify zero claim leak on global-agy: 3 non-pool starts (to reach 10/10) can be checked cleanly when we hold no leak.
	okGlobal := e.agentStart(map[string]any{"machine": "machine-a", "launcher": "agy", "cwd": "/tmp/work", "prompt": "Non-pool start"})
	if okGlobal.IsError {
		t.Fatalf("global-agy leaked or refused at 7/10: %+v", okGlobal)
	}
	if _, ok := e.drainStart(3 * time.Second); !ok {
		t.Fatal("expected non-pool start on machine-a")
	}

	// Sub-case B: 10 working on machine-a + 0 working on machine-b -> global (10/10) blocks pool-beta across machines
	// and leaks 0 claims on pool:pool-beta.
	e.markSessionIdle("machine-b", "sb-0")
	e.markSessionIdle("machine-b", "sb-1")
	for i := 5; i < 10; i++ {
		e.addWorkingTodo(fmt.Sprintf("a-%d", i), "machine-a", "machine-a", fmt.Sprintf("sa-%d", i), "agy")
	}
	blockedByGlobal := e.agentStart(map[string]any{"pool": "pool-beta", "cwd": "/tmp/work", "prompt": "Should hit global cap"})
	if !blockedByGlobal.IsError || len(blockedByGlobal.Content) == 0 || !strings.Contains(blockedByGlobal.Content[0].Text, "global-agy") {
		t.Fatalf("expected global-agy refusal at 10/10, got %+v", blockedByGlobal)
	}
	if view := e.poolView("pool-beta"); view.ActiveTasks != 0 || view.AvailableSlots != 2 {
		t.Fatalf("pool-beta leaked claim after global refusal: active=%d avail=%d, want 0/2", view.ActiveTasks, view.AvailableSlots)
	}

	// Sub-case C: 8 working on machine-a + 0 working on machine-b -> admitted pool-beta start atomically holds BOTH
	// global-agy and pool:pool-beta claims while in-flight, preventing concurrent HTTP execution.pool_reserve oversubscription.
	e.markSessionIdle("machine-a", "sa-8")
	e.markSessionIdle("machine-a", "sa-9")

	enteredB, releaseB := hub.pauseMachine("machine-b")
	defer releaseB()
	startDone := make(chan proto.ToolResult, 1)
	go func() {
		startDone <- e.agentStart(map[string]any{"pool": "pool-beta", "cwd": "/tmp/work", "prompt": "In-flight pool start"})
	}()
	select {
	case <-enteredB:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pool-beta start to enter node RPC")
	}

	// While start 1 is in-flight: pool-beta reports active=1/avail=1, and global-agy is at 9/10 (1 in-flight claim).
	if view := e.poolView("pool-beta"); view.ActiveTasks != 1 || view.AvailableSlots != 1 {
		t.Fatalf("in-flight pool-beta view = active=%d avail=%d, want 1/1", view.ActiveTasks, view.AvailableSlots)
	}
	// Verify global-agy claim is ALSO held: pausing 1 more non-pool start on machine-a reaches 10/10 so a 2nd non-pool start fails.
	enteredA, releaseA := hub.pauseMachine("machine-a")
	defer releaseA()
	startADone := make(chan proto.ToolResult, 1)
	go func() {
		startADone <- e.agentStart(map[string]any{"machine": "machine-a", "launcher": "agy", "cwd": "/tmp/work", "prompt": "Slot 10 of global"})
	}()
	select {
	case <-enteredA:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slot 10 global start on machine-a")
	}
	overGlobal := e.agentStart(map[string]any{"machine": "machine-a", "launcher": "agy", "cwd": "/tmp/work", "prompt": "Over global cap"})
	if !overGlobal.IsError || len(overGlobal.Content) == 0 || !strings.Contains(overGlobal.Content[0].Text, "global-agy") {
		t.Fatalf("expected global-agy refusal while pool-beta + machine-a hold slots 9 & 10, got %+v", overGlobal)
	}
	releaseA()
	if resA := <-startADone; resA.IsError {
		t.Fatalf("slot 10 machine-a start failed: %+v", resA)
	}
	_, _ = e.drainStart(3 * time.Second)

	// Concurrent HTTP execution.pool_reserve sees the in-flight pool:pool-beta claim (active=1 -> takes slot 2, next is saturated).
	resHTTP1 := reservePool("pool-beta")
	if resHTTP1.Result.Saturated || resHTTP1.ReservationID == "" || resHTTP1.Result.ActiveTasks != 1 {
		t.Fatalf("first HTTP reserve = %+v, want not saturated, non-empty reservation, active_tasks=1", resHTTP1)
	}
	resHTTP2 := reservePool("pool-beta")
	if !resHTTP2.Result.Saturated || resHTTP2.ReservationID != "" || resHTTP2.Result.ActiveTasks != 2 {
		t.Fatalf("second HTTP reserve oversubscribed pool-beta: %+v", resHTTP2)
	}
	if !releasePool(resHTTP1.ReservationID) {
		t.Fatal("expected execution.pool_release to release reservation")
	}

	releaseB()
	if resB := <-startDone; resB.IsError {
		t.Fatalf("in-flight pool-beta start failed: %+v", resB)
	}
	if stB, ok := e.drainStart(3 * time.Second); !ok || stB.machine != "machine-b" {
		t.Fatalf("in-flight pool-beta start = (%+v, %v), want machine-b", stB, ok)
	}
	if view := e.poolView("pool-beta"); view.ActiveTasks != 0 || view.AvailableSlots != 2 {
		t.Fatalf("post-release pool-beta view = active=%d avail=%d, want 0/2", view.ActiveTasks, view.AvailableSlots)
	}
}

func TestExecPoolAutoMatchingGlobalMultiAgentAndCanonicalAlias(t *testing.T) {
	t.Run("unscoped_global_launcher_group_counts_all_machines", func(t *testing.T) {
		e := newPoolScopeEnv(t, map[string]any{
			"enabled":              true,
			"max_claude_procs":     40,
			"hub_max_claude_procs": 40,
			"launcher_groups":      []map[string]any{{"name": "global-agy", "launchers": []string{"agy"}, "cap": 2}},
		}, nil)
		e.addWorkingTodo("a-1", "machine-a", "machine-a", "sa-1", "agy")
		e.addWorkingTodo("b-1", "machine-b", "machine-b", "sb-1", "agy")

		res := e.agentStart(map[string]any{"machine": "machine-b", "launcher": "agy", "cwd": "/tmp/work", "prompt": "Third global"})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "global-agy") {
			t.Fatalf("unscoped global launcher group should block across machines, got %+v", res)
		}
	})

	t.Run("auto_matching_pool_counts_all_machines", func(t *testing.T) {
		e := newPoolScopeEnv(t, nil, nil)
		e.putPool("pool-auto", `{
			"name": "Pool Auto",
			"kind": "node",
			"member_mode": "auto_matching",
			"spec": {"runtime": "agy", "channel": "native:agy"},
			"launcher": "agy",
			"max_concurrent_tasks": 2
		}`)
		e.addWorkingTodo("a-1", "machine-a", "machine-a", "sa-1", "agy")
		e.addWorkingTodo("b-1", "machine-b", "machine-b", "sb-1", "agy")

		res := e.agentStart(map[string]any{"pool": "pool-auto", "cwd": "/tmp/work", "prompt": "Third auto pool"})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "pool:pool-auto") {
			t.Fatalf("auto_matching pool should count across all machines, got %+v", res)
		}
	})

	t.Run("multi_agent_todo_counts_once_for_explicit_pool", func(t *testing.T) {
		e := newPoolScopeEnv(t, nil, nil)
		e.putPool("pool-beta", `{
			"name": "Pool Beta",
			"kind": "node",
			"member_mode": "explicit",
			"machines": ["machine-b"],
			"spec": {"runtime": "agy", "channel": "native:agy"},
			"launcher": "agy",
			"max_concurrent_tasks": 2
		}`)
		// Todo with agents only on machine-a counts 0 for pool-beta.
		e.addWorkingTodo("only-a", "machine-a", "machine-a", "sa-only", "agy")

		// Multi-agent todo with 1 working agent on machine-a and 2 working agents on machine-b counts ONCE (1) for pool-beta.
		multiID := e.addWorkingTodo("multi-todo", "machine-a", "machine-a", "sa-multi", "agy")
		for _, sid := range []string{"sb-multi-1", "sb-multi-2"} {
			if _, err := e.svc.TodoLink(context.Background(), assistant.TodoLinkParams{
				TodoID: multiID, MachineID: "machine-b", SessionID: sid, Title: "multi-todo", Cwd: "/tmp/work", Agent: "agy",
			}); err != nil {
				t.Fatalf("TodoLink(%s): %v", sid, err)
			}
		}
		e.setMachineSessions("machine-b",
			proto.Session{SessionID: "sb-multi-1", Launcher: "agy", Agent: "agy", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/tmp/work"},
			proto.Session{SessionID: "sb-multi-2", Launcher: "agy", Agent: "agy", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/tmp/work"},
		)

		// Active count in admission is 1/2, so a new start on pool-beta MUST be admitted.
		resOK := e.agentStart(map[string]any{"pool": "pool-beta", "cwd": "/tmp/work", "prompt": "Second slot"})
		if resOK.IsError {
			t.Fatalf("multi-agent todo was double-counted on pool-beta: %+v", resOK)
		}
		if st, ok := e.drainStart(3 * time.Second); !ok || st.machine != "machine-b" {
			t.Fatalf("expected admitted start on machine-b, got (%+v, %v)", st, ok)
		}

		// Add a second distinct working todo on machine-b -> now 2/2 -> next start refused.
		e.addWorkingTodo("second-b", "machine-b", "machine-b", "sb-second", "agy")
		resFull := e.agentStart(map[string]any{"pool": "pool-beta", "cwd": "/tmp/work", "prompt": "Third slot"})
		if !resFull.IsError || len(resFull.Content) == 0 || !strings.Contains(resFull.Content[0].Text, "pool:pool-beta") {
			t.Fatalf("expected pool:pool-beta refusal at 2/2, got %+v", resFull)
		}
	})

	t.Run("display_name_resolution_matches_explicit_pool", func(t *testing.T) {
		e := newPoolScopeEnv(t, nil, nil)
		// "host-b" is ONLY a display name (Device.Name/SSHHost, NOT in Canonical), exercising machineByName.
		e.putPool("pool-display", `{
			"name": "Pool Display",
			"kind": "node",
			"member_mode": "explicit",
			"machines": ["host-b"],
			"spec": {"runtime": "agy", "channel": "native:agy"},
			"launcher": "agy",
			"max_concurrent_tasks": 1
		}`)
		e.addWorkingTodo("a-disp", "machine-a", "machine-a", "sa-disp", "agy")
		if view := e.poolView("pool-display"); view.ActiveTasks != 0 || view.AvailableSlots != 1 {
			t.Fatalf("pool-display view with only machine-a active = active=%d avail=%d, want 0/1", view.ActiveTasks, view.AvailableSlots)
		}
		e.addWorkingTodo("b-disp", "machine-b", "machine-b", "sb-disp", "agy")
		if view := e.poolView("pool-display"); view.ActiveTasks != 1 || view.AvailableSlots != 0 {
			t.Fatalf("pool-display view with machine-b active = active=%d avail=%d, want 1/0", view.ActiveTasks, view.AvailableSlots)
		}
		resFull := e.agentStart(map[string]any{"pool": "pool-display", "machine": "host-b", "cwd": "/tmp/work", "prompt": "Should hit display-name pool cap"})
		if !resFull.IsError || len(resFull.Content) == 0 || !strings.Contains(resFull.Content[0].Text, "pool:pool-display") {
			t.Fatalf("expected pool:pool-display refusal via display-name resolution, got %+v", resFull)
		}
	})

	t.Run("canonical_alias_resolution_and_dedup_matches_explicit_pool", func(t *testing.T) {
		e := newPoolScopeEnv(t, nil, nil)
		// "legacy-b" is ONLY in Canonical (NOT in Device.Name/SSHHost); listing ["legacy-b", "machine-b"] must
		// resolve via execPoolHost.MachineIDByName canonical fallback and deduplicate without double-counting.
		e.putPool("pool-canonical", `{
			"name": "Pool Canonical",
			"kind": "node",
			"member_mode": "explicit",
			"machines": ["legacy-b", "machine-b"],
			"spec": {"runtime": "agy", "channel": "native:agy"},
			"launcher": "agy",
			"max_concurrent_tasks": 2
		}`)
		// Working task linked via canonical alias "legacy-a" on machine-a must not count against pool-canonical.
		e.addWorkingTodo("a-legacy", "legacy-a", "machine-a", "sa-legacy", "agy")
		if view := e.poolView("pool-canonical"); view.ActiveTasks != 0 || view.AvailableSlots != 2 {
			t.Fatalf("pool-canonical view with only legacy-a active = active=%d avail=%d, want 0/2", view.ActiveTasks, view.AvailableSlots)
		}

		// One working task linked via "legacy-b" (session on canonical "machine-b") must count ONCE (no double-count).
		e.addWorkingTodo("b-legacy-1", "legacy-b", "machine-b", "sb-legacy-1", "agy")
		if view := e.poolView("pool-canonical"); view.ActiveTasks != 1 || view.AvailableSlots != 1 {
			t.Fatalf("pool-canonical view after 1 task on legacy-b = active=%d avail=%d, want 1/1 (deduped)", view.ActiveTasks, view.AvailableSlots)
		}
		resOK := e.agentStart(map[string]any{"pool": "pool-canonical", "cwd": "/tmp/work", "prompt": "Second slot via canonical alias"})
		if resOK.IsError {
			t.Fatalf("pool-canonical refused at 1/2 (possible double-count): %+v", resOK)
		}
		if st, ok := e.drainStart(3 * time.Second); !ok || st.machine != "machine-b" {
			t.Fatalf("expected admitted start on machine-b, got (%+v, %v)", st, ok)
		}

		// Second working task on machine-b fills pool-canonical to 2/2 and blocks a 3rd start.
		e.addWorkingTodo("b-legacy-2", "machine-b", "machine-b", "sb-legacy-2", "agy")
		if view := e.poolView("pool-canonical"); view.ActiveTasks != 2 || view.AvailableSlots != 0 {
			t.Fatalf("pool-canonical view at cap = active=%d avail=%d, want 2/0", view.ActiveTasks, view.AvailableSlots)
		}
		resFull := e.agentStart(map[string]any{"pool": "pool-canonical", "cwd": "/tmp/work", "prompt": "Third slot should hit cap"})
		if !resFull.IsError || len(resFull.Content) == 0 || !strings.Contains(resFull.Content[0].Text, "pool:pool-canonical") {
			t.Fatalf("expected pool:pool-canonical refusal at 2/2, got %+v", resFull)
		}
	})
}

func TestExecPoolAutopullRespectsExplicitMachineScope(t *testing.T) {
	e := newPoolScopeEnv(t, nil, map[string]any{
		"autopull_idle_directions": true,
		"auto_supervision_mode":    "all",
		"leaders":                  []string{"dir-beta"},
	})
	e.putPool("pool-beta", `{
		"name": "Pool Beta",
		"kind": "node",
		"member_mode": "explicit",
		"machines": ["machine-b"],
		"spec": {"runtime": "agy", "channel": "native:agy"},
		"launcher": "agy",
		"max_concurrent_tasks": 1
	}`)
	// Register leader session as idle on machine-a so autopull considers dir-beta active & ready.
	e.setMachineSessions("machine-a", proto.Session{
		SessionID: "dir-beta", MachineID: "machine-a", Assistant: true,
		Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/tmp/work",
	})

	// Temporarily saturate pool-beta (1 working task on machine-b) so task_plan links a started plan onto the
	// todo under dir-beta without launching an agent yet.
	e.addWorkingTodo("b-seed", "machine-b", "machine-b", "sb-seed", "agy")
	planRes := e.svc.Tool(context.Background(), assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "machine-a",
		SessionID: "dir-beta",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Ready beta backlog item","prompt":"Execute beta item","role":"worker","goal":"Finish beta item","done_when":["Done"],"pool":"pool-beta","cwd":"/tmp/work"}]}`),
	})
	if planRes.IsError {
		t.Fatalf("task_plan for autopull test failed: %+v", planRes)
	}
	var planRow db.TaskPlanRow
	deadline := time.After(3 * time.Second)
	for planRow.ID == "" {
		select {
		case p := <-e.st.planUpdated:
			var tasks []map[string]any
			if err := json.Unmarshal(p.Tasks, &tasks); err == nil && len(tasks) > 0 && tasks[0]["queue"] != nil {
				// Clear queue on stored plan so autopull evaluates the todo as ready/unqueued with pool="pool-beta".
				delete(tasks[0], "queue")
				cleaned, _ := json.Marshal(tasks)
				e.st.mu.Lock()
				cur := e.st.plans[p.ID]
				cur.Tasks = cleaned
				e.st.plans[p.ID] = cur
				e.st.mu.Unlock()
				planRow = cur
			}
		case <-deadline:
			t.Fatal("timed out waiting for autopull test plan to queue")
		}
	}

	// Free machine-b and run 4 working agy tasks on machine-a: pool-beta has 0 active on machine-b, so ReadyCount == 1.
	e.markSessionIdle("machine-b", "sb-seed")
	for i := range 4 {
		e.addWorkingTodo(fmt.Sprintf("a-bg-%d", i), "machine-a", "machine-a", fmt.Sprintf("sa-bg-%d", i), "agy")
	}

	readSelfCheck := func() assistantwire.SelfCheckReport {
		t.Helper()
		code, body := e.callHTTP(http.MethodGet, "/api/v1/assistant/self-check", "")
		if code != http.StatusOK {
			t.Fatalf("GET /api/v1/assistant/self-check = %d %s", code, body)
		}
		var rep assistantwire.SelfCheckReport
		if err := json.Unmarshal([]byte(body), &rep); err != nil {
			t.Fatalf("decode self-check: %v (%s)", err, body)
		}
		return rep
	}

	rep1 := readSelfCheck()
	if rep1.AutopullStatus == nil || len(rep1.AutopullStatus.Directions) == 0 {
		t.Fatalf("expected autopull direction status, got %+v", rep1.AutopullStatus)
	}
	if rep1.AutopullStatus.Directions[0].ReadyCount != 1 {
		t.Fatalf("autopull ReadyCount with only machine-a busy = %+v, want ReadyCount=1", rep1.AutopullStatus.Directions[0])
	}

	// Adding 1 working agy task on machine-b saturates pool-beta (1/1) -> ReadyCount drops to 0.
	e.addWorkingTodo("b-bg-0", "machine-b", "machine-b", "sb-bg-0", "agy")
	rep2 := readSelfCheck()
	if rep2.AutopullStatus == nil || len(rep2.AutopullStatus.Directions) == 0 {
		t.Fatalf("expected autopull direction status, got %+v", rep2.AutopullStatus)
	}
	if rep2.AutopullStatus.Directions[0].ReadyCount != 0 {
		t.Fatalf("autopull ReadyCount with machine-b at pool-beta cap = %+v, want ReadyCount=0", rep2.AutopullStatus.Directions[0])
	}
}
