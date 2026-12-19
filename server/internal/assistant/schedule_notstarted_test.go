//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
)

// A one-off follow-up whose run cannot start (its machine offline) was its only run: it is told and tried once more,
// not just recorded as failed and switched off (#5030). A repeating task is left to its next run and streak notice.
func TestAOneOffThatCannotStartIsToldAndRetriedOnce(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	h.runRetry = 50 * time.Millisecond
	n.failAssistant = errors.New("machine is offline")
	setTasks(h,
		schedule.Task{ID: "fu", Title: "看一眼 CI", Prompt: "看一眼 CI", Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute), Enabled: true, CreatedBy: "assistant"},
		schedule.Task{ID: "p", Title: "巡检", Prompt: "巡检", Repeat: schedule.RepeatInterval, EveryMinutes: 30, At: time.Now().Add(-time.Minute), Enabled: true})
	h.schedule().RunDue(context.Background(), time.Now())

	runs := waitRuns(t, h, 3) // the follow-up, the patrol, the follow-up's retry
	time.Sleep(300 * time.Millisecond)
	runs = waitRuns(t, h, 3)
	if len(runs) != 3 {
		t.Fatalf("one retry of the follow-up, none of the patrol: %+v", runs)
	}
	retried := 0
	for _, r := range runs {
		if r.Status != schedule.RunFailed {
			t.Fatalf("every run failed: %+v", r)
		}
		if r.Retried {
			retried++
			if r.RefID != "fu" {
				t.Fatalf("only the one-off is retried: %+v", r)
			}
		}
	}
	if retried != 1 {
		t.Fatalf("the follow-up is retried once: %+v", runs)
	}
	var followup []Notification
	for _, push := range n.pushed() {
		if push.Title == "定时任务失败：看一眼 CI" {
			followup = append(followup, push)
		}
	}
	if len(followup) != 2 || followup[0].Body != "machine is offline" || followup[1].Body != "machine is offline" {
		t.Fatalf("the follow-up's failure and its retry's are pushed: %+v", n.pushed())
	}
	// A confirmed failure before dispatch is an actual run outcome now: the patrol gets one notice per error, not none.
	var patrol int
	for _, push := range n.pushed() {
		if push.Title == "定时任务失败：巡检" {
			patrol++
		}
	}
	if patrol != 1 {
		t.Fatalf("the patrol's confirmed failure was told once: %+v", n.pushed())
	}
}

// A one-off deleted after its run could not start is not tried again.
func TestAOneOffDeletedAfterItCouldNotStartIsNotRetried(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	h.runRetry = 100 * time.Millisecond
	n.failAssistant = errors.New("machine is offline")
	setTasks(h, schedule.Task{ID: "fu", Title: "看一眼 CI", Prompt: "看一眼 CI", Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute), Enabled: true})
	h.schedule().RunDue(context.Background(), time.Now())
	waitRuns(t, h, 1)
	if _, err := h.schedule().DeleteTask(context.Background(), "fu"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if runs := waitRuns(t, h, 1); len(runs) != 1 {
		t.Fatalf("a deleted follow-up is not retried: %+v", runs)
	}
}
