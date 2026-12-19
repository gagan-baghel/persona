//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

func TestStalledStartKeepsTaskAndLauncherHealth(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx := context.Background()
	original := "agent opened but its session was not identified"
	f.failStart = fmt.Errorf("session.start: %w", &rpc.Error{Code: proto.CodeAgentStartStalled, Message: original})
	todo, err := s.createTodo(ctx, "Inspect files", "Inspect files", "conv1", "plan_stalled")
	if err != nil {
		t.Fatal(err)
	}
	task := PlanTask{Title: "Inspect files", Prompt: "Inspect files", Machine: "l4", Cwd: "/home/me/project", Launcher: "work", MachinePolicy: machineFlexible, Permission: "bypassPermissions", TodoID: todo.ID}
	p := &TaskPlan{ID: "plan_stalled", Conversation: "conv1", State: planStarted, Tasks: []PlanTask{task}, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.savePlan(ctx, p); err != nil {
		t.Fatal(err)
	}
	s.startPlanTask(p.ID, p.Conversation, 0, task, false)
	if starts := taskStartMachines(f); len(starts) != 1 || starts[0] != "l4" {
		t.Fatalf("stalled start retried: %v", starts)
	}
	if len(f.checked) != 0 {
		t.Fatalf("stalled start checked: %v", f.checked)
	}
	if r, ok := s.models().LauncherHealth(ctx, "l4", "work"); ok {
		t.Fatalf("stalled start counted: %+v", r)
	}
	stored, err := s.loadPlan(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := stored.Tasks[0]
	if got.Machine != task.Machine || got.Cwd != task.Cwd || got.Error != f.failStart.Error() || got.ErrorCode != proto.CodeAgentStartStalled || got.Reroute != nil {
		t.Fatalf("failed task changed: %+v", got)
	}
	if failed := todoNow(s, todo.ID); failed.DoneAt == nil || failed.StartError != f.failStart.Error() {
		t.Fatalf("failure not recorded: %+v", failed)
	}
}

func TestWorkspaceStartUnknownSaysNothingOfTheLauncher(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		before := s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Ok: true, Source: models.HealthSourceCheck})
		err := taskworkspace.Failure("operation_unknown", "start", "op-workspace", "", "/work/project")
		if !startResultUnknown(err) {
			t.Fatal("an uncertain workspace operation must not authorize a blind retry")
		}
		s.models().RecordStartFailure(ctx, "l4", "work", err)
		synctest.Wait()
		if got := healthState(s, "l4", "work"); !reflect.DeepEqual(got, before) {
			t.Fatalf("an uncertain workspace operation changed launcher health: before %+v, after %+v", before, got)
		}
		if len(f.checked) != 0 {
			t.Fatalf("an uncertain workspace operation was probed as a launcher failure: %v", f.checked)
		}
		if _, ok := s.models().LauncherHealth(ctx, "box", "work"); ok {
			t.Fatal("test setup unexpectedly created another health record")
		}
		s.models().RecordStartFailure(ctx, "box", "work", err)
		synctest.Wait()
		if r, ok := s.models().LauncherHealth(ctx, "box", "work"); ok {
			t.Fatalf("an uncertain workspace operation created a failure: %+v", r)
		}
	})
}
