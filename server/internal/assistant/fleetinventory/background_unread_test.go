package fleetinventory_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/agentviewwire"
	"github.com/nwverse/persona/server/internal/assistant/fleetinventory"
	"github.com/nwverse/persona/server/internal/proto"
)

func resultRow() proto.Session {
	s := proto.Session{SessionID: "result", Status: proto.StatusDone, State: proto.StateUnread,
		StartedByPersona: true, LastText: "Done.", Title: "Archive audit", Cwd: "/project"}
	s.SetView(&agentviewwire.AgentView{Phase: agentviewwire.AgentPhaseDone})
	return s
}

func TestBackgroundUnreadEvidence(t *testing.T) {
	user := resultRow()
	user.Title = strings.Repeat("same ", 50)
	introduced := user
	introduced.SetAgentIntroduced(true)
	launch := introduced
	launch.SetCreationID("todo_scan")
	worker := launch
	worker.Todo = &proto.TodoRef{ID: "todo_scan"}
	mismatch := launch
	mismatch.Todo = &proto.TodoRef{ID: "todo_other"}
	routine := user
	routine.SourceKind = proto.SourceRuntime
	run := routine
	run.Hierarchy = &proto.SessionHierarchy{ScheduledRun: true, View: user.View()}
	unowned := run
	unowned.StartedByPersona = false
	wake := routine
	wake.WokeByTask = true
	child := resultRow()
	child.IsSubagent, child.StartedByPersona = true, false
	child.Title, child.LastText = "", ""
	dispatched := resultRow()
	dispatched.ParentSessionID = "leader"
	dispatched.SetSubagentProvenance("", "", proto.SubagentOriginDispatch)
	missing := dispatched
	missing.ParentSessionID = ""
	for _, tc := range []struct {
		name string
		row  proto.Session
		want bool
	}{
		{"template", user, false}, {"same project", routine, false}, {"broad only", introduced, false},
		{"unlinked", launch, false}, {"reassigned", mismatch, false}, {"exact task", worker, true},
		{"runtime with envelope", run, true}, {"unknown initiator", unowned, false}, {"wake alone", wake, false},
		{"native without prompt", child, true}, {"dispatch", dispatched, true}, {"missing parent", missing, false},
	} {
		if got := fleetinventory.BackgroundUnread(&tc.row); got != tc.want {
			t.Errorf("%s = %t", tc.name, got)
		}
	}
}

func TestBackgroundUnreadAbstainsOnConflicts(t *testing.T) {
	for name, change := range map[string]func(*proto.Session){
		"user":      func(s *proto.Session) { s.Origin = "user" },
		"channel":   func(s *proto.Session) { s.Channels = []string{"chat"} },
		"extension": func(s *proto.Session) { s.OpenedBy = "example" },
		"manual":    func(s *proto.Session) { s.TitleManual = true },
		"handoff":   func(s *proto.Session) { s.Title = "Handoff: next steps" },
		"mention":   func(s *proto.Session) { s.Title = " @owner" },
		"command":   func(s *proto.Session) { s.Title = "/start" },
		"external":  func(s *proto.Session) { s.SetExternalTurn(true) },
		"followup":  func(s *proto.Session) { s.Hierarchy.RuntimeFollowup = true },
		"question":  func(s *proto.Session) { s.AwaitsReply = true },
		"asks":      func(s *proto.Session) { s.Asks = "Continue?" },
		"approval":  func(s *proto.Session) { s.PendingInteractions = 1 },
		"handover":  func(s *proto.Session) { s.Origin = "handover" },
		"waiting":   func(s *proto.Session) { s.Work = &proto.WorkState{On: proto.WaitUser} },
		"blocked":   func(s *proto.Session) { s.Status = proto.StatusBlocked },
		"child":     func(s *proto.Session) { s.SetFold("", "", "", &proto.SessionChildren{NeedsYou: 1}) },
		"error":     func(s *proto.Session) { s.TurnErrorCode = "unavailable" },
		"unknown":   func(s *proto.Session) { s.SetView(nil) },
		"queued":    func(s *proto.Session) { s.Queued = []string{"continue"} },
		"closed":    func(s *proto.Session) { s.Archived = true },
		"missing input": func(s *proto.Session) {
			s.Work = &proto.WorkState{Closeout: &proto.Closeout{Status: proto.CloseoutDone, Missing: "review"}}
		},
	} {
		for _, native := range []bool{true, false} {
			s := resultRow()
			s.IsSubagent, s.SourceKind, s.Hierarchy.ScheduledRun = native, proto.SourceRuntime, !native
			change(&s)
			if fleetinventory.BackgroundUnread(&s) {
				t.Errorf("%s suppressed (native %t)", name, native)
			}
		}
	}
}

