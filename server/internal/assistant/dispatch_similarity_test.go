//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func seedOverlapTodo(t *testing.T, s *Service, f *fakeHub, title, notes, tab, cwd, match string) Todo {
	t.Helper()
	todo := mustCreateTodo(t, t.Context(), s, title, notes)
	if err := s.linkTodoAgent(t.Context(), todo.ID, "box", "previous", tab, cwd, "claude"); err != nil {
		t.Fatal(err)
	}
	todo.Agents = []TodoAgent{{MachineID: "box", SessionID: "previous"}}
	f.mu.Lock()
	f.dispatchMatch = match
	f.mu.Unlock()
	return todo
}

func TestDispatchReuseHighOverlapRequiresAChoice(t *testing.T) {
	for _, entry := range []string{"task_plan", "agent_start", "Start"} {
		t.Run(entry, func(t *testing.T) {
			s, f, _ := briefService(t, "Can you reproduce it with a rotated phone?")
			intent := "Reproduce the landscape login crash on a rotated phone"
			planArgs := briefTask(map[string]any{"title": intent, "prompt": intent, "owner_step": "outward"})
			planID, got, refused := "", "", false
			if entry == "Start" {
				got, refused = tool(t, s, "task_plan", planArgs)
				if planID = planIDRe.FindString(got); refused || planID == "" {
					t.Fatalf("waiting plan: %v %s", refused, got)
				}
			}
			todo := seedOverlapTodo(t, s, f, "Fix the landscape crash on login", "", "login", "/code/other-worktree", similarityReply)
			switch entry {
			case "task_plan":
				got, refused = tool(t, s, entry, planArgs)
			case "agent_start":
				got, refused = tool(t, s, entry, map[string]any{"machine": "box", "cwd": "/code/app", "prompt": intent, "worktree": map[string]string{"branch": "new-work"}})
			case "Start":
				if _, err := s.startPlan(t.Context(), planID, nil, false); err != nil {
					got, refused = err.Error(), true
				}
				if p, err := s.loadPlan(t.Context(), planID); err != nil || p.State != planOpen {
					t.Fatalf("plan did not stay open: %+v %v", p, err)
				}
			}
			if !refused || !strings.Contains(got, "high overlap") || !strings.Contains(got, todo.ID) || !strings.Contains(got, "agent_send") || !strings.Contains(got, "continues") || !strings.Contains(got, "distinct_from") {
				t.Fatalf("expected all three choices for %s: %v %s", todo.ID, refused, got)
			}
			f.mu.Lock()
			worktrees := len(f.worktrees)
			f.mu.Unlock()
			if todoCount(s) != 1 || len(f.started()) != 0 || worktrees != 0 {
				t.Fatalf("refusal mutated dispatch state: todos=%d starts=%d worktrees=%d", todoCount(s), len(f.started()), worktrees)
			}
		})
	}
}

func TestDispatchReuseOverlapDistinctReasonSurvivesStart(t *testing.T) {
	s, f, _ := briefService(t, "Independently verify on a clean checkout")
	todo := seedOverlapTodo(t, s, f, "Fix the landscape crash on login", "", "login", "/code/app", similarityReply)
	reason, intent := "Independent validation on a clean checkout", "Reproduce the landscape login crash on another device"
	got, refused := tool(t, s, "task_plan", briefTask(map[string]any{"title": intent, "prompt": intent, "owner_step": "outward", "distinct_from": []TaskDistinctFrom{{TodoID: todo.ID, Reason: reason}}}))
	if id := planIDRe.FindString(got); refused || id == "" {
		t.Fatalf("separate work did not get a plan: %v %s", refused, got)
	} else if p, err := s.startPlan(t.Context(), id, nil, false); err != nil {
		t.Fatal(err)
	} else if b, ok := s.briefOfTodo(p.Tasks[0].TodoID); !ok || len(b.DistinctFrom) != 1 || b.DistinctFrom[0].Reason != reason {
		t.Fatalf("separation reason missing from new brief: %+v", b.DistinctFrom)
	}
}

