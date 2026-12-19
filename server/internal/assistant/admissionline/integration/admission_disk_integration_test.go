package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/admissionline"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

const diskGiB = int64(1) << 30

type diskTestHub struct {
	mu           sync.Mutex
	helloMachine string
	devices      []assistant.Device
	sessions     map[string][]proto.Session
	cards        chan proto.Interaction
	seenCard     map[string]bool
	starts       chan string
}

func newDiskTestHub() *diskTestHub {
	return &diskTestHub{
		devices: []assistant.Device{
			{ID: "busy", Name: "Busy", Home: "/home/dev", Online: true, Reachable: true},
			{ID: "idle", Name: "Idle", Home: "/home/dev", Online: true, Reachable: true},
		},
		sessions: map[string][]proto.Session{
			"busy": {{SessionID: "main-sess", Assistant: true, Cwd: "/home/dev/.persona/assistant", PermissionMode: "default"}},
		},
		cards:    make(chan proto.Interaction, 16),
		seenCard: map[string]bool{},
		starts:   make(chan string, 16),
	}
}

func (h *diskTestHub) Hello(context.Context) (assistant.Hello, error) {
	mid := h.helloMachine
	if mid == "" {
		mid = "busy"
	}
	return assistant.Hello{Owner: "owner", Locale: "en", Assistant: assistant.Placement{MachineID: mid}}, nil
}

