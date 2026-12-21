package availability

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
)

// reviewHost is the smallest Host that captures WorkEvent and answers Store; the rest of the Host surface is
// supplied by the embedded nil interface because reviewRecorded touches only these two.
type reviewHost struct {
	Host
	events []recordedEvent
	store  platform.Store
}

type recordedEvent struct {
	machine, session, kind string
	detail                 map[string]any
}

func (h *reviewHost) WorkEvent(machine, session, kind string, detail map[string]any) {
	h.events = append(h.events, recordedEvent{machine, session, kind, detail})
}

func (h *reviewHost) Store() platform.Store { return h.store }

// routingStore embeds the Store interface (the test never calls its other methods) and adds the one routing read
// reviewRecorded asserts against.
type routingStore struct {
	platform.Store
	row *db.ModelRoutingRow
}

func (s routingStore) LatestModelRouting(context.Context, string) (*db.ModelRoutingRow, error) {
	return s.row, nil
}

// The review event carries the reviewed worker's dispatch snapshot and the round's rework_kind alongside the
// reviewer's own model fields, so the tier x worker-model read has its source (#31963).
func TestReviewRecordedCarriesWorkerAndKind(t *testing.T) {
	h := &reviewHost{store: routingStore{row: &db.ModelRoutingRow{Tier: "dev", Model: "seed", Effort: "max", Active: true}}}
	c := New(h)
	c.reviewRecorded(context.Background(), "t1", reviewRework, 1, 1, "repeated_error", "bg", SupervisorBackground, "fable", "high")
	if len(h.events) != 1 {
		t.Fatalf("one event wanted, got %d", len(h.events))
	}
	d := h.events[0].detail
	for k, want := range map[string]any{
		"todo": "t1", "verdict": reviewRework, "rework_kind": "repeated_error",
		"model": "fable", "effort": "high", // the reviewer's own fields stay
		"tier": "dev", "worker_model": "seed", "worker_effort": "max",
	} {
		if got := d[k]; got != want {
			t.Errorf("detail[%s] = %v, want %v (full %v)", k, got, want, d)
		}
	}
}

// Without a routing row the worker keys are omitted, never empty strings that would form a fake cell.
func TestReviewRecordedWithoutRoutingOmitsWorker(t *testing.T) {
	h := &reviewHost{store: routingStore{row: nil}}
	c := New(h)
	c.reviewRecorded(context.Background(), "t2", reviewAccepted, 0, 0, "", "main", SupervisorMain, "", "")
	d := h.events[0].detail
	for _, k := range []string{"tier", "worker_model", "worker_effort", "rework_kind"} {
		if _, ok := d[k]; ok {
			t.Errorf("detail[%s] must be omitted when unknown: %v", k, d)
		}
	}
}
