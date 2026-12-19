package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func concernTodo(t *testing.T, s *Service, title, origin string) Todo {
	t.Helper()
	td := createRequestAndPiece(t, s, origin, title, "", "", nil)
	s.todos.mu.Lock()
	cur := s.todos.todos[td.ID]
	cur.Kind = db.KindConcern
	out := copyTodoLocked(cur)
	s.todos.mu.Unlock()
	return out
}

func TestConcernParentCloseoutWakesMainAndNeedsConcernReport(t *testing.T) {
	s, f := newTodoReadyService(t, &memStore{})
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	setSettings(t, s, func(v *Settings) { v.Main, v.Leaders = "conv1", []string{"lead1"} })
	ctx := context.Background()

	parent := concernTodo(t, s, "Will the release be delayed?", "lead1")
	child := createRequestAndPiece(t, s, "lead1", "Check the release gate", "", parent.ID, nil)
	if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
		t.Fatal(err)
	}
	if _, ok := pendingParentCloseout(s, parent.ID); !ok {
		t.Fatal("completed concern child did not queue parent_closeout")
	}
	if got := todoNow(s, parent.ID); got.DoneAt != nil {
		t.Fatal("concern was auto-closed by the child completion")
	}

	sendPendingPRConflicts(t, s)
	toMain := sendsToConversation(f, "conv1")
	if len(toMain) != 1 || strings.Contains(strings.Join(toMain, "\n"), "todo_complete") {
		t.Fatalf("concern closeout to main = %q", toMain)
	}
	if got := sendsToConversation(f, "lead1"); len(got) != 0 {
		t.Fatalf("concern closeout routed to a leader: %q", got)
	}
	for _, want := range []string{"signal=" + sigParentCloseout, "concern_report"} {
		if !strings.Contains(toMain[0], want) {
			t.Errorf("concern closeout missing %q:\n%s", want, toMain[0])
		}
	}
	s.maybeEmitParentCloseout(ctx, todoNow(s, parent.ID))
	if _, ok := pendingParentCloseout(s, parent.ID); ok {
		t.Fatal("the same concern closeout was queued twice")
	}

	// The reopen generation is a new idempotence key; the same completed child set can wake again.
	reopened := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.todos[parent.ID].ReopenedAt = &reopened
	s.todos.mu.Unlock()
	s.resetParentCloseoutWake(ctx, parent.ID)
	s.maybeEmitParentCloseout(ctx, todoNow(s, parent.ID))
	if _, ok := pendingParentCloseout(s, parent.ID); !ok {
		t.Fatal("reopened concern did not get a new closeout generation")
	}
}

func TestConcernDirectDeliveryPRMergeWakesMain(t *testing.T) {
	for _, role := range []string{repository.LinkRoleDelivery, ""} {
		t.Run("role="+role, func(t *testing.T) {
			st := &todoReadyRepoStore{memStore: &memStore{}}
			s, f := newTodoReadyService(t, st)
			s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
			setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
			ctx, now := context.Background(), time.Now()
			concern := concernTodo(t, s, "Will the release be delayed?", "conv1")
			const pr = "https://github.com/example/app/pull/77"
			st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
				Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: role}},
			}}})
			forge := &prsForge{byNumber: map[int]TodoPRStatus{77: {State: "open", HeadOID: "h"}}}
			s.deploy.forge = forge
			s.sweepPRStatuses(ctx, now)
			if forge.calls[77] == 0 {
				t.Fatal("concern delivery PR was not followed")
			}
			forge.byNumber[77] = TodoPRStatus{State: "merged", HeadOID: "h"}
			s.sweepPRStatuses(ctx, now.Add(deployRecheck))
			if _, ok := pendingPRMerged(s, concern.ID, pr); !ok {
				t.Fatalf("merged concern PR did not queue sigPRMerged: %v", pendingKinds(s, concern.ID))
			}
			if got := todoNow(s, concern.ID); got.DoneAt != nil {
				t.Fatal("concern was auto-closed by its merged PR")
			}
			sendPendingPRConflicts(t, s)
			notices := sendsToConversation(f, "conv1")
			if len(notices) != 1 || !strings.Contains(notices[0], "concern_report") ||
				strings.Contains(notices[0], "task_review(accepted)") || strings.Contains(notices[0], "todo_complete") {
				t.Fatalf("concern PR wake = %q", notices)
			}
			s.sweepPRStatuses(ctx, now.Add(2*deployRecheck))
			if _, ok := pendingPRMerged(s, concern.ID, pr); ok {
				t.Fatal("the same concern PR merge was queued twice")
			}
			reopened := now.Add(2 * deployRecheck).UTC()
			s.todos.mu.Lock()
			s.todos.todos[concern.ID].ReopenedAt = &reopened
			s.todos.mu.Unlock()
			s.sweepPRStatuses(ctx, now.Add(3*deployRecheck))
			if _, ok := pendingPRMerged(s, concern.ID, pr); !ok {
				b := &s.supervise
				b.mu.Lock()
				t.Logf("pending after reopen: %+v", b.pending)
				b.mu.Unlock()
				t.Fatal("reopened concern PR merge did not produce a new generation wake")
			}
		})
	}
}

