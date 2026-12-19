//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"slices"
	"testing"
	"time"
)

// Owner waits earlier versions pushed straight to the owner move to the supervisor once; the supervisor's own
// needs_user and a legacy owner_priority park stay as they are, and a second pass moves nothing.
func TestMigrateOwnerWaitsMovesOnlyTheJudgesToTheSupervisor(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()
	at := time.Now().Add(-time.Hour).UTC()
	wait := &OwnerWait{Work: at.Add(-time.Minute), At: at, Reason: "需要你本人操作", PushPending: false}
	judge := Todo{ID: "judge-wait", Title: "judge", Origin: "conv1",
		Supervision: &Supervision{Supervisor: "conv1", State: reviewNeedsUser, Waits: wait}}
	judgeRework := Todo{ID: "judge-wait-rework", Title: "judge rework", Origin: "conv1",
		Supervision: &Supervision{Supervisor: "conv1", State: reviewNeedsUser, Round: 2, Waits: &OwnerWait{Work: at, At: at, Reason: "选哪版"},
			Reviews: []TaskReview{{At: at.Add(-time.Hour), Verdict: reviewRework}}}}
	supervisor := Todo{ID: "supervisor-decision", Title: "supervisor", Origin: "conv1",
		Supervision: &Supervision{Supervisor: "conv1", State: reviewNeedsUser, Reviews: []TaskReview{{At: at, Verdict: reviewNeedsUser}}}}
	supervisorAfterWait := Todo{ID: "supervisor-after-wait", Title: "supervisor after the wait", Origin: "conv1",
		Supervision: &Supervision{Supervisor: "conv1", State: reviewNeedsUser, Waits: &OwnerWait{Work: at, At: at},
			Reviews: []TaskReview{{At: at.Add(time.Minute), Verdict: reviewNeedsUser}}}}
	legacyPark := Todo{ID: "legacy-park", Title: "legacy park", Origin: "conv1",
		Supervision: &Supervision{Supervisor: "conv1", State: reviewNeedsUser, Waits: &OwnerWait{Work: at, At: at},
			Reviews: []TaskReview{{At: at.Add(-time.Minute), Verdict: reviewParked}}}}
	for _, td := range []Todo{judge, judgeRework, supervisor, supervisorAfterWait, legacyPark} {
		putTodo(s, td)
	}

	moved := s.migrateOwnerWaits(ctx)
	slices.Sort(moved)
	if !slices.Equal(moved, []string{"judge-wait", "judge-wait-rework"}) {
		t.Fatalf("moved %v", moved)
	}
	if v := todoNow(s, "judge-wait").Supervision; v.State != "" || v.Waits == nil {
		t.Fatalf("judge wait after the move: %+v", v)
	}
	if v := todoNow(s, "judge-wait-rework").Supervision; v.State != reviewRework || v.Waits == nil {
		t.Fatalf("judge wait in rework after the move: %+v", v)
	}
	for _, id := range []string{"supervisor-decision", "supervisor-after-wait", "legacy-park"} {
		if st := todoNow(s, id).Supervision.State; st != reviewNeedsUser {
			t.Errorf("%s: the supervisor's needs_user was moved: %q", id, st)
		}
	}
	if got := f.pushed(); len(got) != 0 {
		t.Fatalf("the move pushed: %+v", got)
	}
	if again := s.migrateOwnerWaits(ctx); len(again) != 0 {
		t.Fatalf("a second pass moved %v", again)
	}
}

// The to-dos' first load writes (the wait's move) and so publishes; publishSnapshot runs it before its lock. While the
// to-dos cannot be read the snapshot is partial without them, and once they can it has them.
func TestFirstTodoLoadInsideSnapshotPublishes(t *testing.T) {
	ctx, database := context.Background(), managerDB(t)
	s, _ := newQuietServiceOn(t, database)
	task, err := s.createTodo(ctx, "judge", "", "conv1", "")
	if err == nil {
		err = s.superviseTodo(ctx, task.ID, "conv1", []string{"done"}, 0)
	}
	at := time.Now().Add(-time.Hour).UTC()
	if _, _, werr := s.updateSupervision(ctx, task.ID, func(v *Supervision) bool {
		v.State, v.Waits = reviewNeedsUser, &OwnerWait{Work: at, At: at, Reason: "pick one"}
		return true
	}); err != nil || werr != nil {
		t.Fatal(err, werr)
	}
	restarted, f := newQuietServiceOn(t, newFailTodoLoadStore())
	publish := func(when string) Snapshot {
		published := make(chan struct{})
		go func() { restarted.publish(ctx); close(published) }()
		select {
		case <-published:
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: the publish never finished: a to-do load under its lock published again", when)
		}
		return f.lastSnapshot()
	}
	if snap := publish("unreadable"); !snap.Partial || snap.Todos != nil {
		t.Fatalf("snapshot while the to-dos cannot be read: partial %v, to-dos %+v", snap.Partial, snap.Todos)
	}
	restarted.setStore(func() Store { return database })
	snap, v := publish("readable"), todoNow(restarted, task.ID).Supervision
	if snap.Partial || snap.Todos == nil || len(snap.Todos.Origins) == 0 || v.State != "" || v.Waits == nil {
		t.Fatalf("first snapshot with the to-dos: partial %v, to-dos %+v; owner wait %+v", snap.Partial, snap.Todos, v)
	}
}
