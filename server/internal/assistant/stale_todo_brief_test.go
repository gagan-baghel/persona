//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func briefStaleTimePtr(at time.Time) *time.Time { return &at }

func TestBriefStaleTodoUsesConfiguredThresholdAndSwitch(t *testing.T) {
	needsBriefingModule(t)
	ctx := context.Background()
	now := time.Now().UTC()
	e := newTodoEventEnv(t, nil)
	hour, day := 60, 1440
	setSettings(t, e.s, func(v *Settings) {
		v.Main = "conv1"
		v.StaleTodoAfterMinutes = &hour
		v.StaleTodoBriefAfterMinutes = &day
		v.StaleTodoOwnerAfterMinutes = &[]int{10080}[0]
	})
	at := now.Add(-25 * time.Hour)
	installStaleTestTodo(e.s, Todo{ID: "todo_brief_configured", Title: "Configured", CreatedAt: at, UpdatedAt: at})

	dirs, _ := e.s.briefDirections(ctx, now, i18n.ZhHans, testWeb)
	if len(dirs) != 1 || len(dirs[0].Waits) != 1 || dirs[0].Waits[0].TodoID != "todo_brief_configured" {
		t.Fatalf("configured 24h briefing did not include 25h item: %+v", dirs)
	}
	off := false
	setSettings(t, e.s, func(v *Settings) { v.StaleTodoEnabled = &off })
	dirs, _ = e.s.briefDirections(ctx, now, i18n.ZhHans, testWeb)
	if len(dirs) != 1 || len(dirs[0].Waits) != 0 {
		t.Fatalf("disabled stale briefing still has rows: %+v", dirs)
	}
}

func TestBriefDirectionsListsOnlyLongStaleUnplannedTodos(t *testing.T) {
	needsBriefingModule(t)
	ctx := context.Background()
	now := time.Now().UTC()
	e := newTodoEventEnv(t, nil)
	setSettings(t, e.s, func(v *Settings) { v.Main = "conv1" })

	put := func(id, title string, age time.Duration, mutate func(*Todo)) {
		at := now.Add(-age)
		task := Todo{ID: id, Title: title, CreatedAt: at, UpdatedAt: at}
		if mutate != nil {
			mutate(&task)
		}
		installStaleTestTodo(e.s, task)
	}
	put("todo_brief_24h", "One day old", 25*time.Hour, nil)
	put("todo_brief_72h", "Three days old", 73*time.Hour, nil)
	put("todo_brief_agent", "Old but assigned", 96*time.Hour, func(v *Todo) {
		v.Agents = []TodoAgent{{LinkedAt: now.Add(-96 * time.Hour)}}
	})
	put("todo_brief_needs_user", "Old but waiting for owner", 96*time.Hour, func(v *Todo) {
		v.Supervision = &Supervision{State: reviewNeedsUser, UpdatedAt: now.Add(-time.Hour),
			Reviews: []TaskReview{{At: now.Add(-time.Hour), Verdict: reviewNeedsUser}}}
	})
	put("todo_brief_remind", "Old but reminded", 96*time.Hour, func(v *Todo) {
		v.RemindAt = briefStaleTimePtr(now.Add(24 * time.Hour))
	})
	put("todo_brief_waiting", "Old but structured wait", 96*time.Hour, func(v *Todo) {
		v.WaitingKind = db.WaitingKindExternal
	})

	dirs, _ := e.s.briefDirections(ctx, now, i18n.ZhHans, testWeb)
	if len(dirs) != 1 {
		t.Fatalf("directions = %+v", dirs)
	}
	d := dirs[0]
	if d.Open != 0 || d.Undispatched != 0 {
		t.Fatalf("originless stale rows changed task counts: %+v", d)
	}
	if len(d.Waits) != 1 || d.Waits[0].TodoID != "todo_brief_72h" || d.Waits[0].Kind != sigStaleTodo {
		t.Fatalf("stale waits = %+v; want only the 72h+ unplanned item", d.Waits)
	}
	if d.Waits[0].Line == "" || d.Waits[0].Link == "" {
		t.Fatalf("stale row is not renderable: %+v", d.Waits[0])
	}
}
