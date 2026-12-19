package schedule

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestUntilExpiresAnIntervalThatIsAlreadyDue(t *testing.T) {
	h, loc := untilService(t)
	now := time.Date(2026, 11, 9, 10, 0, 0, 0, loc)
	at := now.Add(-time.Hour)
	end := now.Add(-time.Minute)
	setTasks(h, Task{ID: "p", Title: "巡检", Prompt: "看看", Repeat: RepeatInterval, EveryMinutes: 30,
		At: at, Until: end.UTC(), Enabled: true})

	h.RunDue(context.Background(), now)

	got, ok := taskByID(h, "p")
	reason := i18n.T(i18n.Default, "assistant-schedule.until")
	if !ok || got.Enabled || !got.At.Equal(at) || !got.LastRun.Equal(now.UTC()) || got.LastStatus != RunSkipped || got.LastError != reason {
		t.Fatalf("an interval whose end time has passed is turned off, not run: %+v", got)
	}
	runs := scheduleRuns(h)
	if len(runs) != 1 || runs[0].Status != RunSkipped || runs[0].Error != reason || runs[0].RefID != "p" ||
		runs[0].Kind != got.Kind() || runs[0].Title != "巡检" || !runs[0].Due.Equal(end.UTC()) ||
		!runs[0].At.Equal(now.UTC()) || !runs[0].Of.Equal(now.UTC()) || !runs[0].Ended {
		t.Fatalf("skipped run: %+v", runs)
	}
}

func TestUntilExpiresADailyThatIsNotDueYet(t *testing.T) {
	h, loc := untilService(t)
	now := time.Date(2026, 11, 9, 10, 0, 0, 0, loc)
	last := time.Date(2026, 11, 9, 9, 0, 0, 0, loc)
	end := time.Date(2026, 11, 9, 9, 30, 0, 0, loc)
	setTasks(h, Task{ID: "d", Title: "早报", Prompt: "x", Repeat: RepeatDaily, Time: "09:00", Enabled: true,
		LastRun: last.UTC(), Until: end.UTC()})

	h.RunDue(context.Background(), now)
	h.SchedState().Inflight.Wait()

	got, _ := taskByID(h, "d")
	reason := i18n.T(i18n.Default, "assistant-schedule.until")
	if got.Enabled || got.LastStatus != RunSkipped || got.LastError != reason {
		t.Fatalf("a daily task past its end time is turned off even when today's run already happened: %+v", got)
	}
	runs := scheduleRuns(h)
	if len(runs) != 1 || runs[0].Status != RunSkipped || runs[0].Error != reason || !runs[0].Due.Equal(end.UTC()) || runs[0].RefID != "d" {
		t.Fatalf("skipped run: %+v", runs)
	}
}

func TestUntilAtTheExactEndTimeDoesNotRun(t *testing.T) {
	h, _ := untilService(t)
	now := time.Now().UTC().Truncate(time.Second)
	at := now.Add(-time.Minute)
	setTasks(h, Task{ID: "p", Title: "巡检", Prompt: "w", Repeat: RepeatInterval, EveryMinutes: 30,
		At: at, Until: now, Enabled: true})

	h.RunDue(context.Background(), now)

	got, _ := taskByID(h, "p")
	if got.Enabled || !got.At.Equal(at) || got.LastStatus != RunSkipped {
		t.Fatalf("a run at exactly the end time does not go: %+v", got)
	}
}

func TestUntilInDescribeSchedule(t *testing.T) {
	h, loc := untilService(t)
	end := time.Date(2026, 12, 1, 18, 0, 0, 0, loc)
	hidden := time.Date(2026, 12, 2, 18, 0, 0, 0, loc)
	setTasks(h,
		Task{ID: "d", Title: "早报", Prompt: "x", Repeat: RepeatDaily, Time: "09:00", Enabled: true, Until: end.UTC()},
		Task{ID: "e", Title: "晚报", Prompt: "y", Repeat: RepeatDaily, Time: "21:00", Enabled: true},
		Task{ID: "f", Title: "一次", Prompt: "z", Repeat: RepeatOnce, At: time.Now().Add(time.Hour), Enabled: true, Until: hidden.UTC()},
	)
	text := h.DescribeSchedule(context.Background(), "")
	line := func(id string) string {
		t.Helper()
		for _, l := range strings.Split(text, "\n") {
			if strings.Contains(l, "- "+id+" ") {
				return l
			}
		}
		t.Fatalf("no line for %s in %s", id, text)
		return ""
	}
	if !strings.Contains(line("d"), ", until 2026-12-01 18:00") {
		t.Fatalf("daily: %s", text)
	}
	if strings.Contains(line("e"), ", until") || strings.Contains(line("f"), ", until") || strings.Contains(text, "2026-12-02 18:00") {
		t.Fatalf("end time showed where it should not: %s", text)
	}
}

// The root's helpers in schedule_until_test.go these tests use; the root keeps them for its tests that stay.

func untilService(t *testing.T) (*Component, *time.Location) {
	t.Helper()
	f := newFakeHubL4()
	f.settings = &settingsL4{Timezone: "Asia/Shanghai"}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return newStorelessL4(t, f), loc
}

func scheduleRuns(s *Component) []ScheduleRun {
	sc := s.LoadSchedule(context.Background())
	sc.Mu.Lock()
	defer sc.Mu.Unlock()
	return append([]ScheduleRun(nil), sc.Runs...)
}

