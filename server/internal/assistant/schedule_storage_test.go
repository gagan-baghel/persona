//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
)

// scheduleWriteStore rejects just one setting, without disrupting model settings or reads.
type scheduleWriteStore struct {
	Store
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

func scheduleStorageFixture(t *testing.T) (*Service, *fakeHub, *scheduleWriteStore) {
	t.Helper()
	return scheduleStorageOn(t, &memStore{})
}

func scheduleStorageOn(t *testing.T, store Store) (*Service, *fakeHub, *scheduleWriteStore) {
	t.Helper()
	st := &scheduleWriteStore{Store: store}
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	tasks := []schedule.Task{
		{ID: "once", Title: "Once", Prompt: "Example", Repeat: schedule.RepeatOnce, At: at, Enabled: true,
			RunMachineID: "server", RunSessionID: "kept", RunLauncher: "claude"},
		{ID: "daily", Title: "Daily", Prompt: "Example", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true,
			Weekdays: []int{1, 3}, Launcher: "claude", PermissionMode: "default", LastStatus: schedule.RunOK, LastSessionID: "previous"},
		{ID: "interval", Title: "Interval", Prompt: "Example", Repeat: schedule.RepeatInterval, At: at, EveryMinutes: 30, Enabled: true},
	}
	if err := st.PutSetting(t.Context(), schedule.TasksKey, tasks); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(t.Context(), schedule.RunsKey, []schedule.ScheduleRun{{ID: "existing", RefID: "daily", SessionID: "previous", Status: schedule.RunOK}}); err != nil {
		t.Fatal(err)
	}
	f := readyHub()
	f.known["kept"] = true
	s := newServiceOn(t, f, st)
	s.schedule().LoadSchedule(t.Context())
	return s, f, st
}

func assertScheduleStored(t *testing.T, s *Service, st Store) {
	t.Helper()
	live, _ := scheduleState(s)
	var stored []schedule.Task
	if _, err := st.Setting(t.Context(), schedule.TasksKey, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(live, stored) {
		t.Fatalf("live tasks differ from storage:\nlive: %+v\nstored: %+v", live, stored)
	}
	restarted := newServiceOn(t, newFakeHub(), st)
	reloaded, _ := scheduleState(restarted)
	if !reflect.DeepEqual(live, reloaded) {
		t.Fatalf("tasks changed after restart:\nlive: %+v\nreloaded: %+v", live, reloaded)
	}
}

func TestScheduleMutationWriteFailure(t *testing.T) {
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "tasks", `{"title":"New","prompt":"Example","repeat":"once","at":"2099-01-01T09:00:00Z","enabled":true}`},
		{"PUT", "tasks/daily", `{"title":"Edited","prompt":"Changed","repeat":"daily","time":"10:00","weekdays":[2,4],"enabled":false}`},
		{"DELETE", "tasks/once", ""},
		{"POST", "tasks/once/fresh", ""},
		{"PUT", "routines", `{"routines":[{"id":"daily","title":"Edited","prompt":"Changed","time":"10:00","enabled":false}]}`},
		{"DELETE", "followups/once", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			s, f, st := scheduleStorageFixture(t)
			before, history := scheduleState(s)
			events := f.eventTypes()
			st.failWrites(schedule.TasksKey)
			w := scheduleRequest(s, tc.method, tc.path, tc.body)
			if w.Code != http.StatusServiceUnavailable || w.Body.Len() == 0 {
				t.Fatalf("failed save: HTTP %d: %s", w.Code, w.Body)
			}
			after, runs := scheduleState(s)
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, runs) || f.eventTypes() != events {
				t.Fatal("failed mutation changed tasks, history or broadcasts")
			}
			assertScheduleStored(t, s, st)
			st.failWrites("")
			if w := scheduleRequest(s, tc.method, tc.path, tc.body); w.Code != http.StatusOK {
				t.Fatalf("retry: HTTP %d: %s", w.Code, w.Body)
			}
			assertScheduleStored(t, s, st)
			if _, runs := scheduleState(s); !reflect.DeepEqual(history, runs) {
				t.Fatal("successful edit changed existing history")
			}
		})
	}
}

func TestScheduleToolWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name, session, args string
		attest              bool
	}{
		{"schedule_followup", "", `{"at":"30m","title":"New","prompt":"New task"}`, false},
		{"schedule_followup", "previous", `{"at":"30m","title":"Daily","prompt":"Example updated","user_requested":true}`, true},
		{"schedule_followup", "once-run", `{"at":"30m","title":"Once","prompt":"Example","user_requested":true}`, true},
		{"schedule_routine", "s1", `{"title":"New","prompt":"Example","time":"10:00","user_requested":true}`, true},
		{"schedule_routine", "s1", `{"id":"daily","title":"Edited","time":"10:00","user_requested":true}`, true},
		{"cancel_followup", "", `{"id":"once"}`, false},
		{"delete_routine", "", `{"id":"daily"}`, false},
	} {
		t.Run(tc.name+tc.args, func(t *testing.T) {
			s, f, st := scheduleStorageFixture(t)
			if tc.session == "once-run" {
				s.schedule().SchedState().Mu.Lock()
				s.schedule().SchedState().Tasks[s.schedule().SchedState().IndexLocked("once")].Enabled = false
				s.schedule().SchedState().Mu.Unlock()
				s.schedule().RecordRun(schedule.ScheduleRun{RefID: "once", SessionID: tc.session, Status: schedule.RunOK, At: time.Now().UTC()})
			}
			if tc.attest {
				attestScheduleOwnerTurn(t, s, f, "server", tc.session, "每天定时帮我新建或修改这个周期任务")
			}
			before, history := scheduleState(s)
			events := f.eventTypes()
			st.failWrites(schedule.TasksKey)
			out, err := s.runTool(t.Context(), "server", tc.session, tc.name, json.RawMessage(tc.args))
			if !errors.Is(err, schedule.ErrScheduleSave) || out != "" {
				t.Fatalf("failed tool save returned %q, %v", out, err)
			}
			after, runs := scheduleState(s)
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, runs) || f.eventTypes() != events {
				t.Fatal("failed tool changed tasks, history or broadcasts")
			}
			assertScheduleStored(t, s, st)
			st.failWrites("")
			if _, err := s.runTool(t.Context(), "server", tc.session, tc.name, json.RawMessage(tc.args)); err != nil {
				t.Fatal(err)
			}
			assertScheduleStored(t, s, st)
		})
	}
}

func scheduleSendCount(f *fakeHub) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call.Method == DeviceAssistantSend {
			n++
		}
	}
	return n
}

func TestScheduleDueAdmissionWriteFailure(t *testing.T) {
	now := time.Date(2026, 11, 2, 9, 1, 0, 0, time.UTC)
	for _, repeat := range []string{schedule.RepeatOnce, schedule.RepeatInterval, schedule.RepeatDaily, "stale daily"} {
		t.Run(repeat, func(t *testing.T) {
			s, f, st := scheduleStorageFixture(t)
			if _, err := s.updateSettings(t.Context(), func(v *Settings) error { v.Timezone = "UTC"; return nil }); err != nil {
				t.Fatal(err)
			}
			task := schedule.Task{ID: "due", Title: "Due", Prompt: "Example", Repeat: repeat, Enabled: true,
				At: now.Add(-time.Minute), EveryMinutes: 30, Time: "09:00", LastRun: now.Add(-24 * time.Hour)}
			if repeat == "stale daily" {
				task.Repeat, task.Time = schedule.RepeatDaily, "08:00"
			}
			// Include a completed task that cleanup would remove in the same batch.
			tasks := []schedule.Task{task, {ID: "done", Repeat: schedule.RepeatOnce, LastRun: now.Add(-48 * time.Hour)}}
			if err := st.PutSetting(t.Context(), schedule.TasksKey, tasks); err != nil {
				t.Fatal(err)
			}
			setTasks(s, tasks...)
			before, history := scheduleState(s)
			events := f.eventTypes()
			st.failWrites(schedule.TasksKey)
			s.schedule().RunDue(t.Context(), now)
			s.schedule().SchedState().Inflight.Wait()
			after, runs := scheduleState(s)
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, runs) || scheduleSendCount(f) != 0 || f.eventTypes() != events {
				t.Fatalf("failed admission consumed or dispatched tasks: %+v, %+v", after, runs)
			}
			assertScheduleStored(t, s, st)
			st.failWrites("")
			s.schedule().RunDue(t.Context(), now)
			s.schedule().SchedState().Inflight.Wait()
			wantSends := 1
			if repeat == "stale daily" {
				wantSends = 0
			}
			if scheduleSendCount(f) != wantSends {
				t.Fatalf("recovered admission: sent %d, want %d", scheduleSendCount(f), wantSends)
			}
			assertScheduleStored(t, s, st)
			restarted := newServiceOn(t, readyHub(), st)
			restarted.schedule().RunDue(t.Context(), now)
			restarted.schedule().SchedState().Inflight.Wait()
			_, reloadedRuns := scheduleState(restarted)
			if len(reloadedRuns) != len(history)+1 {
				t.Fatalf("restart repeated a consumed run: %+v", reloadedRuns)
			}
		})
	}
}

