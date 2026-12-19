package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func interruptedWorkerFacts() Facts {
	return Facts{
		ID: "todo_interrupted", CreatedAt: hours(-5), UpdatedAt: hours(-2),
		Agents: []Agent{{MachineID: "box", SessionID: "interrupted", LinkedAt: at(hours(-4))}},
		Sessions: []proto.Session{{
			MachineID: "box", SessionID: "interrupted", Title: "Interrupted worker",
			State: proto.StateIdle, StateSince: hours(-2), TurnError: "API error: 503 Service Unavailable",
		}},
	}
}

func TestInterruptedRunSkipsArchivedOrDeletedSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		mark func(*proto.Session)
	}{
		{"archived", func(s *proto.Session) { s.Archived = true }},
		{"deleted", func(s *proto.Session) { s.SetDeleted(true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := interruptedWorkerFacts()
			tc.mark(&f.Sessions[0])

			t.Run("ordinary link", func(t *testing.T) {
				for _, v := range []assistantwire.TodoSummary{View(f, testNow), Views([]Facts{f}, testNow)[0]} {
					if v.Section != assistantwire.TodoListSectionTodo || v.Reason != assistantwire.TodoReasonRest {
						t.Errorf("view = %+v, want an idle to-do", v)
					}
				}
			})

			t.Run("canonical working line", func(t *testing.T) {
				canonical := f
				canonical.Canonical = &assistantwire.TodoDisplayState{Section: "working", Lifecycle: "open", ExecutionState: "running"}
				canonical.Agents = append(canonical.Agents, Agent{MachineID: "box", SessionID: "running", LinkedAt: at(hours(-5))})
				canonical.Sessions = append(canonical.Sessions, proto.Session{
					MachineID: "box", SessionID: "running", Title: "Running worker", State: proto.StateWorking,
				})
				v := View(canonical, testNow)
				if v.Section != assistantwire.TodoListSectionWorking || v.Line == nil ||
					!v.Line.HasKey(assistantwire.TodoLineKeyWorking) || v.Line.Args["run"] != "Running worker" {
					t.Errorf("view = %+v, line = %+v, want the running worker on the canonical Working row", v, v.Line)
				}
			})

			t.Run("pinned park card", func(t *testing.T) {
				f.Supervision = linkedParkFacts(f.ID).Supervision
				card := proto.Interaction{ID: "ix_read_only", MachineID: "box", SessionID: "interrupted",
					Kind: proto.IxPermission, CreatedAt: hours(-2)}
				f.Interactions = []proto.Interaction{card}
				for _, v := range []assistantwire.TodoSummary{View(f, testNow), Views([]Facts{f}, testNow)[0]} {
					if v.Reason != assistantwire.TodoReasonAgentAsks || len(v.Asks) != 1 || string(v.Asks[0].Interaction) != card.ID {
						t.Errorf("view = %+v, want the linked park card %q", v, card.ID)
					}
				}

				other := f
				other.ID, other.Supervision = "todo_other", nil
				f.Sessions[0].Todo = &proto.TodoRef{ID: other.ID}
				views := Views([]Facts{other, f}, testNow)
				if len(views[0].Asks) != 0 || len(views[1].Asks) != 1 || string(views[1].Asks[0].Interaction) != card.ID {
					t.Errorf("shared worker views = %+v, want the linked card only on %s", views, f.ID)
				}
			})
		})
	}
}

func TestExpiredUsageLimitYieldsToCleanWorkAfterGrace(t *testing.T) {
	f := interruptedWorkerFacts()
	f.Sessions[0].TurnErrorKind = proto.TurnErrorUsageLimit
	f.Sessions[0].TurnErrorResetsAt = at(hours(-1))
	f.Agents = append([]Agent{{MachineID: "box", SessionID: "clean", LinkedAt: at(hours(-3))}}, f.Agents...)
	f.Sessions = append(f.Sessions, proto.Session{MachineID: "box", SessionID: "clean", Title: "Clean worker",
		State: proto.StateUnread, StateSince: testNow.Add(-30 * time.Minute)})

	v := View(f, testNow)
	if v.Reason != assistantwire.TodoReasonFinishedUnseen || v.Line == nil || v.Line.Args["run"] != "Clean worker" {
		t.Fatalf("view = %+v, line = %+v, want the clean worker that finished after the grace period", v, v.Line)
	}
}

func TestInterruptedRunYieldsToNewerCleanWork(t *testing.T) {
	for _, mode := range []struct {
		name    string
		sup     *Supervision
		section assistantwire.TodoListSection
		reason  assistantwire.TodoReason
	}{
		{"unsupervised", nil, assistantwire.TodoListSectionNeedsYou, assistantwire.TodoReasonInterrupted},
		{"supervised", &Supervision{Supervisor: "conv_lead"}, assistantwire.TodoListSectionWorking, assistantwire.TodoReasonPersonaWorking},
	} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				linkedAt   time.Time
				finishedAt time.Time
				supersedes bool
			}{
				{"clean session linked after the error", hours(-1), hours(-3), true},
				{"later-linked run finished after the error", hours(-3), hours(-1), true},
				{"parallel sibling finished before the error", hours(-4), hours(-3), false},
				{"parallel sibling finished at the time of the error", hours(-4), hours(-2), false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					f := interruptedWorkerFacts()
					f.Supervision = mode.sup
					f.Agents = append([]Agent{{MachineID: "box", SessionID: "clean", LinkedAt: at(tc.linkedAt)}}, f.Agents...)
					f.Sessions = append(f.Sessions, proto.Session{MachineID: "box", SessionID: "clean", Title: "Clean worker",
						State: proto.StateUnread, StateSince: tc.finishedAt})

					section, reason, key, title, since := mode.section, mode.reason, assistantwire.TodoLineKeyInterrupted,
						f.Sessions[0].Title, f.Sessions[0].StateSince
					if tc.supersedes {
						section, reason, key, title, since = assistantwire.TodoListSectionJustFinished, assistantwire.TodoReasonFinishedUnseen,
							assistantwire.TodoLineKeyFinished, f.Sessions[1].Title, tc.finishedAt
					}
					v := View(f, testNow)
					if v.Section != section || v.Reason != reason || !v.Line.HasKey(key) ||
						v.Line.Args["run"] != title || !v.Since.Equal(since) {
						t.Errorf("view = %+v, line = %+v, want %s/%s, %s for %q since %v", v, v.Line, section, reason, key, title, since)
					}
				})
			}
		})
	}
}
