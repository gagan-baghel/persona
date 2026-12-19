//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestInboxTaskRepositoryLinksOverrideProse(t *testing.T) {
	ctx := t.Context()
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	in := newFakeInbox()
	f.inbox, in.svc = in, s
	if err := s.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	const base = "https://github.com/example/project"
	task := supervisedTodo(t, s, "Review the change, compare #15 and #16")
	setNotes(s, task.ID, base+"/pull/14#discussion_r1 and example/project#15")
	links := []repository.LinkInput{
		{URL: base + "/pull/12"},
		{URL: base + "/issues/13"},
		{URL: base + "/pull/14", Role: repository.LinkRoleReference},
		{URL: base + "/issues/15", Role: repository.LinkRoleReference},
	}
	if _, _, err := st.ImportTodoRepositoryLinkDetails(ctx, task.ID, links, "explicit"); err != nil {
		t.Fatal(err)
	}
	legacy := supervisedTodo(t, s, "Follow example/project PR #12")
	refOnly := supervisedTodo(t, s, "Follow example/project PR #18 and issue #19")
	if _, _, err := st.ImportTodoRepositoryLinkDetails(ctx, refOnly.ID, []repository.LinkInput{
		{URL: base + "/pull/18", Role: repository.LinkRoleReference},
	}, "explicit"); err != nil {
		t.Fatal(err)
	}
	boundOnly := supervisedTodo(t, s, "Review the release")
	if _, _, err := st.ImportTodoRepositoryLinks(ctx, boundOnly.ID, []string{base + "/pull/20"}, "explicit"); err != nil {
		t.Fatal(err)
	}

	delivery := githubItem("github:delivery", "pull", "12")
	issue := githubItem("github:issue", "issues", "13")
	prRef := githubItem("github:pr-ref", "pull", "14")
	issueRef := githubItem("github:issue-ref", "issues", "15")
	issueRef.Context = "Also see " + base + "/issues/13"
	unbound := githubItem("github:unbound", "pull", "16")
	bareRef := githubItem("github:bare-ref", "pull", "18")
	legacyBare := githubItem("github:legacy-bare", "issues", "19")
	release := githubItem("github:release", "pull", "20")
	prRef.Agent = &InboxAgent{TodoID: task.ID} // a link created before the reference role was enforced
	putItems(s, delivery, issue, prRef, issueRef, unbound, bareRef, legacyBare, release)

	for _, enabled := range []bool{false, true, false} {
		setSettings(t, s, func(v *Settings) { v.TodosV2 = &enabled })
		s.linkInboxTaskURLs(ctx)
		for item, want := range map[*InboxItem]string{
			delivery: task.ID, issue: task.ID, legacyBare: refOnly.ID, release: boundOnly.ID,
			prRef: "", issueRef: "", unbound: "", bareRef: "",
		} {
			if got := linkedTo(s, item); got != want {
				t.Errorf("todos_v2=%v: %s routed to %q, want %q (competing legacy task %s)", enabled, item.ID, got, want, legacy.ID)
			}
		}
	}
}

