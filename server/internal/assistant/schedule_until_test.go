//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
)

func untilService(t *testing.T) (*Service, *time.Location) {
	t.Helper()
	f := newFakeHub()
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return newStorelessService(t, f), loc
}

func scheduleRuns(s *Service) []schedule.ScheduleRun {
	sc := s.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	defer sc.Mu.Unlock()
	return append([]schedule.ScheduleRun(nil), sc.Runs...)
}

func TestUntilInTheFutureStillRuns(t *testing.T) {
	h, _ := untilService(t)
	now := time.Now()
	at := now.Add(-time.Minute)
	end := now.Add(time.Hour).UTC()
	setTasks(h, schedule.Task{ID: "p", Title: "巡检", Prompt: "w", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
		At: at, Until: end, Enabled: true})

	h.schedule().RunDue(context.Background(), now)
	h.schedule().SchedState().Inflight.Wait()

	got, _ := taskByID(h, "p")
	if !got.Enabled || !got.At.Equal(at.Add(30*time.Minute)) || !got.Until.Equal(end) {
		t.Fatalf("a due interval whose end time is still ahead runs and stays on: %+v", got)
	}
	reason := i18n.T(i18n.Default, "assistant-schedule.until")
	for _, r := range scheduleRuns(h) {
		if r.Error == reason {
			t.Fatalf("it was expired instead of run: %+v", r)
		}
	}
}

