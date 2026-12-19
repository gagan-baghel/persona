package duegroups_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/duegroups"
	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func at(t *testing.T, s string) *time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return &v
}

// buckets reads a board's buckets as key -> ids, and checks the counts agree with the rows and the order is fixed.
func buckets(t *testing.T, due *assistantwire.TodoBoardDue) map[assistantwire.TodoBoardDueKey][]wireids.TodoID {
	t.Helper()
	out := map[assistantwire.TodoBoardDueKey][]wireids.TodoID{}
	var keys []assistantwire.TodoBoardDueKey
	for _, g := range due.Groups {
		if g.TotalCount != len(g.TodoIds) || g.VisibleCount != len(g.TodoIds) {
			t.Errorf("%s: total %d visible %d for %d rows", g.Key, g.TotalCount, g.VisibleCount, len(g.TodoIds))
		}
		keys = append(keys, g.Key)
		out[g.Key] = g.TodoIds
	}
	if !slices.Equal(keys, assistantwire.TodoBoardDueKeys) {
		t.Errorf("bucket order %v, want %v", keys, assistantwire.TodoBoardDueKeys)
	}
	return out
}

func ids(s ...string) []wireids.TodoID {
	out := make([]wireids.TodoID, len(s))
	for i, id := range s {
		out[i] = wireids.TodoID(id)
	}
	return out
}

// The cases spec/fixtures/due-groups/cases.json holds, which Personal To-dos' buckets pass too
// (modules/personal-todos, due.go): the same items at the same moment land in the same bucket in both.
func TestSharedDueCases(t *testing.T) {
	raw, err := os.ReadFile("../../../../../spec/fixtures/due-groups/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name  string `json:"name"`
			Now   string `json:"now"`
			Zone  string `json:"zone"`
			Items []struct {
				ID      string `json:"id"`
				DueAt   string `json:"due_at"`
				DueDate string `json:"due_date"`
				Open    *bool  `json:"open"`
			} `json:"items"`
			Overdue      []string `json:"overdue"`
			DueToday     []string `json:"due_today"`
			Later        []string `json:"later"`
			NextBoundary string   `json:"next_boundary"`
			OutZone      string   `json:"out_zone"`
			JSON         string   `json:"json"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			loc := time.FixedZone("Local", 0) // what the manager reads days in while the owner's zone is unknown
			if c.Zone != "Local" {
				if loc, err = time.LoadLocation(c.Zone); err != nil {
					t.Skip("no zone data:", err)
				}
			}
			list := make([]projection.Facts, len(c.Items))
			closed := map[int]bool{}
			for i, it := range c.Items {
				list[i] = projection.Facts{ID: it.ID, DueDate: it.DueDate, Loc: loc}
				if it.DueAt != "" {
					list[i].DueAt = at(t, it.DueAt)
				}
				closed[i] = it.Open != nil && !*it.Open
			}
			due := duegroups.Board(list, func(i int) bool { return !closed[i] }, *at(t, c.Now), loc)
			got := buckets(t, due)
			for key, want := range map[assistantwire.TodoBoardDueKey][]string{
				assistantwire.TodoBoardDueKeyOverdue:  c.Overdue,
				assistantwire.TodoBoardDueKeyDueToday: c.DueToday,
				assistantwire.TodoBoardDueKeyLater:    c.Later,
			} {
				if !slices.Equal(got[key], ids(want...)) {
					t.Errorf("%s = %v, want %v", key, got[key], want)
				}
			}
			out, err := json.Marshal(due)
			if err != nil {
				t.Fatal(err)
			}
			var wire struct {
				NextBoundary string `json:"next_boundary"`
				Zone         string `json:"zone"`
			}
			if err := json.Unmarshal(out, &wire); err != nil {
				t.Fatal(err)
			}
			if wire.NextBoundary != c.NextBoundary || wire.Zone != c.OutZone {
				t.Errorf("next_boundary %q zone %q, want %q %q", wire.NextBoundary, wire.Zone, c.NextBoundary, c.OutZone)
			}
			if c.JSON != "" && string(out) != c.JSON {
				t.Errorf("answer\n got %s\nwant %s", out, c.JSON)
			}
		})
	}
}

// At the boundary the to-do has moved, and the next boundary is a later one: a client that reads again then sees the
// change and never the same boundary twice.
func TestBoundaryMovesTheTodo(t *testing.T) {
	list := []projection.Facts{
		{ID: "at-2200z", DueAt: at(t, "2026-12-05T22:00:00Z")},
		{ID: "day-dec6", DueDate: "2026-12-06"},
	}
	all := func(int) bool { return true }
	first := duegroups.Board(list, all, *at(t, "2026-12-05T20:00:00Z"), time.UTC)
	if want := *at(t, "2026-12-05T22:00:00Z"); !first.NextBoundary.Equal(want) {
		t.Fatalf("first boundary %v, want %v", first.NextBoundary, want)
	}
	second := duegroups.Board(list, all, first.NextBoundary, time.UTC)
	got := buckets(t, second)
	if !slices.Equal(got[assistantwire.TodoBoardDueKeyOverdue], ids("at-2200z")) {
		t.Errorf("at the boundary overdue = %v", got[assistantwire.TodoBoardDueKeyOverdue])
	}
	if want := *at(t, "2026-12-06T00:00:00Z"); !second.NextBoundary.Equal(want) {
		t.Errorf("second boundary %v, want the next midnight %v", second.NextBoundary, want)
	}
	third := duegroups.Board(list, all, second.NextBoundary, time.UTC)
	got = buckets(t, third)
	if !slices.Equal(got[assistantwire.TodoBoardDueKeyDueToday], ids("day-dec6")) {
		t.Errorf("after midnight today = %v", got[assistantwire.TodoBoardDueKeyDueToday])
	}
	if want := *at(t, "2026-12-07T00:00:00Z"); !third.NextBoundary.Equal(want) {
		t.Errorf("third boundary %v, want the end of the day %v", third.NextBoundary, want)
	}
	// The list's cache expires at the start of a due day too, or a cached answer would keep the old buckets.
	if got := projection.NextReadBoundary(&list[1], *at(t, "2026-12-05T20:00:00Z")); !got.Equal(*at(t, "2026-12-06T00:00:00Z")) {
		t.Errorf("NextReadBoundary = %v, want the start of the due day", got)
	}
}
