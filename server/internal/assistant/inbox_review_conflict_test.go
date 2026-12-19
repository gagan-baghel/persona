//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

// A persisted publication must resume forwarding after the process-local kick is lost.
func TestReviewConflictRestartBeforeForwardResumesStoredItem(t *testing.T) {
	ctx := t.Context()
	f := newExternalRoutingFixture(t)
	target := f.todo(t, "todo_restart_conflict", "restart_agent")
	const url = "https://github.com/example/repo/pull/304"
	if _, _, err := f.store.ImportTodoRepositoryLinkDetails(ctx, string(target.ID), []repository.LinkInput{{URL: url, Role: "delivery"}}, "explicit"); err != nil {
		t.Fatal(err)
	}
	f.Service.followStagePRs(ctx, string(target.ID), []string{url})
	turnInboxTodoForwardOn(t, f.Service)
	// At the crash boundary only the row and head receipt survive. Source collection must not
	// start either of the old service's background passes that can forward the row.
	oldInbox := &f.Service.inbox
	oldInbox.handing.Lock()
	defer oldInbox.handing.Unlock()
	oldInbox.forwarding.Lock()
	defer oldInbox.forwarding.Unlock()
	f.collect(t, w.InboxSource{ID: "github", Extension: true})
	status := TodoPRStatus{URL: url, State: "open", Own: true, Conflicts: true, HeadOID: "restart-head", BaseOID: "base", CheckedAt: time.Now()}
	if err := f.Service.publishReviewConflict(ctx, string(target.ID), status); err != nil {
		t.Fatal(err)
	}
	if got := f.sent(); len(got) != 0 {
		t.Fatalf("sent before simulated restart: %v", got)
	}
	stored := 0
	if err := f.store.InboxItems(ctx, time.Time{}, func(raw []byte) error {
		var it InboxItem
		if err := json.Unmarshal(raw, &it); err != nil {
			return err
		}
		if it.Kind == "review_conflict" && it.Last == status.HeadOID {
			stored++
			if it.TodoForward != nil {
				t.Error("undelivered row already has a forwarding receipt")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("stored work before restart = %d, want 1", stored)
	}
	restart := func() {
		f.Service = New(Options{Hub: f.hub, Store: func() Store { return f.store }, Logf: testLogf(t)})
		f.hub.inbox.svc = f.Service
		if err := f.Service.ensureTodosLoaded(ctx); err != nil {
			t.Fatal(err)
		}
	}
	restart()
	// Only the existing PR observer runs: no new Inbox collection or direct
	// manual forwarding call is allowed to conceal a lost wake.
	status.CheckedAt = time.Now().Add(deployRecheck)
	if err := f.Service.publishReviewConflict(ctx, string(target.ID), status); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "persisted conflict delivery after restart", func() bool { return len(f.sent()) > 0 })
	f.Service.inbox.forwarding.Lock()
	f.Service.inbox.forwarding.Unlock()
	if got := f.sent(); len(got) != 1 || got[0] != "restart_agent" {
		t.Fatalf("recovered sends: %v", got)
	}
	queued := false
	if err := f.store.InboxItems(ctx, time.Time{}, func(raw []byte) error {
		var it InboxItem
		if err := json.Unmarshal(raw, &it); err != nil {
			return err
		}
		if it.Last == status.HeadOID && it.TodoForward != nil {
			queued = it.TodoForward.Status == TodoForwardQueued && it.TodoForward.SessionID == "restart_agent"
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !queued {
		t.Fatal("working Agent's accepted queue receipt was not persisted")
	}
	// A second process restart must load the completed/queued ledger instead
	// of duplicating the accepted input while the bound Agent is working.
	restart()
	for range 3 {
		if err := f.Service.publishReviewConflict(ctx, string(target.ID), status); err != nil {
			t.Fatal(err)
		}
	}
	f.Service.inbox.forwarding.Lock()
	f.Service.inbox.forwarding.Unlock()
	if got := f.sent(); len(got) != 1 {
		t.Fatalf("restart replayed a queued delivery: %v", got)
	}
}

func TestReviewConflictExternalCaptureAdmission(t *testing.T) {
	for _, tc := range []struct{ scoped, collected, extension bool }{
		{false, true, false}, {true, true, false}, {true, false, false},
		{false, true, true}, {true, true, true},
	} {
		t.Run(fmt.Sprintf("scoped=%t/collected=%t/extension=%t", tc.scoped, tc.collected, tc.extension), func(t *testing.T) {
			ctx := t.Context()
			f := newExternalRoutingFixture(t)
			target := f.todo(t, "todo_conflict", "conflict_agent")
			const url = "https://github.com/example/repo/pull/303"
			if _, _, err := f.store.ImportTodoRepositoryLinkDetails(ctx, string(target.ID), []repository.LinkInput{{URL: url, Role: "delivery"}}, "explicit"); err != nil {
				t.Fatal(err)
			}
			f.Service.todos.mu.Lock()
			f.Service.todos.todos[string(target.ID)].PRURL = url
			f.Service.todos.mu.Unlock()
			turnInboxTodoForwardOn(t, f.Service)
			// An ordinary collection enables production external-source capture.
			if tc.collected {
				f.collect(t, w.InboxSource{ID: "github", Extension: tc.extension})
			}
			if tc.scoped {
				path, err := externalbindingadapt.Path(githubExternalRef(connector.InboxThing{URL: url}))
				if err != nil {
					t.Fatal(err)
				}
				f.bind(t, path[0], target, externalRealtime())
			}
			status := TodoPRStatus{URL: url, State: "open", Own: true, Conflicts: true, HeadOID: "conflict-head", BaseOID: "base-one", CheckedAt: time.Now()}
			if err := f.Service.publishReviewConflict(ctx, string(target.ID), status); err != nil {
				t.Fatal(err)
			}
			f.Service.inbox.forwarding.Lock()
			f.Service.inbox.forwarding.Unlock()
			f.Service.inbox.mu.Lock()
			admitted := 0
			for _, it := range f.Service.inbox.items {
				if it.Kind == "review_conflict" {
					admitted++
				}
				if it.Kind == "review_conflict" && it.externalChecking {
					f.Service.inbox.mu.Unlock()
					t.Fatal("synthetic conflict is stuck awaiting source admission")
				}
				if tc.scoped && it.Kind == "review_conflict" && it.ExternalRouteOf != status.HeadOID {
					f.Service.inbox.mu.Unlock()
					t.Fatal("synthetic conflict bypassed its configured scoped route")
				}
			}
			f.Service.inbox.mu.Unlock()
			if admitted != 1 {
				t.Fatalf("synthetic conflict admitted %d Inbox items, want 1", admitted)
			}
			f.Service.forwardInboxToTodos(ctx)
			f.sweep(t, time.Now())
			// A collection-triggered pass may already own the durable delivery
			// claim; observe its completion rather than race that background pass.
			waitFor(t, "conflict delivery", func() bool { return len(f.sent()) > 0 })
			if got := f.sent(); len(got) != 1 || got[0] != "conflict_agent" {
				t.Fatalf("want one linked Agent delivery, got %v", got)
			}
			persisted := 0
			if err := f.store.InboxItems(ctx, time.Time{}, func(raw []byte) error {
				var it InboxItem
				if err := json.Unmarshal(raw, &it); err != nil {
					return err
				}
				if it.Kind == "review_conflict" && it.Last == status.HeadOID {
					persisted++
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if persisted != 1 {
				t.Fatalf("persisted conflicts = %d, want 1", persisted)
			}
			for range 3 {
				status.BaseOID = "base-two"
				if err := f.Service.publishReviewConflict(ctx, string(target.ID), status); err != nil {
					t.Fatal(err)
				}
				f.Service.forwardInboxToTodos(ctx)
				f.sweep(t, time.Now().Add(time.Minute))
			}
			if got := f.sent(); len(got) != 1 {
				t.Fatalf("same head redelivered: %v", got)
			}
		})
	}
}

func TestReviewConflictInboxDedupAndForward(t *testing.T) {
	ctx := context.Background()
	h := newInboxHub(t)
	s, f := h.Service, h.f
	task := agentTask(t, s, f)
	const url = "https://github.com/example/repo/pull/303"
	setTodoPRURL(s, url, task)
	f.setSessions("box", proto.Session{SessionID: "sec00001", MachineID: "box", Cwd: "/code/desk", Agent: "claude", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: time.Now()})
	status := TodoPRStatus{URL: url, Title: "Review conflict", State: "open", Own: true, Conflicts: true, HeadOID: "head-one", BaseOID: "base-one", CheckedAt: time.Now()}
	before := len(sentToAgent(f))
	// Ingestion works with forwarding off; it must never opt the owner in.
	if err := s.publishReviewConflict(ctx, task.ID, status); err != nil {
		t.Fatal(err)
	}
	if len(openItems(h)) != 1 {
		t.Fatalf("want one durable conflict item, got %d", len(openItems(h)))
	}
	item := openItems(h)[0]
	for _, want := range []string{url, "head-one", "base-one"} {
		if !strings.Contains(item.Context, want) {
			t.Fatalf("missing evidence %q in %q", want, item.Context)
		}
	}
	if len(sentToAgent(f)) != before {
		t.Fatal("forwarded while disabled")
	}
	turnInboxTodoForwardOn(t, s)
	s.forwardInboxToTodos(ctx)
	if got := len(sentToAgent(f)) - before; got != 1 {
		t.Fatalf("want one Agent wake via existing forwarding, got %d", got)
	}
	// Repeated polls, a changed base tip and recovery to this same head cannot repeat.
	for range 3 {
		status.BaseOID = "base-two"
		if err := s.publishReviewConflict(ctx, task.ID, status); err != nil {
			t.Fatal(err)
		}
	}
	s.forwardInboxToTodos(ctx)
	if len(openItems(h)) != 1 || len(sentToAgent(f))-before != 1 {
		t.Fatal("duplicate event or wake")
	}
	// Receipt survives the service's in-memory Inbox forgetting the activity.
	s.inbox.mu.Lock()
	s.inbox.drop(item.ID)
	s.inbox.mu.Unlock()
	if err := s.publishReviewConflict(ctx, task.ID, status); err != nil {
		t.Fatal(err)
	}
	if len(openItems(h)) != 0 {
		t.Fatal("forgotten activity was synthesized again")
	}
	// A new head after resolving conflicts can raise its own notification.
	status.Conflicts = false
	if err := s.publishReviewConflict(ctx, task.ID, status); err != nil {
		t.Fatal(err)
	}
	status.Conflicts = true
	status.HeadOID = "head-two"
	if err := s.publishReviewConflict(ctx, task.ID, status); err != nil {
		t.Fatal(err)
	}
	if len(openItems(h)) != 1 {
		t.Fatal("new head did not generate an event")
	}
}

func TestReviewConflictInboxScope(t *testing.T) {
	for _, tc := range []string{"not-owned", "closed-pr", "clean", "unknown-head", "unknown-base", "unbound", "closed-task"} {
		t.Run(tc, func(t *testing.T) {
			h := newInboxHub(t)
			task := agentTask(t, h.Service, h.f)
			const url = "https://github.com/example/repo/pull/304"
			h.Service.todos.mu.Lock()
			h.Service.todos.todos[task.ID].PRURL = url
			h.Service.todos.mu.Unlock()
			st := TodoPRStatus{URL: url, State: "open", Own: true, Conflicts: true, HeadOID: "head", BaseOID: "base", CheckedAt: time.Now()}
			switch tc {
			case "not-owned":
				st.Own = false
			case "closed-pr":
				st.State = "closed"
			case "clean":
				st.Conflicts = false
			case "unknown-head":
				st.HeadOID = ""
			case "unknown-base":
				st.BaseOID = ""
			case "unbound":
				st.URL = "https://github.com/example/repo/pull/305"
			case "closed-task":
				h.Service.todos.mu.Lock()
				now := time.Now()
				h.Service.todos.todos[task.ID].DoneAt = &now
				h.Service.todos.mu.Unlock()
			}
			if err := h.Service.publishReviewConflict(context.Background(), task.ID, st); err != nil {
				t.Fatal(err)
			}
			if len(openItems(h)) != 0 {
				t.Fatal("out-of-scope notification")
			}
		})
	}
}

func TestGitHubConflictObservationIncludesOwnerAndBase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/example/repo/pulls/304":
			fmt.Fprint(w, `{"state":"open","mergeable":false,"mergeable_state":"dirty","user":{"login":"owner"},"head":{"sha":"head"},"base":{"sha":"base"}}`)
		case "/user":
			fmt.Fprint(w, `{"login":"owner"}`)
		case "/repos/example/repo/pulls/304/reviews":
			fmt.Fprint(w, `[]`)
		case "/repos/example/repo/commits/head/status":
			fmt.Fprint(w, `{"total_count":0}`)
		case "/repos/example/repo/commits/head/check-runs":
			fmt.Fprint(w, `{"check_runs":[]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.Error(w, "unexpected", 404)
		}
	}))
	defer srv.Close()
	st, err := (githubForge{base: srv.URL, client: srv.Client()}).PRStatus(context.Background(), "example/repo", 304)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Own || !st.Conflicts || st.BaseOID != "base" || st.HeadOID != "head" {
		t.Fatalf("incomplete conflict observation: %+v", st)
	}
}

func TestReviewConflictStatusClaimUsesInboxWithoutSecondWake(t *testing.T) {
	st := newInboxMemStore()
	session := proto.Session{SessionID: "agent-one", MachineID: "box", Cwd: "/code/app", Agent: "claude", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: time.Now()}
	s, f, task := newBoundPRTask(t, st, session)
	in := newFakeInbox()
	f.inbox, in.svc = in, s
	turnInboxTodoForwardOn(t, s)
	turnPREventsRouteOn(t, s)
	before := len(sentToAgent(f))
	status := TodoPRStatus{URL: task.PRURL, State: "open", Own: true, Conflicts: true, HeadOID: "head-one", BaseOID: "base-one", CheckedAt: time.Now()}
	if err := s.applyPRStatus(context.Background(), task, status); err != nil {
		t.Fatal(err)
	}
	s.inbox.forwarding.Lock()
	s.inbox.forwarding.Unlock()
	s.forwardInboxToTodos(context.Background())
	s.inbox.mu.Lock()
	count := len(s.inbox.items)
	s.inbox.mu.Unlock()
	if count != 1 {
		t.Fatalf("status claim generated %d Inbox items, want 1", count)
	}
	if got := len(sentToAgent(f)) - before; got != 1 {
		t.Fatalf("conflict generated %d Agent wakes, want exactly 1", got)
	}
	if _, ok := pendingPRConflict(s, task.ID); ok {
		t.Fatal("legacy conflict wake duplicates Inbox routing")
	}
	if err := s.applyPRStatus(context.Background(), task, status); err != nil {
		t.Fatal(err)
	}
	s.forwardInboxToTodos(context.Background())
	if got := len(sentToAgent(f)) - before; got != 1 {
		t.Fatalf("replayed observation generated %d wakes", got)
	}
}

func TestReviewConflictInboxRetriesFailedPersistence(t *testing.T) {
	h := newInboxHub(t)
	task := agentTask(t, h.Service, h.f)
	const url = "https://github.com/example/repo/pull/306"
	h.Service.todos.mu.Lock()
	h.Service.todos.todos[task.ID].PRURL = url
	h.Service.todos.mu.Unlock()
	status := TodoPRStatus{URL: url, State: "open", Own: true, Conflicts: true, HeadOID: "head", BaseOID: "base", CheckedAt: time.Now()}
	if err := h.Service.inboxReady(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.st.imu.Lock()
	h.st.down = fmt.Errorf("database unavailable")
	h.st.imu.Unlock()
	if err := h.Service.publishReviewConflict(context.Background(), task.ID, status); err == nil {
		t.Fatal("failed write was acknowledged")
	}
	if len(openItems(h)) != 0 {
		t.Fatal("failed item was not rolled back")
	}
	h.st.imu.Lock()
	h.st.down = nil
	h.st.imu.Unlock()
	if err := h.Service.publishReviewConflict(context.Background(), task.ID, status); err != nil {
		t.Fatal(err)
	}
	if len(openItems(h)) != 1 {
		t.Fatal("failed write could not be retried")
	}
}

type conflictFactsHost struct{ facts TodoPRStatus }

func (conflictFactsHost) Name() string { return "Another forge" }
func (conflictFactsHost) ReviewStatus(context.Context, string) (repository.ReviewStatus, error) {
	panic("state-only method should not run")
}
func (h conflictFactsHost) ReviewFacts(context.Context, string) (TodoPRStatus, error) {
	return h.facts, nil
}
func TestReviewConflictProviderFactsSeam(t *testing.T) {
	want := TodoPRStatus{State: "open", Own: true, Conflicts: true, HeadOID: "h", BaseOID: "b"}
	got, err := otherPRStatus(context.Background(), conflictFactsHost{want}, "https://gitlab.com/example/repo/-/merge_requests/7")
	if err != nil || got != want {
		t.Fatalf("provider facts lost: %+v %v", got, err)
	}
}