func TestUntilOnScheduleTools(t *testing.T) {
	h, loc := untilService(t)
	ctx := context.Background()
	setTasks(h)
	endText := "2099-06-01 12:00"
	want := time.Date(2099, 6, 1, 12, 0, 0, 0, loc).UTC()
	suffix := " Stops at " + endText + "."

	attestScheduleOwner(t, h, "server", "s1")
	out, err := h.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(`{"title":"周报","prompt":"起草周报","time":"17:00","until":"`+endText+`","user_requested":true}`))
	if err != nil || !strings.HasSuffix(out, suffix) || strings.Contains(strings.TrimSuffix(out, suffix), "Stops at") {
		t.Fatalf("set: %q %v", out, err)
	}
	sc := h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	rt := sc.Tasks[len(sc.Tasks)-1]
	sc.Mu.Unlock()
	if rt.Repeat != schedule.RepeatDaily || !rt.Until.Equal(want) {
		t.Fatalf("routine until: %+v", rt)
	}

	out, err = h.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(`{"id":"`+rt.ID+`","title":"周报二","user_requested":true}`))
	if err != nil || !strings.HasSuffix(out, suffix) {
		t.Fatalf("omit keeps it, and the reply still says when it stops: %q %v", out, err)
	}
	if got, _ := taskByID(h, rt.ID); got.Title != "周报二" || !got.Until.Equal(want) {
		t.Fatalf("omit: %+v", got)
	}

	out, err = h.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(`{"id":"`+rt.ID+`","until":null,"user_requested":true}`))
	if err != nil || strings.Contains(out, "Stops at") {
		t.Fatalf("null: %q %v", out, err)
	}
	if got, _ := taskByID(h, rt.ID); !got.Until.IsZero() {
		t.Fatalf("null did not clear: %+v", got)
	}

	plain, err := h.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(`{"title":"无截止","prompt":"看看","time":"09:00","user_requested":true}`))
	if err != nil || strings.Contains(plain, "Stops at") {
		t.Fatalf("unset reply changed: %q %v", plain, err)
	}

	n := len(h.schedule().TasksView(ctx, nil))
	if _, err := h.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(`{"title":"过期","prompt":"看看","time":"09:00","enabled":true,"until":"2000-01-01 00:00","user_requested":true}`)); err == nil || err.Error() != i18n.T(i18n.Default, "assistant-schedule.until_passed") {
		t.Fatalf("past until: %v", err)
	}
	if len(h.schedule().TasksView(ctx, nil)) != n {
		t.Fatal("a past until was saved")
	}

	out, err = h.schedule().ToolScheduleFollowup(ctx, "server", "s1", json.RawMessage(`{"every":"30m","prompt":"看看部署","title":"部署巡检","until":"`+endText+`","user_requested":true}`))
	if err != nil || !strings.HasSuffix(out, suffix) {
		t.Fatalf("every: %q %v", out, err)
	}
	var patrol schedule.Task
	for _, task := range h.schedule().TasksView(ctx, nil) {
		if task.Title == "部署巡检" {
			patrol = task
		}
	}
	if patrol.Repeat != schedule.RepeatInterval || !patrol.Until.Equal(want) {
		t.Fatalf("follow-up until: %+v", patrol)
	}

	out, err = h.schedule().ToolScheduleFollowup(ctx, "server", "s1", json.RawMessage(`{"at":"2h","prompt":"提醒我喝水","title":"喝水","until":"`+endText+`"}`))
	if err != nil || strings.Contains(out, "Stops at") {
		t.Fatalf("a one-off ignores until: %q %v", out, err)
	}
	var once schedule.Task
	for _, task := range h.schedule().TasksView(ctx, nil) {
		if task.Title == "喝水" {
			once = task
		}
	}
	if once.Repeat != schedule.RepeatOnce || !once.Until.IsZero() {
		t.Fatalf("one-off stored until: %+v", once)
	}
	if _, err := h.schedule().ToolScheduleFollowup(ctx, "server", "s1", json.RawMessage(`{"at":"2h","prompt":"另一个提醒","until":"tomorrow"}`)); err != nil {
		t.Fatalf("a bad until on a one-off is ignored: %v", err)
	}

	n = len(h.schedule().TasksView(ctx, nil))
	if _, err := h.schedule().ToolScheduleFollowup(ctx, "server", "s1", json.RawMessage(`{"every":"30m","prompt":"过期的","until":"2000-01-01 00:00"}`)); err == nil || err.Error() != i18n.T(i18n.Default, "assistant-schedule.until_passed") {
		t.Fatalf("past every: %v", err)
	}
	if len(h.schedule().TasksView(ctx, nil)) != n {
		t.Fatal("a past until on a new interval was saved")
	}

	// A run rescheduling its own task: omit keeps, null clears, a string sets, a past one saves nothing.
	kept := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	setTasks(h, schedule.Task{ID: "own", Title: "巡检", Prompt: "看看", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
		At: time.Now().Add(time.Hour), Enabled: true, Until: kept})
	h.schedule().RecordRun(schedule.ScheduleRun{RefID: "own", SessionID: "run-1", Status: schedule.RunOK})
	own := func(args string) (string, error) {
		return h.schedule().ToolScheduleFollowup(ctx, "server", "run-1", json.RawMessage(args))
	}
	if out, err = own(`{"prompt":"看看","title":"巡检","at":"2h"}`); err != nil || !strings.Contains(out, "Stops at") {
		t.Fatalf("omit on its own task: %q %v", out, err)
	}
	if got, _ := taskByID(h, "own"); !got.Until.Equal(kept) {
		t.Fatalf("omit did not keep it: %+v", got)
	}
	if out, err = withConsentApproved(t, h, func() (string, error) {
		return own(`{"prompt":"看看","title":"巡检","at":"2h","until":null}`)
	}); err != nil || strings.Contains(out, "Stops at") {
		t.Fatalf("null on its own task: %q %v", out, err)
	}
	if got, _ := taskByID(h, "own"); !got.Until.IsZero() {
		t.Fatalf("null did not clear its own task: %+v", got)
	}
	if out, err = withConsentApproved(t, h, func() (string, error) {
		return own(`{"prompt":"看看","title":"巡检","at":"2h","until":"` + endText + `"}`)
	}); err != nil || !strings.HasSuffix(out, suffix) {
		t.Fatalf("set on its own task: %q %v", out, err)
	}
	if got, _ := taskByID(h, "own"); !got.Until.Equal(want) {
		t.Fatalf("set on its own task stored %v", got.Until)
	}
	if _, err = own(`{"prompt":"看看","title":"巡检","at":"2h","until":"2000-01-01 00:00"}`); err == nil || err.Error() != i18n.T(i18n.Default, "assistant-schedule.until_passed") {
		t.Fatalf("past on its own task: %v", err)
	}
	if got, _ := taskByID(h, "own"); !got.Until.Equal(want) || !got.Enabled {
		t.Fatalf("the refused reschedule was saved: %+v", got)
	}

	// A one-off this call turns into an interval takes until. One that stays a one-off does not.
	setTasks(h, schedule.Task{ID: "fu", Title: "巡检", Prompt: "看看", Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute),
		Enabled: false, LastRun: time.Now(), Until: kept})
	h.schedule().RecordRun(schedule.ScheduleRun{RefID: "fu", SessionID: "run-2", Status: schedule.RunOK})
	out, err = withConsentApproved(t, h, func() (string, error) {
		return h.schedule().ToolScheduleFollowup(ctx, "server", "run-2", json.RawMessage(`{"at":"30m","prompt":"看看","title":"巡检","until":"`+endText+`"}`))
	})
	if err != nil || !strings.HasSuffix(out, suffix) {
		t.Fatalf("converted: %q %v", out, err)
	}
	if got, _ := taskByID(h, "fu"); got.Repeat != schedule.RepeatInterval || !got.Until.Equal(want) {
		t.Fatalf("a one-off turned into an interval keeps until: %+v", got)
	}
}
