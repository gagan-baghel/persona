package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type dedicatedTestDevices struct {
	*diskTestDevices
	list []devices.Summary
}

func (d *dedicatedTestDevices) Has(id string) bool {
	for _, s := range d.list {
		if s.ID == id {
			return true
		}
	}
	return false
}

func (d *dedicatedTestDevices) ConnectedNodeIDs() []string {
	out := make([]string, 0, len(d.list))
	for _, s := range d.list {
		out = append(out, s.ID)
	}
	return out
}

func (d *dedicatedTestDevices) List() []devices.Summary { return slices.Clone(d.list) }

func (d *dedicatedTestDevices) Summary(id string) (devices.Summary, bool) {
	for _, s := range d.list {
		if s.ID == id {
			return s, true
		}
	}
	return devices.Summary{}, false
}

// newDedicatedService creates a 3-machine fleet: hub ("hub"), shared worker ("shared"), and dedicated worker ("gpu-box").
// gpu-box intentionally has more free RAM and free disk than shared so naive ranking would always pick gpu-box first.
func newDedicatedService(t *testing.T, adm map[string]any, healthRecords []models.LauncherHealth) (*assistant.Service, *diskTestHub, *dedicatedTestDevices, *diskMemStore) {
	t.Helper()
	ctx := context.Background()
	st := &diskMemStore{MemStore: &platformtest.MemStore{}, planUpdated: make(chan db.TaskPlanRow, 32)}
	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":           "hub",
		"main":                 "main-sess",
		"orchestration_policy": settings.OrchestrationAutonomous,
	}); err != nil {
		t.Fatal(err)
	}
	if adm != nil {
		if err := st.PutSetting(ctx, "assistant.admission", adm); err != nil {
			t.Fatal(err)
		}
	}
	if len(healthRecords) > 0 {
		if err := st.PutSetting(ctx, models.LaunchersHealthKey, models.HealthStore{Records: healthRecords}); err != nil {
			t.Fatal(err)
		}
	}

	hub := &diskTestHub{
		helloMachine: "hub",
		devices: []assistant.Device{
			{ID: "gpu-box", Name: "GPU Box", Home: "/home/dev", Online: true, Reachable: true},
			{ID: "shared", Name: "Shared", Home: "/home/dev", Online: true, Reachable: true},
			{ID: "hub", Name: "Hub", Kind: "local", Home: "/home/dev", Online: true, Reachable: true},
		},
		sessions: map[string][]proto.Session{
			"hub": {{SessionID: "main-sess", Assistant: true, Cwd: "/home/dev/.persona/assistant", PermissionMode: "default"}},
		},
		cards:    make(chan proto.Interaction, 16),
		seenCard: map[string]bool{},
		starts:   make(chan string, 16),
	}

	lowLoad := 0.2
	zeroProcs := 0
	gpuSample := &proto.MetricSample{
		T:           time.Now().Unix(),
		Load:        &lowLoad,
		MemTotal:    128 * diskGiB,
		MemUsed:     8 * diskGiB,
		ClaudeProcs: &zeroProcs,
		Disks:       []proto.DiskSpace{diskOf("/", proto.DiskHoldsSystem, 400)},
	}
	sharedSample := &proto.MetricSample{
		T:           time.Now().Unix(),
		Load:        &lowLoad,
		MemTotal:    32 * diskGiB,
		MemUsed:     16 * diskGiB,
		ClaudeProcs: &zeroProcs,
		Disks:       []proto.DiskSpace{diskOf("/", proto.DiskHoldsSystem, 120)},
	}
	hubSample := &proto.MetricSample{
		T:           time.Now().Unix(),
		Load:        &lowLoad,
		MemTotal:    32 * diskGiB,
		MemUsed:     16 * diskGiB,
		ClaudeProcs: &zeroProcs,
		Disks:       []proto.DiskSpace{diskOf("/", proto.DiskHoldsSystem, 120)},
	}

	baseDevs := &diskTestDevices{
		hub: hub,
		machines: map[string]*proto.Machine{
			"hub":     {ID: "hub", Name: "Hub", Kind: "local", OS: "linux", Arch: "amd64", Online: true, System: &proto.System{OS: "linux", Arch: "amd64", Cores: 8, Memory: 32 * diskGiB}},
			"shared":  {ID: "shared", Name: "Shared", OS: "linux", Arch: "amd64", Online: true, System: &proto.System{OS: "linux", Arch: "amd64", Cores: 8, Memory: 32 * diskGiB}},
			"gpu-box": {ID: "gpu-box", Name: "GPU Box", OS: "linux", Arch: "amd64", Online: true, System: &proto.System{OS: "linux", Arch: "amd64", Cores: 16, Memory: 128 * diskGiB}},
		},
		samples: map[string]*proto.MetricSample{
			"hub":     hubSample,
			"shared":  sharedSample,
			"gpu-box": gpuSample,
		},
	}
	devs := &dedicatedTestDevices{
		diskTestDevices: baseDevs,
		list: []devices.Summary{
			{ID: "hub", Name: "Hub", Kind: "local", Home: "/home/dev", Online: true, Reachable: true},
			{ID: "shared", Name: "Shared", Home: "/home/dev", Online: true, Reachable: true},
			{ID: "gpu-box", Name: "GPU Box", Home: "/home/dev", Online: true, Reachable: true},
		},
	}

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

