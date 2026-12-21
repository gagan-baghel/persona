package projection

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskStalledTimeoutRendered(t *testing.T) {
	e := prompts.SuperviseEntry{ID: "todo_1", Title: "Fix the stall", Kind: "timed_out"}
	if got := prompts.RenderSupervise(prompts.Supervise{Entries: []prompts.SuperviseEntry{e}}); !strings.Contains(got, "Agent 已停止") ||
		!strings.Contains(got, "原会话和工作区保留") {
		t.Fatalf("supervise:\n%s", got)
	}
	if got := prompts.RenderWorkerSupervise([]prompts.SuperviseEntry{e}); !strings.Contains(got, "the Agent was stopped") ||
		!strings.Contains(got, "session and workspace are retained") {
		t.Fatalf("worker supervise:\n%s", got)
	}
}
func TestForegroundStallRequiresCurrentForegroundEvidence(t *testing.T) {
	now := time.Date(2026, 12, 5, 13, 14, 15, 0, time.UTC)
	start := now.Add(-10 * time.Minute)
	base := proto.Session{PaneID: "w1:p1", Status: proto.StatusWorking, State: proto.StateWorking,
		UpdatedAt: start.Add(-time.Second), ForegroundStalledSince: proto.UnixTime32Of(start)}
	for _, tc := range []struct {
		name   string
		change func(*proto.Session)
	}{
		{"eligible", nil},
		{"older node", func(s *proto.Session) { s.ForegroundStalledSince = 0 }},
		{"pending interaction", func(s *proto.Session) { s.PendingInteractions = 1 }},
		{"blocked despite host status", func(s *proto.Session) { s.State = proto.StateNeedsYou }},
		{"foreground turn ended", func(s *proto.Session) { s.Status = proto.StatusDone }},
		{"background only", func(s *proto.Session) { s.BackgroundWorking = true }},
		{"active workflow", func(s *proto.Session) { s.Workflows = []proto.Workflow{{Status: proto.WorkflowRunning}} }},
		{"active subagent", func(s *proto.Session) { s.Subagents = []proto.Subagent{{Running: true}} }},
		{"active child on another machine", func(s *proto.Session) { s.SetFold("", "", "", &proto.SessionChildren{Working: 1}) }},
		{"background command", func(s *proto.Session) { s.Background = []proto.BackgroundTask{{Kind: proto.BackgroundTaskKindShell}} }},
		{"newer transcript", func(s *proto.Session) { s.UpdatedAt = start.Add(time.Minute) }},
		{"newer activity", func(s *proto.Session) { s.ActivityAt = &now }},
		{"no pane", func(s *proto.Session) { s.PaneID = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := base
			want := start
			if tc.change != nil {
				tc.change(&row)
				want = time.Time{}
			}
			if got := ForegroundStallSince(&row, now); !got.Equal(want) {
				t.Fatalf("since = %v, want %v", got, want)
			}
		})
	}
}

func TestDaemonDoesNotDeferStuckWatch(t *testing.T) {
	now := time.Now()
	s := proto.Session{UpdatedAt: now.Add(-time.Hour), Background: []proto.BackgroundTask{{Kind: "monitor", Daemon: true, StartedAt: now}}}
	if DefersStuckWatch(s, now, false) || !LastSessionProgress(s).Equal(s.UpdatedAt) {
		t.Fatal("a standing schedule counted as progress")
	}
}

func TestAliveBackgroundShellRequiresProgress(t *testing.T) {
	now := time.Date(2026, 12, 5, 13, 14, 15, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		waiting bool
		stalled proto.UnixTime32
		alive   bool
	}{
		{name: "waiting", waiting: true},
		{name: "stalled", stalled: proto.UnixTime32Of(now.Add(-time.Hour))},
		{name: "active", alive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := proto.Session{
				BackgroundWorking: true, BackgroundWaiting: tc.waiting, BackgroundStalledSince: tc.stalled,
				Background: []proto.BackgroundTask{{ID: "b1", Kind: proto.BackgroundTaskKindShell}},
			}
			if got := AliveBackgroundWork(row, now); got != tc.alive {
				t.Fatalf("alive = %t, want %t", got, tc.alive)
			}
		})
	}
}

func TestBackgroundShellWaitDefersStuckWatch(t *testing.T) {
	now := time.Now()
	c := proto.Session{
		Status: proto.StatusIdle, State: proto.StateWorking, BackgroundWorking: true, BackgroundWaiting: true,
		Background: []proto.BackgroundTask{{Kind: proto.BackgroundTaskKindShell, StartedAt: now.Add(-2 * time.Hour)}},
	}
	if !DefersStuckWatch(c, now, false) {
		t.Fatal("passive wait raised an ordinary stuck signal")
	}
	if DefersStuckWatch(c, now, true) {
		t.Fatal("shell wait hid an overdue park")
	}
	c.BackgroundWaiting = false
	c.BackgroundStalledSince = proto.UnixTime32Of(now.Add(-time.Hour))
	if DefersStuckWatch(c, now, false) {
		t.Fatal("stalled shell suppressed the stuck signal")
	}
}