// Exercise the production pass: matching must not depend on triage, the twin, or a model response.
func TestInboxTaskURLRouting(t *testing.T) {
	const pr = "https://github.com/example/project/pull/123"
	now := time.Now()
	for _, c := range []struct {
		name, field, link                                       string
		enabled, noMatch, done, ambiguous, existing, signalsOff bool
	}{
		{name: "PR URL with twin off", field: "pr_url", link: pr + "#issuecomment-456"},
		{name: "PR from title only", field: "title", link: pr + "?notification_referrer_id=1#discussion_r456", noMatch: true},
		{name: "PR from notes only", field: "notes", link: pr + "/", noMatch: true},
		{name: "issue", field: "issue", link: "https://github.com/example/project/issues/456#issuecomment-789"},
		{name: "context", field: "context", link: pr},
		{name: "preview", field: "preview", link: pr},
		{name: "item title", field: "item title", link: pr},
		{name: "delivery with markdown punctuation", field: "pr_url", link: pr + "#discussion_r456)."},
		{name: "stale link from PR notes", field: "notes", link: pr, existing: true, noMatch: true},
		{name: "twin on skips judge", field: "pr_url", link: pr, enabled: true},
		{name: "completed", field: "pr_url", link: pr, done: true, noMatch: true},
		{name: "different repository", field: "pr_url", link: "https://github.com/other/project/pull/123", noMatch: true},
		{name: "different host", field: "pr_url", link: "https://git.example.com/example/project/pull/123", noMatch: true},
		{name: "issue and PR share GitHub's numbers", field: "pr_url", link: "https://github.com/example/project/issues/123"},
		{name: "number boundary", field: "pr_url", link: pr + "4", noMatch: true},
		{name: "bare number", field: "pr_url", link: "#123", noMatch: true},
		{name: "ambiguous tasks", field: "pr_url", link: pr, ambiguous: true, noMatch: true},
		{name: "forwarding off still links", field: "pr_url", link: pr, signalsOff: true},
		{name: "existing link receives new content", field: "pr_url", link: pr, existing: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			s, f := newQuietService(t)
			s.superviseTimes.gather = time.Hour
			in := newFakeInbox()
			f.inbox, in.svc = in, s
			h := &inboxHub{Service: s, f: f, in: in}
			if err := s.inboxReady(ctx); err != nil {
				t.Fatal(err)
			}
			h.setConfig(func(cfg *assistantwire.InboxConfig) { cfg.Agent.Enabled = c.enabled })
			if !c.signalsOff {
				turnInboxSignalsOn(t, s)
			}
			todo := supervisedTodo(t, s, "Review the change")
			s.todos.mu.Lock()
			task := s.todos.todos[todo.ID]
			switch c.field {
			case "title":
				task.Title = "Review " + pr
			case "notes":
				task.Notes = "See [change](" + pr + ")."
			case "issue":
				task.Notes = "https://github.com/example/project/issues/456"
			default:
				task.PRURL = pr
			}
			if c.done {
				task.DoneAt = &now
			}
			s.todos.mu.Unlock()
			if c.ambiguous {
				other := supervisedTodo(t, s, "Another task")
				setTodoPRURL(s, pr, other)
			}
			model, calls := captureModel(t, `{"task_id":"wrong-task"}`)
			in.setModel(model)
			it := &InboxItem{ID: "github:comment", Source: "github", Kind: KindMention, Title: "New review comment", Last: "comment-456", UpdatedAt: now,
				Context: "A review comment arrived", Connector: &InboxConnector{URL: c.link}}
			switch c.field {
			case "context":
				it.Connector = nil
				it.Context = "Review [comment](" + c.link + ")"
			case "preview":
				it.Connector = nil
				it.Preview = c.link
			case "item title":
				it.Connector = nil
				it.Title = c.link
			}
			if c.enabled {
				it.Tier, it.TriagedAt = TierAction, it.Last
			}
			if c.existing {
				it.Agent = &InboxAgent{TodoID: todo.ID}
			}
			s.inbox.mu.Lock()
			s.inbox.items[it.ID] = it
			s.inbox.mu.Unlock()
			s.handPass(ctx)
			s.inbox.mu.Lock()
			linked := it.Agent != nil && it.Agent.TodoID == todo.ID
			s.inbox.mu.Unlock()
			if linked == c.noMatch {
				t.Fatalf("linked=%v, want %v; agent=%+v", linked, !c.noMatch, it.Agent)
			}
			if got := calls(); len(got) != 0 {
				t.Fatalf("deterministic pass called the judge %d times", len(got))
			}
			g, raised := pendingInbox(s, todo.ID)
			if raised != (!c.noMatch && !c.signalsOff) {
				t.Fatalf("supervisor signal=%v, want %v: %+v", raised, !c.noMatch && !c.signalsOff, g)
			}
			if raised && g.Inbox.Item != it.ID {
				t.Fatalf("signal item=%q", g.Inbox.Item)
			}
			if !c.enabled && it.Handling != nil {
				t.Fatalf("routing started handling with twin off: %+v", it.Handling)
			}
		})
	}
}

