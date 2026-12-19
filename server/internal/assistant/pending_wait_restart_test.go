//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// These restart cases use the same store before and after replacing the manager. The PostgreSQL variants are the
// integration cases; the shared-store variants keep the regression visible in a plain unit-test run.
func TestScheduledUsageLimitRetryRestoredAfterRestart(t *testing.T) {
	t.Run("shared store", func(t *testing.T) {
		testScheduledUsageLimitRetryRestoredAfterRestart(t, withDelayedWaitCAS(&memStore{}))
	})
	t.Run("postgresql", func(t *testing.T) {
		testScheduledUsageLimitRetryRestoredAfterRestart(t, taskRecoveryDatabase(t))
	})
}

func testScheduledUsageLimitRetryRestoredAfterRestart(t *testing.T, st Store) {
	t.Helper()
	n := newFakeHub().withMachine()
	first := newServiceOn(t, n, st)
	first.runRetry = time.Hour
	first.schedule().SchedState().LimitWait = func(time.Time, time.Time) time.Duration { return 0 } // already overdue

	// Hold the old watcher after its original wait but before it can claim or send the retry. This models losing the
	// process without letting the old manager win the race against its replacement.
	oldAtDeadline := make(chan struct{})
	releaseOld := make(chan struct{})
	oldExited := make(chan struct{})
	var once sync.Once
	first.schedule().SetRetryNow(func() time.Time {
		once.Do(func() { close(oldAtDeadline) })
		<-releaseOld
		defer close(oldExited)
		runtime.Goexit() // abandon this old-manager watcher without dispatching it
		panic("unreachable")
	})
	t.Cleanup(func() {
		close(releaseOld)
		// Only a watcher parked at its deadline is waited for. A test that failed before one got there must stay a
		// failure, not hang its partition; one that arrives later passes the closed releaseOld and exits (#16028).
		select {
		case <-oldAtDeadline:
			<-oldExited
		default:
		}
	})

	limitRun(t, n, first, nil)
	select {
	case <-oldAtDeadline:
	case <-time.After(2 * time.Second):
		t.Fatal("the original usage-limit retry did not reach its deadline")
	}
	if got := n.sent(); got != 1 {
		t.Fatalf("the failed run sent %d times before the retry, want 1", got)
	}

	// runNow in limitRun does not advance the ordinary interval schedule. Put its next ordinary run safely in the
	// future so only restoration of the failed run's retry can dispatch on the replacement manager.
	sc := first.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	i := sc.IndexLocked("p")
	if i < 0 {
		sc.Mu.Unlock()
		t.Fatal("the scheduled task disappeared")
	}
	sc.Tasks[i].At = time.Now().Add(time.Hour)
	err := first.schedule().SaveLocked(sc, sc.Tasks)
	sc.Mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	type send struct {
		session    string
		resumeOnly bool
	}
	sent := make(chan send, 4)
	n.mu.Lock()
	n.onAssistantSend = func(_ *fakeHub, p map[string]any) {
		session, _ := p["session_id"].(string)
		resumeOnly, _ := p["resume_only"].(bool)
		sent <- send{session: session, resumeOnly: resumeOnly}
	}
	n.mu.Unlock()

	runCtx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	second := newServiceOn(t, n, st)
	second.runRetry = time.Hour
	go second.Run(runCtx)

	select {
	case got := <-sent:
		if got.session != "s1" || !got.resumeOnly {
			t.Fatalf("restored retry went to the wrong conversation: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("scheduled usage-limit retry was not restored after manager replacement; sends=%d", n.sent())
	}
	waitFor(t, "the restored retry to be recorded", func() bool { return retried(second) })
	if got := n.sent(); got != 2 {
		t.Fatalf("restored retry sent %d total task messages, want 2", got)
	}

	// Constructing another manager from the same database must not restore an already claimed retry a second time.
	third := newServiceOn(t, n, st)
	third.runRetry = time.Hour
	go third.Run(runCtx)
	select {
	case got := <-sent:
		t.Fatalf("repeated restore dispatched the claimed retry again: %+v", got)
	case <-time.After(500 * time.Millisecond):
	}
	if got := n.sent(); got != 2 {
		t.Fatalf("repeated restore produced %d total task messages, want 2", got)
	}
}

func TestTaskReceiptRecheckRestoredAfterRestart(t *testing.T) {
	t.Run("shared store", func(t *testing.T) {
		st := withDelayedWaitCAS(planUpdateStore{&planMemStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}})
		testTaskReceiptRecheckRestoredAfterRestart(t, st)
	})
	t.Run("postgresql", func(t *testing.T) {
		testTaskReceiptRecheckRestoredAfterRestart(t, taskRecoveryDatabase(t))
	})
}

// receiptSettleHub proves that the replaced manager's recheck has read its long settle delay and cannot write the
// receipt while the replacement is being tested. The delay is changed only after that read, so there is no timing race.
type receiptSettleHub struct {
	Hub   Hub
	armed atomic.Bool
	once  sync.Once
	read  chan struct{}
}

func (h *receiptSettleHub) hello(ctx context.Context) (Hello, error) {
	hello, err := h.Hub.Hello(ctx)
	if h.armed.Load() && hello.DoneDelayMS > 0 {
		h.once.Do(func() { close(h.read) })
	}
	return hello, err
}

func testTaskReceiptRecheckRestoredAfterRestart(t *testing.T, st Store) {
	t.Helper()
	f := newFakeHub()
	f.sessions["box"] = nil
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	f.judge = `{"verdict":"done","reason":"Delivery verified"}`
	first := newServiceOn(t, f, st)
	startedTask(t, first, f)
	ctx := context.Background()
	first.taskWorking(ctx, "box", "s1", startRow{})
	f.setItems(turnPage("turn-1", "Delivery verified", true)...)
	f.setSessions("box", proto.Session{MachineID: "box", SessionID: "s1", Agent: "codex", Status: proto.StatusDone,
		State: proto.StateIdle, LastText: "Delivery verified", UpdatedAt: time.Now(), Rev: 1})
	if got := feedKinds(first, "conv1"); strings.Contains(got, "receipt") {
		t.Fatalf("fixture produced a receipt before the recheck: %s", got)
	}

	f.mu.Lock()
	f.hello.DoneDelayMS = int64(time.Hour / time.Millisecond)
	f.mu.Unlock()
	hub := &receiptSettleHub{Hub: f, read: make(chan struct{})}
	setHub(first, &hubOver{Hub: f, hello: hub.hello})
	hub.armed.Store(true)
	first.taskTurnEndedAfter(ctx, "box", "s1", time.Now().Add(-time.Second)) // overdue: restore promptly
	select {
	case <-hub.read:
	case <-time.After(2 * time.Second):
		t.Fatal("the original task receipt recheck did not reach its deadline")
	}

	// The old timer is now asleep for an hour with its already-read delay. A replacement must not depend on that timer.
	f.mu.Lock()
	f.hello.DoneDelayMS = 0
	f.mu.Unlock()
	second := newServiceOn(t, f, st)
	copyReceiptFixtureTasks(first, second)
	runCtx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go second.Run(runCtx)
	waitFor(t, "the task receipt recheck restored after manager replacement", func() bool {
		return strings.Count(feedKinds(second, "conv1"), "receipt") == 1
	})

	waitFor(t, "the restored completion judgment", func() bool {
		current := onlyTodo(second)
		return current.Check != nil && current.Check.Verdict == verdictDone && current.DoneAt == nil && current.Supervision == nil
	})
	// Universal supervision does not close a judged task or invent a reviewer while main is absent. Once main is
	// configured, the same recovered turn reaches its review without another receipt (#5732).
	setSettings(t, second, func(v *Settings) { v.Main = "conv1" })
	second.superviseWatch(ctx, time.Now())
	waitFor(t, "the restored completion review", func() bool {
		current := onlyTodo(second)
		return current.Supervision != nil && current.Supervision.Supervisor == "conv1" && current.Supervision.State == reviewPending && current.DoneAt == nil
	})
	// Replaying the same closed turn after restoration is synchronous and must not add a second receipt or close the task.
	second.taskTurnEnded(ctx, "box", "s1")
	if got := strings.Count(feedKinds(second, "conv1"), "receipt"); got != 1 {
		t.Fatalf("same-turn replay produced %d receipts, want 1", got)
	}
	if current := onlyTodo(second); current.DoneAt != nil || current.Check == nil || current.Check.Verdict != verdictDone ||
		current.Supervision == nil || current.Supervision.State != reviewPending {
		t.Fatalf("same-turn replay changed completion or review: %+v", current)
	}
}
