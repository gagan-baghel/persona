//go:build !assistant_shard || assistant_task

package assistant

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// The overlap judge deliberately returns no match. Exact titles and declared
// conflicts must not silently fall through to advisory-only duplicate hints.
func TestDoneAgentFollowupWithoutSemanticMatch(t *testing.T) {
	for _, match := range []string{"same title", "declared conflict", "matched done Agent"} {
		for _, state := range []string{proto.StateIdle, proto.StateUnread} {
			t.Run(match+"/"+state, func(t *testing.T) {
				s, f, _ := briefService(t, "Add a requirement to the existing feature")
				todo, err := s.createTodo(t.Context(), "Extend the chart comparison", "", "conv1", "")
				if err != nil {
					t.Fatal(err)
				}
				const sid = "original-done-session"
				if err := s.linkTodoAgent(t.Context(), todo.ID, "box", sid, "Chart", "/code/app", "claude"); err != nil {
					t.Fatal(err)
				}
				f.setSessions("box", proto.Session{MachineID: "box", SessionID: sid, Cwd: "/code/app", Agent: "claude", Status: proto.StatusDone, State: state, Capabilities: &proto.SessionCapabilities{Read: true, Send: true, StopCause: proto.StopTaskCompleted}})
				title := "Extend the chart comparison"
				var distinct []TaskDistinctFrom
				if match == "declared conflict" || match == "matched done Agent" {
					title = "Add the next chart comparison"
				}
				if match == "declared conflict" {
					f.mu.Lock()
					f.dispatchMatch = `{"candidate":1,"proposed_evidence":"chart comparison","existing_evidence":"chart comparison"}`
					f.mu.Unlock()
				}

				// An explicit request already finds the original task even in the old guard.
				// This case independently exposes the done-availability bypass.
				if match == "matched done Agent" {
					err := s.checkDispatchReuse(t.Context(), "conv1", PlanTask{Title: title, DistinctFrom: distinct}, &BriefRequest{Text: todo.ID})
					if err == nil || !strings.Contains(err.Error(), sid) {
						t.Fatalf("done Agent not reusable: %v", err)
					}
					return
				}
				got, refused := tool(t, s, "task_plan", briefTask(map[string]any{"title": title, "prompt": "Inspect the chart requirement", "readonly": true, "distinct_from": distinct}))
				if !refused {
					t.Fatalf("advisory-only dispatch accepted: %s", got)
				}
				for _, word := range []string{todo.ID, sid, "agent_send", "resume=true", "task_scope"} {
					if !strings.Contains(got, word) {
						t.Fatalf("missing %q: %s", word, got)
					}
				}
				if todoCount(s) != 1 || len(f.started()) != 0 {
					t.Fatal("refusal dispatched work")
				}
			})
		}
	}
}

func TestDoneAgentFollowupAfterUserCheckAndSendTask(t *testing.T) {
	s, f, todo := acceptedForUserCheck(t)
	// The shared verification fixture uses a short synthetic ID; normalize it to
	// a realistic canonical ID before exercising public Agent tools.
	const sid = "original-done-session"
	s.todos.mu.Lock()
	delete(s.todos.activeBySession, [2]string{todo.Agents[0].MachineID, todo.Agents[0].SessionID})
	s.todos.todos[todo.ID].Agents[0].SessionID = sid
	s.todos.activeBySession[[2]string{todo.Agents[0].MachineID, sid}] = todo.ID
	s.todos.mu.Unlock()
	todo = todoNow(s, todo.ID)
	f.mu.Lock()
	c := f.sessions["box"][0]
	f.mu.Unlock()
	c.SessionID = sid
	f.setSessions("box", c)

	criteria := append(append([]string{}, todo.Supervision.DoneWhen...), "The comparison includes the additional series")
	agent := todo.Agents[0]
	got, refused := tool(t, s, "agent_send", map[string]any{"machine": agent.MachineID, "session_id": agent.SessionID, "text": "Extend the chart comparison", "task": map[string]any{"done_when": criteria}})
	if refused || strings.Contains(got, "NOT changed") {
		t.Fatalf("scope expansion failed: %v %s", refused, got)
	}
	cur := todoNow(s, todo.ID)
	if cur.Supervision.state(cur) == reviewUserCheck || len(cur.Supervision.DoneWhen) != len(criteria) {
		t.Fatalf("not reopened: %+v", cur)
	}
	startsBefore := len(f.started())
	f.setSessions(agent.MachineID, proto.Session{MachineID: agent.MachineID, SessionID: agent.SessionID, Cwd: agent.Cwd, Agent: "claude", Status: proto.StatusDone, State: proto.StateUnread})
	got, refused = tool(t, s, "task_plan", briefTask(map[string]any{"title": todo.Title, "readonly": true}))
	if !refused || !strings.Contains(got, agent.SessionID) || !strings.Contains(got, "resume=true") {
		t.Fatalf("post-user_check done Agent bypassed guard: %v %s", refused, got)
	}
	if todoCount(s) != 1 || len(f.started()) != startsBefore {
		t.Fatal("created a replacement task or Agent")
	}
}

