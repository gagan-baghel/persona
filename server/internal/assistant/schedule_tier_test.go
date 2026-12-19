//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

func putTask(t *testing.T, s *Service, id string, body map[string]any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	r := request(s, http.MethodPut, "/api/v1/assistant/tasks/"+id, string(raw))
	return r.Code, r.Body.String()
}

func listedTask(t *testing.T, s *Service, id string) map[string]any {
	t.Helper()
	r := request(s, http.MethodGet, "/api/v1/assistant/tasks", "")
	var out struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &out) != nil {
		t.Fatalf("list: %d %s", r.Code, r.Body)
	}
	for _, task := range out.Tasks {
		if task["id"] == id {
			return task
		}
	}
	t.Fatalf("task %s not listed: %s", id, r.Body)
	return nil
}

func sentModel(t *testing.T, f *fakeHub) [3]any {
	t.Helper()
	got := f.lastSend(t)
	return [3]any{got["launcher"], got["model"], got["effort"]}
}

// A task on a tier runs on what that tier is in the profile in use at each run: switching profiles moves the same
// task, with nothing of it edited (#20809).
func TestRoutineTierFollowsTheProfileInUse(t *testing.T) {
	s, f := routineTierFixture(t)
	setTasks(s, schedule.Task{ID: "report", Title: "Report", Prompt: "Give the report", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true})
	if code, body := putTask(t, s, "report", map[string]any{"tier": " core "}); code != http.StatusOK {
		t.Fatalf("tier refused: %d %s", code, body)
	}
	if task, _ := taskByID(s, "report"); task.Tier != "core" {
		t.Fatalf("stored tier %q", task.Tier)
	}
	listed := listedTask(t, s, "report")
	ex, _ := listed["execution"].(map[string]any)
	if listed["tier"] != "core" || listed["launcher"] != nil || ex["launcher"] != "alpha" || ex["model"] != "m-fast" || ex["effort"] != "medium" {
		t.Fatalf("listed: %v", listed)
	}

	if _, err := runNow(t, s, "report"); err != nil {
		t.Fatal(err)
	}
	if got := sentModel(t, f); got != [3]any{"alpha", "m-fast", "medium"} {
		t.Fatalf("economy run: %v", got)
	}

	putTierProfiles(t, s, "performance",
		map[string]models.ModelTier{"core": {Launcher: "alpha", Model: "m-fast", Effort: "medium"}},
		map[string]models.ModelTier{"core": {Launcher: "beta", Model: "m-deep", Effort: "high"}, "deep": {Launcher: "beta", Effort: "xhigh"}})
	if _, err := runNow(t, s, "report"); err != nil {
		t.Fatal(err)
	}
	if got := sentModel(t, f); got != [3]any{"beta", "m-deep", "high"} {
		t.Fatalf("performance run: %v", got)
	}
	if task, _ := taskByID(s, "report"); task.Tier != "core" || modelRecordOf(t, s, "task.report").Binding != (ModelBinding{}) {
		t.Fatalf("the switch edited the task: %+v", task)
	}
}

