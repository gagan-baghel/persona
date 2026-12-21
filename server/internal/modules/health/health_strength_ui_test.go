package health

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func strengthPageHTTP(t *testing.T, s *Service, p strengthPageState, action string, values map[string]string, version int) wire.ActionResult {
	t.Helper()
	raw, _ := json.Marshal(p)
	return intakePageResult(t, intakePageHTTP(s, "", action, values, string(raw), version, "full"))
}
func strengthState(t *testing.T, r wire.ActionResult) strengthPageState {
	t.Helper()
	p, ok := readStrengthPage(r.View.State)
	if !ok {
		t.Fatal(r.View.State)
	}
	return p
}
func TestStrengthPageInvalidStates(t *testing.T) {
	for _, raw := range []string{`{"page":"strength.bad"}`, `{"page":"strength.exercise","exercise":"bad"}`, `{"page":"strength.edit","draft":"bad"}`, `{"page":"strength.home","days":1}`, `{"page":"strength.home","offset":-1}`} {
		if _, ok := readStrengthPage(raw); ok {
			t.Fatal("invalid state accepted", raw)
		}
	}
}

func TestStrengthPageManagePagination(t *testing.T) {
	// More than one page of managed exercises must still fit the shared 300-item protocol bound.
	var es []assistantwire.StrengthExercise
	rows := []assistantwire.StrengthSet{}
	now := time.Now()
	for i := range 80 {
		id := healthIntakeUUID(fmt.Sprintf("many-%d", i))
		es = append(es, assistantwire.StrengthExercise{ID: id, Name: fmt.Sprintf("Exercise %d", i), WeightRule: "stack", Primary: []string{fmt.Sprintf("Muscle %d", i)}})
		rows = append(rows, assistantwire.StrengthSet{ExerciseID: id, At: now, Weight: 40, Reps: 10})
	}
	p := strengthPageState{Page: "strength.overview", Manage: true, Days: 30, Metric: "weight"}
	for _, offset := range []int{0, 30, 60, 10000} {
		p.ExercisesOffset = offset
		view := drawStrengthPage(p, es, rows, nil, nil, now, time.UTC, "en", 11, false)
		if err := wire.CheckView(&view); err != nil {
			t.Fatal(offset, err)
		}
	}
}

type memStrengthStore struct {
	*memStore
	smu       sync.Mutex
	exercises map[string]assistantwire.StrengthExercise
}

