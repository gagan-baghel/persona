package weeklyreview

import (
	"fmt"
	"time"
)

const windowDays = 7

const scheduledLate = 12 * time.Hour

// location is the zone the manager names. While the user's zone is unset or invalid, the manager omits Hub.Timezone
// (extmgr userWireTZName); an empty or unloadable name reads UTC, the hub's zone, while "Local" from an older manager
// still loads the process's local zone.
func location(name string) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.UTC
}

func zoneOrUTC(loc *time.Location) *time.Location {
	if loc == nil {
		return time.UTC
	}
	return loc
}

func windowAt(end time.Time, loc *time.Location) (from, to time.Time, id reviewID, week int) {
	loc = zoneOrUTC(loc)
	to = end.In(loc).Truncate(time.Minute)
	last := to.Add(-time.Nanosecond)
	from = time.Date(last.Year(), last.Month(), last.Day()-(windowDays-1), 0, 0, 0, 0, loc)
	year, week := last.ISOWeek()
	return from, to, weekID(fmt.Sprintf("%04d-W%02d", year, week)), week
}

func dueIn(now time.Time, loc *time.Location, weekday, minutes int) time.Time {
	loc = zoneOrUTC(loc)
	local := now.In(loc)
	back := (int(local.Weekday()) + 6) % 7
	monday := time.Date(local.Year(), local.Month(), local.Day()-back, 0, 0, 0, 0, loc)
	day := monday.AddDate(0, 0, weekday-1)
	return time.Date(day.Year(), day.Month(), day.Day(), minutes/60, minutes%60, 0, 0, loc)
}

func stamp(at time.Time, loc *time.Location) string {
	return at.In(zoneOrUTC(loc)).Format(time.RFC3339)
}
