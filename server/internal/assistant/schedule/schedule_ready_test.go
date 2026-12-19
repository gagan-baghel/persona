package schedule

import (
	"slices"
	"testing"
)

// The defaults a new hub starts with stay as they were: the weekday morning briefing at 09:00 on, the evening one off.
func TestDefaultRoutinesUnchanged(t *testing.T) {
	r := DefaultRoutines("zh-Hans")
	if len(r) != 2 || r[0].ID != "morning" || !r[0].Enabled || r[0].Time != "09:00" || !slices.Equal(r[0].Weekdays, []int{1, 2, 3, 4, 5}) ||
		r[1].ID != "evening" || r[1].Enabled {
		t.Fatalf("defaults %+v", r)
	}
}
