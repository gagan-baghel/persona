package schedule

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type kernelTestHost struct {
	*busyScheduleHost
	beforeSend func()
}

func (host *kernelTestHost) ValidateTaskSelections(context.Context, string, string, map[string]any, bool) error {
	if host.beforeSend != nil {
		host.beforeSend()
	}
	return nil
}

func kernelManager(t *testing.T, store *db.DB, task Task) (*Component, *kernelTestHost) {
	t.Helper()
	session := proto.Session{MachineID: task.MachineID, SessionID: task.SessionID, Assistant: true, Status: proto.StatusDone, State: proto.StateIdle}
	_, base, _ := newBusyScheduleHarness(t, task.ID, session)
	base.store = store
	base.sendFn = func(busyCallRecord) error { return errors.New("reply lost after delivery") }
	host := &kernelTestHost{busyScheduleHost: base}
	component := NewWithFeatures(host, nil, nil, host.PushRoutine)
	if err := component.ScheduleReadable(t.Context()); err != nil {
		t.Fatal(err)
	}
	return component, host
}

func kernelWriter(t *testing.T, store *db.DB) *db.ManagerWriterLease {
	t.Helper()
	lease, err := store.TakeoverManagerWriterLease(t.Context(), "schedule-test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	store.SetWriterLease(lease)
	t.Cleanup(func() {
		if err := store.ReleaseManagerWriterLease(context.Background(), lease); err != nil {
			t.Error(err)
		}
	})
	return lease
}

func kernelFixture(t *testing.T) (*db.DB, Task) {
	t.Helper()
	store := scheduleStore(t)
	kernelWriter(t, store)
	task := Task{ID: "check", Prompt: "Check", Repeat: RepeatInterval, EveryMinutes: 15, Enabled: true,
		At: time.Now().UTC().Add(-time.Second), MachineID: "mac", SessionID: "chat-1", CreatedBy: "assistant"}
	if err := store.PutSettings(t.Context(), map[string]any{TasksKey: []Task{task}, DelayedWaitsKey: DelayedWaitDoc{}}); err != nil {
		t.Fatal(err)
	}
	return store, task
}

func disableKernelTask(t *testing.T, component *Component) {
	t.Helper()
	schedule, err := component.LockedSchedule(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer schedule.Mu.Unlock()
	tasks := slices.Clone(schedule.Tasks)
	tasks[0].Enabled = false
	if err := component.SaveLocked(schedule, tasks); err != nil {
		t.Fatal(err)
	}
}

func TestKernelPostgresFencesPreparedSend(t *testing.T) {
	for _, change := range []string{"disable", "disable-elsewhere", "takeover", "rebind", "revoked", "stop"} {
		t.Run(change, func(t *testing.T) {
			store, task := kernelFixture(t)
			component, host := kernelManager(t, store, task)
			prepared, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			host.beforeSend = func() { close(prepared); <-resume }
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			component.RunDue(ctx, time.Now())
			select {
			case <-prepared:
			case <-time.After(5 * time.Second):
				t.Fatal("did not reach send preparation")
			}
			switch change {
			case "disable":
				disableKernelTask(t, component)
			case "disable-elsewhere":
				other, _ := kernelManager(t, store, task)
				disableKernelTask(t, other)
			case "revoked":
				if err := component.UpdateDelayedWaits(ctx, func(doc *DelayedWaitDoc) (bool, error) {
					doc.Waits[0].Claim = "replacement"
					return true, nil
				}); err != nil {
					t.Fatal(err)
				}
			case "takeover", "rebind":
				previous := store.WriterLease()
				writer := store
				if change == "takeover" {
					other, err := db.Open(ctx, os.Getenv("PERSONA_TEST_DATABASE_URL"), db.ManagerSet)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(other.Close)
					writer = other
				}
				if next := kernelWriter(t, writer); next.Epoch <= previous.Epoch {
					t.Fatal("writer epoch did not advance")
				}
			case "stop":
				cancel()
			}
			release()
			component.sched.Inflight.Wait()
			if host.sendCount() != 0 || host.startConvCalls.Load() != 0 {
				t.Fatal("a stale dispatcher reached the node")
			}
			if change == "revoked" {
				doc, err := component.ReadDelayedWaits(ctx)
				if err != nil || len(doc.Waits) != 1 || doc.Waits[0].Claim != "replacement" {
					t.Fatalf("stale dispatcher changed the new claim: %+v, %v", doc, err)
				}
			}
		})
	}
}

func TestKernelPostgresSingleDueAdmission(t *testing.T) {
	store, task := kernelFixture(t)
	first, firstHost := kernelManager(t, store, task)
	second, secondHost := kernelManager(t, store, task)
	var workers sync.WaitGroup
	for index, manager := range []*Component{first, second} {
		workers.Go(func() {
			manager.RunDue(t.Context(), task.At.Add(time.Duration(index+1)*time.Millisecond))
			manager.sched.Inflight.Wait()
		})
	}
	workers.Wait()
	if count := firstHost.sendCount() + secondHost.sendCount(); count != 1 {
		t.Fatalf("two snapshots of the same due time sent %d times", count)
	}
	restarted, host := kernelManager(t, store, task)
	if !restarted.RestoreDelayedWaits(t.Context()) {
		t.Fatal("restore failed")
	}
	restarted.RunDue(t.Context(), time.Now())
	restarted.sched.Inflight.Wait()
	runs := busyTaskRuns(restarted, task.ID)
	if host.sendCount() != 0 || len(runs) != 1 || !runs[0].Due.Equal(task.At) || runs[0].Phase != assistantwire.ScheduleUnconfirmed {
		t.Fatalf("unexpected replay after lost receipt: sends=%d runs=%+v", host.sendCount(), runs)
	}
}

type kernelTaskModels struct {
	*busyModelsHost
	tasks []Task
}

func (host kernelTaskModels) TaskViews(context.Context) []assistantwire.TaskView {
	var views []assistantwire.TaskView
	for _, task := range host.tasks {
		views = append(views, assistantwire.TaskView{ID: task.ID, Repeat: task.Repeat, MachineID: task.MachineID, Enabled: true})
	}
	return views
}

func TestKernelPostgresIndependentDueClaims(t *testing.T) {
	store, task := kernelFixture(t)
	var tasks []Task
	var sessions []proto.Session
	for _, id := range []string{"first", "second", "third", "fourth"} {
		task.ID, task.SessionID = id, "chat-"+id
		tasks = append(tasks, task)
		sessions = append(sessions, proto.Session{MachineID: task.MachineID, SessionID: task.SessionID, Assistant: true, Status: proto.StatusDone, State: proto.StateIdle})
	}
	if err := store.PutSetting(t.Context(), TasksKey, tasks); err != nil {
		t.Fatal(err)
	}
	component, host := kernelManager(t, store, task)
	host.base.SetSessions(task.MachineID, sessions...)
	host.models = models.New(kernelTaskModels{&busyModelsHost{store: host.base.MemStore()}, tasks})
	component.RunDue(t.Context(), time.Now())
	component.sched.Inflight.Wait()
	if host.sendCount() != len(tasks) {
		t.Fatalf("sent %d out of %d independent occurrences", host.sendCount(), len(tasks))
	}
	for _, item := range tasks {
		if runs := busyTaskRuns(component, item.ID); len(runs) != 1 || !runs[0].Due.Equal(item.At) {
			t.Fatalf("%s: unexpected run history %+v", item.ID, runs)
		}
	}
}

func TestKernelPostgresRestartPending(t *testing.T) {
	store, task := kernelFixture(t)
	manager, previous := kernelManager(t, store, task)
	now := time.Now().UTC()
	wait := NewScheduledDispatchWait(task, task.At, now, now)
	task.Started(now)
	task.At = task.At.Add(15 * time.Minute)
	if err := manager.PersistScheduledDispatches(t.Context(), []DelayedWait{wait}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(t.Context(), TasksKey, []Task{task}); err != nil {
		t.Fatal(err)
	}
	kernelWriter(t, store)
	manager.RunDue(t.Context(), now)
	manager.sched.Inflight.Wait()
	if previous.sendCount() != 0 {
		t.Fatal("the previous generation dispatched a pending occurrence")
	}
	restarted, host := kernelManager(t, store, task)
	for range 2 {
		if !restarted.RestoreDelayedWaits(t.Context()) {
			t.Fatal("restore failed")
		}
		restarted.sched.Inflight.Wait()
	}
	if host.sendCount() != 1 || len(busyTaskRuns(restarted, task.ID)) != 1 {
		t.Fatalf("pending dispatch sent %d times", host.sendCount())
	}
}

func TestKernelPostgresDisableInterruptsBackoff(t *testing.T) {
	for _, kind := range []string{"busy", "transient", "briefing", "provider"} {
		t.Run(kind, func(t *testing.T) {
			store, task := kernelFixture(t)
			task.Report = kind == "briefing"
			if err := store.PutSetting(t.Context(), TasksKey, []Task{task}); err != nil {
				t.Fatal(err)
			}
			component, host := kernelManager(t, store, task)
			want := 0
			switch kind {
			case "busy", "transient":
				want = 1
				component.busyRetryDelay = func(int) time.Duration { return time.Hour }
				component.SetTransientRetryPolicy(2, 0, time.Hour, time.Hour, 0, 0)
				host.sendFn = func(busyCallRecord) error {
					if kind == "busy" {
						return busyRPCError("runner_still_running")
					}
					return rpc.NotSent(errors.New("HTTP 429 Too Many Requests"))
				}
				component.RunDue(t.Context(), time.Now())
			case "briefing":
				failed := ScheduleRun{RefID: task.ID, Due: task.At, At: time.Now(), Status: RunFailed}
				failed.ID = component.RecordRun(failed)
				component.RetryNotStarted(task.ID, modapi.BriefScheduleRun{ID: failed.ID, RefID: task.ID, Due: task.At})
			case "provider":
				wait := DelayedWait{ID: "provider", Kind: DelayedScheduledRetry, At: time.Now().Add(time.Hour),
					Retry: &ScheduledLimitRetry{Run: ScheduleRun{RefID: task.ID, Status: RunFailed, At: time.Now()}}}
				if err := component.PersistScheduledRetry(t.Context(), wait); err != nil {
					t.Fatal(err)
				}
				go component.RunScheduledLimitRetry(t.Context(), wait, true)
			}
			waitForBusyCondition(t, 5*time.Second, "retry to enter backoff", func() bool {
				component.sched.Mu.Lock()
				defer component.sched.Mu.Unlock()
				return len(component.sched.retryWaiters) == 1
			})
			doc, err := component.ReadDelayedWaits(t.Context())
			if err != nil || len(doc.Waits) != 1 {
				t.Fatalf("missing durable wait: %+v, %v", doc, err)
			}
			disableKernelTask(t, component)
			waitForBusyCondition(t, 3*time.Second, "disable to interrupt the long wait", func() bool {
				doc, err := component.ReadDelayedWaits(t.Context())
				return err == nil && len(doc.Waits) == 0
			})
			component.sched.Inflight.Wait()
			restarted, nextHost := kernelManager(t, store, task)
			if !restarted.RestoreDelayedWaits(t.Context()) {
				t.Fatal("could not restore")
			}
			restarted.RunDue(t.Context(), time.Now().Add(2*time.Hour))
			restarted.sched.Inflight.Wait()
			if host.sendCount() != want || nextHost.sendCount() != 0 {
				t.Fatalf("sends before/after restart = %d/%d, want %d/0", host.sendCount(), nextHost.sendCount(), want)
			}
		})
	}
}

func TestKernelPostgresRetryEpochHandoff(t *testing.T) {
	store, task := kernelFixture(t)
	task.Repeat, task.Enabled, task.LastRun = RepeatOnce, false, task.At
	failed := ScheduleRun{ID: "failed", RefID: task.ID, Due: task.At, At: task.At, Status: RunFailed}
	if err := store.PutSettings(t.Context(), map[string]any{TasksKey: []Task{task}, RunsKey: []ScheduleRun{failed}}); err != nil {
		t.Fatal(err)
	}
	previous, stale := kernelManager(t, store, task)
	wait := DelayedWait{ID: "oneoff", Kind: DelayedOneOffRetry, At: task.At, OneOff: &oneOffRetryWait{Run: failed}}
	if err := previous.PersistScheduledRetry(t.Context(), wait); err != nil {
		t.Fatal(err)
	}
	kernelWriter(t, store)
	previous.RunScheduledLimitRetry(t.Context(), wait, true)
	doc, err := previous.ReadDelayedWaits(t.Context())
	if err != nil || stale.sendCount() != 0 || len(doc.Waits) != 1 || doc.Waits[0].Claim != "" {
		t.Fatalf("stale timer consumed the retry: waits=%+v err=%v sends=%d", doc, err, stale.sendCount())
	}
	for _, want := range []int{1, 0} {
		current, host := kernelManager(t, store, task)
		if !current.RestoreDelayedWaits(t.Context()) {
			t.Fatal("restore failed")
		}
		waitForBusyCondition(t, 5*time.Second, "retry to settle", func() bool {
			doc, err := current.ReadDelayedWaits(t.Context())
			return err == nil && len(doc.Waits) == 0
		})
		current.sched.Inflight.Wait()
		if host.sendCount() != want {
			t.Fatalf("restored retry sent %d times, want %d", host.sendCount(), want)
		}
	}
}

func TestKernelPostgresRestartClaimedOneOffRetry(t *testing.T) {
	store, task := kernelFixture(t)
	task.Repeat, task.Enabled, task.LastRun = RepeatOnce, false, task.At
	failed := ScheduleRun{ID: "failed", RefID: task.ID, Due: task.At, At: task.At, Status: RunFailed}
	wait := DelayedWait{ID: "oneoff", Kind: DelayedOneOffRetry, At: task.At, Claim: "previous", OneOff: &oneOffRetryWait{Run: failed}}
	if err := store.PutSettings(t.Context(), map[string]any{TasksKey: []Task{task}, RunsKey: []ScheduleRun{failed},
		DelayedWaitsKey: DelayedWaitDoc{Waits: []DelayedWait{wait}}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		kernelWriter(t, store)
		component, host := kernelManager(t, store, task)
		if !component.RestoreDelayedWaits(t.Context()) {
			t.Fatal("restore failed")
		}
		doc, err := component.ReadDelayedWaits(t.Context())
		runs := busyTaskRuns(component, task.ID)
		if err != nil || len(doc.Waits) != 0 || len(runs) != 1 || !runs[0].DeliveryUnknown || host.sendCount() != 0 {
			t.Fatalf("a claimed retry must settle without replay: waits=%+v err=%v runs=%+v sends=%d", doc, err, runs, host.sendCount())
		}
	}
}
