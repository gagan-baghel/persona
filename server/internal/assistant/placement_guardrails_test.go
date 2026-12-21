//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

const placementGuardrailVerdictsPath = "/api/v1/assistant/placement/machine-verdicts"

func placementGuardrailPlanArgs(t *testing.T, title, machine string, force bool, forceReason string) json.RawMessage {
	t.Helper()
	task := map[string]any{
		"title":          title,
		"prompt":         "Inspect repository files",
		"machine":        machine,
		"cwd":            "~/repo",
		"role":           "worker",
		"readonly":       true,
		"goal":           "Confirm layout",
		"user_requested": true,
		"why":            "Explicit target requested",
	}
	if force {
		task["force_machine"] = true
	}
	if forceReason != "" {
		task["force_reason"] = forceReason
	}
	raw, err := json.Marshal(map[string]any{"tasks": []map[string]any{task}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func placementGuardrailPutVerdict(t *testing.T, e *placementTestEnv, level, reason string, expiresAt time.Time) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"verdicts": []map[string]any{{
		"machine":    "linux-idle",
		"level":      level,
		"reason":     reason,
		"expires_at": expiresAt.Format(time.RFC3339),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return e.doReq(http.MethodPut, placementGuardrailVerdictsPath, roleExtension, "sched-ext", string(body))
}

func placementGuardrailPendingTask(t *testing.T, e *placementTestEnv, title string) (string, string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"tasks": []map[string]any{{
		"title": title, "prompt": "Inspect repository files", "cwd": "~/repo", "launcher": "codex",
		"role": "worker", "readonly": true, "goal": "Confirm layout", "user_requested": true,
		"why": "Any healthy Linux worker", "placement_constraints": map[string]any{"os": "linux"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.s.toolTaskPlan(context.Background(), "conv_pub", raw)
	if err != nil {
		t.Fatal(err)
	}
	planID := extractPlanID(t, res)
	p, err := e.s.loadPlan(context.Background(), planID)
	if err != nil {
		t.Fatal(err)
	}
	return planID, p.Tasks[0].TodoID
}

func placementGuardrailDecode(t *testing.T, body string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return out
}

func TestPlacementMachineVerdictsRequireActiveLeaseAndValidateInput(t *testing.T) {
	e := newPlacementTestEnv(t)
	validExpiry := e.clockNow().Add(time.Minute)

	if rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance", validExpiry); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT without a lease = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", ""); rec.Code != http.StatusOK {
		t.Fatalf("acquire lease = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.doReq(http.MethodPut, placementGuardrailVerdictsPath, roleExtension, "other-ext",
		fmt.Sprintf(`{"verdicts":[{"machine":"linux-idle","level":"normal","expires_at":%q}]}`, validExpiry.Format(time.RFC3339))); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT by non-holder = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := e.doReq(http.MethodPut, placementGuardrailVerdictsPath, roleFull, "",
		fmt.Sprintf(`{"verdicts":[{"machine":"linux-idle","level":"normal","expires_at":%q}]}`, validExpiry.Format(time.RFC3339))); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT without extension identity = %d %s, want 403", rec.Code, rec.Body.String())
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"level", fmt.Sprintf(`{"verdicts":[{"machine":"linux-idle","level":"paused","expires_at":%q}]}`, validExpiry.Format(time.RFC3339))},
		{"reason", fmt.Sprintf(`{"verdicts":[{"machine":"linux-idle","level":"blocked","reason":%q,"expires_at":%q}]}`, strings.Repeat("x", 201), validExpiry.Format(time.RFC3339))},
		{"time", `{"verdicts":[{"machine":"linux-idle","level":"blocked","expires_at":"not-a-time"}]}`},
		{"machine", fmt.Sprintf(`{"verdicts":[{"machine":"","level":"blocked","expires_at":%q}]}`, validExpiry.Format(time.RFC3339))},
		{"unknown-field", fmt.Sprintf(`{"verdicts":[{"machine":"linux-idle","level":"blocked","expires_at":%q,"extra":true}]}`, validExpiry.Format(time.RFC3339))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := e.doReq(http.MethodPut, placementGuardrailVerdictsPath, roleExtension, "sched-ext", tc.body); rec.Code != http.StatusBadRequest {
				t.Fatalf("PUT invalid input = %d %s, want 400", rec.Code, rec.Body.String())
			}
		})
	}

	rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance", e.clockNow().Add(time.Hour))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT valid verdict = %d %s", rec.Code, rec.Body.String())
	}
	out := placementGuardrailDecode(t, rec.Body.String())
	verdicts, ok := out["verdicts"].([]any)
	if !ok || len(verdicts) != 1 {
		t.Fatalf("PUT response verdicts = %#v", out["verdicts"])
	}
	gotExpiry, err := time.Parse(time.RFC3339, verdicts[0].(map[string]any)["expires_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if maxExpiry := e.clockNow().Add(2 * placementLeaseTTL); gotExpiry.After(maxExpiry) {
		t.Fatalf("expires_at = %s, want capped at %s", gotExpiry, maxExpiry)
	}
}

func TestPlacementMachineVerdictBlocksExplicitMachineAndAuditsForce(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	if rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance window", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
	}

	_, err := e.s.toolTaskPlan(context.Background(), "conv_pub", placementGuardrailPlanArgs(t, "Blocked task", "linux-idle", false, ""))
	if err == nil || !strings.Contains(err.Error(), "machine_blocked_by_scheduler") || !strings.Contains(err.Error(), "maintenance window") {
		t.Fatalf("blocked task_plan error = %v, want code and scheduler reason", err)
	}
	if starts := taskStartMachines(e.f.Hub.(*fakeHub)); len(starts) != 0 {
		t.Fatalf("blocked task started sessions: %v", starts)
	}

	rec := e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?since="+e.clockNow().Add(-time.Second).Format(time.RFC3339)+"&limit=200", roleFull, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET blocked audit = %d %s", rec.Code, rec.Body.String())
	}
	out := placementGuardrailDecode(t, rec.Body.String())
	entries, ok := out["audit"].([]any)
	if !ok || len(entries) != 1 {
		t.Fatalf("blocked audit = %#v, want one entry", out["audit"])
	}
	blocked := entries[0].(map[string]any)
	if blocked["action"] != "blocked" || blocked["machine"] != "linux-idle" || blocked["reason"] != "maintenance window" {
		t.Fatalf("blocked audit entry = %#v", blocked)
	}

	res, err := e.s.toolTaskPlan(context.Background(), "conv_pub", placementGuardrailPlanArgs(t, "Forced task", "linux-idle", true, "owner approved maintenance test"))
	if err != nil {
		t.Fatalf("forced task_plan: %v", err)
	}
	if !strings.Contains(res, "plan_") {
		t.Fatalf("forced task_plan response = %q", res)
	}
	waitFor(t, "forced task starts", func() bool { return len(taskStartMachines(e.f.Hub.(*fakeHub))) == 1 && e.s.taskStarting.Load() == 0 })

	rec = e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?limit=200", roleExtension, "sched-ext", "")
	out = placementGuardrailDecode(t, rec.Body.String())
	entries = out["audit"].([]any)
	var forced map[string]any
	for _, raw := range entries {
		entry := raw.(map[string]any)
		if entry["action"] == "forced" {
			forced = entry
		}
	}
	if forced == nil || forced["force_reason"] != "owner approved maintenance test" || forced["machine"] != "linux-idle" {
		t.Fatalf("forced audit entry = %#v in %#v", forced, entries)
	}

	for _, query := range []string{"?since=not-a-time", "?limit=0", "?limit=201"} {
		if rec := e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit"+query, roleExtension, "sched-ext", ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("GET audit%s = %d %s, want 400", query, rec.Code, rec.Body.String())
		}
	}
	rec = e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?limit=1", roleExtension, "sched-ext", "")
	if out := placementGuardrailDecode(t, rec.Body.String()); len(out["audit"].([]any)) != 1 {
		t.Fatalf("audit limit=1 returned %#v", out["audit"])
	}
	rec = e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?since="+e.clockNow().Add(time.Second).Format(time.RFC3339), roleExtension, "sched-ext", "")
	if out := placementGuardrailDecode(t, rec.Body.String()); len(out["audit"].([]any)) != 0 {
		t.Fatalf("future audit since returned %#v", out["audit"])
	}
}

