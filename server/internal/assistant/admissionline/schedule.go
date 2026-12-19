package admissionline

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Opt-in local-time admission windows (#26889): an optional list of windows, global or per computer, each naming a
// local start and end (24-hour HH:MM, a start after the end wrapping over midnight), optional ISO weekdays (1 Monday
// through 7 Sunday, empty for every day) and an optional IANA time zone. A window only overrides the limits it names;
// every other line keeps the static value it would have without windows. Nothing here reads a clock or the store:
// evaluation takes the instant, so a window boundary is the caller's to choose and a test's to pin.

// MaxWindowsPerLevel bounds how many windows one level (the global list or one computer's) may carry.
const MaxWindowsPerLevel = 16

var clockTime = lazyre.New(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)

// ValidateTimezone accepts an empty value or an IANA zone this machine knows.
func ValidateTimezone(tz, field string) error {
	if strings.TrimSpace(tz) == "" {
		return nil
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("%s: %q is not an IANA time zone", field, tz)
	}
	return nil
}

// ValidateWindows rejects malformed times, zero-length windows, invalid days or zones, non-positive lines, more than
// MaxWindowsPerLevel windows, duplicate names and windows that overlap at the same level.
func ValidateWindows(windows []assistantwire.AdmissionWindow, field string) error {
	if len(windows) > MaxWindowsPerLevel {
		return fmt.Errorf("%s accepts at most %d windows", field, MaxWindowsPerLevel)
	}
	names := map[string]bool{}
	for i := range windows {
		w := &windows[i]
		where := fmt.Sprintf("%s[%d]", field, i)
		if name := strings.TrimSpace(w.Name); name != "" {
			if names[name] {
				return fmt.Errorf("%s: the window name %q is used twice", field, name)
			}
			names[name] = true
		}
		if !clockTime.MatchString(w.Start) {
			return fmt.Errorf("%s.start must be a 24-hour HH:MM time, got %q", where, w.Start)
		}
		if !clockTime.MatchString(w.End) {
			return fmt.Errorf("%s.end must be a 24-hour HH:MM time, got %q", where, w.End)
		}
		if w.Start == w.End {
			return fmt.Errorf("%s: start and end are both %s, so the window is empty", where, w.Start)
		}
		for _, d := range w.Days {
			if d < 1 || d > 7 {
				return fmt.Errorf("%s.days: %d is not a weekday from 1 (Monday) to 7 (Sunday)", where, d)
			}
		}
		if err := ValidateTimezone(w.Timezone, where+".timezone"); err != nil {
			return err
		}
		if w.MinMemoryBytes != nil && *w.MinMemoryBytes <= 0 {
			return fmt.Errorf("%s.min_memory_bytes must be a positive number when set", where)
		}
		if w.MaxClaudeProcs != nil && *w.MaxClaudeProcs <= 0 {
			return fmt.Errorf("%s.max_claude_procs must be a positive number when set", where)
		}
		if w.LoadPerCore != nil && *w.LoadPerCore <= 0 {
			return fmt.Errorf("%s.load_per_core must be a positive number when set", where)
		}
		if w.MaxSwapPercent != nil && (*w.MaxSwapPercent <= 0 || *w.MaxSwapPercent > 100) {
			return fmt.Errorf("%s.max_swap_percent must be in (0, 100] when set", where)
		}
		if w.MinFreeDiskBytes != nil && *w.MinFreeDiskBytes <= 0 {
			return fmt.Errorf("%s.min_free_disk_bytes must be a positive number when set", where)
		}
	}
	for i := range windows {
		for j := i + 1; j < len(windows); j++ {
			if WindowsOverlap(&windows[i], &windows[j]) {
				return fmt.Errorf("%s: windows %s and %s overlap", field, windowLabel(&windows[i], i), windowLabel(&windows[j], j))
			}
		}
	}
	return nil
}

func windowLabel(w *assistantwire.AdmissionWindow, i int) string {
	if name := strings.TrimSpace(w.Name); name != "" {
		return fmt.Sprintf("%q", name)
	}
	return fmt.Sprintf("#%d", i)
}

// overlapWeeks are the reference weeks overlap detection scans, at one-minute granularity: one in each hemisphere's
// daylight-saving season, so a pair that overlaps only while a zone is offset by an hour is still caught.
var overlapWeeks = []time.Time{
	time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC),
	time.Date(2026, time.July, 6, 0, 0, 0, 0, time.UTC),
}