func (h *diskTestHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch call.Method {
	case assistant.DeviceDevicesList:
		return json.Marshal(map[string]any{"devices": h.devices, "complete": true})
	case assistant.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": h.sessions[call.Device]})
	case assistant.DeviceSessionGet:
		var args struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &args)
		for _, sess := range h.sessions[call.Device] {
			if sess.SessionID == args.SessionID {
				return json.Marshal(map[string]any{"session": sess, "ok": true})
			}
		}
		return json.RawMessage(`{"ok":false}`), nil
	case "session.create", "session.start":
		h.starts <- call.Device
		return json.RawMessage(`{"session_id":"worker-1","ok":true}`), nil
	case "fs.stat":
		return statDirsResponse(call.Params)
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (*diskTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*diskTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*diskTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*diskTestHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (*diskTestHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}

func (h *diskTestHub) recordCard(ix proto.Interaction) {
	if ix.ID == "" {
		return
	}
	h.mu.Lock()
	if !h.seenCard[ix.ID] {
		h.seenCard[ix.ID] = true
		select {
		case h.cards <- ix:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *diskTestHub) Tell(event string, payload any) error {
	if event == assistantwire.EventFleetInteraction {
		if fi, ok := payload.(assistantwire.FleetInteraction); ok {
			h.recordCard(fi.Interaction)
		}
	}
	return nil
}

func (h *diskTestHub) Snapshot(_ context.Context, snap assistant.Snapshot) (assistant.SnapshotResult, error) {
	for _, ix := range snap.Interactions {
		h.recordCard(ix)
	}
	return assistant.SnapshotResult{}, nil
}

type diskTestDevices struct {
	hub      *diskTestHub
	mu       sync.Mutex
	machines map[string]*proto.Machine
	samples  map[string]*proto.MetricSample
}

var _ assistant.Devices = (*diskTestDevices)(nil)

func healthySample(disks ...proto.DiskSpace) *proto.MetricSample {
	procs := 1
	load := 0.5
	return &proto.MetricSample{
		T:           time.Now().Unix(),
		Load:        &load,
		MemTotal:    32 * diskGiB,
		MemUsed:     4 * diskGiB,
		ClaudeProcs: &procs,
		Disks:       disks,
	}
}

func newDiskTestDevices(hub *diskTestHub) *diskTestDevices {
	return &diskTestDevices{
		hub: hub,
		machines: map[string]*proto.Machine{
			"busy": {ID: "busy", Name: "Busy", OS: "linux", Online: true, System: &proto.System{OS: "linux", Cores: 8, Memory: 32 * diskGiB}},
			"idle": {ID: "idle", Name: "Idle", OS: "linux", Online: true, System: &proto.System{OS: "linux", Cores: 8, Memory: 32 * diskGiB}},
		},
		samples: map[string]*proto.MetricSample{
			"busy": healthySample(),
			"idle": healthySample(diskOf("/", proto.DiskHoldsSystem, 200)),
		},
	}
}

func diskOf(mount, holds string, freeGiB int64) proto.DiskSpace {
	return proto.DiskSpace{Mount: mount, Holds: []string{holds}, Free: freeGiB * diskGiB, Total: 500 * diskGiB}
}

func (d *diskTestDevices) setBusyDisks(disks ...proto.DiskSpace) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.samples["busy"] = healthySample(disks...)
}

func (d *diskTestDevices) Hello(json.RawMessage)                  {}
func (d *diskTestDevices) BusUp()                                 {}
func (d *diskTestDevices) SetKeep(map[string][]string)            {}
func (d *diskTestDevices) Event(string, json.RawMessage) bool     { return false }
func (d *diskTestDevices) Handler(next http.Handler) http.Handler { return next }
func (d *diskTestDevices) Has(id string) bool                     { return id == "busy" || id == "idle" }
func (d *diskTestDevices) Canonical(id string) string             { return id }
func (d *diskTestDevices) ConnectedNodeIDs() []string             { return []string{"busy", "idle"} }
func (d *diskTestDevices) ConnectedAt(string) time.Time           { return time.Time{} }
func (d *diskTestDevices) Watched(string, string) bool            { return false }
func (d *diskTestDevices) Usage() assistantwire.UsageSummary      { return assistantwire.UsageSummary{} }
func (d *diskTestDevices) CapacitySnapshot(context.Context) proto.CapacitySnapshot {
	return proto.CapacitySnapshot{}
}
func (d *diskTestDevices) UsageAccounts(context.Context) []proto.UsageAccount { return nil }
func (d *diskTestDevices) UsageGatewayAccounts() proto.GatewayAccounts {
	return proto.GatewayAccounts{}
}
func (d *diskTestDevices) UsageGatewaySourceForURL(string) (string, bool)     { return "", false }
func (d *diskTestDevices) GatewayRetryAt(string, string, time.Time) time.Time { return time.Time{} }
func (d *diskTestDevices) Follow(context.Context, string, string, bool) error { return nil }
func (d *diskTestDevices) SetAttention(link.Attention)                        {}
func (d *diskTestDevices) LinkRang(context.Context, string, time.Duration) bool {
	return false
}
func (d *diskTestDevices) HeldMessages(string, i18n.Lang) map[string][]proto.UndeliveredMessage {
	return nil
}
func (d *diskTestDevices) HeldRetry(context.Context, string, string) (bool, error) { return false, nil }
func (d *diskTestDevices) HeldDelete(context.Context, string, string) (bool, error) {
	return false, nil
}
func (d *diskTestDevices) AgentTransfer(context.Context, devices.AgentTransfer) (devices.AgentTransferResult, error) {
	return devices.AgentTransferResult{}, errors.New("unused")
}
func (d *diskTestDevices) Shown(string) (devices.Shown, bool) { return devices.Shown{}, false }
func (d *diskTestDevices) List() []devices.Summary {
	return []devices.Summary{
		{ID: "busy", Name: "Busy", Home: "/home/dev", Online: true, Reachable: true},
		{ID: "idle", Name: "Idle", Home: "/home/dev", Online: true, Reachable: true},
	}
}
func (d *diskTestDevices) Summary(id string) (devices.Summary, bool) {
	for _, s := range d.List() {
		if s.ID == id {
			return s, true
		}
	}
	return devices.Summary{}, false
}
func (d *diskTestDevices) MachineResources(id string) (*proto.Machine, *proto.MetricSample, *bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := d.machines[id]
	s := d.samples[id]
	if m == nil || s == nil {
		return nil, nil, nil
	}
	cpM, cpS := *m, *s
	cpS.Disks = slices.Clone(s.Disks)
	return &cpM, &cpS, nil
}
func (d *diskTestDevices) Sessions(id string) ([]proto.Session, bool) {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	return slices.Clone(d.hub.sessions[id]), true
}
func (d *diskTestDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return append(dst, rows...), ok
}
func (d *diskTestDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	out := rows[:0]
	for i := range rows {
		if keep(&rows[i]) {
			out = append(out, rows[i])
		}
	}
	return out, ok
}
func (d *diskTestDevices) Session(id, session string) (proto.Session, bool) {
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	for _, row := range d.hub.sessions[id] {
		if row.SessionID == session {
			return row, true
		}
	}
	return proto.Session{}, false
}
func statDirsResponse(params json.RawMessage) (json.RawMessage, error) {
	var req struct {
		Paths []string `json:"paths"`
	}
	_ = json.Unmarshal(params, &req)
	type stat struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	}
	stats := make([]stat, 0, len(req.Paths))
	for _, p := range req.Paths {
		stats = append(stats, stat{Path: p, Kind: "dir"})
	}
	return json.Marshal(map[string]any{"stats": stats})
}

func (d *diskTestDevices) CallNode(_ context.Context, machine, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case "session.create", "session.start":
		d.hub.starts <- machine
		return json.RawMessage(`{"session_id":"worker-1","ok":true}`), nil
	case "fs.stat":
		return statDirsResponse(params)
	default:
		return json.RawMessage(`{}`), nil
	}
}
func (d *diskTestDevices) Request(ctx context.Context, method string, params json.RawMessage) (any, bool, error) {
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

type diskMemStore struct {
	*platformtest.MemStore
	mu          sync.Mutex
	plans       map[string]db.TaskPlanRow
	planUpdated chan db.TaskPlanRow
}

func (st *diskMemStore) CreateTaskPlan(_ context.Context, p db.TaskPlanRow) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.plans == nil {
		st.plans = map[string]db.TaskPlanRow{}
	}
	p.Tasks = slices.Clone(p.Tasks)
	st.plans[p.ID] = p
	return nil
}

func (st *diskMemStore) TaskPlan(_ context.Context, id string) (*db.TaskPlanRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	p, ok := st.plans[id]
	if !ok {
		return nil, db.ErrTaskPlanNotFound
	}
	p.Tasks = slices.Clone(p.Tasks)
	return &p, nil
}

func (st *diskMemStore) TaskPlansByID(_ context.Context, ids []string) ([]db.TaskPlanRow, error) {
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

func (st *diskMemStore) TaskPlans(_ context.Context, conversation string) ([]db.TaskPlanRow, error) {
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

func (st *diskMemStore) FeedConversations(_ context.Context, _ []string, _ []string) (map[string][]string, error) {
	return map[string][]string{}, nil
}

func (st *diskMemStore) TaskPlansQueued(_ context.Context, since time.Time) ([]db.TaskPlanRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []db.TaskPlanRow
	for _, p := range st.plans {
		if p.UpdatedAt.IsZero() || !p.UpdatedAt.Before(since) {
			p.Tasks = slices.Clone(p.Tasks)
			out = append(out, p)
		}
	}
	return out, nil
}

func (st *diskMemStore) UpdateTaskPlan(_ context.Context, id, from, to string, tasks json.RawMessage, at time.Time) (bool, error) {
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

func newDiskService(t *testing.T, tier string, adm map[string]any) (*assistant.Service, *diskTestHub, *diskTestDevices, *diskMemStore) {
	t.Helper()
	ctx := context.Background()
	st := &diskMemStore{MemStore: &platformtest.MemStore{}, planUpdated: make(chan db.TaskPlanRow, 16)}
	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":           "busy",
		"main":                 "main-sess",
		"orchestration_policy": tier,
	}); err != nil {
		t.Fatal(err)
	}
	if adm != nil {
		if err := st.PutSetting(ctx, "assistant.admission", adm); err != nil {
			t.Fatal(err)
		}
	}
	hub := newDiskTestHub()
	devs := newDiskTestDevices(hub)
	svc := assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     hub,
		Devices: devs,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    func(string, ...any) {},
	})
	return svc, hub, devs, st
}

