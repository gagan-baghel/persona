package assistant

import (
	"fmt"
	"testing"
	"time"
)

func TestClosedTurnLoggedCapBoundsMemory(t *testing.T) {
	s := withKnowledge(&Service{})
	now := time.Now().UTC()
	for i := 0; i < closedTurnLoggedCap+10; i++ {
		td := Todo{ID: fmt.Sprintf("todo_%04d", i), DoneAt: &now}
		if !s.shouldLogClosedTurn(td, "box", "s1", true) {
			t.Fatalf("first call for %s unexpectedly suppressed", td.ID)
		}
		if s.shouldLogClosedTurn(td, "box", "s1", true) {
			t.Fatalf("repeat call for %s was not suppressed", td.ID)
		}
	}
	s.tasks.mu.Lock()
	n := len(s.tasks.closedTurnLogged)
	s.tasks.mu.Unlock()
	if n > closedTurnLoggedCap {
		t.Fatalf("closedTurnLogged grew to %d > cap %d", n, closedTurnLoggedCap)
	}
}
