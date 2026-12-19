//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestInboxAssociationRegisteredLinkPrecedesWaitingLink(t *testing.T) {
	const source = "https://forge.example.org/team/app/reviews/17"
	if canonical, _, ok := normalizeTaskLinkURL(source); ok {
		t.Fatalf("built-in provider normalized %q to %q. Use a URL layout no built-in provider recognizes", source, canonical)
	}
	idx := newInboxForwardTodoIndex()
	idx.add(Todo{ID: "registered"}, []repository.TaskRepository{
		{Links: []repository.TaskLink{{CanonicalURL: source, Kind: "merge_request"}}},
	}, nil)
	now := time.Now()
	idx.add(Todo{ID: "waiting", Phase: assistantwire.TaskPhaseWaiting, runtimeAt: now.Add(-time.Minute),
		WaitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal,
			Target: assistantwire.TaskWaitTarget{Ref: source}}}, nil, nil)
	it := InboxItem{Connector: &InboxConnector{URL: source + "#note-1"}, UpdatedAt: now}
	if m, ok := idx.match(&it); !ok || m.todo.ID != "registered" {
		t.Fatalf("registered object should win over the same waiting object: %+v, %v", m, ok)
	}
	it.Connector, it.Preview = nil, source
	// Quoted text never routes to a link registered only by an extension. Since #19421 it may wake the explicit
	// wait on that exact object (docs/assistant/inbox.md): the waiting task, marked as a wait match.
	if m, ok := idx.match(&it); ok && m.todo.ID == "registered" {
		t.Fatalf("a link registered only by an extension gained routing authority from quoted text: %+v", m)
	} else if !ok || m.todo.ID != "waiting" {
		t.Fatalf("quoted text did not wake the explicit wait on the same object: %+v, %v", m, ok)
	}
}

func TestInboxAssociationWaitLinkWakesAgent(t *testing.T) {
	for _, tc := range []struct {
		name, source, event, mode string
	}{
		{"terminal", "https://github.com/example/app/pull/42", "#issuecomment-17", "terminal"},
		{"terminal or review", "https://github.com/example/app/pull/42", "#issuecomment-18", "terminal_or_review"},
		{"external runtime wait", "https://forge.example.org/team/app/merge_requests/42", "#note-17", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newQuietService(t)
			ctx := t.Context()
			forwardInbox(t, s, f, nil)
			todo := agentTask(t, s, f)
			now := time.Now().UTC()
			s.todos.mu.Lock()
			row := s.todos.todos[todo.ID]
			if tc.mode == "" {
				row.Phase, row.runtimeAt = assistantwire.TaskPhaseWaiting, now.Add(-time.Minute)
				row.WaitState = &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal,
					Target: assistantwire.TaskWaitTarget{Ref: tc.source}, Reason: "Waiting for a change"}
			} else {
				row.Supervision = &Supervision{Supervisor: "conv1", State: reviewParked,
					Reviews: []TaskReview{{At: now.Add(-time.Minute), Verdict: reviewParked, Until: now.Add(time.Hour),
						WaitingOn: parkExternalEvent, Evidence: &ParkEvidence{Kind: parkExternalEvent, URL: tc.source, PREvent: tc.mode}}}}
			}
			s.todos.mu.Unlock()

			it := &InboxItem{ID: "test:comment", Kind: KindBot, Sender: "maintainer-bot", Last: "event-17",
				UpdatedAt: now, Connector: &InboxConnector{URL: tc.source + tc.event}}
			s.inbox.mu.Lock()
			s.inbox.items[it.ID] = it
			s.inbox.mu.Unlock()
			before := len(sentToAgent(f))
			s.forwardInboxToTodos(ctx)
			s.forwardInboxToTodos(ctx)
			got := len(sentToAgent(f)) - before
			if tc.mode != "" {
				// The PR poll wakes a wait on a PR event on that event alone (park_external_pr.go): a comment on the PR
				// reaches neither the worker nor the supervisor, and the park stays (#33392).
				if got != 0 || it.TodoForward != nil || todoNow(s, todo.ID).Supervision.parking() == nil {
					t.Fatalf("a comment on the waited PR was forwarded: %d to the worker, receipt %+v", got, it.TodoForward)
				}
				return
			}
			if got != 1 {
				t.Fatalf("worker got %d messages, want one", got)
			}
			if it.TodoForward == nil || it.TodoForward.TodoID != todo.ID || it.TodoForward.Status != TodoForwardSent {
				t.Fatalf("missing worker delivery receipt: %+v", it.TodoForward)
			}
		})
	}
}