// The event entry point must schedule a routing pass even when no twin work is queued.
func TestInboxTaskURLRoutingStartsWithTwinOff(t *testing.T) {
	ctx := context.Background()
	s, f := newQuietService(t)
	turnInboxSignalsOn(t, s)
	in := newFakeInbox()
	f.inbox, in.svc = in, s
	if err := s.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	todo := supervisedTodo(t, s, "Review the change")
	setTodoPRURL(s, "https://github.com/example/project/pull/123", todo)
	it := &InboxItem{ID: "github:real-comment", Source: "github", Kind: KindMention, Title: "Review comment", Sender: "Reviewer", Last: "1", UpdatedAt: time.Now(),
		Connector: &InboxConnector{URL: "https://github.com/example/project/pull/123#issuecomment-456"}}
	s.inbox.mu.Lock()
	s.inbox.items[it.ID] = it
	s.inbox.mu.Unlock()
	s.handInbox(ctx)
	waitFor(t, "the task supervisor receives the comment", func() bool {
		for _, notice := range f.notices() {
			if strings.Contains(notice, it.ID) {
				return true
			}
		}
		return false
	})
	s.handInbox(ctx)
	s.inbox.handing.Lock()
	s.inbox.handing.Unlock()
	if len(f.notices()) != 1 {
		t.Fatalf("repeated pass duplicated supervisor notice: %v", f.notices())
	}
}

// With no unique URL match, the original judge still gets the event and can link it.
func TestInboxTaskURLJudgeFallback(t *testing.T) {
	for _, ambiguous := range []bool{false, true} {
		t.Run(map[bool]string{false: "no URL", true: "ambiguous URL"}[ambiguous], func(t *testing.T) {
			ctx := context.Background()
			h := agentHub(t)
			todo, err := h.Service.createTodo(ctx, "Review the change", "", "conv1", "")
			if err != nil {
				t.Fatal(err)
			}
			it := actionItem("github:fallback", time.Now())
			if ambiguous {
				other, err := h.Service.createTodo(ctx, "Another change", "", "conv1", "")
				if err != nil {
					t.Fatal(err)
				}
				h.Service.todos.mu.Lock()
				for _, id := range []string{todo.ID, other.ID} {
					h.Service.todos.todos[id].PRURL = "https://github.com/example/project/pull/123"
				}
				h.Service.todos.mu.Unlock()
				it.Connector = &InboxConnector{URL: "https://github.com/example/project/pull/123#discussion_r456"}
			}
			h.setConfig(func(cfg *assistantwire.InboxConfig) { cfg.Agent.Enabled = true })
			model, calls := captureModel(t, `{"task_id":"`+todo.ID+`","evidence":"Review the change"}`)
			h.in.setModel(model)
			h.Service.inbox.mu.Lock()
			h.Service.inbox.items[it.ID] = it
			h.Service.inbox.mu.Unlock()
			h.Service.handPass(ctx)
			if it.Agent == nil || it.Agent.TodoID != "" {
				t.Fatalf("unconfirmed judge fallback should not populate TodoID: %+v", it.Agent)
			}
			if got := calls(); len(got) != 1 {
				t.Fatalf("judge calls=%d, want 1", len(got))
			}
		})
	}
}

// Two different items on one task must count only new messages across repeated passes.
func TestInboxTaskURLRepeatedPassCountsOnce(t *testing.T) {
	ctx := context.Background()
	h := agentHub(t)
	turnInboxSignalsOn(t, h.Service)
	h.Service.superviseTimes.gather = time.Hour
	todo := supervisedTodo(t, h.Service, "Review the change")
	h.Service.todos.mu.Lock()
	h.Service.todos.todos[todo.ID].PRURL = "https://github.com/example/project/pull/123"
	h.Service.todos.mu.Unlock()
	h.Service.inbox.mu.Lock()
	for _, id := range []string{"github:first", "github:second"} {
		h.Service.inbox.items[id] = &InboxItem{ID: id, Kind: KindMention, Last: "1", Connector: &InboxConnector{URL: "https://github.com/example/project/pull/123"}}
	}
	h.Service.inbox.mu.Unlock()
	h.Service.handPass(ctx)
	if g, ok := pendingInbox(h.Service, todo.ID); !ok || g.Inbox.Count != 2 {
		t.Fatalf("first pass: %+v, %v", g.Inbox, ok)
	}
	h.Service.handPass(ctx)
	if g, ok := pendingInbox(h.Service, todo.ID); !ok || g.Inbox.Count != 2 {
		t.Fatalf("repeat pass: %+v, %v", g.Inbox, ok)
	}
	h.Service.inbox.mu.Lock()
	h.Service.inbox.items["github:first"].Last = "2"
	h.Service.inbox.mu.Unlock()
	h.Service.handPass(ctx)
	if g, ok := pendingInbox(h.Service, todo.ID); !ok || g.Inbox.Count != 3 {
		t.Fatalf("new comment: %+v, %v", g.Inbox, ok)
	}
}

