package assistantwire

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestTodoConditionEnumsValid(t *testing.T) {
	for _, tc := range []struct {
		value TodoConditionKind
		want  bool
	}{
		{TodoConditionKindMachineDisk, true}, {"", false}, {"shell", false}, {"Machine_Disk", false}, {"machine_disk ", false},
	} {
		if got := tc.value.Valid(); got != tc.want {
			t.Errorf("kind %q: got %v, want %v", tc.value, got, tc.want)
		}
	}
	for _, tc := range []struct {
		value TodoConditionState
		want  bool
	}{
		{TodoConditionStateActive, true}, {TodoConditionStateCleared, true}, {TodoConditionStateInconclusive, true},
		{"", false}, {"done", false}, {"Active", false}, {"cleared ", false},
	} {
		if got := tc.value.Valid(); got != tc.want {
			t.Errorf("state %q: got %v, want %v", tc.value, got, tc.want)
		}
	}
	for _, tc := range []struct {
		value TodoConditionComparison
		want  bool
	}{
		{TodoConditionComparisonLT, true}, {TodoConditionComparisonLTE, true}, {TodoConditionComparisonGT, true}, {TodoConditionComparisonGTE, true},
		{"", false}, {"eq", false}, {"LT", false}, {"gte ", false},
	} {
		if got := tc.value.Valid(); got != tc.want {
			t.Errorf("comparison %q: got %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestTodoConditionEnumsJSONCompatibility(t *testing.T) {
	for _, state := range []string{"active", "cleared", "inconclusive"} {
		for _, comparison := range []string{"lt", "lte", "gt", "gte"} {
			for _, threshold := range []string{`"free_bytes":100`, `"used_percent":90`} {
				want := fmt.Sprintf(`{"todo_id":"todo_disk","condition":{"kind":"machine_disk","machine_id":"m-test","mount":"/data","comparison":%q,%s},"generation":1,"revision":2,"state":%q,"armed":true,"crossing":0,"sample_at":"2026-12-11T01:00:00Z","checked_at":"2026-12-11T01:00:00Z"}`, comparison, threshold, state)
				var binding TodoConditionBinding
				if err := json.Unmarshal([]byte(want), &binding); err != nil {
					t.Fatal(err)
				}
				if binding.Condition.Kind != TodoConditionKindMachineDisk || !binding.Condition.Kind.Valid() || !binding.State.Valid() || !binding.Condition.Comparison.Valid() {
					t.Fatalf("decoded invalid enum: %+v", binding)
				}
				got, err := json.Marshal(binding)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != want {
					t.Fatalf("wire changed:\ngot  %s\nwant %s", got, want)
				}
			}
		}
	}
	// Unknown strings remain representable for boundary validation rather than being silently coerced into a valid state.
	var unknown TodoConditionBinding
	if err := json.Unmarshal([]byte(`{"condition":{"kind":"unknown","comparison":"eq"},"state":"done"}`), &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Condition.Kind.Valid() || unknown.Condition.Comparison.Valid() || unknown.State.Valid() {
		t.Fatal("unknown value became valid")
	}
}
