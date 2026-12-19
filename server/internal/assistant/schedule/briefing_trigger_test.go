package schedule

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type briefingTestHost struct{ *transientTestHost }

func (host briefingTestHost) DirectionTaskPrompt(_ context.Context, task Task, due, now time.Time, loc *time.Location, manual, kb bool) string {
	return TaskPrompt(task, due, now, loc, manual, kb, true)
}

func (host briefingTestHost) finishTurn(session proto.Session, ask proto.Item, fail bool) {
	host.setItems(ask)
	session.Status, session.State = proto.StatusWorking, proto.StateWorking
	host.base.SetSessions(session.MachineID, session)
	<-time.After(3 * time.Second)
	synctest.Wait()
	session.Status, session.State = proto.StatusDone, proto.StateIdle
	if fail {
		session.TurnError, session.TurnErrorCode = "model_not_found", proto.TurnErrorModelRoute
	}
	host.base.SetSessions(session.MachineID, session)
	host.setItems(ask, proto.Item{ID: "answer", Role: "assistant", Kind: proto.KindText, Text: "Result"},
		proto.Item{ID: "end", Role: "assistant", Kind: "turn_duration"})
	<-time.After(5 * time.Second)
	synctest.Wait()
}

type briefingRecorder struct {
	disabled bool
	prepared int
	sent     []ScheduleRun
	reached  []string
	fallback []ScheduleRun
	retries  []bool
}

func (rec *briefingRecorder) Prepare(_ context.Context, task *Task, _ time.Time, _ func() bool) bool {
	rec.prepared++
	task.PreparedBriefing = !rec.disabled
	if task.PreparedBriefing {
		task.FactsText = "Fixed facts from this occurrence"
	}
	return false
}

func (rec *briefingRecorder) Sent(run ScheduleRun, _ Task) {
	rec.sent = append(rec.sent, run)
}

func (rec *briefingRecorder) Reached(session string) { rec.reached = append(rec.reached, session) }

func (rec *briefingRecorder) Fallback(_ context.Context, run ScheduleRun, _ Task, _ assistantwire.Device) {
	rec.fallback = append(rec.fallback, run)
}

func (rec *briefingRecorder) NotStarted(_ context.Context, _ Task, _ ScheduleRun, retry bool) {
	rec.retries = append(rec.retries, retry)
}

func (*briefingRecorder) InputsQuiet(context.Context, Task, time.Time) bool { return false }

func TestBriefingScheduledTrigger(t *testing.T) {
	for _, test := range []struct {
		name                    string
		disabled, absent, fails bool
	}{
		{name: "success"},
		{name: "model failure", fails: true},
		{name: "disabled", disabled: true},
		{name: "disabled failure", disabled: true, fails: true},
		{name: "no hooks", absent: true},
		{name: "no hooks failure", absent: true, fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				session := proto.Session{MachineID: "mac", SessionID: "chat-1", Assistant: true, Status: proto.StatusDone, State: proto.StateIdle}
				_, transient, base := newTransientHarness(t, "morning", ctx, session)
				host := briefingTestHost{transient}
				base.SetLocation(time.FixedZone("owner", 9*60*60))
				recorder := &briefingRecorder{disabled: test.disabled}
				var hooks Briefing = recorder
				if test.absent {
					hooks = nil
				}
				component := NewWithFeatures(host, hooks, nil, host.PushRoutine)
				due := time.Now().UTC()
				task := Task{ID: "morning", Title: "Morning", Prompt: "Check", Repeat: RepeatDaily, Time: "09:00", Facts: true,
					Enabled: true, MachineID: session.MachineID, SessionID: session.SessionID}
				if err := base.MemStore().PutSetting(ctx, TasksKey, []Task{task}); err != nil {
					t.Fatal(err)
				}
				ask := proto.Item{ID: "ask", Role: "user", Kind: proto.KindText}
				host.onSend = func(_ int, args map[string]any) error {
					ask.Source = args["message_source"].(*proto.MessageSource)
					ask.Text = args["text"].(string)
					return nil
				}
				component.RunDue(ctx, due)
				synctest.Wait()
				if ask.Source == nil || ask.Source.ScheduleRunID == "" || len(recorder.reached) != 0 {
					t.Fatalf("expected one dispatch, not a completed briefing: source=%+v reached=%v", ask.Source, recorder.reached)
				}
				active := !test.absent && !test.disabled
				if strings.Contains(ask.Text, "Fixed facts from this occurrence") != active {
					t.Fatalf("unexpected facts in prompt: %q", ask.Text)
				}
				host.finishTurn(session, ask, test.fails)
				NewWithFeatures(host, hooks, nil, host.PushRoutine).RunDue(ctx, due.Add(time.Minute))
				synctest.Wait()
				if sends, _ := host.sendRecords(); len(sends) != 1 {
					t.Fatalf("sends after restart = %d, want 1", len(sends))
				}
				runs := busyTaskRuns(component, task.ID)
				if len(runs) != 1 || !runs[0].Due.Equal(due) || runs[0].ID != ask.Source.ScheduleRunID {
					t.Fatalf("wrong occurrence: %+v", runs)
				}
				if !test.absent && (recorder.prepared != 1 || len(recorder.sent) != 1 || !recorder.sent[0].Due.Equal(due)) {
					t.Fatalf("prepared=%d sent=%+v", recorder.prepared, recorder.sent)
				}
				pushes := host.pushList()
				switch {
				case !test.fails:
					if runs[0].Phase != assistantwire.ScheduleSucceeded || len(pushes)+len(recorder.fallback) != 0 ||
						!test.absent && !slices.Equal(recorder.reached, []string{session.SessionID}) {
						t.Fatalf("success: phase=%s reached=%v notices=%d", runs[0].Phase, recorder.reached, len(pushes))
					}
				case runs[0].Status != RunFailed || len(recorder.reached) != 0:
					t.Fatalf("model failure: status=%s reached=%v", runs[0].Status, recorder.reached)
				case active:
					if len(pushes) != 0 || len(recorder.fallback) != 1 || recorder.fallback[0].ID != runs[0].ID {
						t.Fatalf("fallback=%+v notices=%d", recorder.fallback, len(pushes))
					}
				case len(pushes) != 1 || len(recorder.fallback) != 0:
					t.Fatalf("expected only the ordinary failure notice, got %d notices, %d fallbacks", len(pushes), len(recorder.fallback))
				}
			})
		})
	}
}

