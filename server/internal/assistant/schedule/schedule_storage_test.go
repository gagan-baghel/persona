package schedule

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/prompts"
)

func TestWorkoutReceiptPrecedesTaskRemoval(t *testing.T) {
	for _, action := range []string{"delete", "prune"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC()
			task := Task{ID: "workout-w", WorkoutID: "w", Repeat: RepeatOnce, LastRun: now.Add(-doneKeep - time.Hour)}
			const receipt = "health.workout.receipt.w"
			st := &scheduleWriteStore{Store: &platformtest.MemStore{}}
			if err := st.PutSetting(ctx, TasksKey, []Task{task}); err != nil {
				t.Fatal(err)
			}
			s := newServiceOnL4(t, newFakeHubL4(), st)
			remove := func(wantRemoved bool) {
				t.Helper()
				if action == "prune" {
					s.RunDue(ctx, now)
				} else if removed, err := s.DeleteTask(ctx, task.ID); removed != wantRemoved || (err == nil) != wantRemoved {
					t.Fatalf("delete returned %v, %v, want removed=%v", removed, err, wantRemoved)
				}
				if _, present := taskByID(s, task.ID); present == wantRemoved {
					t.Fatalf("task present=%v, want removed=%v", present, wantRemoved)
				}
				assertScheduleStored(t, s, st)
			}

			st.failWrites(receipt)
			remove(false) // The task still deduplicates a retried upload.
			st.failWrites(TasksKey)
			remove(false) // Even a failed schedule save must already have a receipt.
			var kept bool
			if _, err := st.Setting(ctx, receipt, &kept); err != nil || !kept {
				t.Fatalf("receipt missing before schedule save: %v", err)
			}
			st.failWrites("")
			remove(true)
		})
	}
}

func TestScheduleRuntimeWriteFailureRetainsOutcomes(t *testing.T) {
	for _, key := range []string{TasksKey, RunsKey} {
		t.Run(key, func(t *testing.T) {
			s, _, st := scheduleStorageFixture(t)
			now := time.Now().UTC()
			st.failWrites(key)
			s.AdoptConversation("daily", false, "server", "new-session", "claude")
			r := ScheduleRun{RefID: "daily", Kind: "routine", SessionID: "new-session", Status: RunOK, At: now, Of: now}
			r.ID = s.RecordRun(r)
			if r.ID == "" {
				t.Fatal("an executed run lost its ID, so its watcher cannot update it")
			}
			s.UpdateRun(r, RunFailed, "Example runtime failure")
			task, _ := taskByID(s, "daily")
			_, runs := scheduleState(s)
			if task.LastStatus != RunFailed || task.RunSessionID != "new-session" || runs[len(runs)-1].Status != RunFailed {
				t.Fatalf("runtime result or ownership rolled back: %+v, %+v", task, runs)
			}
			// A rejected user mutation must preserve even runtime state not yet saved, including history.
			st.failWrites(TasksKey)
			if ok, err := s.DeleteTask(t.Context(), "daily"); ok || !errors.Is(err, ErrScheduleSave) {
				t.Fatalf("delete: %v, %v", ok, err)
			}
			if task, _ := taskByID(s, "daily"); task.LastStatus != RunFailed || task.RunSessionID != "new-session" {
				t.Fatalf("rejected edit erased a real result: %+v", task)
			}
			st.failWrites("")
			s.UpdateRun(r, RunFailed, "Example runtime failure")
			assertScheduleStored(t, s, st)
			restarted := newServiceOnL4(t, newFakeHubL4(), st)
			_, reloaded := scheduleState(restarted)
			if len(reloaded) != 2 || reloaded[0].ID != "existing" || reloaded[1].ID != r.ID || reloaded[1].Status != RunFailed {
				t.Fatalf("runtime history did not recover: %+v", reloaded)
			}
		})
	}
}

func TestScheduleLateOutcomesPreserveOwnership(t *testing.T) {
	s, _, st := scheduleStorageFixture(t)
	now := time.Now().UTC()
	s.SchedState().Mu.Lock()
	i := s.SchedState().IndexLocked("daily")
	s.SchedState().Tasks[i].LastRun = now
	s.SchedState().Tasks[i].RunSessionID = "current"
	err := s.SaveLocked(s.SchedState(), s.SchedState().Tasks)
	s.SchedState().Mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	st.failWrites(TasksKey)
	r := ScheduleRun{RefID: "daily", SessionID: "old", Status: RunFailed, Of: now.Add(-time.Hour)}
	r.ID = s.RecordRun(r)
	s.UpdateRun(r, RunFailed, "Old run failed")
	cur, _ := taskByID(s, "daily")
	if cur.LastStatus != RunOK || cur.LastSessionID != "previous" || cur.RunSessionID != "current" {
		t.Fatalf("an old result took ownership of the current task: %+v", cur)
	}
	st.failWrites("")
	if _, err := s.DeleteTask(t.Context(), "daily"); err != nil {
		t.Fatal(err)
	}
	s.AdoptConversation("daily", false, "server", "late", "claude")
	s.UpdateRun(r, RunFailed, "Old run failed")
	if _, ok := taskByID(s, "daily"); ok {
		t.Fatal("a late result or adoption resurrected a deleted task")
	}
	assertScheduleStored(t, s, st)
	restarted := newServiceOnL4(t, newFakeHubL4(), st)
	_, runs := scheduleState(restarted)
	if len(runs) != 2 || runs[1].ID != r.ID || runs[1].Error != "Old run failed" {
		t.Fatalf("deletion erased a real run's history: %+v", runs)
	}
}

