package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// The fixture's low-disk ID is historical: its sample gives it the best rank in these tests.
	preferredExecutionMachine = "low-disk"
	codexExecutionMachine     = "healthy-disk"
	hubExecutionMachine       = "hub-box"
)

func newDispatchExecutionFixture(t *testing.T) (*assistant.Service, *intTestHub) {
	t.Helper()
	svc, hub, devs, _ := newIntegrationService(t, nil)
	hub.dispatchOn = true
	hub.mu.Lock()
	hub.launchers[preferredExecutionMachine] = []proto.Launcher{{Name: "claude", Agent: "claude", Source: "path"}}
	hub.launchers[codexExecutionMachine] = []proto.Launcher{{Name: "codex", Agent: "codex", Source: "path"}}
	hub.mu.Unlock()
	devs.mu.Lock()
	devs.samples[preferredExecutionMachine] = makeSample(0.2, 64, 16, 0, proto.DiskSpace{Mount: "/", Free: 500 * testGiB, Total: 1000 * testGiB})
	devs.samples[codexExecutionMachine] = makeSample(1.2, 32, 12, 1, proto.DiskSpace{Mount: "/", Free: 240 * testGiB, Total: 500 * testGiB})
	devs.mu.Unlock()
	return svc, hub
}

func dispatchExecutionArgs(field, candidates string) string {
	return fmt.Sprintf(`{"machine":"auto","cwd":"/home/dev/repo","prompt":"choose","placement_constraints":{"candidate_machines":%s},%s}`, candidates, field)
}

type dispatchStartWire struct {
	Speed string `json:"speed"`
	Exec  struct {
		Spec proto.ExecutionSpec `json:"spec"`
	} `json:"exec"`
}

func readDispatchStart(t *testing.T, hub *intTestHub) (string, dispatchStartWire) {
	t.Helper()
	var started dispatchStartWire
	var machine string
	select {
	case machine = <-hub.starts:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for dispatch start")
	}
	hub.mu.Lock()
	raw := hub.lastStart
	hub.mu.Unlock()
	if err := json.Unmarshal(raw, &started); err != nil {
		t.Fatal(err)
	}
	return machine, started
}

func TestDispatchStartAutoChecksExecutionConstraints(t *testing.T) {
	t.Run("without execution constraints the first ranked candidate wins", func(t *testing.T) {
		svc, hub := newDispatchExecutionFixture(t)
		res := dispatchNodeResult(t, svc, hubExecutionMachine, "caller-1",
			`{"machine":"auto","cwd":"/home/dev/repo","prompt":"choose"}`)
		if res.IsError {
			t.Fatalf("unconstrained auto dispatch failed: %+v", res)
		}
		machine, _ := readDispatchStart(t, hub)
		if machine != preferredExecutionMachine {
			t.Fatalf("unconstrained auto picked %q, want first-ranked %q", machine, preferredExecutionMachine)
		}
	})

	for _, tc := range []struct {
		name      string
		field     string
		wantSpec  func(proto.ExecutionSpec) bool
		wantLabel string
	}{
		{
			name:  "runtime only skips a computer without it",
			field: `"runtime":"  codex  "`,
			wantSpec: func(spec proto.ExecutionSpec) bool {
				return spec.Runtime == "codex"
			},
			wantLabel: "runtime codex",
		},
		{
			name:  "channel only skips a computer without it",
			field: `"channel":"  native:codex  "`,
			wantSpec: func(spec proto.ExecutionSpec) bool {
				return spec.Channel == "native:codex"
			},
			wantLabel: "channel native:codex",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, hub := newDispatchExecutionFixture(t)
			res := dispatchNodeResult(t, svc, hubExecutionMachine, "caller-1",
				dispatchExecutionArgs(tc.field, fmt.Sprintf(`[%q,%q]`, preferredExecutionMachine, codexExecutionMachine)))
			if res.IsError {
				t.Fatalf("auto dispatch failed: %+v", res)
			}
			machine, started := readDispatchStart(t, hub)
			if machine != codexExecutionMachine || !tc.wantSpec(started.Exec.Spec) {
				t.Fatalf("started on %q with runtime=%q channel=%q, want %q and %s",
					machine, started.Exec.Spec.Runtime, started.Exec.Spec.Channel, codexExecutionMachine, tc.wantLabel)
			}
		})
	}

	t.Run("unsupported speed refuses during candidate selection", func(t *testing.T) {
		svc, hub := newDispatchExecutionFixture(t)
		res := dispatchNodeResult(t, svc, hubExecutionMachine, "caller-1",
			dispatchExecutionArgs(`"speed":"  ultrafast  "`, fmt.Sprintf(`[%q]`, preferredExecutionMachine)))
		if !res.IsError || !strings.Contains(fmt.Sprint(res), "no available computer") {
			t.Fatalf("unsupported speed result = %+v, want auto selection refusal", res)
		}
		select {
		case machine := <-hub.starts:
			t.Fatalf("incompatible speed started on %q", machine)
		default:
		}
	})

	t.Run("explicit launcher and unsupported speed are checked together", func(t *testing.T) {
		svc, hub := newDispatchExecutionFixture(t)
		res := dispatchNodeResult(t, svc, hubExecutionMachine, "caller-1",
			dispatchExecutionArgs(`"launcher":"claude","speed":"ultrafast"`, fmt.Sprintf(`[%q]`, preferredExecutionMachine)))
		if !res.IsError || !strings.Contains(fmt.Sprint(res), "no available computer") {
			t.Fatalf("explicit launcher speed result = %+v, want auto selection refusal", res)
		}
		select {
		case machine := <-hub.starts:
			t.Fatalf("incompatible explicit launcher started on %q", machine)
		default:
		}
	})

	t.Run("supported speed is trimmed and carried to the start", func(t *testing.T) {
		svc, hub := newDispatchExecutionFixture(t)
		res := dispatchNodeResult(t, svc, hubExecutionMachine, "caller-1",
			dispatchExecutionArgs(`"speed":"  fast  "`, fmt.Sprintf(`[%q]`, preferredExecutionMachine)))
		if res.IsError {
			t.Fatalf("supported speed failed: %+v", res)
		}
		machine, started := readDispatchStart(t, hub)
		if machine != preferredExecutionMachine || started.Speed != "fast" {
			t.Fatalf("started on %q with speed %q, want %s / fast", machine, started.Speed, preferredExecutionMachine)
		}
	})
}