func TestScheduleManualAdmissionWriteFailure(t *testing.T) {
	for _, path := range []string{"tasks/once/run", "followups/once/run", "tasks/daily/run", "routines/daily/run", "tasks/interval/run"} {
		t.Run(path, func(t *testing.T) {
			s, f, st := scheduleStorageFixture(t)
			before, history := scheduleState(s)
			events := f.eventTypes()
			st.failWrites(schedule.TasksKey)
			if w := scheduleRequest(s, "POST", path, ""); w.Code != http.StatusServiceUnavailable {
				t.Fatalf("failed admission: HTTP %d: %s", w.Code, w.Body)
			}
			after, runs := scheduleState(s)
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, runs) || scheduleSendCount(f) != 0 || f.eventTypes() != events {
				t.Fatal("failed manual admission changed state or dispatched work")
			}
			assertScheduleStored(t, s, st)
			st.failWrites("")
			if w := scheduleRequest(s, "POST", path, ""); w.Code != http.StatusOK {
				t.Fatalf("retry: HTTP %d: %s", w.Code, w.Body)
			}
			if scheduleSendCount(f) != 1 {
				t.Fatalf("retry sends: %d", scheduleSendCount(f))
			}
			assertScheduleStored(t, s, st)
		})
	}
}

func TestScheduleSentRunSurvivesOutcomeWriteFailure(t *testing.T) {
	for _, key := range []string{schedule.TasksKey, schedule.RunsKey} {
		t.Run(key, func(t *testing.T) {
			s, f, st := scheduleStorageFixture(t)
			if _, _, err := s.schedule().ForgetConversation(t.Context(), "once"); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			f.onAssistantSend = func(_ *fakeHub, _ map[string]any) { st.failWrites(key) }
			f.mu.Unlock()
			w := scheduleRequest(s, "POST", "tasks/once/run", "")
			if w.Code != http.StatusOK || scheduleSendCount(f) != 1 {
				t.Fatalf("work was sent, but its real outcome was hidden: HTTP %d, sends %d: %s", w.Code, scheduleSendCount(f), w.Body)
			}
			task, _ := taskByID(s, "once")
			_, runs := scheduleState(s)
			r := runs[len(runs)-1]
			if task.Enabled || task.RunSessionID == "" || task.RunSessionID != r.SessionID || r.Status != schedule.RunOK {
				t.Fatalf("executed work or its conversation was rolled back: %+v, %+v", task, r)
			}
			st.failWrites("")
			s.schedule().UpdateRun(r, schedule.RunOK, "")
			assertScheduleStored(t, s, st)
			restarted := newServiceOn(t, newFakeHub(), st)
			_, reloaded := scheduleState(restarted)
			if len(reloaded) != len(runs) || reloaded[len(reloaded)-1].ID != r.ID {
				t.Fatalf("run history was lost: %+v", reloaded)
			}
		})
	}
}

