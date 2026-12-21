package dispatchguard

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestQueuedReceiptNamesBlockersAndDoesNotClaimStart(t *testing.T) {
	got := QueuedReceipt("Build release", "Waiting for prerequisites: todo_a", []string{BlockerLabel("todo_aaa", "Run tests"), BlockerLabel("todo_bbb", "Approve plan")})
	for _, want := range []string{"Build release", `"Run tests" (todo_aaa)`, `"Approve plan" (todo_bbb)`, "queued", "no Agent start was initiated"} {
		if !strings.Contains(got, want) {
			t.Fatalf("receipt %q misses %q", got, want)
		}
	}
	if strings.Contains(got, "automatic start initiated") || strings.Contains(got, "(dispatching)") {
		t.Fatalf("queued receipt claims dispatch: %q", got)
	}
}

func TestQueuedReceiptFallsBackToQueueReasonAndUnknownID(t *testing.T) {
	got := QueuedReceipt("Ship", "waiting for workspace lock", []string{BlockerLabel("todo_gone", "")})
	if !strings.Contains(got, "todo_gone") || strings.Contains(got, "waiting for workspace lock") {
		t.Fatalf("known blocker IDs should replace the raw reason: %q", got)
	}
	got = QueuedReceipt("Ship", "waiting for workspace lock", nil)
	if !strings.Contains(got, "waiting for workspace lock") {
		t.Fatalf("queue reason omitted: %q", got)
	}
}

func TestQueueReminderBoundaryAndLegacyZero(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"zero unknown", time.Time{}, false},
		{"just queued", now, false},
		{"before 15 minutes", now.Add(-15 * time.Minute).Add(time.Second), false},
		{"exactly 15 minutes is not over", now.Add(-15 * time.Minute), false},
		{"over 15 minutes", now.Add(-15*time.Minute - time.Second), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := QueueReminderDue(tc.at, now); got != tc.want {
				t.Fatalf("QueueReminderDue = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestPromptTodoIDsUniqueAndBounded(t *testing.T) {
	prompt := "Continue todo_0123456789abcdef after todo_ABCDEF12. Do not match todo_short or xtodo_ffffffff; todo_0123456789abcdef is current."
	got := PromptTodoIDs(prompt)
	want := []string{"todo_0123456789abcdef", "todo_ABCDEF12"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ids = %#v, want %#v", got, want)
	}
	if got := PromptTodoIDs("no task id"); len(got) != 0 {
		t.Fatalf("unexpected ids: %#v", got)
	}
}

func TestExecutingWithBackgroundWait(t *testing.T) {
	wait := proto.Session{Status: proto.StatusIdle, BackgroundWaiting: true,
		Background: []proto.BackgroundTask{{Kind: proto.BackgroundTaskKindShell}}}
	daemon := proto.BackgroundTask{Kind: "monitor", Daemon: true}
	only := proto.Session{Background: []proto.BackgroundTask{daemon}, BackgroundWaiting: true}
	if Executing(only) || WaitingOnShell(only) {
		t.Fatal("a daemon alone blocked parking or counted as waiting")
	}
	wait.Background = append(wait.Background, daemon)
	projected := wait
	projected.State, projected.BackgroundWorking = proto.StateWorking, true
	if Executing(wait) || Executing(projected) {
		t.Fatal("passive shell wait blocked parking")
	}
	for _, tc := range []struct {
		name string
		edit func(*proto.Session)
	}{
		{"active shell", func(c *proto.Session) { c.BackgroundWaiting = false }},
		{"queued input", func(c *proto.Session) { c.Queued = []string{"next"} }},
		{"starting", func(c *proto.Session) { c.Starting = true }},
		{"running turn", func(c *proto.Session) { c.Status = proto.StatusWorking }},
		{"subagent", func(c *proto.Session) { c.Subagents = []proto.Subagent{{Running: true}} }},
		{"workflow", func(c *proto.Session) { c.Workflows = []proto.Workflow{{Running: true}} }},
		{"monitor", func(c *proto.Session) { c.Background = []proto.BackgroundTask{{Kind: proto.BackgroundTaskKindMonitor}} }},
	} {
		c := wait
		tc.edit(&c)
		if !Executing(c) {
			t.Errorf("%s did not block parking", tc.name)
		}
	}
}