// WindowsOverlap reports whether a and b are both active at any minute of the reference weeks. Both windows are
// evaluated in their own zones (an empty zone follows UTC here), which is what two windows of one level may name.
func WindowsOverlap(a, b *assistantwire.AdmissionWindow) bool {
	for _, week := range overlapWeeks {
		for i := 0; i < 7*24*60; i++ {
			at := week.Add(time.Duration(i) * time.Minute)
			if windowMatches(a, at, time.UTC) && windowMatches(b, at, time.UTC) {
				return true
			}
		}
	}
	return false
}

// MatchWindow returns the first window active at now, in list order; false when none is. fallbackLoc is the computer's
// resolved local zone, used by a window that names none.
func MatchWindow(windows []assistantwire.AdmissionWindow, now time.Time, fallbackLoc *time.Location) (assistantwire.AdmissionWindow, bool) {
	if fallbackLoc == nil {
		fallbackLoc = time.UTC
	}
	for i := range windows {
		if windowMatches(&windows[i], now, fallbackLoc) {
			return windows[i], true
		}
	}
	return assistantwire.AdmissionWindow{}, false
}

// windowMatches reports whether w is active at now. The window belongs to the day it starts on: a window that wraps
// over midnight is active after Start on one of its Days, or before End on the day after one of them.
func windowMatches(w *assistantwire.AdmissionWindow, now time.Time, fallbackLoc *time.Location) bool {
	loc := fallbackLoc
	if strings.TrimSpace(w.Timezone) != "" {
		if named, err := time.LoadLocation(w.Timezone); err == nil {
			loc = named
		}
	}
	local := now.In(loc)
	day := isoWeekday(local)
	minutes := local.Hour()*60 + local.Minute()
	start, end := clockMinutes(w.Start), clockMinutes(w.End)
	on := func(d int) bool { return len(w.Days) == 0 || slices.Contains(w.Days, d) }
	if start < end {
		return on(day) && minutes >= start && minutes < end
	}
	// Wrapping: after the start on one of its days, or before the end on the day after one of them.
	if on(day) && minutes >= start {
		return true
	}
	return on(prevWeekday(day)) && minutes < end
}

func isoWeekday(t time.Time) int {
	if wd := int(t.Weekday()); wd != 0 {
		return wd
	}
	return 7
}

func prevWeekday(day int) int {
	if day == 1 {
		return 7
	}
	return day - 1
}

func clockMinutes(v string) int {
	if len(v) != 5 {
		return 0
	}
	return int(v[0]-'0')*10*60 + int(v[1]-'0')*60 + int(v[3]-'0')*10 + int(v[4]-'0')
}

// Timezone sources, as the settings API reports them.
const (
	TimezoneWindow    = "window"
	TimezoneMachine   = "machine"
	TimezoneNode      = "node"
	TimezoneSettings  = "settings"
	TimezoneAssistant = "assistant"
	TimezoneUTC       = "utc"
)

// ResolveLocation picks the zone one computer's windows are evaluated in: the window's own, then the computer's
// configured zone, then the zone the node reported, then the setting's zone, then the assistant's, then UTC. The
// source is one of the Timezone* names.
func ResolveLocation(windowTZ, machineTZ, nodeTZ, cfgTZ string, assistant *time.Location) (*time.Location, string) {
	for _, named := range []struct {
		tz     string
		source string
	}{{windowTZ, TimezoneWindow}, {machineTZ, TimezoneMachine}, {nodeTZ, TimezoneNode}, {cfgTZ, TimezoneSettings}} {
		if strings.TrimSpace(named.tz) == "" {
			continue
		}
		if loc, err := time.LoadLocation(named.tz); err == nil {
			return loc, named.source
		}
	}
	if assistant != nil {
		return assistant, TimezoneAssistant
	}
	return time.UTC, TimezoneUTC
}
