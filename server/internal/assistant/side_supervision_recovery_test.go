//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestIneligibleSideSupervisionHandsOverPendingWorkToMain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(context.Context, *Service, *proto.Session)
	}{
		{name: "Inbox", prepare: func(ctx context.Context, s *Service, _ *proto.Session) {
			s.originSet(ctx, "server", "side1", OriginInbox, "item-1", "")
		}},
		{name: "listed archived", prepare: func(_ context.Context, _ *Service, c *proto.Session) { c.Archived = true }},
		{name: "listed deleted", prepare: func(_ context.Context, _ *Service, c *proto.Session) { c.SetDeleted(true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &sideFeedStore{}
			s, f := newQuietServiceTimed(t, st, superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour})
			ctx := context.Background()
			c := proto.Session{SessionID: "side1", MachineID: "server", Assistant: true, Status: proto.StatusIdle,
				SourceKind: proto.SourceRuntime, Capabilities: &proto.SessionCapabilities{SupervisionPolicy: true}}
			tc.prepare(ctx, s, &c)
			f.known["side1"] = true
			f.setSessions("server",
				proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle}, c)
			updated := time.Now().UTC()
			putTodo(s, Todo{ID: "todo_side", Origin: "side1", Supervision: &Supervision{
				Supervisor: "side1", SupervisorSource: "plan", State: reviewPending, UpdatedAt: updated,
			}})
			for _, kind := range []string{sigReview, sigAllStopped, sigOwnerPresent} {
				key := "pending-" + kind
				if kind == sigReview {
					key = reviewKey(todoNow(s, "todo_side").Supervision)
				}
				s.signal(superviseSignal{Todo: "todo_side", Kind: kind, Key: key, At: updated})
			}
			queued := superviseSignal{Todo: "todo_side", Kind: sigOverdue, Key: "queued-overdue", At: updated}
			if !s.queueDigest("side1", relayMsg{From: superviseTool, Tool: superviseTool, At: updated}, []superviseSignal{queued}, updated, time.Time{}) {
				t.Fatal("the historical queued signal was not admitted")
			}

			flushDigest := func() {
				setSuperviseTimingsForTest(s, superviseTimings{gather: 1, every: 1, urgent: 1})
				s.sendDigest(ctx)
				setSuperviseTimingsForTest(s, superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour})
				waitForTodoRelayDrain(t, s)
			}

			// Recovery may restore an outbox before the first watch. The guard must hold it without waking either side.
			flushDigest()
			if n := reviewsTold(f, "side1", "todo_side"); n != 0 {
				t.Fatalf("ineligible supervisor received %d review digest(s) before handover", n)
			}
			if n := reviewsTold(f, "conv1", "todo_side"); n != 0 {
				t.Fatalf("main received %d review digest(s) before the ledger handover", n)
			}

			s.superviseWatch(ctx, updated.Add(time.Minute))
			cur := todoNow(s, "todo_side")
			if cur.Supervision == nil || cur.Supervision.Supervisor != "conv1" || cur.Supervision.SupervisorSource != "explicit" {
				t.Fatalf("handover ledger = %+v, want main with explicit ownership", cur.Supervision)
			}
			if got := s.queuedFor("side1"); got != 0 {
				t.Fatalf("the old supervisor still has %d queued message(s)", got)
			}
			pending := storedSupervisePending(t, s)
			for _, kind := range []string{sigReview, sigAllStopped, sigOverdue, sigOwnerPresent} {
				if _, ok := pending["todo_side|"+kind]; !ok {
					t.Errorf("handover lost pending %s: %+v", kind, pending)
				}
			}
			if !s.startRemedyAllowed(ctx, "conv1", cur) {
				t.Fatal("main cannot remedy the handed-over task's failed start")
			}
			flushDigest()
			if n := reviewsTold(f, "conv1", "todo_side"); n != 1 {
				t.Fatalf("main received %d handed-over review digest(s), want 1", n)
			}
			if n := reviewsTold(f, "side1", "todo_side"); n != 0 {
				t.Fatalf("the old supervisor received %d digest(s) after handover", n)
			}
			if _, err := runJSON(t, s, "side1", "task_review", map[string]any{
				"todo_id": "todo_side", "verdict": "accepted", "note": "late review from the old supervisor",
			}); err == nil {
				t.Fatal("the old supervisor retained review authority after handover")
			}
			if _, err := runJSON(t, s, "conv1", "task_review", map[string]any{
				"todo_id": "todo_side", "verdict": "accepted", "note": "main verified after handover",
			}); err != nil {
				t.Fatalf("main could not review the handed-over task: %v", err)
			}
			if todoNow(s, "todo_side").DoneAt == nil {
				t.Fatal("main's acceptance did not close the handed-over task")
			}

			s.superviseWatch(ctx, updated.Add(2*time.Minute))
			flushDigest()
			if n := reviewsTold(f, "conv1", "todo_side"); n != 1 {
				t.Fatalf("a repeated handover produced %d total review digests, want 1", n)
			}
		})
	}
}

