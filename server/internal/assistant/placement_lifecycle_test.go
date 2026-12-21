//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

func newPlacementLifecycleEnv(t *testing.T) *placementTestEnv {
	t.Helper()
	e := newPlacementTestEnv(t)
	e.s.models().HealthState().Loaded = true
	e.s.models().HealthState().Recs = map[string]*models.LauncherHealth{}
	return e
}

func TestAgentStartTodoAssociation(t *testing.T) {
	e := newPlacementLifecycleEnv(t)
	ctx := context.Background()
	todo, err := e.s.createTodo(ctx, "Existing task", "keep its ledger", "conv_pub", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.superviseTodo(ctx, todo.ID, "conv_pub", []string{"original acceptance"}, 45); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{
		"machine": "linux-idle", "cwd": "/home/linux/repo", "prompt": "Start another worker on it", "launcher": "codex", "todo_id": todo.ID,
	})
	if _, err := e.s.runTool(ctx, "hub-1", "conv_pub", "agent_start", raw); err != nil {
		t.Fatalf("agent_start(todo_id): %v", err)
	}
	current, ok := e.s.todoNow(todo.ID)
	if !ok || len(current.Agents) != 1 || current.Agents[0].SessionID != "s1" {
		t.Fatalf("existing todo agents = %+v", current.Agents)
	}
	if current.Supervision == nil || current.Supervision.Supervisor != "conv_pub" || len(current.Supervision.DoneWhen) != 1 ||
		current.Supervision.DoneWhen[0] != "original acceptance" || current.Supervision.ExpectMinutes != 45 {
		t.Fatalf("existing supervision was replaced: %+v", current.Supervision)
	}
	if len(e.s.todos.todos) != 1 {
		t.Fatalf("agent_start created a second todo: %d", len(e.s.todos.todos))
	}
	second, _ := e.s.createTodo(ctx, "Second task", "", "conv_pub", "")
	if _, err := e.s.resolveAgentStartTodo(ctx, "conv_pub", "", "work on "+todo.ID+" and "+second.ID); err == nil ||
		!strings.Contains(err.Error(), "pass todo_id explicitly") {
		t.Fatalf("multiple prompt IDs err = %v", err)
	}
	resolved, err := e.s.resolveAgentStartTodo(ctx, "conv_pub", "", "see todo_unknown000000")
	if err != nil || resolved.ID != "" {
		t.Fatalf("unknown prompt ID must not bind: %+v %v", resolved, err)
	}
}

func TestPlacementLifecycleConfirmedStart(t *testing.T) {
	t.Run("agent_start confirms chosen only with session_id", func(t *testing.T) {
		e := newPlacementTestEnv(t)
		ctx := context.Background()

		out, err := e.s.runTool(ctx, "hub-1", "conv_pub", "agent_start", json.RawMessage(`{
			"machine":"linux-idle",
			"cwd":"/home/linux/repo",
			"prompt":"Inspect repository status",
			"launcher":"codex"
		}`))
		if err != nil {
			t.Fatalf("toolAgentStart: %v", err)
		}
		if !strings.Contains(out, "s1") {
			t.Fatalf("toolAgentStart output = %q, want session id s1", out)
		}

		entries := storedPlacements(t, e.store.memStore)
		if len(entries) != 1 {
			t.Fatalf("stored placements = %d, want 1", len(entries))
		}
		got := entries[0]
		if got.dec.Status != placementStatusChosen || got.dec.Choice != "linux-idle" || got.dec.Target != "linux-idle" || got.dec.SessionID != "s1" || got.dec.Error != "" {
			t.Fatalf("placement decision = %+v, want chosen on linux-idle with session s1", got.dec)
		}
		if got.row.Machine != "linux-idle" || got.row.SessionID != "s1" {
			t.Fatalf("placement row = %+v, want machine=linux-idle session_id=s1", got.row)
		}
	})

	t.Run("task_plan confirms chosen after session starts", func(t *testing.T) {
		e := newPlacementTestEnv(t)
		ctx := context.Background()

		res, err := e.s.toolTaskPlan(ctx, "conv_pub", json.RawMessage(`{
			"tasks":[{
				"title":"Inspect workspace",
				"prompt":"Check repository layout",
				"machine":"linux-idle",
				"cwd":"~/repo",
				"role":"worker",
				"readonly":true,
				"goal":"Confirm files",
				"user_requested":true,
				"why":"Target machine requested"
			}]
		}`))
		if err != nil {
			t.Fatalf("toolTaskPlan: %v", err)
		}
		planID := extractPlanID(t, res)
		waitFor(t, "plan task confirmed placement", func() bool {
			p, err := e.s.loadPlan(ctx, planID)
			return err == nil && len(p.Tasks) == 1 && p.Tasks[0].Placement != nil && p.Tasks[0].Placement.Status == placementStatusChosen
		})

		p, err := e.s.loadPlan(ctx, planID)
		if err != nil {
			t.Fatal(err)
		}
		pt := p.Tasks[0]
		if pt.Placement == nil || pt.Placement.Status != placementStatusChosen || pt.Placement.Choice != "linux-idle" || pt.Placement.SessionID == "" {
			t.Fatalf("task placement = %+v, want chosen with non-empty session_id", pt.Placement)
		}
		entries := storedPlacementsForTask(t, e.store.memStore, pt.TodoID)
		if len(entries) == 0 {
			t.Fatalf("no persisted placement rows for todo %s", pt.TodoID)
		}
		last := entries[len(entries)-1]
		if last.dec.Status != placementStatusChosen || last.dec.Choice != "linux-idle" || last.dec.SessionID != pt.Placement.SessionID {
			t.Fatalf("persisted placement = %+v, want chosen matching task", last.dec)
		}
		if last.row.Machine != "linux-idle" || last.row.SessionID != pt.Placement.SessionID {
			t.Fatalf("persisted placement row = %+v, want machine=linux-idle session_id=%s", last.row, pt.Placement.SessionID)
		}
	})
}

