//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentviewwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentsListUserNeedsYou(t *testing.T) {
	for _, withViews := range []bool{true, false} {
		t.Run(fmt.Sprintf("views=%t", withViews), func(t *testing.T) {
			hub := newFakeHub()
			var sessions []proto.Session
			for index := range 10 {
				id := fmt.Sprintf("held-%d", index)
				session := proto.Session{SessionID: id, State: proto.StateNeedsYou}
				if withViews {
					session.SetView(&agentviewwire.AgentView{Phase: agentviewwire.AgentPhaseWorking})
				}
				sessions = append(sessions, session)
				hub.hubCards = append(hub.hubCards, proto.Interaction{ID: "card-" + id, MachineID: "box",
					SessionID: id, Kind: proto.IxPermission, Delegating: true})
			}
			terminal := proto.Session{SessionID: "terminal", State: proto.StateNeedsYou}
			if withViews {
				terminal.SetView(&agentviewwire.AgentView{Phase: agentviewwire.AgentPhaseNeedsYou, Counted: true})
			}
			hub.setSessions("box", append(sessions, terminal)...)
			service := newStorelessService(t, hub)
			list := func(args string) string {
				t.Helper()
				result := service.Tool(t.Context(), ToolCall{MachineID: "box", Name: "agents_list", Arguments: []byte(args)})
				if result.IsError || len(result.Content) != 1 {
					t.Fatalf("agents_list(%s): %+v", args, result)
				}
				return result.Content[0].Text
			}
			all := list(`{"state":"needs_you"}`)
			if strings.Count(all, "session_id=") != 11 || strings.Count(all, "interaction_id=card-held-") != 10 || list(`{}`) != all {
				t.Fatalf("default and needs_you must keep all waits and held cards:\n%s", all)
			}
			user := list(`{"state":"user_needs_you","limit":1}`)
			if strings.Count(user, "session_id=") != 1 || !strings.Contains(user, "session_id=terminal ") || strings.Contains(user, "held-") {
				t.Fatalf("expected just the terminal wait:\n%s", user)
			}
			if list(`{"state":"user_needs_you"}`) != user {
				t.Fatal("the badge filter must run before pagination")
			}
		})
	}
}

func TestAgentsListUserNeedsYouViewsAndMixedCards(t *testing.T) {
	hub := newFakeHub()
	held := proto.Session{SessionID: "held", State: proto.StateNeedsYou}
	held.SetView(&agentviewwire.AgentView{Phase: agentviewwire.AgentPhaseWorking})
	counted := proto.Session{SessionID: "counted", State: proto.StateWorking}
	counted.SetView(&agentviewwire.AgentView{Phase: agentviewwire.AgentPhaseNeedsYou, Counted: true})
	hub.setSessions("box", held, counted,
		proto.Session{SessionID: "muted", State: proto.StateNeedsYou},
		proto.Session{SessionID: "quiet", State: proto.StateNeedsYou, Quiet: true},
		proto.Session{SessionID: "mixed", State: proto.StateWorking},
		proto.Session{SessionID: "routed", State: proto.StateNeedsYou})
	hub.muted = map[string][]string{"box": {"muted"}}
	hub.hubCards = []proto.Interaction{
		{ID: "supervised", MachineID: "box", SessionID: "mixed", Kind: proto.IxPlan, Delegating: true},
		{ID: "open", MachineID: "box", SessionID: "mixed", Kind: proto.IxQuestion},
		{ID: "delegated", MachineID: "box", SessionID: "routed", Kind: proto.IxQuestion, Delegating: true},
	}
	service := newStorelessService(t, hub)
	got := service.describeAgents(t.Context(), userNeedsYou, "", "")
	if strings.Count(got, "session_id=") != 2 || !strings.Contains(got, "session_id=counted ") ||
		!strings.Contains(got, "session_id=mixed ") || strings.Count(got, "interaction_id=") != 1 || !strings.Contains(got, "interaction_id=open)") {
		t.Fatalf("expected the counted view and the mixed session's open card only:\n%s", got)
	}
}

