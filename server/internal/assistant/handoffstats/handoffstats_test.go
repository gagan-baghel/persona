package handoffstats

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/custody"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func takenAt(kind string, handed time.Time, wait time.Duration) db.WorkEvent {
	return db.WorkEvent{At: handed.Add(wait), SessionID: "conv-x", Kind: TakenEvent, Detail: Detail(kind, handed)}
}

func TestNothingAnswersNoRows(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	got := Summarize(14, now.AddDate(0, 0, -13), now, time.UTC, nil, nil)
	raw, err := json.Marshal(got)
	if err != nil || string(raw) != `{"days":14,"zone":"UTC","rows":[]}` {
		t.Fatalf("empty window = %s, %v", raw, err)
	}
}

func TestBucketsByDayAndKind(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	day1 := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	var events []db.WorkEvent
	for _, wait := range []time.Duration{10, 20, 30, 40, 50, 60, 70, 80, 90, 100} {
		events = append(events, takenAt(Return, day1, wait*time.Second))
	}
	events = append(events,
		takenAt(Decision, day1, 5*time.Minute),
		takenAt(Kept, day2, 3*time.Hour),
		takenAt(Send, day2, 0),
		takenAt(Send, day2, -time.Second),                                              // a clock step: never a negative wait
		takenAt("unknown", day2, time.Second),                                          // a kind this version does not know
		takenAt(Send, now.AddDate(0, 0, -20), time.Second),                             // before the window
		db.WorkEvent{At: day2, Kind: TakenEvent, Detail: map[string]any{"kind": Send}}, // no hand-off time
		db.WorkEvent{At: day2, Kind: DroppedEvent, Detail: Detail(Kept, day1)},
		db.WorkEvent{At: day2, Kind: "round", Detail: Detail(Send, day2)},
	)
	pending := []Pending{NewPending(Decision, day2), NewPending(Kept, day1)}
	got := Summarize(14, now.AddDate(0, 0, -13), now, time.UTC, events, pending).rows
	want := []dayKind{
		{Date: "2026-12-04", Kind: Decision, Pending: 1},
		{Date: "2026-12-04", Kind: Send, Samples: 2},
		{Date: "2026-12-04", Kind: Kept, Samples: 1, MedianSeconds: 10800, P90Seconds: 10800, MaxSeconds: 10800},
		{Date: "2026-12-03", Kind: Return, Samples: 10, MedianSeconds: 50, P90Seconds: 90, MaxSeconds: 100},
		{Date: "2026-12-03", Kind: Decision, Samples: 1, MedianSeconds: 300, P90Seconds: 300, MaxSeconds: 300},
		{Date: "2026-12-03", Kind: Kept, Pending: 1, Dropped: 1},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rows:\n got %+v\nwant %+v", got, want)
	}
}

// A hand-off counts on the day it was made in the zone asked for, and the window starts at its first day's start there.
func TestDaysFollowTheZone(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	events := []db.WorkEvent{takenAt(Return, time.Date(2026, 12, 3, 23, 30, 0, 0, time.UTC), time.Minute)}
	utc8, err := time.LoadLocation("Etc/GMT-8")
	if err != nil {
		t.Skip("no zone data:", err)
	}
	for _, tc := range []struct {
		loc  *time.Location
		date string
	}{{time.UTC, "2026-12-03"}, {utc8, "2026-12-04"}} {
		got := Summarize(2, now.AddDate(0, 0, -1), now, tc.loc, events, nil)
		if len(got.rows) != 1 || got.rows[0].Date != tc.date || got.zone != tc.loc.String() {
			t.Fatalf("%s: %+v, want one row on %s", tc.loc, got, tc.date)
		}
	}
	early := []db.WorkEvent{takenAt(Return, time.Date(2026, 12, 2, 17, 0, 0, 0, time.UTC), time.Minute)}
	if got := Summarize(2, now.AddDate(0, 0, -1), now, utc8, early, nil); len(got.rows) != 1 || got.rows[0].Date != "2026-12-03" {
		t.Fatalf("a hand-off early on the window's first day in the zone: %+v", got.rows)
	}
}

func TestNearestRank(t *testing.T) {
	for _, tc := range []struct {
		n    int
		q    float64
		want int
	}{{1, 0.5, 0}, {1, 0.9, 0}, {2, 0.5, 0}, {2, 0.9, 1}, {10, 0.5, 4}, {10, 0.9, 8}, {11, 0.5, 5}} {
		if got := nearestRank(tc.n, tc.q); got != tc.want {
			t.Errorf("nearestRank(%d, %v) = %d, want %d", tc.n, tc.q, got, tc.want)
		}
	}
}

func TestKindOf(t *testing.T) {
	if KindOf(custody.ClassReturn()) != Return || KindOf(custody.ClassDecision()) != Decision {
		t.Fatal("a class names the wrong hand-off kind")
	}
}

type events struct {
	got  []db.WorkEvent
	err  error
	asks [][]string
}

func (e *events) WorkEventsBetween(_ context.Context, _, _ time.Time, kinds []string) ([]db.WorkEvent, error) {
	e.asks = append(e.asks, kinds)
	return e.got, e.err
}

// The handler reads the work events of its window and what waits, for a full device or a read-only session only, and
// answers counts and seconds alone.
func TestHandler(t *testing.T) {
	store := &events{got: []db.WorkEvent{takenAt(Send, time.Now().Add(-time.Hour), 90*time.Second)}}
	var raw any = store
	pending := func(context.Context) []Pending { return []Pending{NewPending(Kept, time.Now().Add(-time.Minute))} }
	get := func(role, query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/handoff-latency"+query, nil)
		if role != "" {
			req.Header.Set(assistantwire.RoleHeader, role)
		}
		Handler(func(context.Context) *time.Location { return time.UTC }, func() any { return raw }, pending).ServeHTTP(rec, req)
		return rec
	}
	for _, role := range []string{"", roleFull, roleReadOnly} {
		rec := get(role, "?days=3&tz=UTC")
		var got struct {
			Days int
			Zone string
			Rows []dayKind
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("role %q: %d %s", role, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "conv-x") || got.Days != 3 || got.Zone != "UTC" || len(got.Rows) != 2 ||
			got.Rows[0].Samples+got.Rows[1].Samples != 1 || got.Rows[0].Pending+got.Rows[1].Pending != 1 {
			t.Fatalf("role %q: %s", role, rec.Body.String())
		}
	}
	if !slices.Equal(store.asks[0], []string{TakenEvent, DroppedEvent}) {
		t.Fatalf("read the events %v", store.asks[0])
	}
	for _, tc := range []struct {
		role, query string
		store       any
		want        int
	}{
		{"extension", "", store, http.StatusForbidden},
		{"", "?tz=Nowhere/Else", store, http.StatusBadRequest},
		{"", "?days=99", nil, http.StatusOK}, // no database: no events, and days falls back
		{"", "", "not a store", http.StatusServiceUnavailable},
		{"", "", &events{err: errors.New("down")}, http.StatusServiceUnavailable},
	} {
		raw = tc.store
		if rec := get(tc.role, tc.query); rec.Code != tc.want {
			t.Errorf("%q %q %T: %d, want %d", tc.role, tc.query, tc.store, rec.Code, tc.want)
		} else if tc.query == "?days=99" && !strings.Contains(rec.Body.String(), `"days":14`) {
			t.Errorf("days=99: %s", rec.Body.String())
		}
	}
}
