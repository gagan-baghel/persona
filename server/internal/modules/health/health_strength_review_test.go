package health

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestStrengthRecordsRequireWorkingSetBaseline(t *testing.T) {
	now := time.Now()
	e := assistantwire.StrengthExercise{ID: healthIntakeUUID("record-exercise"), Name: "Press"}
	current := assistantwire.StrengthSet{ExerciseID: e.ID, Weight: 40, Reps: 10, At: now.Add(-time.Minute)}
	for _, prior := range [][]assistantwire.StrengthSet{nil, {{ExerciseID: e.ID, Weight: 20, Reps: 10, Warmup: true, At: now.Add(-time.Hour)}}} {
		input := strengthReportInputs([]assistantwire.StrengthSet{current}, prior, []assistantwire.StrengthExercise{e}, time.UTC)
		if len(input) != 1 || input[0].Sets[0].Record {
			t.Fatalf("first working set marked as record: %+v", input)
		}
		rows := append([]assistantwire.StrengthSet{current}, prior...)
		if got := strengthRecentRecords(rows, []assistantwire.StrengthExercise{e}, now, time.UTC, "en"); len(got) != 0 {
			t.Fatalf("first working set in recent records: %+v", got)
		}
	}
	prior := []assistantwire.StrengthSet{{ExerciseID: e.ID, Weight: 20, Reps: 10, At: now.AddDate(0, 0, -40)}}
	if !strengthReportInputs([]assistantwire.StrengthSet{current}, prior, []assistantwire.StrengthExercise{e}, time.UTC)[0].Sets[0].Record {
		t.Fatal("improved working set lost record")
	}
	if got := strengthRecentRecords(append([]assistantwire.StrengthSet{current}, prior...), []assistantwire.StrengthExercise{e}, now, time.UTC, "en"); len(got) != 1 {
		t.Fatal("improved set missing from home", got)
	}
}

func TestStrengthReportPlanNamesIncludeDeletedExercises(t *testing.T) {
	at := time.Now()
	weight := 40.0
	e := assistantwire.StrengthExercise{ID: healthIntakeUUID("deleted-plan-exercise"), Name: "Seated press", DeletedAt: &at}
	plan, err := strengthReportPlan([]draftSet{{Exercise: e.ID, Weight: &weight, Reps: 10, At: &at}}, []assistantwire.StrengthExercise{e})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), e.ID) || strings.Contains(string(raw), `"at"`) || !strings.Contains(string(raw), "Seated press") {
		t.Fatal(string(raw))
	}
}
