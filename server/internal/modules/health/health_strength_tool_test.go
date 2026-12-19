package health

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func strengthCall(s *Service, ctx context.Context, args string) (string, error) {
	return s.Tool(ctx, assistantwire.HealthToolCall{Name: assistantwire.CapabilityHealthStrength, Machine: "computer", Session: "training", Args: json.RawMessage(args)})
}
func createStrengthExercise(t *testing.T, s *Service, ctx context.Context, rule string) assistantwire.StrengthExercise {
	t.Helper()
	args := `{"action":"create","name":"Press","aliases":["Seat press"],"equipment":"machine"}`
	if rule != "" {
		args = `{"action":"create","name":"Press","aliases":["Seat press"],"equipment":"machine","weight_rule":"` + rule + `"}`
	}
	out, err := strengthCall(s, ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	var e assistantwire.StrengthExercise
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// The HTTP editor reports a toast for either conflict. Check the distinct errors at the module boundary too.
func TestStrengthDraftEditConflicts(t *testing.T) {
	const id = "draft"
	st := &memStrengthArchiveStore{drafts: map[string]assistantwire.StrengthDraft{
		id: {ID: id, Status: "open", Revision: 2},
	}}
	s := newServiceOn(t, newFakeHub(), st)
	if _, err := s.editStrengthDraft(t.Context(), id, 1, nil); !errors.Is(err, assistantwire.ErrHealthStrengthDraftStale) {
		t.Fatal("stale edit", err)
	}
	st.drafts[id] = assistantwire.StrengthDraft{ID: id, Status: "discarded", Revision: 3}
	if _, err := s.editStrengthDraft(t.Context(), id, 3, nil); !errors.Is(err, assistantwire.ErrHealthStrengthDraftSettled) {
		t.Fatal("settled edit", err)
	}
}