func TestBriefingNotStartedRetry(t *testing.T) {
	for _, disable := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			session := proto.Session{MachineID: "mac", SessionID: "chat-1", Assistant: true, Status: proto.StatusDone, State: proto.StateIdle}
			_, host, _ := newTransientHarness(t, "evening", t.Context(), session)
			recorder := &briefingRecorder{}
			component := NewWithFeatures(host, recorder, nil, host.PushRoutine)
			component.SetTransientRetryPolicy(0, 0, 0, 0, 0, 0)
			due := time.Now().UTC()
			task := Task{ID: "evening", Title: "Review", Prompt: "Check", Repeat: RepeatDaily, Time: "21:30", LastRun: due,
				Enabled: true, Report: true, MachineID: session.MachineID, SessionID: session.SessionID}
			component.sched.Loaded, component.sched.Tasks = true, []Task{task}
			host.onSend = func(int, map[string]any) error { return rpc.NotSent(errors.New("offline")) }
			if _, err := component.RunTask(task, due, due, false, false); err == nil {
				t.Fatal("unsent report succeeded")
			}
			initial := busyTaskRuns(component, task.ID)
			if len(initial) != 1 || initial[0].Retried || initial[0].DeliveryUnknown || !initial[0].Due.Equal(due) {
				t.Fatalf("expected one confirmed failure: %+v", initial)
			}
			failed := initial[0]
			component.RetryNotStarted(task.ID, modapi.BriefScheduleRun{ID: failed.ID, RefID: failed.RefID, Due: failed.Due})
			synctest.Wait()
			want := []bool{true, false}
			if disable {
				component.sched.Mu.Lock()
				component.sched.Tasks[0].Enabled = false
				component.sched.Mu.Unlock()
				want = []bool{true}
			}
			<-time.After(2 * RunRetryDelay)
			synctest.Wait()
			if !slices.Equal(recorder.retries, want) || len(recorder.sent)+len(recorder.fallback) != 0 {
				t.Fatalf("wrong pre-delivery delegation: %+v", recorder)
			}
			runs := busyTaskRuns(component, task.ID)
			if len(runs) != len(want) || !disable && !slices.ContainsFunc(runs, func(run ScheduleRun) bool {
				return run.Retried && run.Due.Equal(due) && run.ID != failed.ID
			}) {
				t.Fatalf("disabled=%t: wrong retry occurrence: %+v", disable, runs)
			}
		})
	}
}

func TestBriefingFallbackReceiptAcrossWritersAndRestart(t *testing.T) {
	store := newCASTestStore()
	first := newServiceOnSK(t, readyHubST(), store)
	second := newServiceOnSK(t, readyHubST(), store)
	first.LoadSchedule(t.Context())
	second.LoadSchedule(t.Context())
	claimed := make(chan bool, 2)
	for _, writer := range []*Component{first, second} {
		go func() { claimed <- writer.ClaimFallbackReceipt(t.Context(), "morning@day-one") }()
	}
	if <-claimed == <-claimed {
		t.Fatal("exactly one writer must claim the fallback")
	}
	restarted := newServiceOnSK(t, readyHubST(), store)
	if restarted.ClaimFallbackReceipt(t.Context(), "morning@day-one") || !restarted.ClaimFallbackReceipt(t.Context(), "morning@day-two") {
		t.Fatal("a restart must suppress only the previous occurrence")
	}
}