func TestInboxTaskURLRoutingKeepsTheTwinsAgeLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hours int
		age   time.Duration
	}{
		{"default limit", 0, 48 * time.Hour},
		{"configured limit", 2, 3 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			h := agentHub(t)
			h.setConfig(func(c *assistantwire.InboxConfig) {
				c.Agent.Enabled, c.Agent.MaxAgeHours = false, tc.hours
			})
			todo := supervisedTodo(t, h.Service, "Review the change")
			h.Service.todos.mu.Lock()
			h.Service.todos.todos[todo.ID].PRURL = "https://github.com/example/project/pull/123"
			h.Service.todos.mu.Unlock()
			model, calls := captureModel(t, `{"task_id":"wrong-task"}`)
			h.in.setModel(model)
			it := actionItem("github:old-review", time.Now().Add(-tc.age))
			it.Connector = &InboxConnector{URL: "https://github.com/example/project/pull/123#issuecomment-456"}
			h.Service.inbox.mu.Lock()
			h.Service.inbox.items[it.ID] = it
			h.Service.inbox.mu.Unlock()
			h.Service.handPass(ctx)
			if it.Agent == nil || it.Agent.TodoID != todo.ID || it.Handling != nil {
				t.Fatalf("old message was not linked without starting work: %+v / %+v", it.Agent, it.Handling)
			}
			h.setConfig(func(c *assistantwire.InboxConfig) { c.Agent.Enabled = true })
			h.Service.handPass(ctx)
			if it.Handling != nil || it.Agent.Of != "" || it.Agent.StartedAt != nil || it.Agent.SessionID != "" {
				t.Fatalf("enabling the twin processed old backlog: %+v / %+v", it.Agent, it.Handling)
			}
			checkNoTwinWork(t, h)
			if got := calls(); len(got) != 0 {
				t.Fatalf("old linked message called the judge: %d", len(got))
			}

			h.Service.inbox.mu.Lock()
			it.Last, it.TriagedAt, it.UpdatedAt = "fresh-review", "fresh-review", time.Now()
			h.Service.inbox.mu.Unlock()
			h.Service.handPass(ctx)
			if it.Handling == nil || it.Handling.State != HandlingLooking || it.Agent.SessionID == "" || it.Agent.Of != it.Last {
				t.Fatalf("a fresh message did not start handling: %+v / %+v", it.Agent, it.Handling)
			}
		})
	}
}