func TestPlacementLifecyclePendingInFlight(t *testing.T) {
	t.Run("agent_start stays pending while session.start is in flight", func(t *testing.T) {
		e := newPlacementTestEnv(t)
		ctx := context.Background()

		var snapMu sync.Mutex
		var midFlight []storedPlacementEntry
		e.f.Hub.(*fakeHub).onStart = func(_ *fakeHub, _ map[string]any) {
			snapMu.Lock()
			midFlight = storedPlacements(t, e.store.memStore)
			snapMu.Unlock()
		}

		if _, err := e.s.runTool(ctx, "hub-1", "conv_pub", "agent_start", json.RawMessage(`{
			"machine":"linux-idle",
			"cwd":"/home/linux/repo",
			"prompt":"Inspect files",
			"launcher":"codex"
		}`)); err != nil {
			t.Fatalf("agent_start: %v", err)
		}

		snapMu.Lock()
		inFlight := midFlight
		snapMu.Unlock()
		if len(inFlight) != 1 {
			t.Fatalf("in-flight placements = %d, want 1", len(inFlight))
		}
		if got := inFlight[0]; got.dec.Status != placementStatusPending || got.dec.Target != "linux-idle" || got.dec.Choice != "" || got.dec.SessionID != "" || got.row.Machine != "" || got.row.SessionID != "" {
			t.Fatalf("in-flight placement = dec:%+v row:%+v, want pending targeting linux-idle with empty choice/session/machine", got.dec, got.row)
		}

		after := storedPlacements(t, e.store.memStore)
		if len(after) != 1 || after[0].dec.ID != inFlight[0].dec.ID {
			t.Fatalf("after placements = %+v, want same placement id %s updated", after, inFlight[0].dec.ID)
		}
		if got := after[0]; got.dec.Status != placementStatusChosen || got.dec.Choice != "linux-idle" || got.dec.SessionID == "" || got.row.Machine != "linux-idle" {
			t.Fatalf("confirmed placement = dec:%+v row:%+v, want chosen on linux-idle with session_id", got.dec, got.row)
		}
	})

	t.Run("assign endpoint reports pending before session confirmation", func(t *testing.T) {
		e := newPlacementTestEnv(t)
		ctx := context.Background()
		_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")

		res, err := e.s.toolTaskPlan(ctx, "conv_pub", json.RawMessage(`{
			"tasks":[{
				"title":"Auto-placed task",
				"prompt":"Run checks",
				"cwd":"~/repo",
				"launcher":"codex",
				"role":"worker",
				"readonly":true,
				"user_requested":true,
				"goal":"Verify checks",
				"why":"Pick an idle machine"
			}]
		}`))
		if err != nil {
			t.Fatalf("toolTaskPlan: %v", err)
		}
		planID := extractPlanID(t, res)
		p, err := e.s.loadPlan(ctx, planID)
		if err != nil {
			t.Fatal(err)
		}
		todoID := p.Tasks[0].TodoID
		if p.Tasks[0].Placement == nil || p.Tasks[0].Placement.Status != placementStatusPending || p.Tasks[0].Placement.Choice != "" {
			t.Fatalf("queued placement = %+v, want pending with empty choice", p.Tasks[0].Placement)
		}

		var snapMu sync.Mutex
		var midFlight []storedPlacementEntry
		e.f.Hub.(*fakeHub).onStart = func(_ *fakeHub, _ map[string]any) {
			snapMu.Lock()
			midFlight = storedPlacementsForTask(t, e.store.memStore, todoID)
			snapMu.Unlock()
		}

		rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext", `{"machine":"linux-idle","reason":"idle node","version":1}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("assign = %d %s, want 200", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["placement_status"] != placementStatusPending {
			t.Fatalf("assign response placement_status = %v, want %q", body["placement_status"], placementStatusPending)
		}

		waitFor(t, "assigned task starts and confirms", func() bool {
			pl, err := e.s.loadPlan(ctx, planID)
			return err == nil && pl.Tasks[0].Placement != nil && pl.Tasks[0].Placement.Status == placementStatusChosen
		})

		snapMu.Lock()
		inFlight := midFlight
		snapMu.Unlock()
		if len(inFlight) == 0 {
			t.Fatal("expected in-flight placement snapshot during session.start")
		}
		lastInFlight := inFlight[len(inFlight)-1]
		if lastInFlight.dec.Status != placementStatusPending || lastInFlight.dec.Target != "linux-idle" || lastInFlight.dec.Choice != "" || lastInFlight.dec.SessionID != "" || lastInFlight.row.Machine != "" {
			t.Fatalf("in-flight assigned placement = dec:%+v row:%+v, want pending with empty choice/session/machine", lastInFlight.dec, lastInFlight.row)
		}
	})
}

