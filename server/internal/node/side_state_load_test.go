package node

import "testing"

func TestSideQuestionStateLoadAfterObservation(t *testing.T) {
	for _, tc := range []struct {
		name            string
		current, stored sessionState
		parent          string
		promoted        bool
	}{
		{name: "restore saved membership", stored: sessionState{SideOf: "parent"}, parent: "parent"},
		{name: "keep new membership", current: sessionState{SideOf: "new-parent"}, stored: sessionState{SideOf: "parent"}, parent: "new-parent"},
		{name: "keep local promotion", current: sessionState{SidePromoted: true}, stored: sessionState{SideOf: "parent"}, promoted: true},
		{name: "restore saved promotion", current: sessionState{SideOf: "parent"}, stored: sessionState{SidePromoted: true}, promoted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newState()
			state.Sessions["question"] = tc.current
			state.merge(map[string]sessionState{"question": tc.stored})
			got, _ := state.get("question")
			if got.SideOf != tc.parent || got.SidePromoted != tc.promoted {
				t.Fatalf("loaded side parent=%q promoted=%v; want %q %v", got.SideOf, got.SidePromoted, tc.parent, tc.promoted)
			}
		})
	}
}
