package schedulebackoff_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedulebackoff"
)

func TestNextDailyRun(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	weekdays := []int{1, 2, 3, 4, 5}
	fri := time.Date(2026, 10, 30, 10, 0, 0, 0, loc) // Friday after the 09:00 run
	if got := schedulebackoff.NextDailyRun("09:00", weekdays, fri, loc); !got.Equal(time.Date(2026, 11, 2, 9, 0, 0, 0, loc)) {
		t.Fatalf("after Friday 10:00 the next weekday run is Monday 09:00, got %v", got)
	}
	before := time.Date(2026, 10, 26, 8, 59, 0, 0, loc)
	if got := schedulebackoff.NextDailyRun("09:00", weekdays, before, loc); !got.Equal(time.Date(2026, 10, 26, 9, 0, 0, 0, loc)) {
		t.Fatalf("same day, got %v", got)
	}
	if got := schedulebackoff.NextDailyRun("21:30", nil, time.Date(2026, 10, 31, 22, 0, 0, 0, loc), loc); !got.Equal(time.Date(2026, 11, 1, 21, 30, 0, 0, loc)) {
		t.Fatalf("every day, got %v", got)
	}
	if got := schedulebackoff.NextDailyRun("9am", nil, before, loc); !got.IsZero() {
		t.Fatalf("bad time should never run, got %v", got)
	}
}

func TestNextDailyRunAcrossClockChanges(t *testing.T) {
	for _, tc := range []struct {
		name      string
		zone      string
		after     time.Time
		first     time.Time
		following time.Time
	}{
		{name: "spring gap", zone: "America/New_York",
			after: time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC),
			first: time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC), following: time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC)},
		{name: "fall repeated hour", zone: "Europe/Berlin",
			after: time.Date(2026, 10, 24, 22, 0, 0, 0, time.UTC),
			first: time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), following: time.Date(2026, 10, 26, 1, 30, 0, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			first := schedulebackoff.NextDailyRun("02:30", nil, tc.after, loc)
			if !first.Equal(tc.first) {
				t.Fatalf("first run = %v (%v), want %v", first, first.In(loc), tc.first)
			}
			if following := schedulebackoff.NextDailyRun("02:30", nil, first, loc); !following.Equal(tc.following) {
				t.Fatalf("following run = %v (%v), want %v", following, following.In(loc), tc.following)
			}
		})
	}
}