func TestPlacementLifecycleFailedStart(t *testing.T) {
	t.Run("agent_start RPC error records failed without choice", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()
		e.f.Hub.(*fakeHub).failStart = errors.New("engine unavailable")

		_, err := e.s.runTool(ctx, "hub-1", "conv_pub", "agent_start", json.RawMessage(`{
			"machine":"linux-idle",
			"cwd":"/home/linux/repo",
			"prompt":"Inspect repo",
			"launcher":"codex"
		}`))
		if err == nil {
			t.Fatal("expected agent_start error, got nil")
		}

		entries := storedPlacements(t, e.store.memStore)
		if len(entries) != 1 {
			t.Fatalf("stored placements = %d, want 1", len(entries))
		}
		got := entries[0]
		if got.dec.Status != placementStatusFailed || got.dec.Target != "linux-idle" || got.dec.Choice != "" || got.dec.SessionID != "" || !strings.Contains(got.dec.Error, "engine unavailable") {
			t.Fatalf("failed placement decision = %+v, want failed targeting linux-idle with error and empty choice/session", got.dec)
		}
		if got.row.Machine != "" || got.row.SessionID != "" {
			t.Fatalf("failed placement row = %+v, want empty machine and session_id", got.row)
		}
	})

	t.Run("agent_start reply start_error records failed without choice", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()
		e.f.Hub.(*fakeHub).startFailed = "launcher exited immediately"

		_, _ = e.s.runTool(ctx, "hub-1", "conv_pub", "agent_start", json.RawMessage(`{
			"machine":"linux-idle",
			"cwd":"/home/linux/repo",
			"prompt":"Inspect repo",
			"launcher":"codex"
		}`))

		entries := storedPlacements(t, e.store.memStore)
		if len(entries) != 1 {
			t.Fatalf("stored placements = %d, want 1", len(entries))
		}
		got := entries[0]
		if got.dec.Status != placementStatusFailed || got.dec.Choice != "" || got.dec.SessionID != "" || !strings.Contains(got.dec.Error, "launcher exited immediately") {
			t.Fatalf("start_error placement = %+v, want failed with error and empty choice/session", got.dec)
		}
		if got.row.Machine != "" || got.row.SessionID != "" {
			t.Fatalf("start_error row = %+v, want empty machine and session_id", got.row)
		}
	})

	t.Run("assigned auto-placed task failing start records failed", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()
		e.f.Hub.(*fakeHub).failStart = errors.New("start refused")
		_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")

		res, err := e.s.toolTaskPlan(ctx, "conv_pub", json.RawMessage(`{
			"tasks":[{
				"title":"Failing task",
				"prompt":"Run checks",
				"cwd":"~/repo",
				"launcher":"codex",
				"role":"worker",
				"readonly":true,
				"user_requested":true,
				"goal":"Verify checks",
				"why":"Pick an idle machine"
			}]
		}`))
		if err != nil {
			t.Fatalf("toolTaskPlan: %v", err)
		}
		planID := extractPlanID(t, res)
		p, err := e.s.loadPlan(ctx, planID)
		if err != nil {
			t.Fatal(err)
		}
		todoID := p.Tasks[0].TodoID

		rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext", `{"machine":"linux-idle","reason":"idle node","version":1}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("assign = %d %s, want 200", rec.Code, rec.Body.String())
		}

		waitFor(t, "failed task placement persisted", func() bool {
			pl, err := e.s.loadPlan(ctx, planID)
			return err == nil && pl.Tasks[0].Placement != nil && pl.Tasks[0].Placement.Status == placementStatusFailed
		})

		p, err = e.s.loadPlan(ctx, planID)
		if err != nil {
			t.Fatal(err)
		}
		pt := p.Tasks[0]
		if pt.Placement.Choice != "" || pt.Placement.SessionID != "" || pt.Placement.Target != "linux-idle" || pt.Placement.Error == "" {
			t.Fatalf("plan task failed placement = %+v, want failed targeting linux-idle with error and empty choice/session", pt.Placement)
		}
		entries := storedPlacementsForTask(t, e.store.memStore, todoID)
		if len(entries) == 0 {
			t.Fatalf("expected persisted placement rows for %s", todoID)
		}
		last := entries[len(entries)-1]
		if last.dec.Status != placementStatusFailed || last.dec.Choice != "" || last.dec.SessionID != "" || last.row.Machine != "" || last.row.SessionID != "" {
			t.Fatalf("persisted failed placement = dec:%+v row:%+v, want failed with empty choice/session/machine", last.dec, last.row)
		}
	})
}