func TestConcernPRMergeSkipsReferenceAndUnfinishedChild(t *testing.T) {
	st := &todoReadyRepoStore{memStore: &memStore{}}
	s, _ := newTodoReadyService(t, st)
	setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
	ctx, now := context.Background(), time.Now()
	concern := concernTodo(t, s, "Check the release", "conv1")
	const pr = "https://github.com/example/app/pull/78"
	st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
		Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleReference}},
	}}})
	s.deploy.forge = &prsForge{byNumber: map[int]TodoPRStatus{78: {State: "merged", HeadOID: "h"}}}
	s.sweepPRStatuses(ctx, now)
	if _, ok := pendingPRMerged(s, concern.ID, pr); ok {
		t.Fatal("reference PR merge woke the concern")
	}

	st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
		Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleDelivery}},
	}}})
	child := createRequestAndPiece(t, s, "conv1", "Finish the verification", "", concern.ID, nil)
	s.deploy.forge = &prsForge{byNumber: map[int]TodoPRStatus{78: {State: "merged", HeadOID: "h"}}}
	s.sweepPRStatuses(ctx, now.Add(2*deployRecheck))
	if _, ok := pendingPRMerged(s, concern.ID, pr); ok {
		t.Fatalf("unfinished concern child did not block the PR wake: %v (child %s)", pendingKinds(s, concern.ID), child.ID)
	}
}

