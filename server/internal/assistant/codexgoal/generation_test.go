package codexgoal

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestWaitGenerationCoversStructuredWait(t *testing.T) {
	waiting, generation := WaitGeneration(false, false, time.Time{}, true, &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitDate})
	if !waiting || generation == "" || generation[:5] != "wait:" {
		t.Fatalf("structured wait = %v %q", waiting, generation)
	}
	if waiting, _ := WaitGeneration(false, false, time.Time{}, true, nil); waiting {
		t.Fatal("cleared structured wait still counts as waiting")
	}
	if waiting, _ := WaitGeneration(true, false, time.Now(), false, nil); waiting {
		t.Fatal("a done task is never waiting")
	}
}

func TestWaitGenerationStableAcrossRuntimeRefreshes(t *testing.T) {
	until := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	state := &assistantwire.TaskWaitState{
		WaitingOn: assistantwire.WaitExternal,
		Target:    assistantwire.TaskWaitTarget{Ref: "external:job-1"},
		Until:     until,
	}
	_, first := WaitGeneration(false, false, time.Time{}, true, state)
	if first == "" || first[:5] != "wait:" {
		t.Fatalf("generation = %q, want wait:<digest>", first)
	}
	_, second := WaitGeneration(false, false, time.Time{}, true, state)
	if second != first {
		t.Fatalf("generation changed after a runtime refresh: %q -> %q", first, second)
	}
	state.Until = state.Until.Add(time.Hour)
	_, third := WaitGeneration(false, false, time.Time{}, true, state)
	if third == first {
		t.Fatalf("deadline change did not change generation %q", first)
	}
}

func TestWaitGenerationParkUsesParkedAt(t *testing.T) {
	at := time.Date(2026, 12, 12, 3, 52, 35, 123, time.UTC)
	waiting, generation := WaitGeneration(false, true, at, false, nil)
	if !waiting || generation != "park:"+at.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("park generation = %v %q", waiting, generation)
	}
	// A parked review with a zero timestamp still parks with the same prefix shape.
	if waiting, generation := WaitGeneration(false, true, time.Time{}, false, nil); !waiting || generation != "park:0001-01-01T00:00:00Z" {
		t.Fatalf("zero park generation = %v %q", waiting, generation)
	}
}
