package schedule

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestScheduledPromptLabelsKeepReferenceOnlyTasksVisible(t *testing.T) {
	s := newStorelessL4(t, newFakeHubL4().withMachine())
	refs := `<persona-context kind="skill" ref="review">Review</persona-context>`
	for _, tc := range []struct {
		name, repeat, title, prompt, label string
		selections                         bool
	}{
		{"interval with only references", RepeatInterval, "", refs, "Scheduled task", true},
		{"cron with only references", RepeatCron, "", refs + "\n\n  ", "Scheduled task", true},
		{"explicit title wins", RepeatInterval, "My review", refs, "My review", true},
		{"selected prompt with text", RepeatCron, "", refs + "\n\nReview drafts", "Review drafts", true},
		{"ordinary text", RepeatInterval, "", "Check the build", "Check the build", false},
		{"follow-up", RepeatOnce, "", refs, "Follow-up", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := Task{ID: "review", Title: tc.title, Repeat: tc.repeat, Enabled: true, Prompt: tc.prompt,
				PromptSelections: tc.selections, EveryMinutes: 30, Cron: "@hourly"}
			if got := task.LabelIn(i18n.En); got != tc.label {
				t.Errorf("display label = %q, want %q", got, tc.label)
			}
			label := TaskMessageSource(task).Title
			setTasks(s, task)
			if views := s.TaskViews(t.Context()); len(views) != 1 || views[0].Label != label {
				t.Errorf("task snapshot does not carry run label %q: %+v", label, views)
			}
			now := time.Now()
			header := TaskPrompt(task, now, now, time.UTC, false, false, false)
			if label == "" || !strings.Contains(header, label) {
				t.Errorf("schedule header %q does not carry run label %q", header, label)
			}
		})
	}
}

func TestRoutineDisabledAtTracksTransitionsAndExpiry(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name string
		old  Task
		next Task
		want time.Time
	}{
		{name: "created disabled", old: Task{}, next: Task{ID: "r"}, want: now},
		{name: "POST created disabled", old: Task{ID: "r", CreatedAt: now}, next: Task{ID: "r", CreatedAt: now}, want: now},
		{name: "enabled to disabled", old: Task{ID: "r", Enabled: true}, next: Task{ID: "r"}, want: now},
		{name: "legacy stays unknown", old: Task{ID: "r", CreatedAt: now.Add(-24 * time.Hour)}, next: Task{ID: "r", CreatedAt: now.Add(-24 * time.Hour)}},
		{name: "reenable clears", old: Task{ID: "r", DisabledAt: now.Add(-time.Hour)}, next: Task{ID: "r", Enabled: true, DisabledAt: now.Add(-time.Hour)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			Rearm(tc.old, &tc.next, now)
			if !tc.next.DisabledAt.Equal(tc.want) {
				t.Fatalf("DisabledAt = %s, want %s", tc.next.DisabledAt, tc.want)
			}
		})
	}

	s := newStorelessL4(t, newFakeHubL4().withMachine())
	setTasks(s, Task{ID: "expiring", Title: "Temporary patrol", Prompt: "check", Repeat: RepeatInterval, EveryMinutes: 30,
		Enabled: true, At: now.Add(-time.Hour), Until: now.Add(-time.Minute)})
	s.RunDue(context.Background(), now)
	s.SchedState().Inflight.Wait()
	got, ok := taskByID(s, "expiring")
	if !ok || got.Enabled || !got.DisabledAt.Equal(now) {
		t.Fatalf("Until expiry did not record its disable time: %+v", got)
	}
}
