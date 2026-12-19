//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestScheduledRunImmediateErrorPredatesWatcherBaseline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source bool
	}{
		{name: "new conversation"},
		{name: "source conversation", source: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := readyHub()
				s := New(Options{Hub: f, Logf: testLogf(t)})
				runCtx, cancel := context.WithCancel(context.Background())
				s.running.Store(&runCtx)
				s.schedule().SetTurnPoll(time.Second)
				s.runRetry = time.Minute
				task := schedule.Task{ID: "immediate", Title: "Immediate check", Prompt: "Check now", Repeat: schedule.RepeatOnce,
					At: time.Now(), Enabled: true, MachineID: "server"}
				f.items = []proto.Item{{ID: "old", Role: "assistant", Kind: proto.KindText, Text: "Previous answer"}}
				if tc.source {
					task.SessionID = "s1"
					f.known["s1"] = true
					f.setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Status: proto.StatusDone,
						State: proto.StateIdle, Assistant: true, Cwd: "/home/me/.persona/assistant", UpdatedAt: time.Now().Add(-time.Minute)})
				}
				const errText = "API Error: 400 invalid_request_error: immediate failure"
				f.onAssistantSend = func(f *fakeHub, _ map[string]any) {
					f.items = []proto.Item{{ID: "immediate-error", Role: "assistant", Kind: proto.KindText, Text: errText}}
					f.sessions["server"] = []proto.Session{{SessionID: "s1", MachineID: "server", Status: proto.StatusDone,
						State: proto.StateIdle, Assistant: true, Cwd: "/home/me/.persona/assistant", LastText: errText,
						TurnError: errText, UpdatedAt: time.Now()}}
				}
				setTasks(s, task)
				if _, err := s.schedule().RunTask(task, time.Now(), time.Now(), false, false); err != nil {
					t.Fatal(err)
				}
				<-time.After(3 * s.schedule().TurnPoll())
				synctest.Wait()
				sc := s.schedule().LoadSchedule(context.Background())
				sc.Mu.Lock()
				if len(sc.Runs) != 1 || sc.Runs[0].Status != schedule.RunFailed || sc.Runs[0].Error != errText {
					t.Errorf("immediate terminal turn = %+v, want one failed run with %q", sc.Runs, errText)
				}
				sc.Mu.Unlock()
				if got := f.sent(); got != 1 {
					t.Errorf("immediate failure dispatched %d prompts, want 1", got)
				}
				cancel()
				synctest.Wait()
			})
		})
	}
}

func TestScheduledRunWatchTimeoutRecordsFailureWithoutReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := readyHub()
		s := New(Options{Hub: f, Logf: testLogf(t)})
		s.schedule().SetTurnPoll(time.Second)
		s.runRetry = time.Second
		task := schedule.Task{ID: "timeout", Title: "Long check", Prompt: "Check", Repeat: schedule.RepeatInterval,
			EveryMinutes: 60, At: time.Now(), Enabled: true, MachineID: "server"}
		setTasks(s, task)
		f.setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Status: proto.StatusWorking,
			State: proto.StateWorking, Assistant: true})
		run := schedule.ScheduleRun{RefID: task.ID, Title: task.Title, Status: schedule.RunOK, MachineID: "server", SessionID: "s1", At: time.Now()}
		run.ID = s.schedule().RecordRun(run)
		done := make(chan struct{})
		go func() {
			s.schedule().WatchScheduledRun(run, task, Device{ID: "server", Name: "Example computer"}, schedule.ScheduledRunWatch{Timeout: 5 * time.Second})
			close(done)
		}()
		synctest.Wait()
		<-time.After(6 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("watch did not finish at its timeout")
		}
		sc := s.schedule().LoadSchedule(context.Background())
		sc.Mu.Lock()
		if len(sc.Runs) != 1 || sc.Runs[0].Status != schedule.RunFailed || sc.Runs[0].Error == "" {
			sc.Mu.Unlock()
			t.Fatalf("timed-out watch left the run falsely successful: %+v", sc.Runs)
		}
		failureText := sc.Runs[0].Error
		sc.Mu.Unlock()
		pushes := f.pushed()
		if len(pushes) == 0 || pushes[len(pushes)-1].Body != failureText {
			t.Fatalf("timed-out watch did not alert the owner: %+v", pushes)
		}
		<-time.After(2 * s.runRetry)
		synctest.Wait()
		if got := f.sent(); got != 0 {
			t.Fatalf("unknown watch outcome replayed the task %d times", got)
		}
	})
}