func TestConcernPRMergedDigestPreservesConcernCopyWithSupervision(t *testing.T) {
	st := &todoReadyRepoStore{memStore: &memStore{}}
	s, _ := newTodoReadyService(t, st)
	setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
	ctx, now := context.Background(), time.Now()

	concern := concernTodo(t, s, "Confirm release PR landed", "conv1")
	const pr = "https://github.com/example/app/pull/81"
	st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
		Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleDelivery}},
	}}})
	// Attach Supervision (including a park reason and DoneWhen) to ensure prMergedDigestEntry never overwrites concern copy.
	s.todos.mu.Lock()
	s.todos.todos[concern.ID].Supervision = &Supervision{
		Supervisor: "conv1",
		DoneWhen:   []string{"Verify live"},
		State:      reviewParked,
		Reviews:    []TaskReview{{Verdict: "park", Reason: "waiting for release window", At: now}},
	}
	s.todos.mu.Unlock()

	s.followLinkedDeliveryPRs(ctx, now)
	if err := s.applyPRStatus(ctx, todoNow(s, concern.ID), TodoPRStatus{URL: pr, State: "merged", HeadOID: "h81", CheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	g, ok := pendingPRMerged(s, concern.ID, pr)
	if !ok {
		t.Fatal("merged PR on supervised concern did not queue sigPRMerged")
	}
	entry, ok, retry := s.prMergedDigestEntry(ctx, g, "https://hub.example")
	if !ok || retry {
		t.Fatalf("prMergedDigestEntry: ok=%v retry=%v", ok, retry)
	}
	if !strings.Contains(entry.Detail, "concern_report") {
		t.Fatalf("concern pr_merged detail lost concern_report when Supervision != nil:\n%s", entry.Detail)
	}
	for _, forbidden := range []string{"task_review(accepted)", "done_when", "todo_complete"} {
		if strings.Contains(entry.Detail, forbidden) {
			t.Fatalf("concern pr_merged detail leaked %q when Supervision != nil:\n%s", forbidden, entry.Detail)
		}
	}
}

func TestConcernSequentialWakesAndSameStateDedup(t *testing.T) {
	t.Run("child completes first while PR open, then later PR merge wakes main", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
		ctx, now := context.Background(), time.Now()

		concern := concernTodo(t, s, "Track child and direct PR", "conv1")
		child := createRequestAndPiece(t, s, "conv1", "Prep verification", "", concern.ID, nil)
		const pr = "https://github.com/example/app/pull/82"
		st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleDelivery}},
		}}})
		forge := &prsForge{byNumber: map[int]TodoPRStatus{82: {State: "open", HeadOID: "h82"}}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)

		// Child finishes while direct PR is still open -> Path A wakes main.
		if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(t, s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 || !strings.Contains(got[0], "signal="+sigParentCloseout) {
			t.Fatalf("expected 1 parent_closeout wake, got %q", got)
		}

		// Later, the direct PR merges -> Path B must wake main (not swallowed by earlier parent_closeout marker).
		forge.byNumber[82] = TodoPRStatus{State: "merged", HeadOID: "h82"}
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		sendPendingPRConflicts(t, s)
		got := sendsToConversation(f, "conv1")
		if len(got) != 2 || !strings.Contains(got[1], "signal="+sigPRMerged) || !strings.Contains(got[1], "concern_report") {
			t.Fatalf("expected second pr_merged wake after later PR merge, got %q", got)
		}
		if cur := todoNow(s, concern.ID); cur.DoneAt != nil {
			t.Fatal("concern was auto-closed")
		}
	})

	t.Run("direct PR merges first, then newly added part_of child completes and wakes main", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
		ctx, now := context.Background(), time.Now()

		concern := concernTodo(t, s, "Ship PR then run follow-up", "conv1")
		const pr = "https://github.com/example/app/pull/83"
		st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleDelivery}},
		}}})
		forge := &prsForge{byNumber: map[int]TodoPRStatus{83: {State: "open", HeadOID: "h83"}}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)

		// Direct PR merges first -> Path B wakes main.
		forge.byNumber[83] = TodoPRStatus{State: "merged", HeadOID: "h83"}
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		sendPendingPRConflicts(t, s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 || !strings.Contains(got[0], "signal="+sigPRMerged) {
			t.Fatalf("expected 1 pr_merged wake, got %q", got)
		}

		// Main keeps concern open and adds a follow-up part_of child; completing it must wake main via Path A.
		child := createRequestAndPiece(t, s, "conv1", "Verify production deploy", "", concern.ID, nil)
		if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(t, s)
		got := sendsToConversation(f, "conv1")
		if len(got) != 2 || !strings.Contains(got[1], "signal="+sigParentCloseout) || !strings.Contains(got[1], "concern_report") {
			t.Fatalf("expected second parent_closeout wake after follow-up child completed, got %q", got)
		}
		if cur := todoNow(s, concern.ID); cur.DoneAt != nil {
			t.Fatal("concern was auto-closed")
		}
	})

	t.Run("PR already merged while child open -> child completion wakes once without duplicate PR wake", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
		ctx, now := context.Background(), time.Now()

		concern := concernTodo(t, s, "Wait for child after PR merge", "conv1")
		child := createRequestAndPiece(t, s, "conv1", "Deploy check", "", concern.ID, nil)
		const pr = "https://github.com/example/app/pull/84"
		const childPR = "https://github.com/example/app/pull/104"
		st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleDelivery}},
		}}})
		st.setRepo(child.ID, repository.TaskSet{TodoID: child.ID, Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: childPR, Role: repository.LinkRoleDelivery}},
		}}})
		forge := &prsForge{byNumber: map[int]TodoPRStatus{84: {State: "merged", HeadOID: "h84"}}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)
		if _, ok := pendingPRMerged(s, concern.ID, pr); ok {
			t.Fatal("unfinished child did not block pr_merged wake")
		}

		// Completing child wakes once via Path A and records the already-merged PR as covered.
		main := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusWorking}
		f.setSessions("server", main)
		if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(t, s)
		if got := sendsToConversation(f, "conv1"); len(got) != 0 || s.queuedFor("conv1") != 1 {
			t.Fatalf("busy conversation should have one queued wake and no sends, got %q", got)
		}
		if recorded, err := s.prMergeWakeRecorded(ctx, concern.ID, pr); err != nil || recorded {
			t.Fatalf("queued PR marker = %v, err = %v", recorded, err)
		}
		main.Status = proto.StatusIdle
		f.setSessions("server", main)
		s.drainRelays("server", []proto.Session{main})
		waitFor(t, "queued concern closeout confirmation", func() bool {
			recorded, _ := s.prMergeWakeRecorded(ctx, concern.ID, pr)
			return recorded
		})
		if got := sendsToConversation(f, "conv1"); len(got) != 1 || !strings.Contains(got[0], "signal="+sigParentCloseout) ||
			!strings.Contains(got[0], child.ID) || !strings.Contains(got[0], childPR) || !strings.Contains(got[0], pr) {
			t.Fatalf("expected one parent_closeout wake with child evidence %s and direct PR %s, got %q", childPR, pr, got)
		}

		// Re-polling the already-merged PR must not emit a duplicate pr_merged wake for the same state.
		if err := s.applyPRStatus(ctx, todoNow(s, concern.ID), TodoPRStatus{URL: pr, State: "merged", HeadOID: "h84", CheckedAt: now.Add(deployRecheck)}); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(t, s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 {
			t.Fatalf("same-state PR poll emitted duplicate wake: %q", got)
		}
	})

	t.Run("PR merges while parent closeout is pending without that PR", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
		ctx, now := context.Background(), time.Now()

		concern := concernTodo(t, s, "Track child and direct PR", "conv1")
		child := createRequestAndPiece(t, s, "conv1", "Verify delivery", "", concern.ID, nil)
		const pr = "https://github.com/example/app/pull/86"
		const childPR = "https://github.com/example/app/pull/106"
		st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleDelivery}},
		}}})
		st.setRepo(child.ID, repository.TaskSet{TodoID: child.ID, Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: childPR, Role: repository.LinkRoleDelivery}},
		}}})
		s.deploy.forge = &prsForge{byNumber: map[int]TodoPRStatus{86: {State: "open", HeadOID: "h86"}}}
		s.sweepPRStatuses(ctx, now)
		if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
			t.Fatal(err)
		}
		if _, ok := pendingParentCloseout(s, concern.ID); !ok {
			t.Fatal("expected a pending parent_closeout when the direct PR is still open")
		}
		if err := s.applyPRStatus(ctx, todoNow(s, concern.ID), TodoPRStatus{URL: pr, State: "merged", HeadOID: "h86", CheckedAt: now.Add(deployRecheck)}); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(t, s)
		got := strings.Join(sendsToConversation(f, "conv1"), "\n")
		if !strings.Contains(got, child.ID) || !strings.Contains(got, childPR) || !strings.Contains(got, pr) {
			t.Fatalf("expected both child evidence %s and direct PR %s in delivered messages, got %q", childPR, pr, got)
		}
		if recorded, err := s.prMergeWakeRecorded(ctx, concern.ID, pr); err != nil || !recorded {
			t.Fatalf("delivered PR marker = %v, err = %v", recorded, err)
		}
	})

	t.Run("PR wake covers already-complete child set without duplicate parent_closeout sweep", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
		ctx, now := context.Background(), time.Now()

		concern := concernTodo(t, s, "Already-done child covered by PR wake", "conv1")
		child := createRequestAndPiece(t, s, "conv1", "Completed prep", "", concern.ID, nil)
		doneAt := now.UTC()
		s.todos.mu.Lock()
		s.todos.todos[child.ID].DoneAt = &doneAt
		s.todos.mu.Unlock()
		const pr = "https://github.com/example/app/pull/85"
		st.setRepo(concern.ID, repository.TaskSet{TodoID: concern.ID, Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr, Role: repository.LinkRoleDelivery}},
		}}})
		s.deploy.forge = &prsForge{byNumber: map[int]TodoPRStatus{85: {State: "merged", HeadOID: "h85"}}}
		s.sweepPRStatuses(ctx, now)
		sendPendingPRConflicts(t, s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 || !strings.Contains(got[0], "signal="+sigPRMerged) ||
			!strings.Contains(got[0], pr) || !strings.Contains(got[0], child.ID) {
			t.Fatalf("expected one pr_merged wake with child %s and direct PR %s, got %q", child.ID, pr, got)
		}

		// Subsequent parent_closeout sweep must not duplicate for the same already-complete child set.
		s.sweepParentCloseout(ctx)
		sendPendingPRConflicts(t, s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 {
			t.Fatalf("sweepParentCloseout duplicated wake already covered by pr_merged: %q", got)
		}
	})
}