func TestDispatchReuseChecksOverlapWhenRequestNamesMultipleTodos(t *testing.T) {
	s, f, _ := briefService(t, "")
	old := seedOverlapTodo(t, s, f, "Fix the landscape crash on login", "", "login", "/code/app", similarityReply)
	other := mustCreateTodo(t, t.Context(), s, "Update the billing receipts", "")
	f.setItems(proto.Item{ID: "request", Role: "user", Kind: proto.KindText, Text: "Compare " + other.ID + " with " + old.ID + ", then reproduce the landscape login crash."})
	intent := "Reproduce the landscape login crash on a rotated phone"
	if got, refused := tool(t, s, "task_plan", briefTask(map[string]any{"title": intent, "prompt": intent, "owner_step": "outward"})); !refused || !strings.Contains(got, old.ID) || !strings.Contains(got, "high overlap") {
		t.Fatalf("multiple references bypassed the reuse choice for %s: %v %s", old.ID, refused, got)
	}
	if todoCount(s) != 2 || len(f.started()) != 0 {
		t.Fatal("refused planning started new work")
	}
}

func TestDispatchChecklistReferenceIsNotScopeEvidence(t *testing.T) {
	s, f, _ := briefService(t, "Repair fallback card delivery")
	old := seedOverlapTodo(t, s, f, "Deploy the approved release batch", "Deployment checklist: include #19596 before switching the service", "deploy", "/code/deploy", `{"candidate":1,"proposed_evidence":"#19596","existing_evidence":"#19596"}`)
	f.setSessions("box", proto.Session{SessionID: "previous", MachineID: "box", Agent: "claude", Status: proto.StatusWorking, State: proto.StateWorking})
	for _, distinct := range [][]TaskDistinctFrom{nil, {{TodoID: old.ID, Reason: "Different functional scope: card delivery repair versus deploying a release checklist"}}} {
		if err := s.checkDispatchReuse(t.Context(), "conv1", PlanTask{Title: "Repair fallback card delivery", Prompt: "Investigate missing fallback cards, related to #19596", DistinctFrom: distinct}, nil); err != nil {
			t.Fatalf("distinct=%v: checklist falsely blocked repair: %v", len(distinct) > 0, err)
		}
	}
}

