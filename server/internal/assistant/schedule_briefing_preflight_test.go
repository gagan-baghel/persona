//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func briefingPreflightFixture(t *testing.T, routine string, opts Options, edit func(*schedule.Task)) (*Service, *fakeHub, *selfCheckTestStore, time.Time) {
	t.Helper()
	loc := mustZone(t, "Pacific/Auckland")
	tasks := schedule.TasksFrom(schedule.DefaultRoutines(i18n.En), nil)
	var hour, minute int
	for i := range tasks {
		task := &tasks[i]
		if task.ID != routine {
			continue
		}
		task.Enabled = true
		hour, minute = 9, 1
		if task.ID == "evening" {
			hour, minute = 21, 31
		}
		if edit != nil {
			edit(task)
		}
	}
	f := readyHub()
	f.settings = &Settings{Timezone: loc.String()}
	st := &selfCheckTestStore{memStore: &memStore{}}
	if err := st.PutSetting(t.Context(), schedule.TasksKey, tasks); err != nil {
		t.Fatal(err)
	}
	s := newServiceOnOpts(t, f, st, opts)
	// A transient failure is retried three times, 5, 10 and 20 s apart (#27028): the same three retries, 1 ms apart.
	s.schedule().SetTransientRetryPolicy(schedule.DefaultTransientMaxRetries, 0, time.Millisecond, time.Millisecond, 0, 0)
	// Thursday. The morning occurrence is still Wednesday in UTC.
	return s, f, st, time.Date(2026, 11, 5, hour, minute, 0, 0, loc)
}

func runDueBriefing(t *testing.T, s *Service, id string, now time.Time) schedule.ScheduleRun {
	t.Helper()
	s.schedule().RunDue(t.Context(), now)
	s.schedule().SchedState().Inflight.Wait()
	return lastRunOf(t, s, id)
}

func TestBriefingPreflightSkipsWithLocalizedHistory(t *testing.T) {
	needsBriefingModule(t)
	for _, id := range []string{"morning", "evening"} {
		t.Run(id, func(t *testing.T) {
			s, f, st, now := briefingPreflightFixture(t, id, Options{}, nil)
			run := runDueBriefing(t, s, id, now)
			if !run.QuietBriefingSkip() || run.Error == "" || run.SessionID != "" || run.Execution != nil || schedule.Counted(run) || run.StreakTold {
				t.Fatalf("quiet history = %+v", run)
			}
			if f.sent() != 0 || len(f.modelCalls()) != 0 || len(f.pushed()) != 0 || s.briefTaskRunCount() != 0 {
				t.Fatalf("quiet dispatch: %d sends, %d model calls, %d pushes, %d retained facts", f.sent(), len(f.modelCalls()), len(f.pushed()), s.briefTaskRunCount())
			}
			var runs []schedule.ScheduleRun
			if _, err := st.Setting(t.Context(), schedule.RunsKey, &runs); err != nil || len(runs) != 1 || !runs[0].QuietBriefingSkip() {
				t.Fatalf("stored history = %+v, %v", runs, err)
			}
			for lang, want := range map[string]string{
				"en":      "No new updates. Skipped this run.",
				"zh-Hans": "无新动态，已跳过。",                 // i18n-ignore: exact localized history copy
				"ja":      "新しい動きがなかったため、今回はスキップしました。", // i18n-ignore: exact localized history copy
			} {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/runs?ref="+id, nil)
				req.Header.Set("Accept-Language", lang)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, req)
				var got struct{ Runs []schedule.ScheduleRun }
				if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || len(got.Runs) != 1 || got.Runs[0].Error != want {
					t.Fatalf("history %s: HTTP %d, %s, %v", lang, w.Code, w.Body, err)
				}
			}
			if _, total := s.todayFailures(t.Context(), "*", run.At.Add(-time.Minute), now.Location()); total != 0 {
				t.Fatal("an intentional skip appeared in the failure digest")
			}
		})
	}
}

func TestBriefingPreflightFourthWeekdayRunsAfterRestart(t *testing.T) {
	needsBriefingModule(t)
	s, f, st, thursday := briefingPreflightFixture(t, "morning", Options{}, nil)
	for _, offset := range []int{0, 1, 4} { // Thursday, Friday, Monday
		if got := runDueBriefing(t, s, "morning", thursday.AddDate(0, 0, offset)); !got.QuietBriefingSkip() {
			t.Fatalf("weekday %+v did not skip: %+v", offset, got)
		}
	}
	if f.sent() != 0 || len(f.pushed()) != 0 {
		t.Fatalf("quiet weekdays made %d sends and %d pushes", f.sent(), len(f.pushed()))
	}
	restartedHub := readyHub()
	s = newServiceOn(t, restartedHub, st)
	if got := runDueBriefing(t, s, "morning", thursday.AddDate(0, 0, 5)); got.Status != schedule.RunOK || got.Quiet || got.SessionID == "" || restartedHub.sent() != 1 {
		t.Fatalf("fourth weekday after restart: %+v, %d sends", got, restartedHub.sent())
	}
	if got := runDueBriefing(t, s, "morning", thursday.AddDate(0, 0, 6)); !got.QuietBriefingSkip() || restartedHub.sent() != 1 {
		t.Fatalf("regular run did not reset quiet streak: %+v, %d sends", got, restartedHub.sent())
	}
}