func TestScheduleFailedMutationPreservesConcurrentChanges(t *testing.T) {
	for _, outcome := range []bool{false, true} {
		t.Run(map[bool]string{false: "user edit", true: "runtime outcome"}[outcome], func(t *testing.T) {
			s, _, base := scheduleStorageFixture(t)
			var blockOnce sync.Once
			entered, release := make(chan struct{}), make(chan struct{})
			st := &storeOver{Store: base, putSetting: func(ctx context.Context, key string, value any) error {
				blocked := false
				if key == schedule.TasksKey {
					blockOnce.Do(func() {
						blocked = true
						close(entered)
					})
				}
				if blocked {
					select {
					case <-release:
						return errors.New("injected delayed write failure")
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return base.PutSetting(ctx, key, value)
			}}
			s.setStore(func() Store { return st })
			failed := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				failed <- scheduleRequest(s, "PUT", "tasks/daily", `{"title":"Rejected","prompt":"Rejected","repeat":"daily","time":"10:00","enabled":false}`)
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("mutation did not reach the failing write")
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if outcome {
					s.schedule().RecordRun(schedule.ScheduleRun{RefID: "once", Status: schedule.RunFailed, Error: "Example failure"})
				} else {
					_, _, _ = s.schedule().ForgetConversation(context.Background(), "once")
				}
			}()
			close(release)
			if w := <-failed; w.Code != http.StatusServiceUnavailable {
				t.Fatalf("failed write: HTTP %d: %s", w.Code, w.Body)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("concurrent change did not finish")
			}
			daily, _ := taskByID(s, "daily")
			once, _ := taskByID(s, "once")
			if daily.Title != "Daily" || daily.Time != "09:00" || !daily.Enabled {
				t.Fatalf("rejected mutation leaked: %+v", daily)
			}
			if outcome && once.LastStatus != schedule.RunFailed || !outcome && once.RunSessionID != "" {
				t.Fatalf("concurrent valid change was lost: %+v", once)
			}
			assertScheduleStored(t, s, st)
		})
	}
}

func TestSchedulePostgresWriteFailure(t *testing.T) {
	s, f, st := scheduleStorageOn(t, scheduleStore(t))
	before, history := scheduleState(s)
	st.failWrites(schedule.TasksKey)
	body := `{"title":"New","prompt":"Example","repeat":"once","at":"2099-01-01T09:00:00Z","enabled":true}`
	if w := scheduleRequest(s, "POST", "tasks", body); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("Postgres write failure: HTTP %d: %s", w.Code, w.Body)
	}
	assertScheduleStored(t, s, st)
	st.failWrites("")
	if w := scheduleRequest(s, "POST", "tasks", body); w.Code != http.StatusOK {
		t.Fatalf("Postgres retry: HTTP %d: %s", w.Code, w.Body)
	}
	assertScheduleStored(t, s, st)
	if tasks, _ := scheduleState(s); len(tasks) != len(before)+1 {
		t.Fatal("successful retry did not create exactly one task")
	}
	// Admit real scheduled work against the same database, with only the node simulated.
	now := time.Now().UTC()
	tasks := []schedule.Task{{ID: "due", Title: "Due", Prompt: "Example", Repeat: schedule.RepeatOnce, Enabled: true, At: now.Add(-time.Minute)}}
	if err := st.PutSetting(t.Context(), schedule.TasksKey, tasks); err != nil {
		t.Fatal(err)
	}
	setTasks(s, tasks...)
	st.failWrites(schedule.TasksKey)
	s.schedule().RunDue(t.Context(), now)
	s.schedule().SchedState().Inflight.Wait()
	if scheduleSendCount(f) != 0 {
		t.Fatal("failed consumed marker dispatched work")
	}
	assertScheduleStored(t, s, st)
	st.failWrites("")
	s.schedule().RunDue(t.Context(), now)
	s.schedule().SchedState().Inflight.Wait()
	assertScheduleStored(t, s, st)
	restarted := newServiceOn(t, readyHub(), st)
	restarted.schedule().RunDue(t.Context(), now)
	restarted.schedule().SchedState().Inflight.Wait()
	_, runs := scheduleState(restarted)
	if scheduleSendCount(f) != 1 || len(runs) != len(history)+1 {
		t.Fatalf("Postgres readback did not keep admission/history: sends %d, runs %+v", scheduleSendCount(f), runs)
	}
}