// An accepted explanation is local to its declared task. It must not exempt
// other overlapping work from the original request/Inbox/semantic checks.
func TestDispatchSeparationDoesNotHideOtherWork(t *testing.T) {
	for _, accepted := range []string{"unavailable", "independent"} {
		for _, match := range []string{"inbox", "request", "semantic"} {
			t.Run(accepted+"/"+match, func(t *testing.T) {
				s, f, _ := briefService(t, "Reproduce the landscape login crash")
				cleared, err := s.createTodo(t.Context(), "Reproduce the landscape login crash", "", "conv1", "")
				if err != nil {
					t.Fatal(err)
				}
				blocked, err := s.createTodo(t.Context(), "Fix the landscape crash on login", "", "conv1", "")
				if err != nil {
					t.Fatal(err)
				}
				if err := s.linkTodoAgent(t.Context(), blocked.ID, "box", "blocked-session", "login", "/code/app", "claude"); err != nil {
					t.Fatal(err)
				}
				sessions := []proto.Session{{MachineID: "box", SessionID: "blocked-session", Status: proto.StatusDone, State: proto.StateUnread, Agent: "claude"}}
				if accepted == "independent" {
					if err := s.linkTodoAgent(t.Context(), cleared.ID, "box", "independent-session", "independent", "/code/validation", "claude"); err != nil {
						t.Fatal(err)
					}
					sessions = append(sessions, proto.Session{MachineID: "box", SessionID: "independent-session", Status: proto.StatusIdle, State: proto.StateIdle, Agent: "claude"})
				}
				f.setSessions("box", sessions...)
				f.mu.Lock()
				if match == "semantic" {
					f.dispatchMatch = similarityReply
				}
				f.mu.Unlock()
				request := BriefRequest{Text: "Reproduce the landscape login crash", Conversation: "conv1", MessageID: "m1"}
				over := map[string]any{"title": "Reproduce the landscape login crash", "prompt": "Reproduce the landscape login crash", "distinct_from": []TaskDistinctFrom{{TodoID: cleared.ID, Reason: "Independent validation in a separate checkout"}}}
				switch match {
				case "inbox":
					item := taskInboxItem(t, s, "example:dispatch-separation", "server", "conv1")
					s.todos.mu.Lock()
					s.todos.todos[blocked.ID].InboxItem = item.ID
					s.todos.mu.Unlock()
					over["inbox_item"] = item.ID
				case "request":
					s.briefFor(t.Context(), briefRecord{Request: &request, StartedBy: briefByOwner}, blocked, nil, 0)
				}
				got, refused := tool(t, s, "task_plan", briefTask(over))
				if !refused || !strings.Contains(got, blocked.ID) || !strings.Contains(got, "blocked-session") {
					t.Fatalf("accepted %s declaration hid %s match: %v %s", accepted, match, refused, got)
				}
				if todoCount(s) != 2 || len(f.started()) != 0 {
					t.Fatal("separation exemption dispatched other overlapping work")
				}
			})
		}
	}
}
