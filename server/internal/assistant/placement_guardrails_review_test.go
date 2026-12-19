//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

func TestPlacementForcedHealthRerouteAuditsFinalTarget(t *testing.T) {
	s, _, d := admissionHub(t)
	healthyIdle(d)
	d.machines["busy"] = admissionMachine(8)
	d.samples["busy"] = admissionSample(0.5, 16*1024*1024*1024, 6*1024*1024*1024, 2)
	s.models().HealthState().Recs = map[string]*models.LauncherHealth{}
	s.models().RecordHealth(context.Background(), "busy", "work", models.HealthResult{
		Err: "terminal launcher is unavailable", Kind: models.ErrKindNotInTerminal, Source: models.HealthSourceStart,
	})
	now := s.placementNow()
	s.touchPlacementLease("sched-ext", now)
	if !s.replacePlacementMachineVerdicts("sched-ext", []placementMachineVerdict{
		{Machine: "busy", Level: placementMachineVerdictBlocked, Reason: "requested maintenance", ExpiresAt: now.Add(time.Minute)},
		{Machine: "idle", Level: placementMachineVerdictBlocked, Reason: "final maintenance", ExpiresAt: now.Add(time.Minute)},
	}, now) {
		t.Fatal("failed to install test verdicts")
	}
	task := admissionPlanTask("busy", machineFlexible)
	task.ForceMachine, task.ForceReason = true, "owner approved both maintenance checks"
	p := newPlacement("busy", "enforce")
	ctx := context.WithValue(context.Background(), placementKey{}, p)
	m, err := s.placePlanStart(ctx, task, task.launchPick(), map[string]any{"launcher": "work"}, false)
	if task.admissionRelease != nil {
		defer task.admissionRelease()
	}
	if err != nil || m.ID != "idle" {
		t.Fatalf("forced health reroute = machine %q err=%v, want idle", m.ID, err)
	}
	var machines []string
	for _, entry := range s.placementSched.audit {
		if entry.Action == "forced" {
			machines = append(machines, entry.Machine)
		}
	}
	if !slices.Equal(machines, []string{"busy", "idle"}) {
		t.Fatalf("forced reroute audit machines = %v, want requested and final targets", machines)
	}
}

