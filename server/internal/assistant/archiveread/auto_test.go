package archiveread

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// closedAutoAgent is the closed-session shape the auto-admission table starts from, mirroring the root test kit's
// closedAgent (the pure rule has no Service or store dependency).
func closedAutoAgent(at time.Time) proto.Session {
	return proto.Session{SessionID: "s1", MachineID: "box", Cwd: "/code/app", Agent: "claude", Status: proto.StatusOffline,
		State: proto.StateOffline, StartedByPersona: true, UpdatedAt: at, LastText: "API Error: 400"}
}

func TestAutoArchivable(t *testing.T) {
	now := time.Now()
	idle := 3 * 24 * time.Hour
	old := now.Add(-4 * 24 * time.Hour)
	wake := now.Add(time.Hour)
	type link struct {
		open, filed, onTodo, reviewer bool
		lastDone                      time.Time
	}
	none := link{}
	doneLong := link{onTodo: true, lastDone: old}
	cases := []struct {
		name string
		edit func(*proto.Session)
		link link
		idle time.Duration
		want bool
	}{
		{"closed, idle, on no to-do", func(*proto.Session) {}, none, idle, true},
		{"closed, idle, its to-dos done", func(*proto.Session) {}, doneLong, idle, true},
		{"unread result", func(s *proto.Session) { s.State = proto.StateUnread }, doneLong, idle, true},
		{"asks something, its to-dos done", func(s *proto.Session) { s.AwaitsReply = true }, doneLong, idle, true},
		{"work done", func(s *proto.Session) { s.Work = &proto.WorkState{Phase: proto.WorkDone} }, none, idle, true},
		// The shapes closed sessions have in a real list: no host and no pane, whatever the status says.
		{"hostless, offline / offline", func(s *proto.Session) { s.Status, s.State = proto.StatusOffline, proto.StateOffline }, doneLong, idle, true},
		{"hostless, interrupted / unknown (cut off by a node restart)", func(s *proto.Session) { s.Status, s.State = proto.StatusInterrupted, proto.StateUnknown }, doneLong, idle, true},
		{"hostless, idle / idle", func(s *proto.Session) { s.Status, s.State = proto.StatusIdle, proto.StateIdle }, doneLong, idle, true},
		{"hostless, unknown / unknown", func(s *proto.Session) { s.Status, s.State = proto.StatusUnknown, proto.StateUnknown }, doneLong, idle, true},
		{"hostless, interrupted, on no to-do", func(s *proto.Session) { s.Status, s.State = proto.StatusInterrupted, proto.StateUnknown }, none, idle, true},

		{"switched off", func(*proto.Session) {}, none, 0, false},
		{"active two days ago", func(s *proto.Session) { s.UpdatedAt = now.Add(-2 * 24 * time.Hour) }, none, idle, false},
		{"its to-do done two days ago", func(*proto.Session) {}, link{onTodo: true, lastDone: now.Add(-2 * 24 * time.Hour)}, idle, false},
		{"restored by the user yesterday", func(s *proto.Session) { s.ArchiveChangedAt = ChangedAt(now.Add(-24 * time.Hour)) }, none, idle, false},
		{"no last step known", func(s *proto.Session) { s.UpdatedAt = time.Time{} }, none, idle, false},
		{"archived already", func(s *proto.Session) { s.Archived = true }, none, idle, false},
		{"linked to an open to-do", func(*proto.Session) {}, link{open: true, onTodo: true}, idle, false},
		{"linked to an open to-do and a done one", func(*proto.Session) {}, link{open: true, onTodo: true, lastDone: old}, idle, false},
		{"filed under a current direction", func(*proto.Session) {}, link{filed: true}, idle, false},
		{"filed under a current direction, its to-dos done", func(*proto.Session) {}, link{filed: true, onTodo: true, lastDone: old}, idle, false},
		{"assistant conversation", func(s *proto.Session) { s.Assistant = true }, none, idle, false},
		{"a review's reviewer", func(*proto.Session) {}, link{reviewer: true, onTodo: true, lastDone: old}, idle, false},
		{"a subagent's row", func(s *proto.Session) { s.IsSubagent = true }, none, idle, false},
		{"another tool's session", func(s *proto.Session) { s.SourceKind = "codex_app_server" }, none, idle, false},
		// Closed Codex threads and runtime sessions archive themselves too, in Persona alone (#25036).
		{"a closed Codex thread, the Codex App's too (#25286)", func(s *proto.Session) {
			s.Agent, s.SourceKind, s.AgentSurface, s.Status = "codex", "codex_history", transcript.SurfaceDesktop, proto.StatusOffline
		}, none, idle, true},
		{"a closed runtime session", func(s *proto.Session) {
			s.Agent, s.SourceKind, s.Status, s.State = "agy", proto.SourceRuntime, proto.StatusOffline, proto.StateOffline
		}, none, idle, true},
		{"a runtime session its runtime still lists as idle", func(s *proto.Session) {
			s.Agent, s.SourceKind, s.Status, s.State = "agy", proto.SourceRuntime, proto.StatusIdle, proto.StateIdle
		}, none, idle, false},
		{"the Claude desktop app's session, quiet in its sidebar", func(s *proto.Session) {
			s.Agent, s.AgentSurface, s.Status, s.State = "claude", transcript.SurfaceDesktop, proto.StatusOffline, proto.StateOffline
		}, doneLong, idle, false},
		{"a command-line session", func(s *proto.Session) { s.Agent, s.AgentSurface = "claude", transcript.SurfaceCLI }, none, idle, true},
		{"still open in a tab", func(s *proto.Session) { s.Status, s.PaneID = proto.StatusIdle, "w1:p1" }, none, idle, false},
		{"a tab without a status", func(s *proto.Session) { s.PaneID = "w1:p1" }, none, idle, false},
		{"working", func(s *proto.Session) { s.Status, s.State = proto.StatusWorking, proto.StateWorking }, none, idle, false},
		{"working by its state", func(s *proto.Session) { s.State = proto.StateWorking }, none, idle, false},
		{"working in the background", func(s *proto.Session) { s.BackgroundWorking = true }, none, idle, false},
		{"state unknown in a pane", func(s *proto.Session) { s.Status, s.State, s.PaneID = proto.StatusUnknown, proto.StateUnknown, "w1:p1" }, none, idle, false},
		{"state unknown in a host", func(s *proto.Session) { s.Status, s.State, s.Host = proto.StatusUnknown, proto.StateUnknown, "herdr" }, none, idle, false},
		{"idle in a host without a pane", func(s *proto.Session) { s.Status, s.State, s.Host = proto.StatusIdle, proto.StateIdle, "paseo" }, none, idle, false},
		{"hostless, interrupted, a card waits", func(s *proto.Session) {
			s.Status, s.State, s.PendingInteractions = proto.StatusInterrupted, proto.StateNeedsYou, 1
		}, doneLong, idle, false},
		{"hostless, interrupted, linked to an open to-do", func(s *proto.Session) { s.Status, s.State = proto.StatusInterrupted, proto.StateUnknown },
			link{open: true, onTodo: true}, idle, false},
		{"hostless, blocked", func(s *proto.Session) { s.Status = proto.StatusBlocked }, none, idle, false},
		{"another tool's, idle without a pane", func(s *proto.Session) {
			s.SourceKind, s.Status, s.State = "codex_app_server", proto.StatusIdle, proto.StateIdle
		}, none, idle, false},
		{"starting", func(s *proto.Session) { s.Starting = true }, none, idle, false},
		{"a card waits", func(s *proto.Session) { s.PendingInteractions = 1 }, doneLong, idle, false},
		{"needs you", func(s *proto.Session) { s.State = proto.StateNeedsYou }, doneLong, idle, false},
		{"queued input", func(s *proto.Session) { s.Queued = []string{"next"} }, doneLong, idle, false},
		{"background shell", func(s *proto.Session) { s.Background = []proto.BackgroundTask{{}} }, none, idle, false},
		{"subagent running", func(s *proto.Session) { s.Subagents = []proto.Subagent{{Running: true}} }, none, idle, false},
		{"workflow running", func(s *proto.Session) { s.Workflows = []proto.Workflow{{TaskID: "w", Running: true}} }, none, idle, false},
		{"loop", func(s *proto.Session) { s.Loop = &proto.LoopInfo{} }, none, idle, false},
		{"serving a port", func(s *proto.Session) { s.Ports = []proto.Port{{}} }, none, idle, false},
		{"a wake is due", func(s *proto.Session) { s.Work = &proto.WorkState{Phase: proto.WorkDone, WakeAt: wake} }, doneLong, idle, false},
		{"waits on the user's decision", func(s *proto.Session) { s.Work = &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser} }, doneLong, idle, false},
		{"waits for CI", func(s *proto.Session) { s.Work = &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal} }, doneLong, idle, false},
		{"asks something, on no to-do", func(s *proto.Session) { s.AwaitsReply = true }, none, idle, false},
	}
	for _, c := range cases {
		s := closedAutoAgent(old)
		s.LastText = "done"
		c.edit(&s)
		if got := AutoArchivable(s, now, c.idle, c.link.open, c.link.filed, c.link.onTodo, c.link.reviewer, c.link.lastDone); got != c.want {
			t.Errorf("%s: autoArchivable = %v, want %v", c.name, got, c.want)
		}
	}
}