func seedAutoPlacementPlan(t *testing.T, st *intMemStore, id string, task map[string]any) {
	t.Helper()
	raw, err := json.Marshal([]map[string]any{task})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := st.CreateTaskPlan(context.Background(), db.TaskPlanRow{
		ID: id, Conversation: "main-sess", State: "open", Tasks: raw, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func startAutoPlacementPlan(t *testing.T, svc *assistant.Service, id string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/task-plans/"+id+"/start", strings.NewReader(`{"tasks":[{"machine":"auto"}]}`))
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auto start = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

func queuedPlanTask(t *testing.T, st *intMemStore, id string) map[string]any {
	t.Helper()
	row, err := st.TaskPlan(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var tasks []map[string]any
	if err := json.Unmarshal(row.Tasks, &tasks); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 {
		t.Fatalf("plan has %d tasks, want 1", len(tasks))
	}
	return tasks[0]
}

func placementFilterKeys(task map[string]any, machine string) []string {
	placement, _ := task["placement"].(map[string]any)
	candidates, _ := placement["candidates"].([]any)
	for _, raw := range candidates {
		candidate, _ := raw.(map[string]any)
		if candidate["machine"] != machine {
			continue
		}
		filters, _ := candidate["filters"].([]any)
		keys := make([]string, 0, len(filters))
		for _, rawFilter := range filters {
			filter, _ := rawFilter.(map[string]any)
			if key, ok := filter["key"].(string); ok {
				keys = append(keys, key)
			}
		}
		return keys
	}
	return nil
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestQueuedRuntimeTaskKeepsTemporaryLauncherFailureStructural(t *testing.T) {
	const planID = "plan_runtime_unhealthy_non_hub"
	svc, hub, _, st := newIntegrationService(t, map[string]any{"enabled": true}, models.LauncherHealth{
		Machine: preferredExecutionMachine, Launcher: "codex", State: models.HealthFailing,
		Kind: models.ErrKindUsageLimit, Error: "usage limit reached", CheckedAt: time.Now(),
	})
	hub.mu.Lock()
	hub.launchers[preferredExecutionMachine] = []proto.Launcher{{Name: "codex", Agent: "codex", Source: "path"}}
	hub.launchers[codexExecutionMachine] = []proto.Launcher{{Name: "claude", Agent: "claude", Source: "path"}}
	hub.mu.Unlock()

	seedAutoPlacementPlan(t, st, planID, map[string]any{
		"title": "Runtime queue", "prompt": "Run the checks", "cwd": "/home/dev/repo",
		"machine": preferredExecutionMachine, "machine_policy": "fixed", "readonly": true, "role": "worker",
		"user_requested": true, "runtime": "codex", "workspace": "none",
		"workspace_resolved": map[string]any{"machine": preferredExecutionMachine, "path": "/home/dev/repo"},
		"reroute":            map[string]any{"from_machine": hubExecutionMachine, "to_machine": preferredExecutionMachine, "reason": "stale"},
	})
	startAutoPlacementPlan(t, svc, planID)

	deadline := time.Now().Add(10 * time.Second)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var keys []string
	task := queuedPlanTask(t, st, planID)
	for {
		task = queuedPlanTask(t, st, planID)
		keys = placementFilterKeys(task, preferredExecutionMachine)
		if containsString(keys, "launcher_unhealthy") || containsString(keys, "tier_unavailable") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s filters = %v, want launcher_unhealthy without tier_unavailable; task=%+v", preferredExecutionMachine, keys, task)
		}
		<-ticker.C
	}
	if !containsString(keys, "launcher_unhealthy") || containsString(keys, "tier_unavailable") {
		t.Fatalf("%s filters = %v, want launcher_unhealthy without tier_unavailable; task=%+v", preferredExecutionMachine, keys, task)
	}

	if task["machine"] == hubExecutionMachine {
		t.Fatalf("temporary non-hub launcher failure caused a hub fallback: %+v", task)
	}
	select {
	case machine := <-hub.starts:
		t.Fatalf("task started through hub fallback on %q", machine)
	case <-time.After(500 * time.Millisecond):
	}
}