func TestScheduleDefaultUpgradeWriteFailure(t *testing.T) {
	st := &scheduleWriteStore{Store: &platformtest.MemStore{}}
	old := Task{ID: "morning", Title: "Morning", Repeat: RepeatDaily, Time: "09:00", Prompt: prompts.FormerMorningRoutines()[0],
		RunMachineID: "server", RunSessionID: "kept", LastSessionID: "previous", LastStatus: RunOK}
	if err := st.PutSetting(t.Context(), TasksKey, []Task{old}); err != nil {
		t.Fatal(err)
	}
	st.failWrites(TasksKey)
	s := newServiceOnL4(t, newFakeHubL4(), st)
	if got, ok := taskByID(s, "morning"); !ok || !reflect.DeepEqual(got, old) {
		t.Fatalf("failed default upgrade changed the task: %+v", got)
	}
	assertScheduleStored(t, s, st)
	st.failWrites("")
	restarted := newServiceOnL4(t, newFakeHubL4(), st)
	got, ok := taskByID(restarted, "morning")
	if !ok || got.Prompt != prompts.RenderMorningRoutine() || !got.Facts || got.RunSessionID != old.RunSessionID || got.LastStatus != old.LastStatus {
		t.Fatalf("default upgrade did not recover or changed ownership: %+v", got)
	}
	assertScheduleStored(t, restarted, st)
}

// The root's helpers in schedule_storage_test.go these tests use; the root keeps them for its tests that stay.

// scheduleWriteStore rejects just one setting, without disrupting model settings or reads.
type scheduleWriteStore struct {
	platform.Store
	gate sync.Mutex
	fail string
}

func (st *scheduleWriteStore) failWrites(key string) {
	st.gate.Lock()
	defer st.gate.Unlock()
	st.fail = key
}

func (st *scheduleWriteStore) PutSetting(ctx context.Context, key string, value any) error {
	st.gate.Lock()
	fail := st.fail == key
	st.gate.Unlock()
	if fail {
		return errors.New("injected schedule write failure")
	}
	return st.Store.PutSetting(ctx, key, value)
}

// scheduleStorageFixture is the root's, on a memory store (the root's scheduleStorageOn, which its Postgres test also
// uses). The root's hub was readyHub, with Claude Code on "server" and the session "kept" known: none of the tests here
// starts a run or looks a session up, so the hub here has the machine only.
func scheduleStorageFixture(t *testing.T) (*Component, *hubL4, *scheduleWriteStore) {
	t.Helper()
	st := &scheduleWriteStore{Store: &platformtest.MemStore{}}
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	tasks := []Task{
		{ID: "once", Title: "Once", Prompt: "Example", Repeat: RepeatOnce, At: at, Enabled: true,
			RunMachineID: "server", RunSessionID: "kept", RunLauncher: "claude"},
		{ID: "daily", Title: "Daily", Prompt: "Example", Repeat: RepeatDaily, Time: "09:00", Enabled: true,
			Weekdays: []int{1, 3}, Launcher: "claude", PermissionMode: "default", LastStatus: RunOK, LastSessionID: "previous"},
		{ID: "interval", Title: "Interval", Prompt: "Example", Repeat: RepeatInterval, At: at, EveryMinutes: 30, Enabled: true},
	}
	if err := st.PutSetting(t.Context(), TasksKey, tasks); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(t.Context(), RunsKey, []ScheduleRun{{ID: "existing", RefID: "daily", SessionID: "previous", Status: RunOK}}); err != nil {
		t.Fatal(err)
	}
	f := newFakeHubL4().withMachine()
	s := newServiceOnL4(t, f, st)
	s.LoadSchedule(t.Context())
	return s, f, st
}

func assertScheduleStored(t *testing.T, s *Component, st platform.Store) {
	t.Helper()
	live, _ := scheduleState(s)
	var stored []Task
	if _, err := st.Setting(t.Context(), TasksKey, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(live, stored) {
		t.Fatalf("live tasks differ from storage:\nlive: %+v\nstored: %+v", live, stored)
	}
	restarted := newServiceOnL4(t, newFakeHubL4(), st)
	reloaded, _ := scheduleState(restarted)
	if !reflect.DeepEqual(live, reloaded) {
		t.Fatalf("tasks changed after restart:\nlive: %+v\nreloaded: %+v", live, reloaded)
	}
}
