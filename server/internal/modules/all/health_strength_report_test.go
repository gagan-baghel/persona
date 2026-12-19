//go:build !persona_without_health && !persona_core_only

package all

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/healthhost"
	"github.com/nwverse/persona/server/internal/modules/health/intaketest"
)

// Seed a plan for a specific calendar day. The draft tool always uses today.
func seedStrengthPlan(t *testing.T, d *db.DB, exercise, id string, day time.Time) assistantwire.StrengthDraft {
	t.Helper()
	body := json.RawMessage(fmt.Sprintf(`{"sets":[{"exercise":%q,"weight":40,"reps":10}]}`, exercise))
	plan := assistantwire.StrengthDraft{ID: id, Kind: "plan", Status: "open", Revision: 1, Body: body, PlanDay: &day, Conversation: "training", MachineID: "computer", CardID: healthhost.CardPrefix + id, CardVersion: 1}
	card := assistantwire.StrengthCard{ID: plan.CardID, Conversation: plan.Conversation, MachineID: plan.MachineID, FeedID: "plan", Version: 1, View: json.RawMessage(`{"title":"Plan","sections":[]}`), At: day}
	if err := d.HealthStrengthDraftCreate(t.Context(), plan, card); err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestStrengthWorkoutReportInputsAndGoldens(t *testing.T) {
	for _, scenario := range []string{"sets", "plan", "none"} {
		t.Run(scenario, func(t *testing.T) {
			s, d, ctx := strengthHarness(t)
			e := assistantwire.StrengthExercise{ID: randomUUID(), Name: "Press", WeightRule: "stack"}
			if _, _, err := d.HealthStrengthExerciseSave(ctx, e); err != nil {
				t.Fatal(err)
			}
			start := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
			workout := assistantwire.StrengthWorkout{ID: randomUUID(), Start: start, End: start.Add(time.Hour), Report: json.RawMessage(`{"activity":"Strength training","duration":3600}`)}
			if scenario != "none" {
				// The saved plan ID is part of the prompt in all three languages.
				seedStrengthPlan(t, d, e.ID, "6278d025-8e5b-54e1-bf73-f27e6751d13a", start.Truncate(24*time.Hour))
			}
			if scenario == "sets" {
				rows := []assistantwire.StrengthSet{
					{ID: randomUUID(), ExerciseID: e.ID, Weight: 40, Reps: 10, At: start.AddDate(0, 0, -2)},
					{ID: randomUUID(), ExerciseID: e.ID, Weight: 100, Reps: 3, Warmup: true, At: start.AddDate(0, 0, -2).Add(-time.Minute)},
					{ID: randomUUID(), ExerciseID: e.ID, Weight: 45, Reps: 10, At: start.Add(-10 * time.Minute)},
					{ID: randomUUID(), ExerciseID: e.ID, Weight: 35, Reps: 12, At: start.Add(10 * time.Minute)},
					{ID: randomUUID(), ExerciseID: e.ID, Weight: 60, Reps: 1, Warmup: true, At: start.Add(20 * time.Minute)},
				}
				if _, err := d.HealthStrengthSetAdd(ctx, rows); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.WorkoutReceived(ctx, workout); err != nil {
				t.Fatal(err)
			}
			if scenario == "sets" {
				rows, err := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{Workout: workout.ID})
				if err != nil || len(rows) != 3 || !rows[0].Warmup || rows[1].Weight != 35 || rows[2].Weight != 45 {
					t.Fatal("current sets", rows, err)
				}
				prior, err := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{Until: start.Add(-30 * time.Minute)})
				if err != nil || len(prior) != 2 || prior[0].Weight != 40 || !prior[1].Warmup {
					t.Fatal("previous sets", prior, err)
				}
			}
			for _, language := range []struct{ tag, value string }{{"en", "English"}, {"zh-Hans", ""}, {"ja", "日本語"}} {
				report, ok, err := s.WorkoutReport(ctx, workout.ID, language.value)
				prompt := report.Prompt
				if ok && !report.Start.Equal(workout.Start) {
					t.Fatalf("report start = %v, want %v", report.Start, workout.Start)
				}
				if err != nil || !ok {
					t.Fatal(ok, err)
				}
				if strings.Contains(prompt, "call `phone_workouts_recent` once") {
					t.Fatal("strength report still asks for comparison tool")
				}
				file := filepath.Join("..", "health", "testdata", "workout_report.strength_"+scenario+"."+language.tag+".golden")
				if os.Getenv("UPDATE_GOLDEN") != "" {
					if err = os.MkdirAll(filepath.Dir(file), 0755); err != nil {
						t.Fatal(err)
					}
					if err = os.WriteFile(file, []byte(prompt), 0644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if prompt != string(want) {
					t.Fatalf("%s changed (UPDATE_GOLDEN=1 writes it)", file)
				}
			}
			if err := d.PutSetting(ctx, "health.items", intaketest.ItemsSetting{Items: []string{}, Revision: 2}); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := s.WorkoutReport(ctx, workout.ID, "English"); ok || err != nil {
				t.Fatal("removed item changed report", ok, err)
			}
		})
	}
}

type failingStrengthReportStore struct{ healthhost.StrengthStore }

func (f failingStrengthReportStore) HealthStrengthSets(context.Context, assistantwire.StrengthSetFilter) ([]assistantwire.StrengthSet, error) {
	return nil, errors.New("synthetic report read failure")
}

func TestStrengthWorkoutReportMissingStorageAndOtherActivities(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	id := randomUUID()
	if _, ok, err := s.WorkoutReport(ctx, id, ""); ok || err != nil {
		t.Fatal("missing window assembled", ok, err)
	}
	w := assistantwire.StrengthWorkout{ID: id, Start: time.Now().Add(-time.Hour), End: time.Now(), Report: json.RawMessage(`{"activity":"Running"}`)}
	if err := s.WorkoutReceived(ctx, w); err != nil {
		t.Fatal(err)
	}
	if got, err := d.HealthStrengthWorkout(ctx, id); got != nil || err != nil {
		t.Fatal("running took a strength window")
	}
	w.Report = json.RawMessage(`{"activity":"Strength training"}`)
	if err := s.WorkoutReceived(ctx, w); err != nil {
		t.Fatal(err)
	}
	h := newHealthHost(t, d)
	h.strength = failingStrengthReportStore{d}
	failing := serveHealth(t, h)
	if _, ok, err := failing.WorkoutReport(ctx, id, ""); ok || err == nil {
		t.Fatal("read failure hidden")
	}
	h.strength = nil
	absent := serveHealth(t, h)
	if _, ok, err := absent.WorkoutReport(ctx, id, ""); ok || err != nil {
		t.Fatal("missing storage assembled")
	}
	if err := absent.WorkoutReceived(ctx, w); err == nil {
		t.Fatal("upload acknowledged without strength storage")
	}
}