func newMemStrengthStore(t *testing.T) *memStrengthStore {
	t.Helper()
	st := &memStrengthStore{memStore: &memStore{}, exercises: map[string]assistantwire.StrengthExercise{}}
	if err := st.PutSetting(context.Background(), healthItemsKey, healthItemsSetting{Items: []string{"strength"}, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	return st
}

func (m *memStrengthStore) HealthStrengthExercises(_ context.Context, _ bool) ([]assistantwire.StrengthExercise, error) {
	m.smu.Lock()
	defer m.smu.Unlock()
	out := make([]assistantwire.StrengthExercise, 0, len(m.exercises))
	for _, e := range m.exercises {
		e.Aliases = slices.Clone(e.Aliases)
		e.Primary = slices.Clone(e.Primary)
		e.Secondary = slices.Clone(e.Secondary)
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b assistantwire.StrengthExercise) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (m *memStrengthStore) HealthStrengthExerciseSave(_ context.Context, e assistantwire.StrengthExercise) (assistantwire.StrengthExercise, bool, error) {
	m.smu.Lock()
	defer m.smu.Unlock()
	// Mirror the database unique index on lower(name) only.
	for _, other := range m.exercises {
		if other.ID != e.ID && strings.EqualFold(other.Name, e.Name) {
			return assistantwire.StrengthExercise{}, false, assistantwire.ErrHealthStrengthName
		}
	}
	previous, exists := m.exercises[e.ID]
	e.CatalogKey = previous.CatalogKey
	e.Aliases = slices.Clone(e.Aliases)
	e.Primary = slices.Clone(e.Primary)
	e.Secondary = slices.Clone(e.Secondary)
	m.exercises[e.ID] = e
	return e, !exists, nil
}

func (m *memStrengthStore) HealthStrengthExerciseLink(_ context.Context, id, expected, key string) (bool, error) {
	m.smu.Lock()
	defer m.smu.Unlock()
	e, ok := m.exercises[id]
	if !ok || e.CatalogKey != expected {
		return false, nil
	}
	e.CatalogKey = key
	m.exercises[id] = e
	return true, nil
}

func (m *memStrengthStore) HealthStrengthExerciseDelete(_ context.Context, id string) (bool, error) {
	m.smu.Lock()
	defer m.smu.Unlock()
	_, ok := m.exercises[id]
	delete(m.exercises, id)
	return ok, nil
}

func (m *memStrengthStore) HealthStrengthSetAdd(_ context.Context, sets []assistantwire.StrengthSet) ([]assistantwire.StrengthSet, error) {
	return sets, nil
}
func (m *memStrengthStore) HealthStrengthSetUndo(_ context.Context, _ string) (*assistantwire.StrengthSet, bool, error) {
	return nil, false, nil
}
func (m *memStrengthStore) HealthStrengthSets(_ context.Context, _ assistantwire.StrengthSetFilter) ([]assistantwire.StrengthSet, error) {
	return nil, nil
}
func (m *memStrengthStore) HealthStrengthWorkoutAdd(_ context.Context, _ assistantwire.StrengthWorkout) (int, error) {
	return 0, nil
}
func (m *memStrengthStore) HealthStrengthWorkout(_ context.Context, _ string) (*assistantwire.StrengthWorkout, error) {
	return nil, nil
}
func (m *memStrengthStore) HealthStrengthWorkoutLatest(_ context.Context, _, _ time.Time) (*assistantwire.StrengthWorkout, error) {
	return nil, nil
}
func (m *memStrengthStore) HealthStrengthDraftCreate(_ context.Context, _ assistantwire.StrengthDraft, _ assistantwire.StrengthCard) error {
	return nil
}
func (m *memStrengthStore) HealthStrengthDraft(_ context.Context, _ string) (*assistantwire.StrengthDraft, error) {
	return nil, nil
}
func (m *memStrengthStore) HealthStrengthDraftByCard(_ context.Context, _ string) (*assistantwire.StrengthDraft, error) {
	return nil, nil
}
func (m *memStrengthStore) HealthStrengthDrafts(_ context.Context, _ string) ([]assistantwire.StrengthDraft, error) {
	return nil, nil
}
func (m *memStrengthStore) HealthStrengthDraftEdit(_ context.Context, _ string, _ int64, _, _ json.RawMessage, _ time.Time) (assistantwire.StrengthDraft, assistantwire.StrengthCard, error) {
	return assistantwire.StrengthDraft{}, assistantwire.StrengthCard{}, nil
}
func (m *memStrengthStore) HealthStrengthDraftConfirm(_ context.Context, _ string, _ int64, _ []assistantwire.StrengthSet, _, _ json.RawMessage, _ time.Time) (assistantwire.StrengthDraft, assistantwire.StrengthCard, []assistantwire.StrengthSet, error) {
	return assistantwire.StrengthDraft{}, assistantwire.StrengthCard{}, nil, nil
}
func (m *memStrengthStore) HealthStrengthDraftDiscard(_ context.Context, _ string, _ int64, _, _ json.RawMessage, _ time.Time) (assistantwire.StrengthDraft, assistantwire.StrengthCard, error) {
	return assistantwire.StrengthDraft{}, assistantwire.StrengthCard{}, nil
}
func (m *memStrengthStore) HealthStrengthDraftMove(_ context.Context, _ string, _ int64, _ json.RawMessage, _ assistantwire.StrengthCard) (assistantwire.StrengthDraft, error) {
	return assistantwire.StrengthDraft{}, nil
}

func TestStrengthPageRenameChecksCollisionsSelfAliasAndSerialization(t *testing.T) {
	ctx := context.Background()
	st := newMemStrengthStore(t)
	s := newServiceOn(t, newFakeHub(), st)

	pressID := healthIntakeUUID("rename-press")
	rowID := healthIntakeUUID("rename-row")
	if _, _, err := st.HealthStrengthExerciseSave(ctx, assistantwire.StrengthExercise{
		ID:         pressID,
		Name:       "Bench Press",
		Aliases:    []string{"Seat press", "Chest press"},
		WeightRule: "stack",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.HealthStrengthExerciseSave(ctx, assistantwire.StrengthExercise{
		ID:         rowID,
		Name:       "Row",
		WeightRule: "stack",
	}); err != nil {
		t.Fatal(err)
	}

	// Renaming Row to another exercise's alias or whitespace-variant name must be rejected
	// instead of writing a collision that breaks future health_strength tool updates.
	for _, colliding := range []string{"Seat press", "seat   press", "Bench  Press"} {
		p := strengthPageState{Page: "strength.overview", Manage: true, Exercise: rowID, Field: "rename", Days: 30, Metric: "weight"}
		res := strengthPageHTTP(t, s, p, "update", map[string]string{"value": colliding}, 11)
		if res.Toast == "" {
			t.Fatalf("rename to %q succeeded without collision toast", colliding)
		}
		gotState := strengthState(t, res)
		if gotState.Field != "rename" || gotState.EditValue == nil || *gotState.EditValue != colliding {
			t.Fatalf("rename collision to %q did not preserve edit state: %+v", colliding, gotState)
		}
		if got := st.exercises[rowID].Name; got != "Row" {
			t.Fatalf("rename collision to %q mutated stored name to %q", colliding, got)
		}
		// Tool updates must continue working on both exercises.
		if _, err := strengthCall(s, ctx, fmt.Sprintf(`{"action":"update","id":%q,"setting":"Seat 2"}`, rowID)); err != nil {
			t.Fatalf("tool update after rejected rename %q failed: %v", colliding, err)
		}
	}

	// Renaming an exercise to one of its own aliases must strip that duplicate alias.
	p := strengthPageState{Page: "strength.overview", Manage: true, Exercise: pressID, Field: "rename", Days: 30, Metric: "weight"}
	res := strengthPageHTTP(t, s, p, "update", map[string]string{"value": "Seat   Press"}, 11)
	if res.Toast != "" {
		t.Fatalf("rename to own alias failed with toast %q", res.Toast)
	}
	updated := st.exercises[pressID]
	if updated.Name != "Seat   Press" {
		t.Fatalf("updated name = %q, want %q", updated.Name, "Seat   Press")
	}
	if !slices.Equal(updated.Aliases, []string{"Chest press"}) {
		t.Fatalf("rename to own alias left duplicate self-alias: %v", updated.Aliases)
	}
}