func TestAgentsListDoneAndMutedUseTheSnapshotCategories(t *testing.T) {
	f := newFakeHub()
	now := time.Now()
	f.setSessions("box",
		proto.Session{SessionID: "done-recent", Title: "最近完成", State: proto.StateIdle, UpdatedAt: now.Add(-time.Hour),
			Work: &proto.WorkState{Phase: proto.WorkDone, Line: "修复并验证完成"}},
		proto.Session{SessionID: "done-old", Title: "一天前完成", State: proto.StateIdle, UpdatedAt: now.Add(-25 * time.Hour),
			Work: &proto.WorkState{Phase: proto.WorkDone, Line: "旧结论"}},
		proto.Session{SessionID: "done-muted", Title: "屏蔽的完成", State: proto.StateIdle, UpdatedAt: now,
			Work: &proto.WorkState{Phase: proto.WorkDone, Line: "屏蔽的结论"}},
		proto.Session{SessionID: "muted-need", Title: "屏蔽的提问", State: proto.StateNeedsYou, UpdatedAt: now},
		proto.Session{SessionID: "muted-idle", Title: "屏蔽的普通空闲", State: proto.StateIdle, UpdatedAt: now},
		proto.Session{SessionID: "plain-idle", Title: "普通空闲", State: proto.StateIdle, UpdatedAt: now},
		proto.Session{SessionID: "still-working", Title: "还在工作", State: proto.StateWorking, UpdatedAt: now,
			Work: &proto.WorkState{Phase: proto.WorkWorking}})
	f.muted = map[string][]string{"box": {"done-muted", "muted-need", "muted-idle"}}
	s := newStorelessService(t, f)

	done := s.describeAgents(context.Background(), "done", "", "")
	if !strings.Contains(done, "session_id=done-recent") || !strings.Contains(done, "work=done") ||
		!strings.Contains(done, "修复并验证完成") {
		t.Fatalf("the recent completion and its conclusion are not queryable:\n%s", done)
	}
	for _, unwanted := range []string{"done-old", "done-muted", "muted-need", "muted-idle", "plain-idle", "still-working"} {
		if strings.Contains(done, unwanted) {
			t.Errorf("state=done included %s:\n%s", unwanted, done)
		}
	}

	muted := s.describeAgents(context.Background(), "muted", "", "")
	for _, want := range []string{"session_id=done-muted", "session_id=muted-need", " · muted", "屏蔽的结论"} {
		if !strings.Contains(muted, want) {
			t.Errorf("state=muted lacks %q:\n%s", want, muted)
		}
	}
	for _, unwanted := range []string{"done-recent", "done-old", "muted-idle", "plain-idle", "still-working"} {
		if strings.Contains(muted, unwanted) {
			t.Errorf("state=muted included %s:\n%s", unwanted, muted)
		}
	}
}

// The snapshot gives finished-unread agents as a count with agents_list state=unread (#16606): that filter lists them
// with the work conclusion their snapshot row used to carry, and the default list stays as short as it was.
func TestAgentsListUnreadTellsTheConclusion(t *testing.T) {
	f := newFakeHub()
	now := time.Now()
	f.setSessions("box",
		proto.Session{SessionID: "unread-half", Title: "差线上验证", State: proto.StateUnread, UpdatedAt: now.Add(-time.Hour),
			Work: &proto.WorkState{Line: "没做完：还差线上验证"}, LastText: "先停在这里"},
		proto.Session{SessionID: "unread-plain", Title: "没有结论", State: proto.StateUnread, UpdatedAt: now, LastText: "写好了"},
		proto.Session{SessionID: "plain-idle", Title: "普通空闲", State: proto.StateIdle, UpdatedAt: now})
	s := newStorelessService(t, f)

	unread := s.describeAgents(context.Background(), "unread", "", "")
	for _, want := range []string{"session_id=unread-half", "    结论：没做完：还差线上验证\n", "session_id=unread-plain", "    最后说：写好了\n"} {
		if !strings.Contains(unread, want) {
			t.Errorf("state=unread lacks %q:\n%s", want, unread)
		}
	}
	if strings.Contains(unread, "plain-idle") {
		t.Errorf("state=unread included an idle agent:\n%s", unread)
	}
	if active := s.describeAgents(context.Background(), "active", "", ""); !strings.Contains(active, "session_id=unread-half") || strings.Contains(active, "结论：") {
		t.Errorf("the default list grew a conclusion line:\n%s", active)
	}
}