func TestArchivedSideHandoverWaitsForOriginRecovery(t *testing.T) {
	st := &sideFeedStore{}
	s, f := newQuietServiceTimed(t, st, superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour})
	ctx := context.Background()
	c := proto.Session{SessionID: "side1", MachineID: "server", Assistant: true, Status: proto.StatusIdle,
		SourceKind: proto.SourceRuntime, Capabilities: &proto.SessionCapabilities{SupervisionPolicy: true}}
	f.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle}, c)
	putTodo(s, Todo{ID: "todo_side", Origin: "side1", Supervision: &Supervision{Supervisor: "side1", SupervisorSource: "plan"}})

	s.setStore(func() Store { return originErrorStore{st} })
	s.origins.mu.Lock()
	s.origins.loaded, s.origins.m = false, nil
	s.origins.mu.Unlock()
	changed, err := s.setArchived(ctx, "server", "side1", true, titleByUser)
	if err != nil || !changed {
		t.Fatalf("archive side conversation: changed=%v err=%v", changed, err)
	}
	before := todoNow(s, "todo_side").Supervision
	if before == nil || before.Supervisor != "side1" || before.SupervisorSource != "plan" {
		t.Fatalf("archiving with an unknown origin changed the ledger to %+v", before)
	}

	s.setStore(func() Store { return st })
	s.superviseWatch(ctx, time.Now())
	cur := todoNow(s, "todo_side")
	if cur.Supervision == nil || cur.Supervision.Supervisor != "conv1" || cur.Supervision.SupervisorSource != "explicit" {
		t.Fatalf("origin recovery did not hand the archived task to main: %+v", cur.Supervision)
	}
}

func TestInboxSupervisionHandoverRecoversAfterOriginStoreReturns(t *testing.T) {
	st := &sideFeedStore{}
	s, f := newQuietServiceTimed(t, st, superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour})
	ctx := context.Background()
	s.originSet(ctx, "server", "side1", OriginInbox, "item-1", "")
	c := proto.Session{SessionID: "side1", MachineID: "server", Assistant: true, Status: proto.StatusIdle,
		SourceKind: proto.SourceRuntime, Capabilities: &proto.SessionCapabilities{SupervisionPolicy: true}}
	f.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle}, c)
	putTodo(s, Todo{ID: "todo_side", Origin: "side1", Supervision: &Supervision{
		Supervisor: "side1", SupervisorSource: "plan", State: reviewPending,
		UpdatedAt: time.Now().UTC().Add(-sideReviewAfter - time.Minute),
	}})

	s.setStore(func() Store { return originErrorStore{st} })
	s.origins.mu.Lock()
	s.origins.loaded, s.origins.m = false, nil
	s.origins.mu.Unlock()
	s.superviseWatch(ctx, time.Now())
	before := todoNow(s, "todo_side").Supervision
	if before == nil || before.Supervisor != "side1" || before.SupervisorSource != "plan" {
		t.Fatalf("an unknown origin changed the aged review ledger to %+v", before)
	}

	s.setStore(func() Store { return st })
	s.superviseWatch(ctx, time.Now().Add(time.Minute))
	cur := todoNow(s, "todo_side")
	if cur.Supervision == nil || cur.Supervision.Supervisor != "conv1" || cur.Supervision.SupervisorSource != "explicit" {
		t.Fatalf("origin recovery did not hand the Inbox task to main: %+v", cur.Supervision)
	}
}
