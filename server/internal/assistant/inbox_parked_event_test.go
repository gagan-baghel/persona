//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestInboxNotificationMatchesExactParkedObject(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	task := Todo{ID: "task-event", Supervision: &Supervision{State: reviewParked, Reviews: []TaskReview{{At: at, Verdict: reviewParked, WaitingOn: parkExternalEvent, Evidence: &ParkEvidence{Kind: parkExternalEvent, URL: "https://release.example.org/tickets/42"}}}}}
	for _, tc := range []struct {
		name, text           string
		old, ambiguous, want bool
	}{
		{name: "exact notification URL", text: "Release finished: https://release.example.org/tickets/42", want: true},
		{name: "different object", text: "https://release.example.org/tickets/420"},
		{name: "same number on another provider", text: "https://other.example.org/tickets/42"},
		{name: "bare number is not identity", text: "Ticket 42 finished"},
		{name: "older notification", text: "https://release.example.org/tickets/42", old: true},
		{name: "ambiguous tasks", text: "https://release.example.org/tickets/42", ambiguous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := newInboxForwardTodoIndex()
			idx.add(task, nil, nil)
			if tc.ambiguous {
				other := task
				other.ID = "other-task"
				idx.add(other, nil, nil)
			}
			it := &InboxItem{Source: "connector", Kind: KindBot, Preview: tc.text, UpdatedAt: at.Add(time.Second)}
			if tc.old {
				it.UpdatedAt = at.Add(-time.Second)
			}
			m, ok := idx.match(it)
			if ok != tc.want || ok && (!m.wait || m.todo.ID != task.ID) {
				t.Fatalf("match=%+v ok=%v", m, ok)
			}
		})
	}
}

func TestInboxParkedEventWakesSupervisorWithoutStartingWorker(t *testing.T) {
	s, f, task := newSupervisedService(t)
	holdDigest(s)
	agent := task.Agents[0]
	f.setSessions(agent.MachineID, proto.Session{MachineID: agent.MachineID, SessionID: agent.SessionID, Status: proto.StatusIdle, State: proto.StateIdle}, proto.Session{MachineID: agent.MachineID, SessionID: "conv1", Assistant: true, Status: proto.StatusIdle, State: proto.StateIdle})
	task.Supervision.State = reviewParked
	task.Supervision.Reviews = append(task.Supervision.Reviews, TaskReview{At: time.Now().Add(-time.Minute), Verdict: reviewParked, WaitingOn: parkExternalEvent})
	s.todos.mu.Lock()
	s.todos.todos[task.ID].Supervision = task.Supervision
	s.todos.mu.Unlock()
	it := &InboxItem{ID: "notification-42", Source: "connector", Last: "finished", Context: "Release finished; verify the approval before continuing."}
	envelope := formatInboxTodoForwardEnvelope(it, task, "https://release.example.org/tickets/42", todoForwardMatchLink)
	before := len(sentToAgent(f))
	result := s.deliverInboxForwardToTodo(t.Context(), it, task, "https://release.example.org/tickets/42", envelope, nil)
	if result.status != TodoForwardFallback || result.sessionID != "conv1" || !result.commitLedger {
		t.Fatalf("notification did not reach supervisor: %+v", result)
	}
	if !hasFallbackDelivery(s, f, "conv1", it.ID) {
		t.Fatal("notification evidence missing from supervisor delivery")
	}
	if len(sentToAgent(f)) != before {
		t.Fatal("parked worker was started before supervisor verification")
	}
	if todoNow(s, task.ID).Supervision.parking() == nil {
		t.Fatal("notification itself ended parking")
	}
}

func TestInboxNotificationOnlyCurrentSourceContentWakes(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	object := "https://release.example.org/tickets/42"
	task := Todo{ID: "task-current", Supervision: &Supervision{State: reviewParked, Reviews: []TaskReview{{At: at.Add(-time.Minute), Verdict: reviewParked, WaitingOn: parkExternalEvent, Evidence: &ParkEvidence{Kind: parkExternalEvent, URL: object}}}}}
	currentHeader := "[" + at.Format(time.RFC3339) + "] Release bot: "
	oldHeader := "[" + at.Add(-2*time.Minute).Format(time.RFC3339) + "] Release bot: "
	for _, tc := range []struct {
		name, source, context, bodyOf string
		mail, want                    bool
	}{
		{name: "current bot notification", source: "larkcli", context: "Source context" + larkCurrentMessages + currentHeader + object, want: true},
		{name: "background URL only", source: "larkcli", context: "Source context" + larkCurrentMessages + currentHeader + "Unrelated update" + larkBackground + oldHeader + object},
		{name: "earlier current message only", source: "larkcli", context: "Source context" + larkCurrentMessages + oldHeader + object + "\n" + currentHeader + "Unrelated update"},
		{name: "unframed bot context", source: "larkcli", context: object},
		{name: "verified newest mail body", source: "mail", context: object, bodyOf: "event-current", mail: true, want: true},
		{name: "old mail body", source: "mail", context: object, bodyOf: "previous-event", mail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := newInboxForwardTodoIndex()
			idx.add(task, nil, nil)
			item := &InboxItem{Source: tc.source, Kind: KindBot, Context: tc.context, UpdatedAt: at, Last: "event-current", BodyOf: tc.bodyOf}
			if tc.mail {
				item.Mail = &InboxMail{}
			}
			_, ok := idx.match(item)
			if ok != tc.want {
				t.Fatalf("current source match=%v want=%v", ok, tc.want)
			}
		})
	}
}