func waitStartedMachine(t *testing.T, starts <-chan string) string {
	t.Helper()
	select {
	case m := <-starts:
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for agent start")
		return ""
	}
}

func TestDedicatedMachineAutomaticPlacementAndUnlockPaths(t *testing.T) {
	ctx := context.Background()
	adm := map[string]any{
		"enabled": true,
		"machines": map[string]any{
			"gpu-box": map[string]any{
				"dedicated_capabilities": []string{"GPU", "release-signing"},
			},
		},
	}

	// 1. General automatic placement skips gpu-box (despite larger RAM/disk) and lands on shared.
	svc, hub, _, _ := newDedicatedService(t, adm, nil)
	res := svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"General task","prompt":"Run general task","role":"worker","goal":"Check","done_when":["Done"],"cwd":"/tmp/work"}]}`),
	})
	if res.IsError {
		t.Fatalf("general task_plan failed: %+v", res)
	}
	if got := waitStartedMachine(t, hub.starts); got != "shared" {
		t.Fatalf("general automatic placement picked %q, want shared", got)
	}

	// 2. Requesting a matching capability (case-insensitive, combined with built-in OS tag) unlocks gpu-box.
	svc, hub, _, _ = newDedicatedService(t, adm, nil)
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"GPU job","prompt":"Run GPU job","role":"worker","goal":"Train","done_when":["Done"],"cwd":"/tmp/work","placement_constraints":{"capabilities":["linux","gpu"]}}]}`),
	})
	if res.IsError {
		t.Fatalf("gpu task_plan failed: %+v", res)
	}
	if got := waitStartedMachine(t, hub.starts); got != "gpu-box" {
		t.Fatalf("capability-matched automatic placement picked %q, want gpu-box", got)
	}

	// 3. Explicitly naming gpu-box in candidate_machines unlocks it without capability tags.
	svc, hub, _, _ = newDedicatedService(t, adm, nil)
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Explicit candidate","prompt":"Run on gpu-box","role":"worker","goal":"Check","done_when":["Done"],"cwd":"/tmp/work","placement_constraints":{"candidate_machines":["gpu-box"]}}]}`),
	})
	if res.IsError {
		t.Fatalf("candidate_machines task_plan failed: %+v", res)
	}
	if got := waitStartedMachine(t, hub.starts); got != "gpu-box" {
		t.Fatalf("candidate_machines placement picked %q, want gpu-box", got)
	}

	// 4. Explicit direct target machine ("gpu-box") succeeds without capability tags.
	svc, hub, _, _ = newDedicatedService(t, adm, nil)
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"gpu-box","cwd":"/tmp/work","prompt":"Direct run"}`),
	})
	if res.IsError {
		t.Fatalf("direct agent_start on gpu-box failed: %+v", res)
	}
	if got := waitStartedMachine(t, hub.starts); got != "gpu-box" {
		t.Fatalf("direct agent_start picked %q, want gpu-box", got)
	}

	// 5. When every eligible computer (including hub) is dedicated, general task stays queued with localized dedicated reason.
	allDedicatedAdm := map[string]any{
		"enabled": true,
		"machines": map[string]any{
			"hub":     map[string]any{"dedicated_capabilities": []string{"control-only"}},
			"shared":  map[string]any{"dedicated_capabilities": []string{"build-only"}},
			"gpu-box": map[string]any{"dedicated_capabilities": []string{"gpu"}},
		},
	}
	svc, hub, _, st := newDedicatedService(t, allDedicatedAdm, nil)
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Blocked general","prompt":"Run anywhere","role":"worker","goal":"Check","done_when":["Done"],"cwd":"/tmp/work"}]}`),
	})
	if res.IsError {
		t.Fatalf("queued task_plan failed: %+v", res)
	}
	var queuedReason string
	deadline := time.After(3 * time.Second)
	for queuedReason == "" {
		select {
		case p := <-st.planUpdated:
			var tasks []struct {
				Queue *struct {
					Key    string `json:"key"`
					Reason string `json:"reason"`
				} `json:"queue"`
			}
			if err := json.Unmarshal(p.Tasks, &tasks); err == nil && len(tasks) > 0 && tasks[0].Queue != nil &&
				strings.Contains(tasks[0].Queue.Reason, "dedicated to capabilities") {
				queuedReason = tasks[0].Queue.Reason
			}
		case <-deadline:
			t.Fatal("timed out waiting for queued dedicated-machine diagnosis")
		}
	}
	if !strings.Contains(queuedReason, "gpu") || !strings.Contains(queuedReason, "build-only") {
		t.Fatalf("queued diagnosis missing dedicated capabilities: %q", queuedReason)
	}
	select {
	case m := <-hub.starts:
		t.Fatalf("general task unexpectedly started on dedicated machine %q", m)
	default:
	}
}