func diskRefusalText(mount string, freeGiB, limitGiB int64) string {
	return i18n.T(i18n.En, admissionline.FreeDiskKey, i18n.Args{
		"mount": mount,
		"free":  admissionline.HumanBytes(freeGiB * diskGiB),
		"limit": admissionline.HumanBytes(limitGiB * diskGiB),
	})
}

func diskUnknownRefusalText(limitGiB int64) string {
	return i18n.T(i18n.En, admissionline.FreeDiskUnknownKey, i18n.Args{
		"limit": admissionline.HumanBytes(limitGiB * diskGiB),
	})
}

func TestAdmissionFreeDiskEndToEndGateAndOverrides(t *testing.T) {
	ctx := context.Background()

	// 1. Without a free-disk line, a machine with nearly full disks is admitted as before.
	svc, hub, devs, _ := newDiskService(t, settings.OrchestrationAutonomous, map[string]any{"enabled": true})
	devs.setBusyDisks(diskOf("/", proto.DiskHoldsSystem, 1), diskOf("/data", proto.DiskHoldsWorkspace, 0))
	res := svc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "busy",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"busy","cwd":"/tmp/work","prompt":"Check status"}`),
	})
	if res.IsError {
		t.Fatalf("unset free-disk line refused start: %+v", res)
	}
	select {
	case m := <-hub.starts:
		if m != "busy" {
			t.Fatalf("started on %q, want busy", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected start on busy")
	}

	// 2. When min_free_disk_bytes > 0, missing/empty sample.Disks refuses fail-closed without falling back to DiskUsed/DiskTotal.
	svc, hub, devs, _ = newDiskService(t, settings.OrchestrationAutonomous, map[string]any{
		"enabled":             true,
		"min_free_disk_bytes": 50 * diskGiB,
	})
	devs.mu.Lock()
	s := healthySample()
	s.DiskTotal = 500 * diskGiB
	s.DiskUsed = 10 * diskGiB // 490 GiB system disk free, but sample.Disks is empty
	devs.samples["busy"] = s
	devs.mu.Unlock()
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "busy",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"busy","cwd":"/tmp/work","prompt":"Check status"}`),
	})
	if !res.IsError || !strings.Contains(res.Content[0].Text, diskUnknownRefusalText(50)) {
		t.Fatalf("missing sample.Disks must refuse fail-closed with %q, got %+v", diskUnknownRefusalText(50), res)
	}

	// 2b. Per-computer min_free_disk_bytes: 0 explicitly opts out of the global floor (even with missing/low disks).
	exemptSvc, exemptHub, exemptDevs, _ := newDiskService(t, settings.OrchestrationAutonomous, map[string]any{
		"enabled":             true,
		"min_free_disk_bytes": 50 * diskGiB,
		"machines":            map[string]any{"busy": map[string]any{"min_free_disk_bytes": 0}},
	})
	exemptDevs.setBusyDisks()
	res = exemptSvc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "busy",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"busy","cwd":"/tmp/work","prompt":"Check status"}`),
	})
	if res.IsError {
		t.Fatalf("per-machine 0 opt-out refused missing disks: %+v", res)
	}
	<-exemptHub.starts

	// 3. Multiple disks below the line name the disk with the least free space; exact-at-line passes.
	devs.setBusyDisks(
		diskOf("/", proto.DiskHoldsSystem, 30),
		diskOf("/data", proto.DiskHoldsWorkspace, 4),
		diskOf("/tmp", proto.DiskHoldsTemp, 9),
	)
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "busy",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"busy","cwd":"/tmp/work","prompt":"Check status"}`),
	})
	if !res.IsError || !strings.Contains(res.Content[0].Text, diskRefusalText("/data", 4, 50)) {
		t.Fatalf("expected refusal naming /data with 4.0 GiB, got %+v", res)
	}
	devs.setBusyDisks(diskOf("/", proto.DiskHoldsSystem, 50))
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "busy",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"busy","cwd":"/tmp/work","prompt":"Check status"}`),
	})
	if res.IsError {
		t.Fatalf("disk exactly at limit was refused: %+v", res)
	}
	<-hub.starts

	// 4. Per-machine override works in both directions and without a general line.
	for _, tc := range []struct {
		name      string
		adm       map[string]any
		wantErr   bool
		wantLimit int64
	}{
		{"looser per-machine line admits", map[string]any{
			"enabled": true, "min_free_disk_bytes": 50 * diskGiB,
			"machines": map[string]any{"busy": map[string]any{"min_free_disk_bytes": 20 * diskGiB}},
		}, false, 0},
		{"stricter per-machine line refuses", map[string]any{
			"enabled": true, "min_free_disk_bytes": 10 * diskGiB,
			"machines": map[string]any{"busy": map[string]any{"min_free_disk_bytes": 40 * diskGiB}},
		}, true, 40},
		{"per-machine line alone refuses", map[string]any{
			"enabled":  true,
			"machines": map[string]any{"busy": map[string]any{"min_free_disk_bytes": 40 * diskGiB}},
		}, true, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, h, d, _ := newDiskService(t, settings.OrchestrationAutonomous, tc.adm)
			d.setBusyDisks(diskOf("/", proto.DiskHoldsSystem, 30))
			r := s.Tool(ctx, assistant.ToolCall{
				Name:      "agent_start",
				MachineID: "busy",
				SessionID: "main-sess",
				Arguments: json.RawMessage(`{"machine":"busy","cwd":"/tmp/work","prompt":"Check status"}`),
			})
			if tc.wantErr {
				if !r.IsError || !strings.Contains(r.Content[0].Text, diskRefusalText("/", 30, tc.wantLimit)) {
					t.Fatalf("expected refusal with limit %d GiB, got %+v", tc.wantLimit, r)
				}
			} else {
				if r.IsError {
					t.Fatalf("expected admit, got %+v", r)
				}
				<-h.starts
			}
		})
	}
}

func TestAdmissionFreeDiskReroutesFlexibleAndQueuesPinnedPlanTask(t *testing.T) {
	ctx := context.Background()

	// Flexible task moves to idle when busy is below min_free_disk_bytes across every disk hold kind.
	for _, holds := range []string{proto.DiskHoldsPersona, proto.DiskHoldsWorkspace, proto.DiskHoldsHome, proto.DiskHoldsTemp, proto.DiskHoldsSystem} {
		t.Run("flexible_"+holds, func(t *testing.T) {
			svc, hub, devs, _ := newDiskService(t, settings.OrchestrationAutonomous, map[string]any{
				"enabled":             true,
				"min_free_disk_bytes": 50 * diskGiB,
			})
			devs.setBusyDisks(diskOf("/", proto.DiskHoldsSystem, 200), diskOf("/mnt/low", holds, 12))
			res := svc.Tool(ctx, assistant.ToolCall{
				Name:      "task_plan",
				MachineID: "busy",
				SessionID: "main-sess",
				Arguments: json.RawMessage(`{"tasks":[{"title":"Run check","prompt":"Run check","role":"worker","goal":"Check","done_when":["Done"],"machine":"busy","machine_policy":"flexible","cwd":"/tmp/work"}]}`),
			})
			if res.IsError {
				t.Fatalf("flexible task_plan failed: %+v", res)
			}
			select {
			case startedOn := <-hub.starts:
				if startedOn != "idle" {
					t.Fatalf("flexible task started on %q, want idle", startedOn)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for rerouted start on idle")
			}
		})
	}

	// Pinned task queues with admission_disk key and reason naming the least-free disk; nothing reaches busy.
	svc, hub, devs, st := newDiskService(t, settings.OrchestrationAutonomous, map[string]any{
		"enabled":             true,
		"min_free_disk_bytes": 50 * diskGiB,
	})
	devs.setBusyDisks(diskOf("/data", proto.DiskHoldsWorkspace, 12))
	res := svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "busy",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Pinned build","prompt":"Run pinned build","role":"worker","goal":"Build","done_when":["Built"],"machine":"busy","machine_policy":"fixed","cwd":"/tmp/work"}]}`),
	})
	if res.IsError {
		t.Fatalf("pinned task_plan failed: %+v", res)
	}
	var queuedTask struct {
		TodoID string `json:"todo_id"`
		Queue  *struct {
			Reason string    `json:"reason"`
			Key    string    `json:"key"`
			NextAt time.Time `json:"next_at"`
		} `json:"queue"`
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case p := <-st.planUpdated:
			var tasks []json.RawMessage
			if err := json.Unmarshal(p.Tasks, &tasks); err == nil && len(tasks) > 0 {
				if err := json.Unmarshal(tasks[0], &queuedTask); err == nil && queuedTask.Queue != nil {
					goto checkedQueue
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for pinned task to be queued")
		}
	}
checkedQueue:
	if queuedTask.Queue.Key != admissionline.FreeDiskKey || queuedTask.Queue.NextAt.IsZero() {
		t.Fatalf("unexpected queue metadata: %+v", queuedTask.Queue)
	}
	if !strings.Contains(queuedTask.Queue.Reason, diskRefusalText("/data", 12, 50)) {
		t.Fatalf("queue reason = %q, want %q", queuedTask.Queue.Reason, diskRefusalText("/data", 12, 50))
	}
	select {
	case m := <-hub.starts:
		t.Fatalf("refused pinned task started on %q", m)
	default:
	}
	if queuedTask.TodoID != "" {
		rawArgs, _ := json.Marshal(map[string]string{"id": queuedTask.TodoID})
		tr := svc.Tool(ctx, assistant.ToolCall{
			Name:      "todo_get",
			MachineID: "busy",
			SessionID: "main-sess",
			Arguments: rawArgs,
		})
		if tr.IsError || len(tr.Content) == 0 {
			t.Fatalf("todo_get(%q) failed: %+v", queuedTask.TodoID, tr)
		}
		text := tr.Content[0].Text
		if !strings.Contains(text, "[open, task]") || strings.Contains(text, "start_error") || strings.Contains(text, "[done") {
			t.Fatalf("queued todo should remain open without start_error: %q", text)
		}
	}
}

