package idleclose

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func testSession(at time.Time) proto.Session {
	return proto.Session{
		SessionID: "session-a", MachineID: "machine-a", Agent: "claude", PaneID: "pane-a",
		Status: proto.StatusIdle, StartedByPersona: true, UpdatedAt: at,
	}
}

func TestRetirableAfter(t *testing.T) {
	now := time.Now()
	done := now.Add(-time.Hour)
	old := now.Add(-time.Hour)
	cases := []struct {
		name string
		edit func(*proto.Session)
		done time.Time
		want bool
	}{
		{"idle long enough", func(*proto.Session) {}, done, true},
		{"done status", func(s *proto.Session) { s.Status = proto.StatusDone }, done, true},
		{"done, unread", func(s *proto.Session) { s.State = proto.StateUnread }, done, true},
		{"codex", func(s *proto.Session) { s.Agent = "codex" }, done, true},
		{"agy in a pane", func(s *proto.Session) { s.Agent = "agy" }, done, true},
		{"agy run by its runtime", func(s *proto.Session) { s.Agent, s.SourceKind = "agy", "runtime" }, done, false},
		{"cursor", func(s *proto.Session) { s.Agent = "cursor" }, done, false},
		{"task done just now", func(*proto.Session) {}, now.Add(-time.Second), false},
		{"active just now", func(s *proto.Session) { s.UpdatedAt = now.Add(-time.Second) }, done, false},
		{"working", func(s *proto.Session) { s.Status = proto.StatusWorking }, done, false},
		{"blocked", func(s *proto.Session) { s.Status = proto.StatusBlocked }, done, false},
		{"unknown status", func(s *proto.Session) { s.Status = proto.StatusUnknown }, done, false},
		{"needs you", func(s *proto.Session) { s.State = proto.StateNeedsYou }, done, false},
		{"pending question", func(s *proto.Session) { s.PendingInteractions = 1 }, done, false},
		{"queued", func(s *proto.Session) { s.Queued = []string{"next"} }, done, false},
		{"background shell", func(s *proto.Session) { s.Background = []proto.BackgroundTask{{}} }, done, false},
		{"subagent running", func(s *proto.Session) { s.Subagents = []proto.Subagent{{Running: true}} }, done, false},
		{"subagent finished", func(s *proto.Session) { s.Subagents = []proto.Subagent{{}} }, done, true},
		{"workflow running", func(s *proto.Session) { s.Workflows = []proto.Workflow{{TaskID: "workflow-a", Running: true}} }, done, false},
		{"workflow ended", func(s *proto.Session) {
			s.Workflows = []proto.Workflow{{TaskID: "workflow-a", Status: proto.WorkflowCompleted}}
		}, done, true},
		{"loop", func(s *proto.Session) { s.Loop = &proto.LoopInfo{} }, done, false},
		{"serving a port", func(s *proto.Session) { s.Ports = []proto.Port{{}} }, done, false},
		{"offline", func(s *proto.Session) { s.Status, s.PaneID = proto.StatusOffline, "" }, done, false},
		{"starting", func(s *proto.Session) { s.Starting = true }, done, false},
		{"assistant", func(s *proto.Session) { s.Assistant = true }, done, false},
		{"another tool's", func(s *proto.Session) { s.SourceKind = "external-app" }, done, false},
		{"not started by the hub", func(s *proto.Session) { s.StartedByPersona = false }, done, false},
		{"a runtime's agent", func(s *proto.Session) { s.Agent = "runtime-agent" }, done, false},
	}
	for _, c := range cases {
		s := testSession(old)
		c.edit(&s)
		if got := RetirableAfter(s, c.done, now, time.Hour); got != c.want {
			t.Errorf("%s: RetirableAfter = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCloseableTiersAndProtections(t *testing.T) {
	now := time.Now()
	old := now.Add(-13 * time.Hour)
	recent := now.Add(-5 * time.Minute)
	wake := now.Add(time.Hour)
	idle := 12 * time.Hour
	doneDelay := 30 * time.Minute
	cases := []struct {
		name string
		edit func(*proto.Session)
		idle time.Duration
		done time.Duration
		task TaskProtection
		want Decision
	}{
		{
			name: "done ignores recent open decision-wait update",
			edit: func(s *proto.Session) {
				s.Status = proto.StatusDone
				s.Work = &proto.WorkState{Phase: proto.WorkDone}
			},
			idle: idle, done: doneDelay,
			task: NewTaskProtection(true, now.Add(-time.Hour), false).WithDecisionWait(true),
			want: Decision{close: true, tier: TierDone, quiet: 13 * time.Hour},
		},
		{
			name: "done still waits for its own quiet period",
			edit: func(s *proto.Session) {
				s.Status, s.UpdatedAt = proto.StatusDone, recent
				s.Work = &proto.WorkState{Phase: proto.WorkDone}
			},
			idle: 0, done: doneDelay,
			want: Decision{},
		},
		{
			name: "done tier off and ordinary tier off",
			edit: func(s *proto.Session) { s.Status = proto.StatusDone },
			idle: 0, done: 0,
			want: Decision{},
		},
		{
			name: "done keeps user acceptance protection",
			edit: func(s *proto.Session) {
				s.Status = proto.StatusDone
				s.Work = &proto.WorkState{Phase: proto.WorkDone}
			},
			idle: idle, done: doneDelay,
			task: NewTaskProtection(true, now, true),
			want: Decision{},
		},
		{
			name: "done keeps session wake protection",
			edit: func(s *proto.Session) {
				s.Status = proto.StatusDone
				s.Work = &proto.WorkState{Phase: proto.WorkDone, WakeAt: wake}
			},
			idle: idle, done: doneDelay,
			want: Decision{},
		},
		{
			name: "done keeps blocked work protection",
			edit: func(s *proto.Session) {
				s.Status = proto.StatusDone
				s.Work = &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal}
			},
			idle: idle, done: doneDelay,
			want: Decision{},
		},
		{
			name: "done status without work evidence cannot bypass open task protection",
			edit: func(s *proto.Session) { s.Status = proto.StatusDone },
			idle: idle, done: doneDelay,
			task: NewTaskProtection(true, now.Add(-time.Hour), false),
			want: Decision{},
		},
		{
			name: "no open todo with ordinary idle off still needs work evidence",
			edit: func(s *proto.Session) { s.Status = proto.StatusDone },
			idle: 0, done: doneDelay,
			want: Decision{},
		},
		{
			name: "empty work phase is not done evidence",
			edit: func(s *proto.Session) {
				s.Status = proto.StatusDone
				s.Work = &proto.WorkState{}
			},
			idle: 0, done: doneDelay,
			want: Decision{},
		},
		{
			name: "done evidence on an active open todo stays under the ordinary protection",
			edit: func(s *proto.Session) {
				s.Status = proto.StatusDone
				s.Work = &proto.WorkState{Phase: proto.WorkDone}
			},
			idle: idle, done: doneDelay,
			task: NewTaskProtection(true, now.Add(-time.Hour), false),
			want: Decision{},
		},
		{
			name: "viewed idle terminal with done evidence uses the completed tier",
			edit: func(s *proto.Session) {
				s.Status = proto.StatusIdle
				s.Work = &proto.WorkState{Phase: proto.WorkDone}
			},
			idle: 0, done: doneDelay,
			want: Decision{close: true, tier: TierDone, quiet: 13 * time.Hour},
		},
		{
			name: "ordinary idle keeps recent open task protection",
			edit: func(*proto.Session) {},
			idle: idle, done: 0,
			task: NewTaskProtection(true, now.Add(-time.Hour), false),
			want: Decision{},
		},
		{
			name: "ordinary idle closes a stalled open task",
			edit: func(*proto.Session) {},
			idle: idle, done: 0,
			task: NewTaskProtection(true, now.Add(-40*time.Hour), false),
			want: Decision{close: true, tier: TierIdle, quiet: 13 * time.Hour},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := testSession(old)
			c.edit(&s)
			got := Closeable(s, old, now, c.idle, c.done, c.task)
			if got.ShouldClose() != c.want.close || got.Tier() != c.want.tier {
				t.Fatalf("Closeable = %+v, want close=%v tier=%q", got, c.want.close, c.want.tier)
			}
			if got.ShouldClose() && got.Quiet() < c.want.quiet {
				t.Fatalf("quiet = %s, want at least %s", got.Quiet(), c.want.quiet)
			}
		})
	}
}

func TestDoneWorkingBackgroundStartsQuietOnlyAfterItEnds(t *testing.T) {
	now := time.Now()
	busyAt := now.Add(-2 * time.Hour)
	s := testSession(busyAt)
	s.Status = proto.StatusDone
	s.State = proto.StateWorking
	s.Background = []proto.BackgroundTask{{}}
	if !Busy(s) {
		t.Fatal("running background work was not observed as busy")
	}
	if got := Closeable(s, busyAt, now, 12*time.Hour, 30*time.Minute, TaskProtection{}); got.ShouldClose() {
		t.Fatalf("done session with working state and background work closed: %+v", got)
	}

	// The root restarts its observation clock while busy. When the background task ends, the session is idle and its
	// work phase is done, but the quiet period starts at that transition.
	ended := now
	s.State = proto.StateIdle
	s.Work = &proto.WorkState{Phase: proto.WorkDone}
	s.Background = nil
	if Busy(s) {
		t.Fatal("idle session after background work still counted as busy")
	}
	if got := Closeable(s, ended, ended, 12*time.Hour, 30*time.Minute, TaskProtection{}); got.ShouldClose() {
		t.Fatalf("closed immediately after background work ended: %+v", got)
	}
	later := ended.Add(31 * time.Minute)
	got := Closeable(s, ended, later, 12*time.Hour, 30*time.Minute, TaskProtection{})
	if !got.ShouldClose() || got.Tier() != TierDone {
		t.Fatalf("after the quiet period, decision = %+v, want done close", got)
	}
}

func TestEvaluateTodoGate(t *testing.T) {
	now := time.Now()
	older := NewTodoGateFact(now.Add(-time.Hour), true, false)
	newerActive := NewTodoGateFact(now, false, false)
	userCheck := NewTodoGateFact(now, false, true)

	open, touched, check, waiting := EvaluateTodoGate(nil, false)
	if open || !waiting || !touched.IsZero() || check {
		t.Fatalf("no open todo: open=%v touched=%v check=%v waiting=%v", open, touched, check, waiting)
	}
	open, touched, check, waiting = EvaluateTodoGate([]TodoGateFact{older, NewTodoGateFact(now, true, false)}, false)
	if !open || !waiting || !touched.Equal(now) || check {
		t.Fatalf("all decision waits: open=%v touched=%v check=%v waiting=%v", open, touched, check, waiting)
	}
	if _, _, _, waiting = EvaluateTodoGate([]TodoGateFact{older, newerActive}, false); waiting {
		t.Fatal("one active open todo must defeat the decision-wait exemption")
	}
	if _, _, check, _ = EvaluateTodoGate([]TodoGateFact{userCheck}, false); !check {
		t.Fatal("user acceptance was not aggregated")
	}
	if open, _, _, waiting = EvaluateTodoGate(nil, true); !open || waiting {
		t.Fatal("a missing active todo row must fail closed")
	}
}

func TestSettingsDefaultsAndValidation(t *testing.T) {
	if got := DoneAfter(nil); got != 30*time.Minute {
		t.Fatalf("unset done_close_minutes = %s, want 30m", got)
	}
	zero, seven, negative := 0, 7, -1
	if got := DoneAfter(&zero); got != 0 {
		t.Fatalf("zero = %s, want off", got)
	}
	if got := DoneAfter(&seven); got != 7*time.Minute {
		t.Fatalf("seven minutes = %s", got)
	}
	if got := DoneAfter(&negative); got != 30*time.Minute {
		t.Fatalf("negative stored value = %s, want the default", got)
	}
	if got := IdleAfter(nil); got != 12*time.Hour {
		t.Fatalf("unset idle_close_hours = %s, want 12h", got)
	}
	for _, valid := range []int{0, 30, MaxDoneCloseMinutes} {
		if !ValidDoneMinutes(valid) {
			t.Fatalf("%d should be accepted", valid)
		}
	}
	if ValidDoneMinutes(-1) || ValidDoneMinutes(MaxDoneCloseMinutes+1) {
		t.Fatal("invalid done_close_minutes was accepted")
	}
}