func TestDedicatedMachineSchedulerAssignRerouteAndHealthDetour(t *testing.T) {
	ctx := context.Background()
	adm := map[string]any{
		"enabled":             true,
		"min_free_disk_bytes": 50 * diskGiB,
		"machines": map[string]any{
			"gpu-box": map[string]any{
				"dedicated_capabilities": []string{"gpu"},
				"min_free_disk_bytes":    0,
			},
		},
	}

	// 1. Scheduler assign rejects gpu-box for a general task even with force_machine=true, and accepts shared.
	svc, hub, _, _ := newDedicatedService(t, adm, nil)
	// Activate scheduler lease so pending task waits for scheduler assignment.
	pollRec := httptest.NewRecorder()
	pollReq := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/placement/pending", nil)
	pollReq.Header.Set(assistant.RoleHeader, "extension")
	pollReq.Header.Set(assistant.ExtensionHeader, "sched-ext")
	svc.ServeHTTP(pollRec, pollReq)
	if pollRec.Code != http.StatusOK {
		t.Fatalf("poll pending status=%d body=%s", pollRec.Code, pollRec.Body)
	}

	res := svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Scheduled task","prompt":"Run scheduled","role":"worker","goal":"Check","done_when":["Done"],"cwd":"/tmp/work"}]}`),
	})
	if res.IsError {
		t.Fatalf("task_plan failed: %+v", res)
	}
	pollRec = httptest.NewRecorder()
	svc.ServeHTTP(pollRec, pollReq)
	var pending struct {
		Tasks []assistantwire.PlacementPendingTask `json:"tasks"`
	}
	if err := json.Unmarshal(pollRec.Body.Bytes(), &pending); err != nil || len(pending.Tasks) != 1 {
		t.Fatalf("expected 1 pending task, got %+v err=%v", pending, err)
	}
	todoID := string(pending.Tasks[0].TodoID)
	assignURL := "/api/v1/assistant/placement/" + todoID + "/assign"
	assignReq := httptest.NewRequest(http.MethodPost, assignURL, strings.NewReader(`{"machine":"gpu-box","version":1,"force_machine":true,"force_reason":"operator override attempt"}`))
	assignReq.Header.Set(assistant.RoleHeader, "extension")
	assignReq.Header.Set(assistant.ExtensionHeader, "sched-ext")
	assignRec := httptest.NewRecorder()
	svc.ServeHTTP(assignRec, assignReq)
	if assignRec.Code != http.StatusUnprocessableEntity || !strings.Contains(assignRec.Body.String(), `"dedicated_machine"`) {
		t.Fatalf("scheduler assign to gpu-box must fail with 422 dedicated_machine, got status=%d body=%s", assignRec.Code, assignRec.Body)
	}
	// Assigning the same pending task to the shared computer succeeds.
	okAssignReq := httptest.NewRequest(http.MethodPost, assignURL, strings.NewReader(`{"machine":"shared","version":1,"reason":"shared worker selected"}`))
	okAssignReq.Header.Set(assistant.RoleHeader, "extension")
	okAssignReq.Header.Set(assistant.ExtensionHeader, "sched-ext")
	okAssignRec := httptest.NewRecorder()
	svc.ServeHTTP(okAssignRec, okAssignReq)
	if okAssignRec.Code != http.StatusOK {
		t.Fatalf("scheduler assign to shared failed: status=%d body=%s", okAssignRec.Code, okAssignRec.Body)
	}
	if got := waitStartedMachine(t, hub.starts); got != "shared" {
		t.Fatalf("scheduler-assigned task started on %q, want shared", got)
	}

	// 2. Admission reroute skips gpu-box: when shared has low disk and hub is healthy, flexible task moves to hub (never gpu-box);
	// when both shared and hub have low disk, fixed refusal on shared never recommends dedicated gpu-box.
	svc, hub, devs, _ := newDedicatedService(t, adm, nil)
	devs.mu.Lock()
	devs.samples["shared"].Disks = []proto.DiskSpace{diskOf("/", proto.DiskHoldsSystem, 5)}
	devs.mu.Unlock()
	rerouteRes := svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Flexible reroute","prompt":"Run flexible","role":"worker","goal":"Check","done_when":["Done"],"machine":"shared","machine_policy":"flexible","cwd":"/tmp/work"}]}`),
	})
	if rerouteRes.IsError {
		t.Fatalf("flexible reroute task_plan failed: %+v", rerouteRes)
	}
	if got := waitStartedMachine(t, hub.starts); got != "hub" {
		t.Fatalf("admission reroute picked %q, want hub (must skip dedicated gpu-box)", got)
	}

	devs.mu.Lock()
	devs.samples["hub"].Disks = []proto.DiskSpace{diskOf("/", proto.DiskHoldsSystem, 5)}
	devs.mu.Unlock()
	refused := svc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"shared","cwd":"/tmp/work","prompt":"Fixed on low disk"}`),
	})
	if !refused.IsError || strings.Contains(refused.Content[0].Text, "GPU Box") || strings.Contains(refused.Content[0].Text, "gpu-box") {
		t.Fatalf("fixed refusal must not recommend dedicated gpu-box, got %+v", refused)
	}

	// 3. Health detour for both flexible task_plan (healthyPlace) and agent_start (tools.go HealthDetour) skips dedicated gpu-box
	// even though gpu-box appears first in DeviceList with HealthOK.
	planUnhealthy := []models.LauncherHealth{
		{
			Machine:   "shared",
			Launcher:  "claude",
			State:     models.HealthFailing,
			Kind:      models.ErrKindNotInTerminal,
			Error:     "launcher broken in terminal",
			CheckedAt: time.Now(),
		},
		{
			Machine:   "gpu-box",
			Launcher:  "claude",
			State:     models.HealthOK,
			CheckedAt: time.Now(),
		},
		{
			Machine:   "hub",
			Launcher:  "claude",
			State:     models.HealthOK,
			CheckedAt: time.Now(),
		},
	}
	svc, hub, _, _ = newDedicatedService(t, adm, planUnhealthy)
	planDetour := svc.Tool(ctx, assistant.ToolCall{
		Name:      "task_plan",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"tasks":[{"title":"Plan health detour","prompt":"Run plan detour","role":"worker","goal":"Check","done_when":["Done"],"machine":"shared","machine_policy":"flexible","cwd":"/tmp/work"}]}`),
	})
	if planDetour.IsError {
		t.Fatalf("flexible task_plan health detour failed: %+v", planDetour)
	}
	if got := waitStartedMachine(t, hub.starts); got != "hub" {
		t.Fatalf("plan healthyPlace detour picked %q, want hub (must skip dedicated gpu-box)", got)
	}

	agentUnhealthy := []models.LauncherHealth{
		{
			Machine:   "hub",
			Launcher:  "claude",
			State:     models.HealthFailing,
			Kind:      models.ErrKindNotInTerminal,
			Error:     "launcher broken in terminal",
			CheckedAt: time.Now(),
		},
		{
			Machine:   "gpu-box",
			Launcher:  "claude",
			State:     models.HealthOK,
			CheckedAt: time.Now(),
		},
		{
			Machine:   "shared",
			Launcher:  "claude",
			State:     models.HealthOK,
			CheckedAt: time.Now(),
		},
	}
	svc, hub, _, _ = newDedicatedService(t, adm, agentUnhealthy)
	res = svc.Tool(ctx, assistant.ToolCall{
		Name:      "agent_start",
		MachineID: "hub",
		SessionID: "main-sess",
		Arguments: json.RawMessage(`{"machine":"hub","cwd":"/tmp/work","prompt":"Health detour test"}`),
	})
	if res.IsError {
		t.Fatalf("agent_start health detour failed: %+v", res)
	}
	if got := waitStartedMachine(t, hub.starts); got != "shared" {
		t.Fatalf("agent_start HealthDetour picked %q, want shared (must skip dedicated gpu-box)", got)
	}

	// 4. GET /api/v1/assistant/admission exposes normalized dedicated_capabilities and effective min_free_disk_bytes=0 for gpu-box.
	admRec := httptest.NewRecorder()
	svc.ServeHTTP(admRec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/admission", nil))
	if admRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant/admission status=%d body=%s", admRec.Code, admRec.Body)
	}
	var view assistantwire.AdmissionView
	if err := json.Unmarshal(admRec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	foundGPU := false
	for _, m := range view.Machines {
		if m.ID == "gpu-box" {
			foundGPU = true
			if m.Effective.MinFreeDiskBytes != 0 {
				t.Fatalf("gpu-box effective min_free_disk_bytes = %d, want 0", m.Effective.MinFreeDiskBytes)
			}
			if !slices.Equal(m.DedicatedCapabilities, []string{"gpu"}) {
				t.Fatalf("gpu-box dedicated_capabilities = %v, want [gpu]", m.DedicatedCapabilities)
			}
		}
	}
	if !foundGPU {
		t.Fatalf("gpu-box missing from admission view: %+v", view.Machines)
	}
}