func TestPlacementMachineVerdictExpiryAndLeaseExpiryFailOpen(t *testing.T) {
	for _, tc := range []struct {
		name       string
		verdictTTL time.Duration
		advance    time.Duration
		refresh    bool
	}{
		{"verdict-expiry", 30 * time.Second, 31 * time.Second, true},
		{"lease-expiry", 2 * time.Minute, placementLeaseTTL, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPlacementTestEnv(t)
			_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
			if rec := placementGuardrailPutVerdict(t, e, "blocked", "temporary hold", e.clockNow().Add(tc.verdictTTL)); rec.Code != http.StatusOK {
				t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
			}
			e.advance(tc.advance)
			if tc.refresh {
				_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
			}
			if _, err := e.s.toolTaskPlan(context.Background(), "conv_pub", placementGuardrailPlanArgs(t, "Fail open task", "linux-idle", false, "")); err != nil {
				t.Fatalf("expired guard refused task: %v", err)
			}
			waitFor(t, "fail-open task starts", func() bool { return len(taskStartMachines(e.f.Hub.(*fakeHub))) == 1 && e.s.taskStarting.Load() == 0 })
		})
	}
}

func TestPlacementMachineVerdictThrottledAssignWarning(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	planID, todoID := placementGuardrailPendingTask(t, e, "Throttled assignment")
	if rec := placementGuardrailPutVerdict(t, e, "throttled", "use sparingly", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT throttled = %d %s", rec.Code, rec.Body.String())
	}

	rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
		`{"machine":"linux-idle","reason":"selected by score","version":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("throttled assign = %d %s", rec.Code, rec.Body.String())
	}
	out := placementGuardrailDecode(t, rec.Body.String())
	warnings, ok := out["warnings"].([]any)
	if !ok || len(warnings) != 1 || warnings[0] != "machine_throttled_by_scheduler: use sparingly" {
		t.Fatalf("throttled warnings = %#v", out["warnings"])
	}
	waitFor(t, "throttled task starts", func() bool { return len(taskStartMachines(e.f.Hub.(*fakeHub))) == 1 && e.s.taskStarting.Load() == 0 })
	p, err := e.s.loadPlan(context.Background(), planID)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Tasks[0].Machine; got != "linux-idle" {
		t.Fatalf("throttled assignment moved to %q", got)
	}
}

func TestTaskPlanExplicitMachineThrottledReturnsWarning(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	if rec := placementGuardrailPutVerdict(t, e, "throttled", "use sparingly", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT throttled = %d %s", rec.Code, rec.Body.String())
	}
	res, err := e.s.toolTaskPlan(context.Background(), "conv_pub", placementGuardrailPlanArgs(t, "Throttled explicit task", "linux-idle", false, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res, `"warnings":["machine_throttled_by_scheduler: use sparingly"]`) {
		t.Fatalf("task_plan throttled response lacks warning: %q", res)
	}
	waitFor(t, "throttled explicit task starts", func() bool { return len(taskStartMachines(e.f.Hub.(*fakeHub))) == 1 && e.s.taskStarting.Load() == 0 })
}

func TestPlacementAssignBlockedReturns422AndForceStartsOnce(t *testing.T) {
	e := newPlacementTestEnv(t)
	_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
	planID, todoID := placementGuardrailPendingTask(t, e, "Blocked assignment")
	if rec := placementGuardrailPutVerdict(t, e, "blocked", "maintenance window", e.clockNow().Add(time.Minute)); rec.Code != http.StatusOK {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body.String())
	}

	rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
		`{"machine":"linux-idle","reason":"selected by score","version":1}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("blocked assign = %d %s, want 422", rec.Code, rec.Body.String())
	}
	out := placementGuardrailDecode(t, rec.Body.String())
	if out["code"] != "machine_blocked_by_scheduler" || out["reason"] != "maintenance window" {
		t.Fatalf("blocked assign body = %#v", out)
	}
	if starts := taskStartMachines(e.f.Hub.(*fakeHub)); len(starts) != 0 {
		t.Fatalf("blocked assignment started sessions: %v", starts)
	}
	p, err := e.s.loadPlan(context.Background(), planID)
	if err != nil {
		t.Fatal(err)
	}
	if task := p.Tasks[0]; task.Queue == nil || task.Queue.Key != pendingPlacementQueueKey || task.Machine != "" {
		t.Fatalf("blocked assignment changed pending task: %+v", task)
	}

	rec = e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
		`{"machine":"linux-idle","reason":"selected by score","version":1,"force_machine":true}`)
	if rec.Code != http.StatusUnprocessableEntity || placementGuardrailDecode(t, rec.Body.String())["code"] != "machine_blocked_by_scheduler" {
		t.Fatalf("force without reason bypassed blocked verdict: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
		fmt.Sprintf(`{"machine":"linux-idle","reason":"selected by score","version":1,"force_machine":true,"force_reason":%q}`, strings.Repeat("x", 201)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("overlong force_reason = %d %s, want 400", rec.Code, rec.Body.String())
	}

	rec = e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
		`{"machine":"linux-idle","reason":"selected by score","version":1,"force_machine":true,"force_reason":"approved recovery check"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("forced assign = %d %s", rec.Code, rec.Body.String())
	}
	waitFor(t, "forced assignment starts", func() bool { return len(taskStartMachines(e.f.Hub.(*fakeHub))) == 1 && e.s.taskStarting.Load() == 0 })
	if starts := taskStartMachines(e.f.Hub.(*fakeHub)); len(starts) != 1 || starts[0] != "linux-idle" {
		t.Fatalf("forced assignment starts = %v", starts)
	}
	auditRec := e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?limit=200", roleFull, "", "")
	auditID := ""
	for _, raw := range placementGuardrailDecode(t, auditRec.Body.String())["audit"].([]any) {
		entry := raw.(map[string]any)
		if entry["action"] == "forced" && entry["force_reason"] == "approved recovery check" {
			auditID = entry["id"].(string)
		}
	}
	if auditID == "" {
		t.Fatalf("forced audit not returned: %s", auditRec.Body.String())
	}
	rawAudit, ok := e.store.Raw("placement." + auditID)
	if !ok {
		t.Fatal("forced assignment audit event was not persisted")
	}
	var persisted placement
	if err := json.Unmarshal(rawAudit, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.SchedulerAction != "forced" || persisted.SchedulerForceReason != "approved recovery check" || persisted.SchedulerReason != "maintenance window" {
		t.Fatalf("persisted forced audit = %+v", persisted)
	}
}

func TestPlacementAssignNodeRPCTimeoutLeavesTaskImmediatelyReassignable(t *testing.T) {
	if placementAssignRPCBudgetDefault != 8*time.Second {
		t.Fatalf("default assign RPC budget = %s, want 8s", placementAssignRPCBudgetDefault)
	}
	synctest.Test(t, func(t *testing.T) {
		e := newPlacementTestEnv(t)
		e.s.placementSched.assignRPCBudget = time.Second
		_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")
		planID, todoID := placementGuardrailPendingTask(t, e, "Hung node assignment")
		e.s.models().HealthState().Recs = map[string]*models.LauncherHealth{}
		e.s.models().RecordHealth(context.Background(), "linux-idle", "codex", models.HealthResult{Err: "previous failure", Source: models.HealthSourceCheck})
		e.f.mu.Lock()
		e.f.Hub.(*fakeHub).checkWait = func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}
		e.f.mu.Unlock()

		startedAt := time.Now()
		rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
			`{"machine":"linux-idle","reason":"selected by score","version":1}`)
		elapsed := time.Since(startedAt)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("hung node assign = %d %s, want 503", rec.Code, rec.Body.String())
		}
		out := placementGuardrailDecode(t, rec.Body.String())
		if out["code"] != "node_rpc_timeout" || out["retry_after_ms"].(float64) <= 0 {
			t.Fatalf("timeout response = %#v", out)
		}
		if elapsed < time.Second || elapsed >= 8*time.Second {
			t.Fatalf("timeout returned after %s, want injected 1s budget and under 8s", elapsed)
		}
		if starts := taskStartMachines(e.f.Hub.(*fakeHub)); len(starts) != 0 {
			t.Fatalf("timed-out assignment started sessions: %v", starts)
		}
		p, err := e.s.loadPlan(context.Background(), planID)
		if err != nil {
			t.Fatal(err)
		}
		if task := p.Tasks[0]; task.Queue == nil || task.Queue.Key != pendingPlacementQueueKey || task.Machine != "" || task.Queue.Placement.Version != 1 {
			t.Fatalf("timed-out assignment changed pending task: %+v", task)
		}

		e.f.mu.Lock()
		e.f.Hub.(*fakeHub).checkWait = nil
		e.f.mu.Unlock()
		synctest.Wait()
		rec = e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext",
			`{"machine":"linux-heavy","reason":"healthy alternative","version":1}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("healthy reassignment = %d %s, want 200 without conflict", rec.Code, rec.Body.String())
		}
		synctest.Wait()
		starts := taskStartMachines(e.f.Hub.(*fakeHub))
		if len(starts) != 1 || starts[0] != "linux-heavy" {
			t.Fatalf("starts after timeout and reassignment = %v, want only linux-heavy", starts)
		}
	})
}
