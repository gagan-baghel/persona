package health

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func archiveOn(t *testing.T, s *Service) {
	t.Helper()
	if w := intakeHTTP(s, "PUT", "/api/v1/assistant/health/archive/settings", `{"enabled":true,"revision":0}`, "full"); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"enabled":true,"revision":1`) {
		t.Fatalf("switch on: %d %s", w.Code, w.Body)
	}
}

type memStrengthArchiveStore struct {
	memStore
	exercises []assistantwire.StrengthExercise
	drafts    map[string]assistantwire.StrengthDraft
	workouts  map[string]assistantwire.StrengthWorkout
	sets      []assistantwire.StrengthSet
}

func (m *memStrengthArchiveStore) HealthArchiveWrite(context.Context, assistantwire.HealthArchiveBatch, time.Time) (assistantwire.HealthArchiveBatchResult, error) {
	return assistantwire.HealthArchiveBatchResult{}, nil
}
func (m *memStrengthArchiveStore) HealthArchiveBatchStatus(context.Context, assistantwire.HealthArchiveBatchID) (assistantwire.HealthArchiveBatchStatus, bool, error) {
	return assistantwire.HealthArchiveBatchStatus{}, false, nil
}
func (m *memStrengthArchiveStore) HealthArchiveChanges(context.Context, assistantwire.HealthArchiveSeq, int, []assistantwire.HealthArchiveSampleType) (assistantwire.HealthArchiveChanges, error) {
	return assistantwire.HealthArchiveChanges{}, nil
}
func (m *memStrengthArchiveStore) HealthArchiveSamples(context.Context, assistantwire.HealthArchiveSampleQuery) (assistantwire.HealthArchiveSamplePage, error) {
	return assistantwire.HealthArchiveSamplePage{}, nil
}
func (m *memStrengthArchiveStore) HealthArchiveStatus(context.Context) (assistantwire.HealthArchiveStatus, error) {
	return assistantwire.HealthArchiveStatus{}, nil
}
func (m *memStrengthArchiveStore) HealthStrengthExercises(context.Context, bool) ([]assistantwire.StrengthExercise, error) {
	return append([]assistantwire.StrengthExercise(nil), m.exercises...), nil
}
func (m *memStrengthArchiveStore) HealthStrengthExerciseSave(_ context.Context, e assistantwire.StrengthExercise) (assistantwire.StrengthExercise, bool, error) {
	for i := range m.exercises {
		if m.exercises[i].ID == e.ID {
			m.exercises[i] = e
			return e, false, nil
		}
	}
	m.exercises = append(m.exercises, e)
	return e, true, nil
}
func (m *memStrengthArchiveStore) HealthStrengthExerciseLink(context.Context, string, string, string) (bool, error) {
	return false, nil
}
func (m *memStrengthArchiveStore) HealthStrengthExerciseDelete(context.Context, string) (bool, error) {
	return false, nil
}
func (m *memStrengthArchiveStore) HealthStrengthSetAdd(_ context.Context, rows []assistantwire.StrengthSet) ([]assistantwire.StrengthSet, error) {
	m.sets = append(m.sets, rows...)
	return rows, nil
}
func (m *memStrengthArchiveStore) HealthStrengthSetUndo(context.Context, string) (*assistantwire.StrengthSet, bool, error) {
	return nil, false, nil
}
func (m *memStrengthArchiveStore) HealthStrengthSets(context.Context, assistantwire.StrengthSetFilter) ([]assistantwire.StrengthSet, error) {
	return append([]assistantwire.StrengthSet(nil), m.sets...), nil
}
func (m *memStrengthArchiveStore) HealthStrengthWorkoutAdd(context.Context, assistantwire.StrengthWorkout) (int, error) {
	return 0, nil
}
func (m *memStrengthArchiveStore) HealthStrengthWorkout(_ context.Context, id string) (*assistantwire.StrengthWorkout, error) {
	if w, ok := m.workouts[id]; ok {
		return &w, nil
	}
	return nil, nil
}
func (m *memStrengthArchiveStore) HealthStrengthWorkoutLatest(context.Context, time.Time, time.Time) (*assistantwire.StrengthWorkout, error) {
	return nil, nil
}
func (m *memStrengthArchiveStore) HealthStrengthDraftCreate(_ context.Context, d assistantwire.StrengthDraft, _ assistantwire.StrengthCard) error {
	if m.drafts == nil {
		m.drafts = map[string]assistantwire.StrengthDraft{}
	}
	m.drafts[d.ID] = d
	return nil
}
func (m *memStrengthArchiveStore) HealthStrengthDraft(_ context.Context, id string) (*assistantwire.StrengthDraft, error) {
	if d, ok := m.drafts[id]; ok {
		cp := d
		return &cp, nil
	}
	return nil, nil
}
func (m *memStrengthArchiveStore) HealthStrengthDraftByCard(context.Context, string) (*assistantwire.StrengthDraft, error) {
	return nil, nil
}
func (m *memStrengthArchiveStore) HealthStrengthDrafts(context.Context, string) ([]assistantwire.StrengthDraft, error) {
	var out []assistantwire.StrengthDraft
	for _, d := range m.drafts {
		out = append(out, d)
	}
	return out, nil
}
func (m *memStrengthArchiveStore) HealthStrengthDraftEdit(_ context.Context, id string, rev int64, body, view json.RawMessage, at time.Time) (assistantwire.StrengthDraft, assistantwire.StrengthCard, error) {
	d := m.drafts[id]
	d.Revision = rev + 1
	d.CardVersion++
	d.Body = body
	d.UpdatedAt = at
	m.drafts[id] = d
	return d, assistantwire.StrengthCard{ID: d.CardID, Conversation: d.Conversation, MachineID: d.MachineID, View: view, Version: d.CardVersion, At: at}, nil
}
func (m *memStrengthArchiveStore) HealthStrengthDraftConfirm(context.Context, string, int64, []assistantwire.StrengthSet, json.RawMessage, json.RawMessage, time.Time) (assistantwire.StrengthDraft, assistantwire.StrengthCard, []assistantwire.StrengthSet, error) {
	return assistantwire.StrengthDraft{}, assistantwire.StrengthCard{}, nil, nil
}
func (m *memStrengthArchiveStore) HealthStrengthDraftDiscard(context.Context, string, int64, json.RawMessage, json.RawMessage, time.Time) (assistantwire.StrengthDraft, assistantwire.StrengthCard, error) {
	return assistantwire.StrengthDraft{}, assistantwire.StrengthCard{}, nil
}
func (m *memStrengthArchiveStore) HealthStrengthDraftMove(context.Context, string, int64, json.RawMessage, assistantwire.StrengthCard) (assistantwire.StrengthDraft, error) {
	return assistantwire.StrengthDraft{}, nil
}

func TestArchiveSettingsQueryStrengthBoundsAndReportSafety(t *testing.T) {
	ctx := context.Background()
	st := &memStrengthArchiveStore{}
	if err := st.PutSetting(ctx, healthItemsKey, healthItemsSetting{Items: []string{"strength"}, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	s := newServiceOn(t, newFakeHub(), st)

	// 1. Archive settings reject null, partial objects, negative revision, and trailing JSON; empty query params fail 400.
	for _, bad := range []string{
		`null`,
		`{}`,
		`{"enabled":true}`,
		`{"revision":0}`,
		`{"enabled":true,"revision":-1}`,
		`{"enabled":true,"revision":0}{"extra":1}`,
	} {
		if w := intakeHTTP(s, "PUT", "/api/v1/assistant/health/archive/settings", bad, "full"); w.Code != http.StatusBadRequest {
			t.Fatalf("PUT archive settings %s: code %d, want 400 (%s)", bad, w.Code, w.Body)
		}
	}
	archiveOn(t, s)
	if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/changes?types=", "", "full"); w.Code != http.StatusBadRequest {
		t.Fatalf("GET archive changes?types= code %d, want 400 (%s)", w.Code, w.Body)
	}
	if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/samples?type=oxygen_saturation&include_deleted=", "", "full"); w.Code != http.StatusBadRequest {
		t.Fatalf("GET archive samples?include_deleted= code %d, want 400 (%s)", w.Code, w.Body)
	}

	// 2. Strength exercise create/update reject cross-exercise alias collisions, oversize/blank muscle/alias entries, and out-of-range set timestamps.
	e1 := createStrengthExercise(t, s, ctx, "stack")
	if _, err := strengthCall(s, ctx, `{"action":"create","name":"Bench","aliases":["Seat press"]}`); err == nil {
		t.Fatal("expected alias colliding with existing exercise alias to fail")
	}
	if _, err := strengthCall(s, ctx, `{"action":"create","name":"Incline","aliases":["Press"]}`); err == nil {
		t.Fatal("expected alias colliding with existing exercise name to fail")
	}
	if _, err := strengthCall(s, ctx, `{"action":"create","name":"Curl","aliases":["`+strings.Repeat("a", 121)+`"]}`); err == nil {
		t.Fatal("expected >120-rune alias to fail")
	}
	if _, err := strengthCall(s, ctx, `{"action":"create","name":"Row","primary":["  "]}`); err == nil {
		t.Fatal("expected blank primary muscle entry to fail")
	}
	for _, badAt := range []string{"1800-01-01T00:00:00Z", "2999-01-01T00:00:00Z"} {
		if _, err := strengthCall(s, ctx, `{"action":"log","sets":[{"exercise":"`+e1.ID+`","weight":40,"reps":8,"at":"`+badAt+`"}]}`); err == nil {
			t.Fatalf("expected out-of-range set timestamp %s to fail", badAt)
		}
	}

	// 3. editStrengthDraft, strengthReportPlan, and strengthReportInputs handle uppercase UUIDs and nil *time.Location safely.
	rawDraft, err := strengthCall(s, ctx, `{"action":"draft","sets":[{"exercise":"`+e1.ID+`","weight":40,"reps":10}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ Draft string }
	if err := json.Unmarshal([]byte(rawDraft), &created); err != nil {
		t.Fatal(err)
	}
	weight := 42.5
	if _, err := s.editStrengthDraft(ctx, created.Draft, 1, []draftSet{{Exercise: strings.ToUpper(e1.ID), Weight: &weight, Reps: 8}}); err != nil {
		t.Fatalf("editStrengthDraft uppercase exercise ID err = %v", err)
	}
	if plan, err := strengthReportPlan([]draftSet{{Exercise: strings.ToUpper(e1.ID), Weight: &weight, Reps: 8}}, []assistantwire.StrengthExercise{e1}); err != nil || len(plan) != 1 {
		t.Fatalf("strengthReportPlan uppercase exercise ID = (%v, %v)", plan, err)
	}
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	inputs := strengthReportInputs(
		[]assistantwire.StrengthSet{{ID: healthIntakeUUID("cur"), ExerciseID: e1.ID, Weight: 45, Reps: 8, At: now}},
		[]assistantwire.StrengthSet{{ID: healthIntakeUUID("pri"), ExerciseID: e1.ID, Weight: 40, Reps: 8, At: now.AddDate(0, 0, -2)}},
		[]assistantwire.StrengthExercise{e1},
		nil,
	)
	if len(inputs) != 1 || inputs[0].Previous == nil || inputs[0].Previous.Day != "2026-11-18" {
		t.Fatalf("strengthReportInputs nil loc = %+v", inputs)
	}
}