// A new task takes a tier on POST as an edit does on PUT.
func TestRoutineTierOnCreate(t *testing.T) {
	s, _ := routineTierFixture(t)
	post := func(tier string) (int, string) {
		raw, _ := json.Marshal(map[string]any{"title": "Report", "prompt": "Give the report", "repeat": "interval", "every_minutes": 30, "enabled": true, "tier": tier})
		r := request(s, http.MethodPost, "/api/v1/assistant/tasks", string(raw))
		return r.Code, r.Body.String()
	}
	if code, body := post("kimi"); code != http.StatusBadRequest || !strings.Contains(body, "core") {
		t.Fatalf("unknown tier: %d %s", code, body)
	}
	code, body := post("core")
	var out struct {
		Task schedule.Task `json:"task"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil || out.Task.Tier != "core" || out.Task.Execution == nil || out.Task.Execution.Launcher != "alpha" {
		t.Fatalf("create: %d %s", code, body)
	}
	if stored, _ := taskByID(s, out.Task.ID); stored.Tier != "core" {
		t.Fatalf("stored: %+v", stored)
	}
}

// A tier the profile does not have is refused when it is saved, and fails the run when a switch took it away, both
// naming the tiers the profile has; nothing is started on another model in its place.
func TestRoutineTierNotInProfile(t *testing.T) {
	s, f := routineTierFixture(t)
	setTasks(s, schedule.Task{ID: "report", Title: "Report", Prompt: "Give the report", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true})
	code, body := putTask(t, s, "report", map[string]any{"tier": "kimi"})
	if code != http.StatusBadRequest || !strings.Contains(body, "kimi") || !strings.Contains(body, "core") {
		t.Fatalf("unknown tier: %d %s", code, body)
	}
	if task, _ := taskByID(s, "report"); task.Tier != "" {
		t.Fatalf("refused tier saved: %q", task.Tier)
	}

	setTasks(s, schedule.Task{ID: "report", Title: "Report", Prompt: "Give the report", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true, Tier: "deep"})
	_, err := runNow(t, s, "report")
	if err == nil || !strings.Contains(err.Error(), "no tier deep") || !strings.Contains(err.Error(), "core") {
		t.Fatalf("run on a tier the profile lacks: %v", err)
	}
	runs := waitRuns(t, s, 1)
	if runs[len(runs)-1].Status != schedule.RunFailed || f.sent() != 0 {
		t.Fatalf("runs=%+v sends=%d", runs, f.sent())
	}
	if ex, _ := listedTask(t, s, "report")["execution_error"].(string); !strings.Contains(ex, "no tier deep") {
		t.Fatalf("list does not say why: %q", ex)
	}
}

// A tier and the task's own launcher / model / effort never both apply: a tier clears them, a body may not give both,
// and a launcher of its own replaces the tier.
func TestRoutineTierReplacesItsOwnModel(t *testing.T) {
	s, f := routineTierFixture(t)
	setTasks(s, schedule.Task{ID: "report", Title: "Report", Prompt: "Give the report", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true})
	if code, body := putTask(t, s, "report", map[string]any{"launcher": "beta", "model": "m-deep", "model_revision": 0}); code != http.StatusOK {
		t.Fatalf("own model: %d %s", code, body)
	}
	if code, body := putTask(t, s, "report", map[string]any{"tier": "core", "launcher": "beta"}); code != http.StatusBadRequest {
		t.Fatalf("tier with a launcher: %d %s", code, body)
	}
	if code, body := putTask(t, s, "report", map[string]any{"tier": "core"}); code != http.StatusOK {
		t.Fatalf("tier: %d %s", code, body)
	}
	record := modelRecordOf(t, s, "task.report")
	if task, _ := taskByID(s, "report"); task.Tier != "core" || record.Binding != (ModelBinding{}) {
		t.Fatalf("tier kept the own model: %+v %+v", task, record)
	}
	if _, err := runNow(t, s, "report"); err != nil {
		t.Fatal(err)
	}
	if got := sentModel(t, f); got != [3]any{"alpha", "m-fast", "medium"} {
		t.Fatalf("tier run: %v", got)
	}
	if code, body := putTask(t, s, "report", map[string]any{"launcher": "beta", "model_revision": record.Revision}); code != http.StatusOK {
		t.Fatalf("own launcher: %d %s", code, body)
	}
	if task, _ := taskByID(s, "report"); task.Tier != "" || modelRecordOf(t, s, "task.report").Binding.Provider != "launcher.beta" {
		t.Fatalf("own launcher did not replace the tier: %+v", task)
	}
}

// A task without a tier runs exactly as before: Main chat's launcher, model and effort, or its own.
func TestRoutineWithoutTierUnchanged(t *testing.T) {
	s, f := routineTierFixture(t)
	setTasks(s, schedule.Task{ID: "report", Title: "Report", Prompt: "Give the report", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true})
	if _, ok := listedTask(t, s, "report")["tier"]; ok {
		t.Fatal("a task without a tier lists one")
	}
	if _, err := runNow(t, s, "report"); err != nil {
		t.Fatal(err)
	}
	if got := sentModel(t, f); got != [3]any{"alpha", "m-fast", "low"} {
		t.Fatalf("Main chat run: %v", got)
	}
	if code, body := putTask(t, s, "report", map[string]any{"launcher": "beta", "effort": "max", "model_revision": 0}); code != http.StatusOK {
		t.Fatalf("own model: %d %s", code, body)
	}
	if _, err := runNow(t, s, "report"); err != nil {
		t.Fatal(err)
	}
	if got := sentModel(t, f); got != [3]any{"beta", nil, "max"} {
		t.Fatalf("own model run: %v", got)
	}
}

// schedule_routine takes a tier as the task body does.
func TestScheduleRoutineToolTakesTier(t *testing.T) {
	s, _ := routineTierFixture(t)
	ctx := context.Background()
	attestScheduleOwner(t, s, "server", "main")
	tool := func(args string) error {
		var m map[string]any
		if err := json.Unmarshal([]byte(args), &m); err == nil {
			m["user_requested"] = true
			b, _ := json.Marshal(m)
			args = string(b)
		}
		_, err := s.runTool(ctx, "server", "main", "schedule_routine", json.RawMessage(args))
		return err
	}
	if err := tool(`{"title":"巡检","prompt":"看看","time":"09:00","tier":"core"}`); err != nil {
		t.Fatal(err)
	}
	var rt schedule.Task
	for _, task := range s.schedule().TasksView(ctx, nil) {
		if task.Title == "巡检" {
			rt = task
		}
	}
	if rt.Tier != "core" || modelRecordOf(t, s, "task."+rt.ID).Binding != (ModelBinding{}) {
		t.Fatalf("routine: %+v", rt)
	}
	if rt.Execution == nil || rt.Execution.Launcher != "alpha" || rt.Execution.Effort != "medium" {
		t.Fatalf("routine resolves to %+v", rt.Execution)
	}
	if err := tool(`{"id":"` + rt.ID + `","tier":"core","model":"m-deep"}`); err == nil {
		t.Fatal("tier with a model accepted")
	}
	if err := tool(`{"title":"坏的","prompt":"看看","time":"10:00","tier":"kimi"}`); err == nil || !strings.Contains(err.Error(), "core") {
		t.Fatalf("unknown tier: %v", err)
	}
	for _, task := range s.schedule().TasksView(ctx, nil) {
		if task.Title == "坏的" {
			t.Fatal("a routine on an unknown tier was left behind")
		}
	}
	if err := tool(`{"id":"` + rt.ID + `","launcher":"beta"}`); err != nil {
		t.Fatal(err)
	}
	if got, _ := taskByID(s, rt.ID); got.Tier != "" || modelRecordOf(t, s, "task."+rt.ID).Binding.Provider != "launcher.beta" {
		t.Fatalf("own launcher did not replace the tier: %+v", got)
	}
}

func TestScheduleTierRequiresAssistantLauncher(t *testing.T) {
	s, f := routineTierFixture(t)
	f.launcherList = append(f.launcherList,
		proto.Launcher{Name: "pi", Agent: "pi", Source: "zshrc"},
		proto.Launcher{Name: "editor", Agent: "cursor", Source: "zshrc"},
		proto.Launcher{Name: "traex", Agent: "traex", Source: "zshrc", Assistant: true})
	putTierProfiles(t, s, "economy", map[string]models.ModelTier{
		"terminal": {Launcher: "pi", Candidates: []models.TierCandidate{{Launcher: "pi"}, {Launcher: "editor"}, {Launcher: proto.ExternalLauncherName("fixture", "target")}}},
		"mixed":    {Launcher: "pi", CandidatePolicy: "ordered", Candidates: []models.TierCandidate{{Launcher: "pi"}, {Launcher: "traex", Model: "m-fast", Effort: "high"}}},
	}, nil)
	ctx := t.Context()
	setTasks(s, schedule.Task{ID: "report", Title: "Report", Prompt: "Review changes", Enabled: true, Repeat: schedule.RepeatInterval, EveryMinutes: 30})
	for _, tool := range []string{"schedule_routine", "schedule_followup"} {
		raw := json.RawMessage(`{"at":"30m","time":"09:00","title":"Check","prompt":"Review changes","new_conversation":true,"tier":"terminal"}`)
		if _, err := s.runTool(ctx, "server", "main", tool, raw); err == nil || !strings.Contains(err.Error(), "terminal") || !strings.Contains(err.Error(), "pi") {
			t.Errorf("%s accepted or obscured an incompatible tier: %v", tool, err)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
		path := "/api/v1/assistant/tasks"
		if method != http.MethodPost {
			path += "/report"
		}
		r := request(s, method, path, `{"title":"Check","prompt":"Review changes","repeat":"interval","every_minutes":30,"tier":"terminal"}`)
		if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "terminal") {
			t.Errorf("%s refusal: %d %s", method, r.Code, r.Body.String())
		}
	}
	if tasks := s.schedule().TasksView(ctx, nil); len(tasks) != 1 || tasks[0].Title != "Report" || tasks[0].Tier != "" {
		t.Errorf("refusals changed the schedule: %+v", tasks)
	}
	b, err := s.schedule().TaskTierBinding(ctx, "mixed", "server")
	if err != nil || b.Provider != "launcher.traex" || b.Effort != "high" {
		t.Fatalf("mixed tier: %+v, %v", b, err)
	}
	if _, err := s.runTool(ctx, "server", "main", "schedule_followup", json.RawMessage(`{"at":"30m","title":"Follow up","prompt":"Review changes later","new_conversation":true,"tier":"mixed"}`)); err != nil {
		t.Fatal(err)
	}
	for _, task := range s.schedule().TasksView(ctx, nil) {
		if task.Title == "Follow up" && task.Tier == "mixed" && task.Execution != nil && task.Execution.Launcher == "traex" {
			if code, body := putTask(t, s, task.ID, map[string]any{"permission_mode": "plan"}); code != http.StatusOK {
				t.Fatalf("set the task permission mode: %d %s", code, body)
			}
			if _, err := runNow(t, s, task.ID); err != nil {
				t.Fatal(err)
			}
			send := f.lastSend(t)
			for k, want := range map[string]any{"launcher": "traex", "model": "m-fast", "effort": "high", "permission_mode": "plan", "origin": OriginTask, "origin_known": true} {
				if send[k] != want {
					t.Errorf("scheduled assistant.send %s = %v, want %v", k, send[k], want)
				}
			}
			return
		}
	}
	t.Fatal("follow-up did not keep and resolve its tier")
}

func TestFollowupReschedulesWithTier(t *testing.T) {
	s, _ := routineTierFixture(t)
	ctx := t.Context()
	task := schedule.Task{ID: "follow", Title: "Review", Prompt: "Review changes", Repeat: schedule.RepeatOnce, MachineID: "server"}
	setTasks(s, task)
	sc := s.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{RefID: task.ID, SessionID: "previous", Status: schedule.RunOK})
	sc.Mu.Unlock()
	update := func(tier string) error {
		raw, _ := json.Marshal(map[string]string{"at": "30m", "title": task.Title, "prompt": task.Prompt, "tier": tier})
		_, err := s.runTool(ctx, "server", "previous", "schedule_followup", raw)
		return err
	}
	if err := update("missing"); err == nil {
		t.Fatal("rescheduled onto a missing tier")
	}
	if got, _ := taskByID(s, task.ID); got.Enabled || got.Tier != "" {
		t.Fatalf("refused reschedule changed the task: %+v", got)
	}
	for _, tier := range []string{"core", ""} {
		if _, err := withConsentApproved(t, s, func() (string, error) {
			raw, _ := json.Marshal(map[string]string{"at": "30m", "title": task.Title, "prompt": task.Prompt, "tier": tier})
			return s.runTool(ctx, "server", "previous", "schedule_followup", raw)
		}); err != nil {
			t.Fatal(err)
		}
		if got, _ := taskByID(s, task.ID); got.Tier != tier || !got.Enabled {
			t.Fatalf("rescheduled follow-up: %+v", got)
		}
	}
}
