package northstarweekly

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func TestCalendarAcrossClockChange(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	in, err := NewInput(loc, "2026-11-04", time.Date(2026, 11, 4, 12, 0, 0, 0, loc)).Calendar()
	if err != nil {
		t.Fatal(err)
	}
	weeks := in.Weeks()
	want := [][2]string{{"2026-10-07", "2026-10-13"}, {"2026-10-28", "2026-11-03"}}
	for _, i := range []int{0, 3} {
		if weeks[i].Start() != want[i/3][0] || weeks[i].End() != want[i/3][1] {
			t.Fatalf("week %d = %s..%s", i, weeks[i].Start(), weeks[i].End())
		}
	}
	if got := weeks[3].Since(); got.Hour() != 0 || got.Location().String() != loc.String() {
		t.Fatalf("DST start = %v", got)
	}
	if got := weeks[3].Until(); !got.Equal(time.Date(2026, 11, 4, 0, 0, 0, 0, loc)) {
		t.Fatalf("DST end = %v", got)
	}
}

func TestWorkspaceBucketsAndLegacyBinding(t *testing.T) {
	plans := []PlanTask{
		NewPlanTask("new", "", "", "new", "created"),
		NewPlanTask("", "legacy", "", "existing", "resolved"),
		NewPlanTask("none", "", "", "none", "resolved"),
		NewPlanTask("missing", "", "", "", ""),
	}
	row := workspaces([][]string{{"new", "legacy", "none", "missing"}}, plans, true)
	cell := row.cells[0].(map[string]any)
	for key, want := range map[string]int{"created": 1, "existing": 1, "none": 1, "not_recorded": 1, "n": 4} {
		if cell[key] != want {
			t.Errorf("%s = %v, want %d", key, cell[key], want)
		}
	}
}

func TestDispatchCoverage(t *testing.T) {
	week := Week{since: time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC), until: time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)}
	at := []time.Time{week.since, time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)}
	row := dispatched([]Week{week}, at, true, false)
	if row.cells[0] != 2 {
		t.Fatalf("covered count = %#v, want 2", row.cells[0])
	}
	row = dispatched([]Week{week}, at, true, true)
	if row.cells[0] != "unknown" {
		t.Fatalf("unknown config = %#v", row.cells[0])
	}
}

func TestIndependentReviewSkipsOnlyStartedRun(t *testing.T) {
	started := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	weeks := []Week{{since: started.Add(-time.Hour), until: started.Add(time.Hour)}}
	raw := []json.RawMessage{
		json.RawMessage(`{"id":"rv-clean","state":"clean","started_at":"2026-11-01T12:00:00Z","ended_at":"2026-11-01T12:01:00Z"}`),
		json.RawMessage(`{"id":"rv-skipped","state":"skipped","started_at":"2026-11-01T12:00:00Z","ended_at":"2026-11-01T12:01:00Z"}`),
	}
	row := independentReview(weeks, raw, []db.TodoAgentRow{}, true, true, false)
	cell := row.cells[0].(map[string]any)
	if cell["runs_started"] != 1 {
		t.Fatalf("runs_started = %v, want 1", cell["runs_started"])
	}
}