func TestUntilThroughTheTaskRoutes(t *testing.T) {
	h, do := routesL4(t, newFakeHubL4(), nil)
	base := `{"title":"巡检","prompt":"看看","repeat":"interval","every_minutes":30,"enabled":true`
	rec := do("POST", "/api/v1/assistant/tasks", base+`,"until":"2099-06-01T12:00:00+08:00"}`)
	var created struct{ Task Task }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.Task.ID == "" {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	want := time.Date(2099, 6, 1, 4, 0, 0, 0, time.UTC)
	if !created.Task.Until.Equal(want) {
		t.Fatalf("stored until = %v, want %v", created.Task.Until, want)
	}
	id := created.Task.ID

	rec = do("PUT", "/api/v1/assistant/tasks/"+id, base+`}`)
	if rec.Code != 200 {
		t.Fatalf("put without until: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, id); !got.Until.Equal(want) {
		t.Fatalf("omitting until wiped it: %+v", got)
	}

	rec = do("PUT", "/api/v1/assistant/tasks/"+id, base+`,"until":null}`)
	if rec.Code != 200 {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, id); !got.Until.IsZero() {
		t.Fatalf("null did not clear until: %+v", got)
	}

	future := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	rec = do("PUT", "/api/v1/assistant/tasks/"+id, base+`,"until":"`+future.Format(time.RFC3339)+`"}`)
	if rec.Code != 200 {
		t.Fatalf("future: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, id); !got.Until.Equal(future) || got.Until.Location() != time.UTC {
		t.Fatalf("future until not stored in UTC: %v", got.Until)
	}

	past := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	before, _ := taskByID(h, id)
	rec = do("PUT", "/api/v1/assistant/tasks/"+id, `{"title":"不该保存","prompt":"看看","repeat":"interval","every_minutes":30,"enabled":true,"until":"`+past+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a past until on an enabled task: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, id); got.Title != before.Title || !got.Until.Equal(before.Until) {
		t.Fatalf("the refused put was saved: %+v", got)
	}
	for _, bad := range []string{`""`, `1`, `{}`, `[]`} {
		rec = do("PUT", "/api/v1/assistant/tasks/"+id, base+`,"until":`+bad+`}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("until %s: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if got, _ := taskByID(h, id); !got.Until.Equal(before.Until) {
		t.Fatalf("a bad until changed it: %+v", got)
	}

	rec = do("PUT", "/api/v1/assistant/tasks/"+id, `{"title":"巡检","prompt":"看看","repeat":"interval","every_minutes":30,"enabled":false,"until":"`+past+`"}`)
	if rec.Code != 200 {
		t.Fatalf("a disabled task may keep a past until: %d %s", rec.Code, rec.Body)
	}
	pastAt, _ := time.Parse(time.RFC3339, past)
	if got, _ := taskByID(h, id); got.Enabled || !got.Until.Equal(pastAt) {
		t.Fatalf("disabled past until: %+v", got)
	}

	rec = do("POST", "/api/v1/assistant/tasks", `{"title":"喝水","prompt":"提醒我喝水","repeat":"once","at":"2099-01-01T09:00:00Z","enabled":true,"until":"2099-06-01T12:00:00Z"}`)
	var once struct{ Task Task }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &once) != nil || !once.Task.Until.IsZero() {
		t.Fatalf("a one-off drops until: %d %s", rec.Code, rec.Body)
	}

	rel := time.Now()
	rec = do("POST", "/api/v1/assistant/tasks", `{"title":"稍后","prompt":"看看","repeat":"interval","every_minutes":30,"enabled":true,"until":"2h"}`)
	var relative struct{ Task Task }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &relative) != nil ||
		relative.Task.Until.Before(rel.Add(2*time.Hour-time.Second)) || relative.Task.Until.After(rel.Add(2*time.Hour+time.Second)) {
		t.Fatalf("relative until: %d %s", rec.Code, rec.Body)
	}
}

func TestEnablingDropsAPastUntilTheClientLeftOut(t *testing.T) {
	h, do := routesL4(t, newFakeHubL4(), nil)
	past := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	setTasks(h, Task{ID: "p", Title: "巡检", Prompt: "看看", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: false, Until: past})
	body := `{"title":"巡检","prompt":"看看","repeat":"interval","every_minutes":30,"enabled":true`
	rec := do("PUT", "/api/v1/assistant/tasks/p", body+"}")
	got, _ := taskByID(h, "p")
	if rec.Code != 200 || !got.Enabled || !got.Until.IsZero() {
		t.Fatalf("turning it back on without until: %d %+v %s", rec.Code, got, rec.Body)
	}
	// Saying the past time while turning it on is still refused, and nothing is saved.
	setTasks(h, Task{ID: "p", Title: "巡检", Prompt: "看看", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: false, Until: past})
	rec = do("PUT", "/api/v1/assistant/tasks/p", body+`,"until":"`+past.Format(time.RFC3339)+`"}`)
	got, _ = taskByID(h, "p")
	if rec.Code != http.StatusBadRequest || got.Enabled || !got.Until.Equal(past) {
		t.Fatalf("an explicit past until while enabling: %d %+v", rec.Code, got)
	}
}

func TestUntilLegacyRoutinesPutKeepsIt(t *testing.T) {
	h, do := routesL4(t, newFakeHubL4(), nil)
	end := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	setTasks(h, Task{ID: "morning", Title: "早报", Prompt: "x", Repeat: RepeatDaily, Time: "09:00", Enabled: true, Until: end})
	rec := do(http.MethodPut, "/api/v1/assistant/routines", `{"routines":[{"id":"morning","title":"早报","prompt":"x2","time":"08:30","enabled":true}]}`)
	got, _ := taskByID(h, "morning")
	if rec.Code != 200 || got.Time != "08:30" || got.Prompt != "x2" || !got.Until.Equal(end) {
		t.Fatalf("routines put %d kept until %v: %+v", rec.Code, end, got)
	}
}