func TestAdmissionFreeDiskValidationAndApprovalCard(t *testing.T) {
	ctx := context.Background()
	svc, hub, _, _ := newDiskService(t, settings.OrchestrationGuided, nil)

	// Negative disk thresholds, zero window disk thresholds, and blank dedicated capability tags are refused before any approval card.
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`{"min_free_disk_bytes":-1}`, "min_free_disk_bytes"},
		{`{"machines":{"m1":{"min_free_disk_bytes":-1}}}`, "min_free_disk_bytes"},
		{`{"windows":[{"start":"09:00","end":"18:00","min_free_disk_bytes":0}]}`, "min_free_disk_bytes"},
		{`{"machines":{"m1":{"dedicated_capabilities":["gpu","  "]}}}`, "dedicated_capabilities"},
	} {
		r := svc.Tool(ctx, assistant.ToolCall{
			Name:      "persona_settings",
			MachineID: "busy",
			SessionID: "main-sess",
			Arguments: json.RawMessage(`{"action":"set","key":"assistant.admission","value":` + tc.raw + `}`),
		})
		if !r.IsError || !strings.Contains(r.Content[0].Text, tc.want) {
			t.Fatalf("expected validation refusal (%s) for %s, got %+v", tc.want, tc.raw, r)
		}
	}

	// Approval card renders general, per-machine override, per-machine 0 opt-out, and dedicated capabilities changes.
	checkCard := func(t *testing.T, before map[string]any, afterRaw, wantLine string) {
		t.Helper()
		s, h, _, _ := newDiskService(t, settings.OrchestrationGuided, before)
		callCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan proto.ToolResult, 1)
		go func() {
			done <- s.Tool(callCtx, assistant.ToolCall{
				Name:      "persona_settings",
				MachineID: "busy",
				SessionID: "main-sess",
				Arguments: json.RawMessage(`{"action":"set","key":"assistant.admission","value":` + afterRaw + `}`),
			})
		}()
		select {
		case card := <-h.cards:
			cancel()
			<-done
			if !strings.Contains(card.Summary, wantLine) {
				t.Fatalf("card summary missing %q:\n%s", wantLine, card.Summary)
			}
		case <-time.After(3 * time.Second):
			cancel()
			<-done
			t.Fatal("timed out waiting for approval card")
		}
	}

	checkCard(t, nil, `{"min_free_disk_bytes":53687091200}`,
		"- Free disk space an Agent’s start needs, every computer: no line → 50.0 GiB")
	checkCard(t, map[string]any{"min_free_disk_bytes": 50 * diskGiB},
		`{"min_free_disk_bytes":53687091200,"machines":{"laptop":{"min_free_disk_bytes":10737418240}}}`,
		"- Free disk space an Agent’s start needs, laptop: 50.0 GiB (the line for every computer) → 10.0 GiB")
	checkCard(t, map[string]any{"min_free_disk_bytes": 50 * diskGiB},
		`{"min_free_disk_bytes":53687091200,"machines":{"laptop":{"min_free_disk_bytes":0}}}`,
		"- Free disk space an Agent’s start needs, laptop: 50.0 GiB (the line for every computer) → no line (exempt)")
	checkCard(t, nil,
		`{"machines":{"gpu-box":{"dedicated_capabilities":["GPU","release-signing"]}}}`,
		"- Dedicated capabilities, gpu-box: shared (any task) → gpu, release-signing")
	_ = hub
}
