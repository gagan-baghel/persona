//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Without delivery evidence, new execute tasks start general regardless of the words in their criteria.
func TestTaskStageKindAtStart(t *testing.T) {
	s, _ := newTaskService(t)
	todo := startPlanTask(t, s, planTaskArgs(false, "Check the rule with real data", "Check the new rule against real data",
		"The rule's results are checked against real data",
		"If the check finds a bug, fix it, add unit tests and redeploy; otherwise leave the code alone"))
	if got := todoNow(s, todo.ID).StageKind; got != "general" {
		t.Fatalf("verification kind = %s", got)
	}
	s2, _ := newTaskService(t)
	unbound := startPlanTask(t, s2, planTaskArgs(false, "Login crash", "Fix the login crash", "PR merged with a regression test"))
	if brief, ok := s2.briefOfTodo(unbound.ID); !ok || brief.WorkModeNow != assistantwire.WorkModeExecute || unbound.StageKind != "general" {
		t.Fatalf("unbound task = %s, brief = %+v", unbound.StageKind, brief)
	}
}

func TestTaskStageKindUsesRepositoryAndCurrentMode(t *testing.T) {
	ctx := t.Context()
	st := newMemRepoStore()
	s, _ := newQuietServiceOn(t, st)
	todo, err := s.newTodo(ctx, "Prepare the artifact", "", "conv1", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetTodoRepositories(ctx, todo.ID, repository.SetInput{Repositories: []repository.TaskInput{{RepoID: "repo_o_r"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.putTaskBrief(ctx, briefRecord{
		taskContract: taskContract{WorkMode: assistantwire.WorkModeExecute},
		Goal:         todo.Title,
		DoneWhen:     []string{"The artifact is ready"},
	}, todo.ID); err != nil {
		t.Fatal(err)
	}
	s.restage(ctx, todo.ID, nil)
	if got := todoNow(s, todo.ID).StageKind; got != "code" {
		t.Fatalf("execute with a repository = %q, want code", got)
	}
	for _, mode := range []assistantwire.WorkMode{assistantwire.WorkModeResearch, assistantwire.WorkModeCoordinate, assistantwire.WorkModeExecute} {
		if _, err := runJSON(t, s, "conv1", "task_scope", map[string]any{
			"todo_id": todo.ID, "change": "Update the work mode", "why": "The required work changed",
			"work_mode": mode, "done_when": []string{"Fix and merge the PR"},
		}); err != nil {
			t.Fatal(err)
		}
		want := "general"
		if mode == assistantwire.WorkModeExecute {
			want = "code"
		}
		if got := todoNow(s, todo.ID).StageKind; got != want {
			t.Fatalf("%s with a repository = %q, want %s", mode, got, want)
		}
	}
}

// The read-only start is kept: a later recompute (new criteria through agent_supervise, a task without a kind) does not
// make the task code by words; a change seen does.
func TestTaskStageKindKeepsReadonly(t *testing.T) {
	s, _ := newTaskService(t)
	ctx := context.Background()
	todo := startPlanTask(t, s, planTaskArgs(true, "Research the crash", "Find out why the login page crashes"))
	if got := todoNow(s, todo.ID); got.StageKind != "general" {
		t.Fatalf("read-only kind = %s", got.StageKind)
	}
	if !s.todoStages(ctx)[todo.ID].Readonly {
		t.Fatalf("stage record = %+v, want readonly kept", s.todoStages(ctx)[todo.ID])
	}
	if brief, ok := s.briefOfTodo(todo.ID); !ok || brief.WorkModeNow != assistantwire.WorkModeResearch {
		t.Fatalf("read-only brief = %+v, want research", brief)
	}
	if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
		v.DoneWhen = []string{"Fix the crash and open a PR"}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	s.restage(ctx, todo.ID, nil)
	if got := todoNow(s, todo.ID).StageKind; got != "general" {
		t.Fatalf("read-only task after new criteria = %s", got)
	}
	// A closeout naming a commit is a change seen, read-only start or not.
	reply := "Pushed the fix.\n<closeout status=\"done\" merged=\"no\" deployed=\"n/a\">\nartifact: commit 1a2b3c4\n</closeout>"
	s.advanceTaskReply(ctx, todoNow(s, todo.ID), "box", "s1", reply)
	if got := todoNow(s, todo.ID).StageKind; got != "code" {
		t.Fatalf("after a commit artifact = %s", got)
	}
	// It stays code when the criteria are read again.
	s.restage(ctx, todo.ID, nil)
	if got := s.todoStages(ctx)[todo.ID]; got.Kind != "code" || !got.Change {
		t.Fatalf("after restage = %+v", got)
	}
}

// Closed with nothing left to deploy, the strip ends with Done; deployed, held, cancelled, failed or general work does not.
func TestTaskStageDone(t *testing.T) {
	done := time.Now()
	pr := "https://github.com/o/r/pull/7"
	for _, tc := range []struct {
		name string
		todo Todo
		want bool
	}{
		{"accepted at develop", Todo{DoneAt: &done, DoneBy: "review", Stage: "develop", StageKind: "code"}, true},
		{"closed by the judge at develop", Todo{DoneAt: &done, DoneBy: "auto", Stage: "develop", StageKind: "code"}, true},
		{"kind from an older hub", Todo{DoneAt: &done, Stage: "develop"}, true},
		{"nothing to ship after a merge", Todo{DoneAt: &done, Stage: "merge", StageKind: "code", PRURL: pr,
			Delivery: &TodoDelivery{State: deliveryNone}}, true},
		{"still open", Todo{Stage: "develop", StageKind: "code"}, false},
		{"general", Todo{DoneAt: &done, Stage: "develop", StageKind: "general"}, false},
		{"no stage", Todo{DoneAt: &done, StageKind: "code"}, false},
		{"cancelled", Todo{DoneAt: &done, DoneBy: "cancelled", Stage: "develop", StageKind: "code"}, false},
		{"cancelled, with its time", Todo{DoneAt: &done, CancelledAt: &done, Stage: "develop", StageKind: "code"}, false},
		{"failed start", Todo{DoneAt: &done, StartError: "offline", Stage: "develop", StageKind: "code"}, false},
		{"deployed", Todo{DoneAt: &done, Stage: "deploy", StageKind: "code", PRURL: pr}, false},
		{"verified", Todo{DoneAt: &done, Stage: "verify", StageKind: "code", PRURL: pr}, false},
		{"held at merge", Todo{DoneAt: &done, Stage: "merge", StageKind: "code", PRURL: pr,
			Delivery: &TodoDelivery{State: deliveryMerged}}, false},
		{"merged, delivery not said", Todo{DoneAt: &done, Stage: "merge", StageKind: "code", PRURL: pr}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stageDone(tc.todo); got != tc.want {
				t.Fatalf("stageDone = %v, want %v", got, tc.want)
			}
		})
	}
}

// The apps get stage_done on a listed to-do, worked out from its state; it is never stored.
func TestTaskStageDoneOnTheWire(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	s, _ := newTaskServiceOn(t, st)
	todo, err := s.createTodo(ctx, "Upgrade the CLI", "", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	s.setTaskStageKind(ctx, todo.ID, "develop", "", "code", false)
	wire, _ := json.Marshal(formatTodo(todoNow(s, todo.ID)))
	if strings.Contains(string(wire), "stage_done") {
		t.Fatalf("open to-do wire = %s", wire)
	}
	closeTodo(t, s, todo.ID)
	wire, _ = json.Marshal(formatTodo(todoNow(s, todo.ID)))
	if !strings.Contains(string(wire), `"stage_done":true`) || !strings.Contains(string(wire), `"stage":"develop"`) {
		t.Fatalf("closed to-do wire = %s", wire)
	}
	var stored map[string]json.RawMessage
	if _, err := st.Setting(ctx, reportStagesKey, &stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored[todo.ID]), "done") {
		t.Fatalf("stored stage = %s", stored[todo.ID])
	}
}