func BenchmarkBackgroundUnread(b *testing.B) {
	row := resultRow()
	row.SourceKind, row.Hierarchy.ScheduledRun = proto.SourceRuntime, true
	b.ReportAllocs()
	for b.Loop() {
		fleetinventory.BackgroundUnread(&row)
	}
}

func TestBackgroundUnreadHandoffsOverrideLaunch(t *testing.T) {
	for _, heading := range []string{
		"交接：", "主动交接　", "请接手", "主动接手：", "引き継ぎ：", // i18n-ignore: incoming headings
		"**Hand-off** ", "Handover: ", "HANDOFF — ", "Hand over: ", "Hand‑off：", "## Handoff / ",
	} {
		for _, field := range []string{"title", "reply", "summary"} {
			s := resultRow()
			s.SourceKind, s.Hierarchy.ScheduledRun = proto.SourceRuntime, true
			text := heading + "Example"
			switch field {
			case "title":
				s.Title = text
			case "reply":
				s.LastText = text
			case "summary":
				s.Work = &proto.WorkState{Phase: proto.WorkDone, Line: text}
			}
			if fleetinventory.BackgroundUnread(&s) {
				t.Errorf("hidden %q in %s", heading, field)
			}
		}
	}
}

func TestBackgroundUnreadOwnerTakeover(t *testing.T) {
	original := resultRow()
	original.SourceKind, original.Hierarchy.ScheduledRun = proto.SourceRuntime, true
	for _, tc := range []struct{ enabled, unattended, want bool }{
		{false, true, false}, {true, true, true}, {true, false, false}, {false, true, false},
	} {
		list := []proto.Session{original}
		fleetinventory.ProjectBackgroundUnread(list, tc.enabled, func(id string) bool { return id == original.SessionID && tc.unattended })
		row := &list[0]
		if row.BackgroundUnread() != tc.want || row.IsAgentIntroduced() || row.Hierarchy.ScheduledRun ||
			row.State != proto.StateUnread || row.Archived || !row.SeenAt.IsZero() || !original.Hierarchy.ScheduledRun {
			t.Fatalf("projection %+v: %+v", tc, row)
		}
	}
	original.IsSubagent = true
	list := []proto.Session{original}
	fleetinventory.ProjectBackgroundUnread(list, true, func(string) bool { return false })
	if list[0].BackgroundUnread() || !list[0].IsSubagent {
		t.Fatal("owner takeover must preserve native identity")
	}
}

func TestSingleTurnDispatch(t *testing.T) {
	base := resultRow()
	base.SourceKind, base.StartedByPersona = proto.SourceRuntime, false
	base.Hierarchy.RuntimeDispatch = true
	for name, edit := range map[string]func(*proto.Session){
		"missing evidence": func(s *proto.Session) { s.Hierarchy.RuntimeDispatch = false },
		"terminal":         func(s *proto.Session) { s.SourceKind = "" },
		"scheduler alone":  func(s *proto.Session) { s.Hierarchy.RuntimeDispatch = false; s.Hierarchy.ScheduledRun = true },
		"manual":           func(s *proto.Session) { s.TitleManual = true },
		"external":         func(s *proto.Session) { s.SetExternalTurn(true) },
		"owner":            func(s *proto.Session) { s.OpenedBy = "owner" },
		"handoff":          func(s *proto.Session) { s.Title = "Handover: review" },
		"follow-up":        func(s *proto.Session) { s.Hierarchy.RuntimeFollowup = true },
		"approval":         func(s *proto.Session) { s.PendingInteractions = 1 },
		"question":         func(s *proto.Session) { s.LastText = "May I proceed?" },
		"error":            func(s *proto.Session) { s.TurnError = "failed" },
		"empty":            func(s *proto.Session) { s.LastText = "" },
		"task":             func(s *proto.Session) { s.Todo = &proto.TodoRef{ID: "owner-task"} },
	} {
		row, h := base, *base.Hierarchy
		row.Hierarchy = &h
		edit(&row)
		if fleetinventory.BackgroundUnread(&row) {
			t.Errorf("hid %s", name)
		}
	}
	for _, tc := range []struct{ on, unattended, want bool }{
		{false, true, false}, {true, true, true}, {true, false, false}, {false, true, false},
	} {
		rows := []proto.Session{base}
		fleetinventory.ProjectBackgroundUnread(rows, tc.on, func(string) bool { return tc.unattended })
		r := rows[0]
		if r.BackgroundUnread() != tc.want || r.IsAgentIntroduced() || r.StartedByPersona || r.Archived || r.State != proto.StateUnread ||
			!r.SeenAt.IsZero() || r.Hierarchy.RuntimeDispatch || !base.Hierarchy.RuntimeDispatch {
			t.Errorf("incorrect projection for %+v", tc)
		}
	}
}
