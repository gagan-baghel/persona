package ownerwords_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
)

// A held prompt is settled by its own session's line from about its hook's time, never by another session's or a
// later turn's; a line judged before its hook arrived still settles it; a settled or released prompt no longer holds
// its task's default, and an expired one stops holding it even unreleased (#28478).
func TestPromptHoldWaitsForItsOwnLine(t *testing.T) {
	var h ownerwords.PromptHold
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	var got []string
	owners := func(text string) { got = append(got, text) }
	release := h.Hold("mac-1", "agent-1", "todo_a", t0, t0, ownerwords.PromptHoldFor, owners)
	if len(got) != 0 || !h.Holds("todo_a", t0.Add(30*time.Second)) || h.Holds("todo_b", t0) {
		t.Fatalf("held: settled %q, or holds the wrong task's default", got)
	}
	h.Judge("mac-1", "agent-2", t0.Add(5*time.Second), true, "another session", t0)
	h.Judge("mac-2", "agent-1", t0.Add(5*time.Second), true, "another computer", t0)
	h.Judge("mac-1", "agent-1", t0.Add(-time.Minute), true, "an earlier turn", t0)
	h.Judge("mac-1", "agent-1", t0.Add(2*time.Minute), true, "a later turn", t0)
	if len(got) != 0 {
		t.Fatalf("other lines settled the prompt: %q", got)
	}
	h.Judge("mac-1", "agent-1", t0.Add(-2*time.Second), true, "B", t0.Add(12*time.Second))
	if len(got) != 1 || got[0] != "B" || h.Holds("todo_a", t0.Add(13*time.Second)) || release() {
		t.Fatalf("its own line: settled %q; it should hold no more", got)
	}

	// Another sender's line first, then a spooled hook: ended at once by the line kept for it, unheard, nothing held.
	h.Judge("mac-1", "agent-3", t0.Add(61*time.Second), false, "relay", t0.Add(70*time.Second))
	if h.Hold("mac-1", "agent-3", "todo_c", t0.Add(time.Minute), t0.Add(80*time.Second), ownerwords.PromptHoldFor, owners)(); len(got) != 1 {
		t.Fatalf("a hook after its line: settled %q", got)
	}
	if h.Holds("todo_c", t0.Add(80*time.Second)) {
		t.Fatal("a prompt settled by a kept line still holds its default")
	}

	// No line: when its hold ends the prompt is the owner's, with no words; release ends a wait once.
	ended := make(chan string, 1)
	h.Hold("mac-1", "agent-4", "todo_d", t0, t0, 50*time.Millisecond, func(text string) { ended <- "owner: " + text })
	if h.Holds("todo_d", t0.Add(50*time.Millisecond)) {
		t.Fatal("a prompt holds its task's default past its hold")
	}
	if got := <-ended; got != "owner: " || h.Holds("todo_d", t0) {
		t.Fatalf("a prompt with no line ended as %q", got)
	}
	kept := h.Hold("mac-1", "agent-5", "todo_e", t0, t0, ownerwords.PromptHoldFor, owners)
	if !kept() || kept() || len(got) != 1 {
		t.Fatalf("release: want true once, then false, and no settle (%q)", got)
	}
}