func TestPlacementAuditBlockedThenSuccessKeepsAppendOnlyHistory(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	_, todoID := placementGuardrailPendingTask(t, e, "Append-only audit")
	if rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
	}
	for attempt := 0; attempt < 2; attempt++ {
		if rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
			`{"machine":"linux-idle","version":1}`); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("blocked attempt %d = %d %s", attempt+1, rec.Code, rec.Body.String())
		}
	}
	readAudit := func(s *Service) []any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/placement/audit?limit=200", nil)
		req.Header.Set(RoleHeader, roleFull)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("audit = %d %s", rec.Code, rec.Body.String())
		}
		return placementGuardrailDecode(t, rec.Body.String())["audit"].([]any)
	}
	before := readAudit(e.s)
	if len(before) != 2 {
		t.Fatalf("repeated blocked attempts produced %d events, want two", len(before))
	}
	firstID := before[0].(map[string]any)["id"].(string)
	secondID := before[1].(map[string]any)["id"].(string)
	if firstID == secondID {
		t.Fatalf("blocked audit events share id %q", firstID)
	}
	if rec := e.doReq(http.MethodPut, placementGuardrailVerdictsPath, roleExtension, "sched-ext", `{"verdicts":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("clear verdicts = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
		`{"machine":"linux-idle","version":1}`); rec.Code != http.StatusOK {
		t.Fatalf("successful assignment = %d %s", rec.Code, rec.Body.String())
	}
	waitFor(t, "successful assignment starts", func() bool { return len(taskStartMachines(e.f.Hub.(*fakeHub))) == 1 && e.s.taskStarting.Load() == 0 })
	if after := readAudit(e.s); len(after) != 2 {
		t.Fatalf("successful assignment erased blocked audit: %#v", after)
	}
	restarted := New(Options{Hub: e.f, Store: func() Store { return e.store }})
	if after := readAudit(restarted); len(after) != 2 {
		t.Fatalf("restart lost append-only audit: %#v", after)
	}
}

func TestPlacementGuardrailFlexibleHealthRerouteCannotBypassBlocked(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	if rec := placementGuardrailPutVerdict(t, e, "blocked", "requested machine is under maintenance", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
	}
	e.s.models().HealthState().Recs = map[string]*models.LauncherHealth{}
	e.s.models().RecordHealth(context.Background(), "linux-idle", "codex", models.HealthResult{
		Err: "terminal launcher is unavailable", Kind: models.ErrKindNotInTerminal, Source: models.HealthSourceStart,
	})
	raw := placementGuardrailPlanArgs(t, "Blocked flexible task", "linux-idle", false, "")
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	task := in["tasks"].([]any)[0].(map[string]any)
	task["machine_policy"] = machineFlexible
	task["launcher"] = "codex"
	raw, _ = json.Marshal(in)

	_, err := e.s.toolTaskPlan(context.Background(), "conv_pub", raw)
	if err == nil || !strings.Contains(err.Error(), "machine_blocked_by_scheduler") {
		t.Fatalf("flexible health reroute bypassed blocked verdict: err=%v", err)
	}
	if starts := taskStartMachines(e.f.Hub.(*fakeHub)); len(starts) != 0 {
		t.Fatalf("blocked flexible request started on another machine: %v", starts)
	}
	if got := len(e.s.placementSched.audit); got != 1 {
		t.Fatalf("blocked flexible audit entries = %d, want exactly one", got)
	}
}

func TestPlacementGuardrailAdmissionRerouteRechecksTarget(t *testing.T) {
	s, f, d := admissionHub(t)
	healthyIdle(d)
	d.machines["busy"] = admissionMachine(8)
	d.samples["busy"] = admissionSample(1.0, 16*1024*1024*1024, 15*1024*1024*1024, 2)
	now := s.placementNow()
	s.touchPlacementLease("sched-ext", now)
	if !s.replacePlacementMachineVerdicts("sched-ext", []placementMachineVerdict{{
		Machine: "idle", Level: placementMachineVerdictBlocked, Reason: "target under maintenance", ExpiresAt: now.Add(time.Minute),
	}}, now) {
		t.Fatal("failed to install test verdict")
	}
	task := admissionPlanTask("busy", machineFlexible)
	p := newPlacement("busy", "enforce")
	ctx := context.WithValue(context.Background(), placementKey{}, p)
	_, err := s.placePlanStart(ctx, task, task.launchPick(), map[string]any{"launcher": "work"}, false)
	if task.admissionRelease != nil {
		defer task.admissionRelease()
	}
	var pe *placementHTTPError
	if !errors.As(err, &pe) || pe.code != "machine_blocked_by_scheduler" || pe.status != http.StatusUnprocessableEntity {
		t.Fatalf("admission reroute to blocked target returned %v, want blocked 422", err)
	}
	if starts := taskStartMachines(f); len(starts) != 0 {
		t.Fatalf("admission reroute reached a session start: %v", starts)
	}
	if got := len(s.placementSched.audit); got != 1 {
		t.Fatalf("admission-reroute blocked audit entries = %d, want exactly one", got)
	}
}

func TestPlacementAuditHidesPrivateAndUnknownTasksFromExtensions(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	if rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
	}
	makePending := func(conversation, title string) (string, int, PlanTask) {
		t.Helper()
		res, err := e.s.toolTaskPlan(context.Background(), conversation, json.RawMessage(`{"tasks":[{"title":"`+title+`","prompt":"Inspect","cwd":"~/repo","role":"worker","readonly":true,"goal":"Check","user_requested":true,"why":"Auto"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		p, err := e.s.loadPlan(context.Background(), extractPlanID(t, res))
		if err != nil {
			t.Fatal(err)
		}
		return p.ID, 0, p.Tasks[0]
	}
	privatePlan, privateIdx, privateTask := makePending("conv_priv", "Private placement")
	if _, err := e.s.assignPendingPlacement(context.Background(), privatePlan, "conv_priv", privateIdx, privateTask, "linux-idle", 1, placementReasonFallback, "fallback", nil); err == nil {
		t.Fatal("fixture private assignment should be blocked")
	}
	unknown := PlanTask{Machine: "linux-idle"}
	if err := e.s.enforcePlacementMachineVerdict(context.Background(), &unknown, "linux-idle", false); err == nil {
		t.Fatal("fixture unknown task should be blocked")
	}
	publicPlan, publicIdx, publicTask := makePending("conv_pub", "Public placement")
	if _, err := e.s.assignPendingPlacement(context.Background(), publicPlan, "conv_pub", publicIdx, publicTask, "linux-idle", 1, placementReasonFallback, "fallback", nil); err == nil {
		t.Fatal("fixture public assignment should be blocked")
	}

	full := e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?limit=200", roleFull, "", "")
	if full.Code != http.StatusOK || len(placementGuardrailDecode(t, full.Body.String())["audit"].([]any)) != 3 {
		t.Fatalf("full audit = %d %s, want three entries", full.Code, full.Body.String())
	}
	ext := e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?limit=200", roleExtension, "sched-ext", "")
	if ext.Code != http.StatusOK {
		t.Fatalf("extension audit = %d %s", ext.Code, ext.Body.String())
	}
	entries := placementGuardrailDecode(t, ext.Body.String())["audit"].([]any)
	if len(entries) != 1 {
		t.Fatalf("extension audit leaked private or unknown entries: %s", ext.Body.String())
	}
	entry := entries[0].(map[string]any)
	if entry["task_id"] != publicTask.TodoID {
		t.Fatalf("extension audit entry = %#v, want only public task %s", entry, publicTask.TodoID)
	}
}

func TestPlacementAuditSurvivesServiceRestart(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	_, todoID := placementGuardrailPendingTask(t, e, "Durable audit")
	if rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
		`{"machine":"linux-idle","version":1}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("fixture blocked assign = %d %s", rec.Code, rec.Body.String())
	}

	restarted := New(Options{Hub: e.f, Store: func() Store { return e.store }})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/placement/audit?limit=200", nil)
	req.Header.Set(RoleHeader, roleFull)
	rec := httptest.NewRecorder()
	restarted.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("restarted audit = %d %s", rec.Code, rec.Body.String())
	}
	entries := placementGuardrailDecode(t, rec.Body.String())["audit"].([]any)
	if len(entries) != 1 {
		t.Fatalf("restarted audit lost persisted entries: %s", rec.Body.String())
	}
	entry := entries[0].(map[string]any)
	if entry["task_id"] != todoID || entry["action"] != "blocked" || entry["reason"] != "maintenance" {
		t.Fatalf("restarted audit entry = %#v", entry)
	}
}

func TestPlacementVerdictsCheckLeaseBeforeBodyValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		acquire bool
		advance time.Duration
		extID   string
	}{
		{"missing-lease", false, 0, "sched-ext"},
		{"expired-lease", true, placementLeaseTTL, "sched-ext"},
		{"different-holder", true, 0, "other-ext"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPlacementTestEnv(t)
			if tc.acquire {
				_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
				e.advance(tc.advance)
			}
			if rec := e.doReq(http.MethodPut, placementGuardrailVerdictsPath, roleExtension, tc.extID, `{"verdicts":`); rec.Code != http.StatusForbidden {
				t.Fatalf("malformed body without matching active lease = %d %s, want 403", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestTaskPlanOwnerStartBlockedReturnsHTTP422AndForce(t *testing.T) {
	e := newPlacementTestEnv(t)
	e.s.mainPlansWait = true
	raw := placementGuardrailPlanArgs(t, "Owner start guard", "linux-idle", false, "")
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	in["tasks"].([]any)[0].(map[string]any)["user_requested"] = false
	in["tasks"].([]any)[0].(map[string]any)["owner_step"] = "money"
	raw, _ = json.Marshal(in)
	res, err := e.s.toolTaskPlan(context.Background(), "conv_pub", raw)
	if err != nil {
		t.Fatal(err)
	}
	planID := extractPlanID(t, res)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	if rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance window", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
	}
	rec := e.doReq(http.MethodPost, "/api/v1/task-plans/"+planID+"/start", roleFull, "", `{}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("owner start = %d %s, want 422", rec.Code, rec.Body.String())
	}
	out := placementGuardrailDecode(t, rec.Body.String())
	if out["code"] != "machine_blocked_by_scheduler" || out["reason"] != "maintenance window" {
		t.Fatalf("owner start error = %#v", out)
	}
	if starts := taskStartMachines(e.f.Hub.(*fakeHub)); len(starts) != 0 {
		t.Fatalf("blocked owner start created sessions: %v", starts)
	}
	rec = e.doReq(http.MethodPost, "/api/v1/task-plans/"+planID+"/start", roleFull, "",
		`{"tasks":[{"force_machine":true,"force_reason":"owner approved maintenance check"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("forced owner start = %d %s", rec.Code, rec.Body.String())
	}
	waitFor(t, "forced owner start session", func() bool { return len(taskStartMachines(e.f.Hub.(*fakeHub))) == 1 && e.s.taskStarting.Load() == 0 })
}