func TestBriefingPreflightLetsSignalsAndUnknownsRun(t *testing.T) {
	needsBriefingModule(t)
	for _, tc := range []struct {
		name        string
		edit        func(*schedule.Task)
		input       func(*Service, *fakeHub, *selfCheckTestStore)
		wantFailure string
	}{
		{name: "routine failure", input: func(s *Service, _ *fakeHub, _ *selfCheckTestStore) {
			s.schedule().RecordRun(schedule.ScheduleRun{ID: "failed-run", RefID: "patrol", Status: schedule.RunFailed, At: time.Now().Add(-time.Minute)})
		}},
		{name: "active agent", input: func(_ *Service, f *fakeHub, _ *selfCheckTestStore) {
			f.setSessions("server", proto.Session{SessionID: "working", State: proto.StateWorking, Status: proto.StatusWorking})
		}},
		{name: "phone calendar", input: func(_ *Service, f *fakeHub, _ *selfCheckTestStore) {
			f.answerApp(assistantwire.AppPhone, assistantwire.PhoneTools, func(json.RawMessage) (any, error) {
				return map[string]any{"tools": []proto.Tool{{Name: "phone_calendar_events"}}}, nil
			})
		}},
		{name: "configured connector", input: func(_ *Service, f *fakeHub, _ *selfCheckTestStore) {
			f.answerAppBlocking(AppConnectors, ConnectorsSignedIn, func(json.RawMessage) (any, error) {
				return map[string]any{"connectors": []string{"calendar"}}, nil
			})
		}},
		{name: "unreadable connector roster", wantFailure: "temporarily unavailable", input: func(_ *Service, f *fakeHub, _ *selfCheckTestStore) {
			f.answerAppBlocking(AppConnectors, ConnectorsSignedIn, func(json.RawMessage) (any, error) {
				return nil, errors.New("temporarily unavailable")
			})
		}},
		{name: "source sync unavailable", input: func(s *Service, _ *fakeHub, _ *selfCheckTestStore) {
			s.SetExtensions(&sourceSyncFixture{ExtensionTools: &guestExt{}, err: errors.New("source sync unavailable")})
		}},
		{name: "unreadable facts", input: func(_ *Service, _ *fakeHub, st *selfCheckTestStore) {
			st.FailKey(acceptanceKey, errors.New("temporarily unavailable"))
		}},
		{name: "custom prompt", edit: func(task *schedule.Task) { task.Prompt = "Review the latest notes." }},
		{name: "ordinary task with facts", edit: func(task *schedule.Task) { task.ID = "my-review" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, st, now := briefingPreflightFixture(t, "morning", Options{}, tc.edit)
			if tc.input != nil {
				tc.input(s, f, st)
			}
			id := "morning"
			if tc.name == "ordinary task with facts" {
				id = "my-review"
			}
			got := runDueBriefing(t, s, id, now)
			if tc.wantFailure != "" {
				if got.Status != schedule.RunFailed || got.Quiet || got.Error != tc.wantFailure {
					t.Fatalf("run failure was lost: %+v", got)
				}
				if len(f.pushedBy(time.Now().Add(time.Second))) == 0 {
					t.Fatal("run failure did not push its fallback")
				}
				return
			}
			if got.Status != schedule.RunOK || got.Quiet || got.SessionID == "" || f.sent() != 1 {
				t.Fatalf("dispatch: %+v, sends=%d", got, f.sent())
			}
		})
	}
}

func TestBriefingPreflightPreservesShellCheck(t *testing.T) {
	needsBriefingModule(t)
	for _, result := range []int{0, 1} {
		s, f, _, now := briefingPreflightFixture(t, "morning", Options{}, func(task *schedule.Task) {
			task.RunIf = &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 1}}
		})
		f.answerNode(proto.MethodRoutineCheck, func(string, json.RawMessage) (any, error) {
			return proto.RoutineCheckResult{ExitCode: result, Reason: "Owner's condition"}, nil
		})
		got := runDueBriefing(t, s, "morning", now)
		if got.Quiet || result == 0 && (got.Status != schedule.RunOK || f.sent() != 1) ||
			result == 1 && (!got.ConditionSkipped || got.Error != "Owner's condition" || f.sent() != 0) {
			t.Fatalf("shell exit %d: %+v, sends=%d", result, got, f.sent())
		}
	}
}

func TestBriefingPreflightUnavailableModulePreservesDispatch(t *testing.T) {
	s, f, _, now := briefingPreflightFixture(t, "morning", Options{ModulesOff: withOptIn("briefing")}, nil)
	if got := runDueBriefing(t, s, "morning", now); got.Status != schedule.RunOK || got.Quiet || got.SessionID == "" || f.sent() != 1 {
		t.Fatalf("dispatch without a briefing runner: %+v, sends=%d", got, f.sent())
	}
}

func TestBriefingPreflightRunNowStillDispatches(t *testing.T) {
	needsBriefingModule(t)
	s, f, _, now := briefingPreflightFixture(t, "morning", Options{}, nil)
	sess, err := s.schedule().RunTaskNow(t.Context(), "morning", now)
	if err != nil || sess.SessionID == "" || f.sent() != 1 || !lastRunOf(t, s, "morning").Manual {
		t.Fatalf("manual dispatch: %+v, %v, sends=%d", sess, err, f.sent())
	}
}

func TestBriefingPreflightRunsIfQuietReceiptCannotBeSaved(t *testing.T) {
	needsBriefingModule(t)
	_, _, st, now := briefingPreflightFixture(t, "morning", Options{}, nil)
	st.putSettingsErr = errors.New("run history write unavailable")
	f := readyHub()
	s := newServiceOn(t, f, st)
	if got := runDueBriefing(t, s, "morning", now); got.Status != schedule.RunOK || got.Quiet || f.sent() != 1 {
		t.Fatalf("dispatch after rejected receipt: %+v, sends=%d", got, f.sent())
	}
}
