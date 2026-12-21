package health

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestStrengthReportInputsComparePreviousSession(t *testing.T) {
	e := assistantwire.StrengthExercise{ID: "press", Name: "Press", WeightRule: "stack"}
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	current := []assistantwire.StrengthSet{
		{ExerciseID: e.ID, Weight: 60, Reps: 1, Warmup: true, At: start.Add(20 * time.Minute)},
		{ExerciseID: e.ID, Weight: 35, Reps: 12, At: start.Add(10 * time.Minute)},
		{ExerciseID: e.ID, Weight: 45, Reps: 10, At: start.Add(-10 * time.Minute)},
	}
	prior := []assistantwire.StrengthSet{
		{ExerciseID: e.ID, Weight: 40, Reps: 10, At: start.AddDate(0, 0, -2)},
		{ExerciseID: e.ID, Weight: 100, Reps: 3, Warmup: true, At: start.AddDate(0, 0, -2).Add(-time.Minute)},
	}
	input := strengthReportInputs(current, prior, []assistantwire.StrengthExercise{e}, time.UTC)
	if len(input) != 1 || len(input[0].Sets) != 3 || input[0].Best["weight"] != 40 || input[0].Previous.Day != "2026-11-18" || !input[0].Sets[0].Record || input[0].Sets[1].Record || input[0].Sets[2].Record {
		t.Fatalf("wrong comparison/record inputs: %+v", input)
	}
}

func TestStrengthReportInputsTracksRunningBest(t *testing.T) {
	ex := assistantwire.StrengthExercise{ID: "ex-press", Name: "Bench Press", WeightRule: "barbell"}
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

	prior := []assistantwire.StrengthSet{
		{ID: "p1", ExerciseID: ex.ID, Weight: 60, Reps: 10, At: start.AddDate(0, 0, -2)}, // e1RM = 80
	}
	// HealthStrengthSets returns rows newest-first; strengthReportInputs reverses them to chronological order.
	currentDesc := []assistantwire.StrengthSet{
		{ID: "c7", ExerciseID: ex.ID, Weight: 72.5, Reps: 5, At: start.Add(6 * time.Minute)},             // backoff below 75 kg & 98 e1RM -> false
		{ID: "c6", ExerciseID: ex.ID, Weight: 75, Reps: 5, At: start.Add(5 * time.Minute)},               // new weight PR (> 70, warmup 80 ignored) -> true
		{ID: "c5", ExerciseID: ex.ID, Weight: 70, Reps: 12, At: start.Add(4 * time.Minute)},              // new e1RM PR (98 > 93.33) -> true
		{ID: "c4", ExerciseID: ex.ID, Weight: 80, Reps: 1, Warmup: true, At: start.Add(3 * time.Minute)}, // warmup -> false, must not raise best
		{ID: "c3", ExerciseID: ex.ID, Weight: 70, Reps: 10, At: start.Add(2 * time.Minute)},              // tied top set -> false
		{ID: "c2", ExerciseID: ex.ID, Weight: 65, Reps: 10, At: start.Add(1 * time.Minute)},              // declining backoff (> prior 60, < c1 70) -> false
		{ID: "c1", ExerciseID: ex.ID, Weight: 70, Reps: 10, At: start},                                   // top set PR (70 > 60, 93.33 > 80) -> true
	}

	got := strengthReportInputs(currentDesc, prior, []assistantwire.StrengthExercise{ex}, time.UTC)
	if len(got) != 1 {
		t.Fatalf("len(inputs) = %d, want 1", len(got))
	}
	// Pre-workout baseline in Best must remain untouched.
	if got[0].Best["weight"] != 60 || got[0].Best["e1rm"] != 80 {
		t.Fatalf("Best = %v, want pre-workout weight=60 e1rm=80", got[0].Best)
	}
	wantRecords := []bool{true, false, false, false, true, true, false}
	if len(got[0].Sets) != len(wantRecords) {
		t.Fatalf("len(sets) = %d, want %d", len(got[0].Sets), len(wantRecords))
	}
	for i, want := range wantRecords {
		if got[0].Sets[i].Record != want {
			t.Errorf("set[%d] (%g kg x %d, warmup=%v) Record = %v, want %v",
				i, got[0].Sets[i].Weight, got[0].Sets[i].Reps, got[0].Sets[i].Warmup, got[0].Sets[i].Record, want)
		}
	}

	// Without prior working sets (first workout), no set is marked as a PR.
	first := strengthReportInputs(currentDesc, nil, []assistantwire.StrengthExercise{ex}, time.UTC)
	for i, set := range first[0].Sets {
		if set.Record {
			t.Errorf("first workout set[%d] unexpectedly marked Record=true", i)
		}
	}
}
