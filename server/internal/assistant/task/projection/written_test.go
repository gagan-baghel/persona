package projection

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	todoview "github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestWrittenMapsTheV2Scalars(t *testing.T) {
	created := time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("x", 5*3600))
	updated := created.Add(time.Hour)
	done := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	cancelledAt := time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC)
	due := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	seen := time.Date(2026, 12, 3, 8, 30, 0, 0, time.UTC)

	facts := &todoview.Facts{
		ID: "t1", Title: "Ship W2-S2", CreatedAt: created, UpdatedAt: updated,
		DoneAt: &done, SeenAt: &seen, CancelledAt: &cancelledAt,
		DueAt: &due, Priority: "high", Project: "roadmap", Quiet: true,
	}
	got := Written("mgr", facts, true, "n")
	if got.ID != "t1" || got.Manager != "mgr" || got.Title != "Ship W2-S2" || got.Notes != "n" {
		t.Fatalf("identity fields wrong: %+v", got)
	}
	if got.CreatedAt.Location().String() != "UTC" || !got.CreatedAt.Equal(created.UTC()) {
		t.Fatalf("created_at not normalized to UTC: %v", got.CreatedAt)
	}
	if !got.DoneAt.Equal(done) || !got.SeenAt.Equal(seen) {
		t.Fatalf("done/seen times wrong: %+v", got)
	}
	if !got.CancelledAt.Equal(cancelledAt) || !got.DueAt.Equal(due) {
		t.Fatalf("cancelled/due times wrong: %+v", got)
	}
	if got.Project != "roadmap" {
		t.Fatalf("project = %q", got.Project)
	}
	if got.Priority != assistantwire.CoreTaskPriorityHigh {
		t.Fatalf("priority = %q, want closed high", got.Priority)
	}
	if !got.Quiet {
		t.Fatal("quiet should map through")
	}
}

func TestWrittenPriorityUsesClosedSet(t *testing.T) {
	for raw, want := range map[string]assistantwire.CoreTaskPriority{
		"high":   assistantwire.CoreTaskPriorityHigh,
		"normal": assistantwire.CoreTaskPriorityNormal,
		"low":    assistantwire.CoreTaskPriorityLow,
		"":       "",
		"urgent": "", // outside the closed set is not forged into a known priority
	} {
		if got := Written("m", &todoview.Facts{Priority: raw}, false, ""); got.Priority != want {
			t.Fatalf("priorityOf(%q) via Written = %q, want %q", raw, got.Priority, want)
		}
	}
}

func TestWrittenCancellationNormalization(t *testing.T) {
	done := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	marker := done.Add(time.Hour)

	// A stored marker wins even when the row is flagged cancelled.
	marked := Written("m", &todoview.Facts{DoneAt: &done, CancelledAt: &marker}, true, "")
	if !marked.CancelledAt.Equal(marker) {
		t.Fatalf("stored cancelled_at must win, got %v", marked.CancelledAt)
	}
	// A legacy cancelled row with no own marker borrows done_at.
	legacy := Written("m", &todoview.Facts{DoneAt: &done}, true, "")
	if !legacy.CancelledAt.Equal(done) {
		t.Fatalf("legacy cancellation must borrow done_at, got %v", legacy.CancelledAt)
	}
	// An open task never borrows done_at as cancelled_at.
	open := Written("m", &todoview.Facts{DoneAt: &done}, false, "")
	if !open.CancelledAt.IsZero() {
		t.Fatalf("open task must omit cancelled_at, got %v", open.CancelledAt)
	}
}

func TestWrittenJSONOmitsEmptyV2ScalarsAndUsesKeys(t *testing.T) {
	raw, err := json.Marshal(Written("m", &todoview.Facts{ID: "t"}, false, ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"due_at"`, `"priority"`, `"project"`, `"cancelled_at"`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("zero receipt must omit %s: %s", key, raw)
		}
	}

	due := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	raw, err = json.Marshal(Written("m", &todoview.Facts{
		ID: "t", DueAt: &due, Priority: "low", Project: "p", DoneAt: &due,
	}, true, ""))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"due_at":"2026-12-20T18:00:00Z"`, `"priority":"low"`, `"project":"p"`, `"cancelled_at":"2026-12-20T18:00:00Z"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("receipt JSON %s missing %s", text, want)
		}
	}
}
