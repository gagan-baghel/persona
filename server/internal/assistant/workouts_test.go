//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/workouts"
	"github.com/nwverse/persona/server/internal/prompts"
)

func sampleWorkout() workouts.WorkoutReport {
	now := time.Now().UTC().Truncate(time.Second)
	return workouts.WorkoutReport{ID: "12345678-1234-1234-1234-123456789abc", Title: "Workout report", Activity: "Running", EnabledAt: now.Add(-2 * time.Hour), Start: now.Add(-time.Hour), End: now, Duration: 3600}
}
func TestWorkoutReceiptSurvivesRestartAndDeletion(t *testing.T) {
	store := scheduleStore(t)
	ctx := context.Background()
	v := sampleWorkout()
	// Isolate the persistent receipt from previous test runs.
	if err := store.PutSetting(ctx, "health.workout.receipt."+v.ID, false); err != nil {
		t.Fatal(err)
	}
	boot := func() *Service { return newServiceOn(t, newFakeHub(), store) }
	s := boot()
	if err := s.workouts().AcceptForTest(ctx, v); err != nil {
		t.Fatal(err)
	}
	v.ID = strings.ToUpper(v.ID)
	if err := s.workouts().AcceptForTest(ctx, v); err != nil {
		t.Fatal(err)
	}
	tasks := s.schedule().TasksView(ctx, nil)
	if len(tasks) != 1 || tasks[0].Space != SpaceHealth || tasks[0].Repeat != schedule.RepeatOnce {
		t.Fatalf("tasks: %+v", tasks)
	}
	s = boot()
	if _, err := s.schedule().DeleteTask(ctx, tasks[0].ID); err != nil {
		t.Fatal(err)
	}
	s = boot()
	if err := s.workouts().AcceptForTest(ctx, v); err != nil {
		t.Fatal(err)
	}
	if tasks := s.schedule().TasksView(ctx, nil); len(tasks) != 0 {
		t.Fatal("retry recreated deleted report")
	}
}
func TestGoldenWorkoutReport(t *testing.T) {
	golden(t, "workout_report", prompts.RenderWorkoutReport(prompts.WorkoutReport{Data: `{"activity":"Running","duration":600,"heart_rate":[]}`}))
}

func TestWorkoutUploadRequiresFullRole(t *testing.T) {
	s := newServiceOn(t, newFakeHub(), &memStore{})
	for _, role := range []string{"answer", "read", "extension", "full"} {
		t.Run(role, func(t *testing.T) {
			// Invalid input reaches validation only after the role check; it never creates a task.
			r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/health/workouts", strings.NewReader(`{}`))
			r.Header.Set(RoleHeader, role)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			want := http.StatusForbidden
			if role == "full" {
				want = http.StatusBadRequest
			}
			if w.Code != want {
				t.Fatalf("status = %d, want %d: %s", w.Code, want, w.Body.String())
			}
		})
	}
}