func TestMutedInboxOnlyExactWaitWakesSupervisor(t *testing.T) {
	for _, scenario := range []string{"exact", "runtime wait", "different object", "bare id", "old event", "no timestamp", "ordinary registered link", "manual done", "manual read", "visibility excluded", "ambiguous", "background only"} {
		t.Run(scenario, func(t *testing.T) {
			s, f, task := newSupervisedService(t)
			holdDigest(s)
			in := newFakeInbox()
			in.svc = s
			f.mu.Lock()
			f.inbox = in
			f.mu.Unlock()
			if err := s.inboxReady(t.Context()); err != nil {
				t.Fatal(err)
			}
			turnInboxTodoForwardOn(t, s)
			at := time.Now().UTC().Add(-time.Minute)
			object := "https://release.example.org/tickets/42"
			agent := task.Agents[0]
			f.setSessions(agent.MachineID, proto.Session{MachineID: agent.MachineID, SessionID: agent.SessionID, Status: proto.StatusIdle, State: proto.StateIdle}, proto.Session{MachineID: agent.MachineID, SessionID: "conv1", Assistant: true, Status: proto.StatusIdle, State: proto.StateIdle})
			task.Supervision.State = reviewParked
			task.Supervision.Reviews = append(task.Supervision.Reviews, TaskReview{At: at, Verdict: reviewParked, WaitingOn: parkExternalEvent, Evidence: &ParkEvidence{Kind: parkExternalEvent, URL: object}})
			if scenario == "ordinary registered link" {
				task.Supervision.State, task.Supervision.Reviews = "", nil
				task.PRURL = linkedPRURL
			}
			if scenario == "runtime wait" {
				task.Supervision.State, task.Supervision.Reviews = "", nil
				task.Phase, task.runtimeAt = assistantwire.TaskPhaseWaiting, at
				task.WaitState = &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Target: assistantwire.TaskWaitTarget{Ref: object}}
			}
			s.todos.mu.Lock()
			*s.todos.todos[task.ID] = task
			if scenario == "ambiguous" {
				other := task
				other.ID = "other-waiting-task"
				s.todos.todos[other.ID] = &other
			}
			s.todos.mu.Unlock()
			it := &InboxItem{ID: "muted-notification", Source: "connector", Kind: KindBot, Sender: "Release bot", Last: "finished", Preview: "Release update: " + object, UpdatedAt: at.Add(time.Second)}
			switch scenario {
			case "different object":
				it.Preview = object + "0"
			case "bare id":
				it.Preview = "Ticket 42 finished"
			case "old event":
				it.UpdatedAt = at.Add(-time.Second)
			case "no timestamp":
				it.UpdatedAt = time.Time{}
			case "ordinary registered link":
				it.Connector = &InboxConnector{URL: linkedPRURL}
			case "visibility excluded":
				it.VisibilityExcluded = true
			case "background only":
				it.Source, it.Preview = "larkcli", "Unrelated update"
				it.Context = larkCurrentMessages + "[" + it.UpdatedAt.Format(time.RFC3339) + "] Release bot: Unrelated update" + larkBackground + object
			}
			s.inbox.mu.Lock()
			s.inbox.items[it.ID] = it
			s.inbox.fileMuted(it, at.Add(2*time.Second), "Release bot")
			if scenario == "manual done" {
				it.done(at.Add(3*time.Second), "user")
			}
			if scenario == "manual read" {
				it.done(at.Add(3*time.Second), "read")
				s.inbox.chainAdd(it, InboxChainEntry{Kind: ChainDone, At: at.Add(3 * time.Second), By: "user"})
			}
			s.inbox.mu.Unlock()
			before := len(sentToAgent(f))
			s.forwardInboxToTodos(t.Context())
			want := scenario == "exact" || scenario == "runtime wait"
			if want {
				if it.TodoForward == nil || it.TodoForward.Status != TodoForwardFallback || !hasFallbackDelivery(s, f, "conv1", it.ID) {
					t.Fatalf("explicit muted wait did not reach supervisor: %+v", it.TodoForward)
				}
				if it.nowKey() != NowDoneMuted {
					t.Fatal("exception reopened an ordinary muted notification")
				}
				if scenario == "exact" && todoNow(s, task.ID).Supervision.parking() == nil {
					t.Fatal("notification was treated as completed approval")
				}
				forwardedAt := it.TodoForward.ForwardedAt
				s.forwardInboxToTodos(t.Context())
				if !it.TodoForward.ForwardedAt.Equal(forwardedAt) {
					t.Fatal("repeated sweep redelivered the same muted event")
				}
			} else if it.TodoForward != nil || hasFallbackDelivery(s, f, "conv1", it.ID) {
				t.Fatalf("ordinary or stale muted notification escaped: %+v", it.TodoForward)
			}
			if len(sentToAgent(f)) != before {
				t.Fatal("muted event started a worker before supervisor verification")
			}
		})
	}
}