func TestPlacementLifecycleRetryAndReroute(t *testing.T) {
	t.Run("retry on another machine turns failed placement into confirmed chosen", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()
		e.f.Hub.(*fakeHub).failStart = errors.New("start refused on linux-heavy")
		_ = e.doReq(http.MethodGet, "/api/v1/assistant/placement/pending", roleExtension, "sched-ext", "")

		res, err := e.s.toolTaskPlan(ctx, "conv_pub", json.RawMessage(`{
			"tasks":[{
				"title":"Retryable task",
				"prompt":"Run verification",
				"machine_policy":"flexible",
				"cwd":"~/repo",
				"launcher":"codex",
				"role":"worker",
				"readonly":true,
				"user_requested":true,
				"goal":"Verify task",
				"why":"Auto place on Linux"
			}]
		}`))
		if err != nil {
			t.Fatalf("toolTaskPlan: %v", err)
		}
		planID := extractPlanID(t, res)
		p, err := e.s.loadPlan(ctx, planID)
		if err != nil {
			t.Fatal(err)
		}
		todoID := p.Tasks[0].TodoID

		rec := e.doReq(http.MethodPost, "/api/v1/assistant/placement/"+todoID+"/assign", roleExtension, "sched-ext", `{"machine":"linux-heavy","reason":"first try","version":1}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("first assign = %d %s, want 200", rec.Code, rec.Body.String())
		}
		waitFor(t, "first attempt fails", func() bool {
			pl, err := e.s.loadPlan(ctx, planID)
			return err == nil && pl.Tasks[0].Placement != nil && pl.Tasks[0].Placement.Status == placementStatusFailed
		})

		e.f.Hub.(*fakeHub).setFailStart(nil)
		e.s.models().RecordHealth(ctx, "linux-heavy", "codex", models.HealthResult{
			Err: "launcher missing in terminal", Source: models.HealthSourceStart, Kind: models.ErrKindNotInTerminal,
		})

		retryArgs, _ := json.Marshal(map[string]string{"todo_id": todoID, "reason": "switch to healthy machine"})
		if _, err := e.s.toolTaskRetry(ctx, "conv_pub", retryArgs); err != nil {
			t.Fatalf("toolTaskRetry: %v", err)
		}
		waitFor(t, "retry reroutes and confirms chosen", func() bool {
			pl, err := e.s.loadPlan(ctx, planID)
			return err == nil && pl.Tasks[0].Placement != nil && pl.Tasks[0].Placement.Status == placementStatusChosen
		})

		p, err = e.s.loadPlan(ctx, planID)
		if err != nil {
			t.Fatal(err)
		}
		pt := p.Tasks[0]
		if pt.Machine == "linux-heavy" || pt.Placement.Choice != pt.Machine || pt.Placement.Target != pt.Machine || pt.Placement.SessionID == "" || pt.Placement.Error != "" {
			t.Fatalf("final retry placement = machine:%q placement:%+v, want chosen on healthy fallback with session_id", pt.Machine, pt.Placement)
		}
		var sawFailed, sawChosen bool
		for _, entry := range storedPlacementsForTask(t, e.store.memStore, todoID) {
			if entry.dec.Choice == "linux-heavy" || entry.row.Machine == "linux-heavy" {
				t.Fatalf("failed machine linux-heavy was wrongly recorded as chosen: dec=%+v row=%+v", entry.dec, entry.row)
			}
			if entry.dec.Status == placementStatusFailed && entry.dec.Target == "linux-heavy" && entry.dec.Choice == "" && entry.row.Machine == "" {
				sawFailed = true
			}
			if entry.dec.Status == placementStatusChosen && entry.dec.Choice == pt.Machine && entry.dec.SessionID != "" && entry.row.Machine == pt.Machine {
				sawChosen = true
			}
		}
		if !sawFailed || !sawChosen {
			t.Fatalf("expected both failed row on linux-heavy (%v) and chosen row on %s (%v)", sawFailed, pt.Machine, sawChosen)
		}
	})

	t.Run("flexible task health detour confirms fallback machine only", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()
		e.s.models().RecordHealth(ctx, "linux-heavy", "codex", models.HealthResult{
			Err: "launcher missing in terminal", Source: models.HealthSourceStart, Kind: models.ErrKindNotInTerminal,
		})

		res, err := e.s.toolTaskPlan(ctx, "conv_pub", json.RawMessage(`{
			"tasks":[{
				"title":"Flexible reroute task",
				"prompt":"Check build",
				"machine":"linux-heavy",
				"machine_policy":"flexible",
				"cwd":"~/repo",
				"launcher":"codex",
				"role":"worker",
				"readonly":true,
				"user_requested":true,
				"goal":"Verify reroute",
				"why":"Any healthy machine works"
			}]
		}`))
		if err != nil {
			t.Fatalf("toolTaskPlan: %v", err)
		}
		planID := extractPlanID(t, res)
		waitFor(t, "rerouted task confirms chosen", func() bool {
			pl, err := e.s.loadPlan(ctx, planID)
			return err == nil && pl.Tasks[0].Placement != nil && pl.Tasks[0].Placement.Status == placementStatusChosen
		})

		p, err := e.s.loadPlan(ctx, planID)
		if err != nil {
			t.Fatal(err)
		}
		pt := p.Tasks[0]
		if pt.Machine == "linux-heavy" || pt.Placement.Choice != pt.Machine || pt.Placement.SessionID == "" {
			t.Fatalf("rerouted task = machine:%q placement:%+v, want chosen on fallback with session_id", pt.Machine, pt.Placement)
		}
		for _, entry := range storedPlacementsForTask(t, e.store.memStore, pt.TodoID) {
			if entry.dec.Choice == "linux-heavy" || entry.row.Machine == "linux-heavy" {
				t.Fatalf("unhealthy origin linux-heavy recorded as chosen: dec=%+v row=%+v", entry.dec, entry.row)
			}
		}
	})
}

func TestPlacementLifecycleReadersAndLegacyView(t *testing.T) {
	t.Run("planWithSpace normalizes legacy empty-session choice to pending", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()

		p := &TaskPlan{
			ID:           "plan_legacy",
			Conversation: "conv_pub",
			State:        planStarted,
			Tasks: []PlanTask{
				{
					Title:     "Legacy empty-session task",
					Placement: &placement{ID: "pl_legacy", Choice: "linux-idle", SessionID: ""},
				},
				{
					Title:     "Confirmed task",
					Placement: &placement{ID: "pl_ok", Choice: "linux-idle", SessionID: "s9"},
				},
			},
		}
		view := e.s.planWithSpace(ctx, p)
		gotLegacy := view.Tasks[0].Placement
		if gotLegacy.Status != placementStatusPending || gotLegacy.Target != "linux-idle" || gotLegacy.Choice != "" || gotLegacy.SessionID != "" {
			t.Fatalf("legacy view placement = %+v, want pending targeting linux-idle with empty choice/session", gotLegacy)
		}
		gotOK := view.Tasks[1].Placement
		if gotOK.Status != placementStatusChosen || gotOK.Choice != "linux-idle" || gotOK.SessionID != "s9" {
			t.Fatalf("confirmed view placement = %+v, want chosen on linux-idle with s9", gotOK)
		}
	})

	t.Run("taskCards and todo_get show pending and failed placement accurately", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()

		pendTodo, err := e.s.newTodo(ctx, "Pending task", "", "conv_pub", "plan_cards", false)
		if err != nil {
			t.Fatal(err)
		}
		failTodo, err := e.s.newTodo(ctx, "Failed task", "", "conv_pub", "plan_cards", false)
		if err != nil {
			t.Fatal(err)
		}
		plan := &TaskPlan{
			ID:           "plan_cards",
			Conversation: "conv_pub",
			State:        planStarted,
			Tasks: []PlanTask{
				{
					Title:  "Pending task",
					TodoID: pendTodo.ID,
					Placement: &placement{
						ID:     "pl_p",
						Status: placementStatusPending,
						Target: "linux-idle",
					},
				},
				{
					Title:  "Failed task",
					TodoID: failTodo.ID,
					Placement: &placement{
						ID:     "pl_f",
						Status: placementStatusFailed,
						Target: "linux-heavy",
						Error:  "launcher crashed",
					},
				},
			},
		}
		if err := e.s.savePlan(ctx, plan); err != nil {
			t.Fatal(err)
		}

		cards, err := e.s.taskCards(ctx, []FeedItem{{Kind: feedPlan, Ref: plan.ID}}, map[string]*TaskPlan{plan.ID: plan})
		if err != nil {
			t.Fatalf("taskCards: %v", err)
		}
		byTodo := map[string]TaskCard{}
		for _, c := range cards {
			byTodo[c.TodoID] = c
		}
		if c := byTodo[pendTodo.ID]; c.State != "not_started" {
			t.Fatalf("pending placement card = %+v, want state not_started (not working)", c)
		}
		if c := byTodo[failTodo.ID]; c.State != "failed" || !strings.Contains(c.Reason, "launcher crashed") {
			t.Fatalf("failed placement card = %+v, want state failed with launcher crashed reason", c)
		}

		pendArgs, _ := json.Marshal(map[string]string{"id": pendTodo.ID})
		pendOut, err := e.s.toolTodoGet(ctx, "hub-1", "conv_pub", pendArgs)
		if err != nil {
			t.Fatalf("toolTodoGet pending: %v", err)
		}
		if !strings.Contains(pendOut, "placement: pending") || !strings.Contains(pendOut, "linux-idle") {
			t.Fatalf("todo_get pending output = %q, want pending placement on linux-idle", pendOut)
		}

		failArgs, _ := json.Marshal(map[string]string{"id": failTodo.ID})
		failOut, err := e.s.toolTodoGet(ctx, "hub-1", "conv_pub", failArgs)
		if err != nil {
			t.Fatalf("toolTodoGet failed: %v", err)
		}
		if !strings.Contains(failOut, "placement: failed") || !strings.Contains(failOut, "launcher crashed") {
			t.Fatalf("todo_get failed output = %q, want failed placement with error", failOut)
		}
	})

	t.Run("placement audit still reports attempted machine for blocked verdict without choice", func(t *testing.T) {
		e := newPlacementLifecycleEnv(t)
		ctx := context.Background()
		e.s.recordPlacementVerdictAudit(ctx, &PlanTask{TodoID: "todo_audit_blocked"}, "linux-heavy", "blocked",
			placementMachineVerdict{Level: placementMachineVerdictBlocked, Reason: "overloaded"}, "")

		rec := e.doReq(http.MethodGet, "/api/v1/assistant/placement/audit?limit=200", roleFull, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("audit = %d %s, want 200", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"machine":"linux-heavy"`) {
			t.Fatalf("audit body = %s, want attempted machine linux-heavy", rec.Body.String())
		}
		entries := storedPlacementsForTask(t, e.store.memStore, "todo_audit_blocked")
		if len(entries) != 1 || entries[0].dec.Status != placementStatusFailed || entries[0].dec.Choice != "" || entries[0].dec.Target != "linux-heavy" {
			t.Fatalf("stored blocked audit row = %+v, want failed with empty choice and target linux-heavy", entries)
		}
	})
}