func TestSimilarDispatchUsesLauncherBudgetAndLogsFailureReason(t *testing.T) {
	ctx, directReq := t.Context(), ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		directReq = string(b)
		fmt.Fprintf(w, `{"model":"relay-model","stop_reason":"end_turn","content":[{"type":"text","text":%q}]}`, similarityReply)
	}))
	defer srv.Close()
	f := newFakeHub().withMachine()
	f.ownModels, f.hello.Models.AI = true, ai.Config{BaseURL: srv.URL, APIKey: "test-key", Model: "relay-model", ReasoningEffort: "high"}
	s := newServiceOn(t, f, &planMemStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}})
	logs, devs := new(logBuffer), &viaDevs{Devices: &fakeDevices{}, run: true, text: similarityReply}
	s.logf = logs.logf
	existing := seedOverlapTodo(t, s, f, "Fix the landscape crash on login", "", "login", "/code/other-worktree", "")
	task := PlanTask{Title: "Reproduce the landscape login crash on a rotated phone", Prompt: "Reproduce the landscape login crash on a rotated phone"}
	if got, matched := s.similarDispatch(ctx, task, nil, []Todo{existing}, true); !matched || got.ID != existing.ID || dispatchSimilarityBudget(true, "") != dispatchSimilarityTimeout || !strings.Contains(directReq, `"effort":"high"`) || strings.Contains(directReq, `"disabled"`) {
		t.Fatalf("direct API matched=%v id=%q budget=%s req=%q", matched, got.ID, dispatchSimilarityBudget(true, ""), directReq)
	}
	s.devs = devs
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "anti", Agent: "agy", API: "responses"}})
	if r := modelRequest(s, "PATCH", "inbox.triage", fmt.Sprintf(`{"revision":%d,"provider":"launcher.anti","model":%q}`, purposeOf(t, s, "inbox.triage").Revision, fmt.Sprintf("gemini-4-sim-%d", time.Now().UnixNano()))); r.Code != 200 {
		t.Fatalf("pick agy: %d %s", r.Code, r.Body.String())
	}
	if err := s.savePlan(ctx, &TaskPlan{ID: "plan-bg", Conversation: "conv1", State: planOpen, Tasks: []PlanTask{task, task}}); err != nil {
		t.Fatal(err)
	} else if err := s.checkDispatchReuse(ctx, "conv1", task, nil); err == nil || !strings.Contains(err.Error(), existing.ID) {
		t.Fatalf("foreground check err=%v, want overlap with %s", err, existing.ID)
	} else if _, err := s.startPlan(ctx, "plan-bg", nil, false); err == nil || !strings.Contains(err.Error(), existing.ID) {
		t.Fatalf("foreground Start err=%v, want overlap with %s", err, existing.ID)
	}
	bgCtx, cancelBG := context.WithCancel(ctx)
	devs.onRun = cancelBG
	s.refreshOpenPlanSuspectedOverlaps(bgCtx, "conv1", s.currentTodoOverlapVersion())
	if cached := s.cachedPlanOverlaps("plan-bg"); len(cached) != 1 || cached[0].TaskIndex != 0 || string(cached[0].TodoID) != existing.ID {
		t.Fatalf("background refresh partial cache after timeout = %+v, want task 0 -> %s", cached, existing.ID)
	}
	s.clearPlanOverlapCache("plan-bg")
	ver := s.currentTodoOverlapVersion()
	devs.onRun = func() { s.bumpTodoOverlapVersion() }
	s.refreshOpenPlanSuspectedOverlaps(ctx, "conv1", ver)
	devs.onRun = nil
	if len(s.tasks.overlapCache) != 0 {
		t.Fatal("background refresh wrote stale cache after todo version changed")
	}
	devs.viaMu.Lock()
	runs := append([]proto.ModelRunParams(nil), devs.runs...)
	devs.err = &rpc.Error{Code: proto.CodeModelRunTimeout, Message: "model.run: no answer in 50s"}
	devs.viaMu.Unlock()
	if len(runs) != 5 || planOverlapRefreshTimeout < 2*dispatchSimilarityLauncherTimeout {
		t.Fatalf("runs=%d (%+v) refreshTimeout=%s", len(runs), runs, planOverlapRefreshTimeout)
	}
	for i, r := range runs {
		if r.Effort != "low" || !r.EffortOptional || (i < 3 && (r.TimeoutMS <= 0 || r.TimeoutMS > 18_000)) || (i >= 3 && (r.TimeoutMS <= 18_000 || r.TimeoutMS > 50_000)) {
			t.Fatalf("run[%d]=%+v, want fg(0..2)<=18s bg(3..4) in (18s,50s] low/optional", i, r)
		}
	}
	if _, matched := s.similarDispatch(ctx, task, nil, []Todo{existing}, true); matched || !strings.Contains(logs.String(), context.DeadlineExceeded.Error()) {
		t.Fatalf("timeout matched=%v logs=%q", matched, logs.String())
	}
	logs.b.Reset()
	putLaunchers(t, s)
	if _, matched := s.similarDispatch(ctx, task, nil, []Todo{existing}, false); matched || !strings.Contains(logs.String(), "dispatch reuse: similarity check unavailable:") || len(devs.runs) != 6 {
		t.Fatalf("resolve failure matched=%v runs=%d logs=%q", matched, len(devs.runs), logs.String())
	}
}
