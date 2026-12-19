package node

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestVisibleSessionsWithCounts verifies the Persona-only filter's accounting: the hub's Work chip needs the full
// inventory size and the hidden count, and the visible list keeps exactly the Persona-origin rows.
func TestVisibleSessionsWithCounts(t *testing.T) {
	n := &Node{
		state: &stateFile{
			Sessions: map[string]sessionState{
				"persona-a":  {ExternalResume: false}, // started by Persona
				"persona-b":  {ExternalResume: false}, // branched/started by Persona
				"terminal-x": {ExternalResume: true},  // opened by the owner in a terminal/desktop app
			},
		},
	}
	list := []proto.Session{
		{SessionID: "persona-a"},
		{SessionID: "terminal-x"},
		{SessionID: "persona-b"},
		{SessionID: "persona-c", StartedByPersona: true}, // carried on the row itself, no state record
	}

	// Filter off: every row is shown and the accounting says so.
	visible, counts := n.visibleSessionsWithCounts(list)
	if len(visible) != 4 || counts.On || counts.Total != 4 || counts.Shown != 4 || counts.Hidden != 0 {
		t.Fatalf("filter off: visible=%d counts=%+v", len(visible), counts)
	}

	// Filter on: the external terminal session is hidden; the three Persona rows stay.
	n.personaStartedSessionsOnly.Store(true)
	visible, counts = n.visibleSessionsWithCounts(list)
	if counts.On != true || counts.Total != 4 || counts.Shown != 3 || counts.Hidden != 1 {
		t.Fatalf("filter on counts=%+v, want total 4 shown 3 hidden 1", counts)
	}
	got := map[string]bool{}
	for _, s := range visible {
		got[s.SessionID] = true
		if !s.StartedByPersona && s.SessionID != "persona-a" && s.SessionID != "persona-b" {
			t.Fatalf("non-Persona row leaked: %s", s.SessionID)
		}
	}
	if !got["persona-a"] || !got["persona-b"] || !got["persona-c"] || got["terminal-x"] {
		t.Fatalf("visible rows = %v", got)
	}
	// The legacy wrapper keeps returning just the filtered list.
	if legacy := n.visibleSessions(list); len(legacy) != 3 {
		t.Fatalf("visibleSessions = %d rows, want 3", len(legacy))
	}
}

// With nothing to hide the counts are zero hidden, which the chip renders as "0 hidden".
func TestVisibleSessionsWithCountsAllPersona(t *testing.T) {
	n := &Node{state: &stateFile{Sessions: map[string]sessionState{
		"p1": {ExternalResume: false},
	}}}
	n.personaStartedSessionsOnly.Store(true)
	list := []proto.Session{{SessionID: "p1"}}
	visible, counts := n.visibleSessionsWithCounts(list)
	if len(visible) != 1 || counts.Hidden != 0 || counts.Shown != 1 || counts.Total != 1 {
		t.Fatalf("all-persona: visible=%d counts=%+v", len(visible), counts)
	}
}
