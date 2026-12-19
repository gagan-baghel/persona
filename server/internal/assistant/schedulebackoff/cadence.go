package schedulebackoff

import (
	"slices"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/lazyre"
)

var dailyHHMM = lazyre.New(`^([01]?\d|2[0-3]):([0-5]\d)$`)

// NextDailyRun is a daily task's first run strictly after `after` at the "HH:MM" wall time in loc, restricted to
// weekdays (1 = Monday … 7 = Sunday; empty means every day). It is the pure cadence rule the assistant root
// scheduler uses; cronrule.WallInstant preserves the node's DST gap/repeated-hour mapping.
func NextDailyRun(timeOfDay string, weekdays []int, after time.Time, loc *time.Location) time.Time {
	m := dailyHHMM.FindStringSubmatch(timeOfDay)
	if m == nil {
		return time.Time{}
	}
	hh, _ := strconv.Atoi(m[1])
	mm, _ := strconv.Atoi(m[2])
	at := after.In(loc)
	for i := 0; i < 8; i++ {
		wall := time.Date(at.Year(), at.Month(), at.Day()+i, hh, mm, 0, 0, time.UTC)
		d := cronrule.WallInstant(wall, loc)
		if !d.After(after) {
			continue
		}
		wd := int(wall.Weekday())
		if wd == 0 {
			wd = 7
		}
		if len(weekdays) == 0 || slices.Contains(weekdays, wd) {
			return d
		}
	}
	return time.Time{}
}