func TestInboxTaskURLRoutingRestoresOnlyPendingLinks(t *testing.T) {
	ctx := context.Background()
	h := agentHub(t)
	turnInboxSignalsOn(t, h.Service)
	h.Service.superviseTimes.gather = time.Hour
	todo := supervisedTodo(t, h.Service, "Review the change")
	h.Service.todos.mu.Lock()
	h.Service.todos.todos[todo.ID].PRURL = "https://github.com/example/project/pull/123"
	h.Service.todos.mu.Unlock()
	it := &InboxItem{ID: "github:review", Kind: KindMention, Last: "1", Count: 1, UpdatedAt: time.Now(),
		Connector: &InboxConnector{URL: "https://github.com/example/project/pull/123"}}
	h.Service.inbox.mu.Lock()
	h.Service.inbox.items[it.ID] = it
	h.Service.inbox.mu.Unlock()
	h.Service.handPass(ctx)
	if g, ok := pendingInbox(h.Service, todo.ID); !ok || g.Inbox.Count != 1 {
		t.Fatalf("new link did not raise its first signal: %+v, %v", g.Inbox, ok)
	}

	again := New(Options{Hub: h.f, Store: func() Store { return h.st }, Logf: testLogf(t)})
	h.in.svc = again
	again.superviseTimes.gather = time.Hour
	if err := again.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	// This fixture persists Inbox rows and settings, not to-do rows. Keep the same supervised task across the reload.
	if err := again.ensureTodosLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	h.Service.todos.mu.RLock()
	task := copyTodoLocked(h.Service.todos.todos[todo.ID])
	h.Service.todos.mu.RUnlock()
	again.todos.mu.Lock()
	again.todos.todos[task.ID] = &task
	again.todos.mu.Unlock()
	if !again.inboxSignalHolds(todoNow(again, task.ID)) || !again.inboxSignalsOn(ctx) {
		t.Fatal("reload lost the supervised task or its forwarding setting")
	}
	again.handPass(ctx)
	// The already raised, undelivered signal survives (#5732), but the stored inbox row is not replayed as new content:
	// there is still this one signal, for the same message and with the same count.
	if g, ok := pendingInbox(again, todo.ID); !ok || g.Inbox.Count != 1 || g.Key != it.ID+"@1" {
		t.Fatalf("restart lost the pending link or replayed stored content: %+v, %v", g.Inbox, ok)
	}
	loaded := again.inbox.items[it.ID]
	again.inbox.mu.Lock()
	prev := seenOf(loaded)
	loaded.Last, loaded.Count, loaded.UpdatedAt = "2", loaded.Count+2, time.Now()
	again.inbox.noteReceived(loaded, prev, nil)
	again.inbox.mu.Unlock()
	again.handPass(ctx)
	if g, ok := pendingInbox(again, todo.ID); !ok || g.Inbox.Count != 3 || g.Key != it.ID+"@2" {
		t.Fatalf("new messages after restart were not combined with the pending one exactly once: %+v, %v", g.Inbox, ok)
	}
	again.handPass(ctx)
	if g, ok := pendingInbox(again, todo.ID); !ok || g.Inbox.Count != 3 {
		t.Fatalf("repeated pass duplicated new content: %+v, %v", g.Inbox, ok)
	}
	checkNoTwinWork(t, h)
}

// An exact URL link that linkInboxTaskURLs admits after handPass's forward pass already ran (the event came before its
// task binding), and a manual SyncInboxTaskLink, run the idempotent forward pass themselves, so the event does not
// wait for the next collection round (#26188).
func TestInboxTaskLinkTriggersForward(t *testing.T) {
	for _, manual := range []bool{false, true} {
		s, f, _, todo := prForwardHub(t, nil)
		it := &InboxItem{ID: "github:pr777-comment", Source: "github", Kind: KindMention, Title: "Review comment on PR #777",
			Sender: "reviewer", Preview: "Please re-check", Last: "c-777", UpdatedAt: time.Now(),
			Connector: &InboxConnector{Thread: "example/repo#777", URL: "https://github.com/example/repo/pull/777#discussion_r9"}}
		putItems(s, it)
		before := len(sentToAgent(f))
		if manual {
			s.SyncInboxTaskLink(t.Context(), assistantwire.ExternalInboxItemID(it.ID), "", assistantwire.TaskID(todo.ID))
		} else {
			s.linkInboxTaskURLs(t.Context()) // the link pass alone, without the forward pass handPass runs before it
		}
		waitForCondition(t, 5*time.Second, "forward after the link", func() bool {
			s.inbox.mu.Lock()
			defer s.inbox.mu.Unlock()
			cur := s.inbox.items[it.ID]
			return cur != nil && cur.TodoForward != nil && isTerminalTodoForwardStatus(cur.TodoForward.Status)
		})
		if got := len(sentToAgent(f)) - before; got != 1 {
			t.Fatalf("manual=%v: %d forwards after the link, want 1", manual, got)
		}
		s.forwardInboxToTodos(t.Context()) // the triggered pass has finished: running it again sends nothing new
		if got := len(sentToAgent(f)) - before; got != 1 {
			t.Fatalf("manual=%v: %d forwards after a rerun, want 1", manual, got)
		}
	}
}
