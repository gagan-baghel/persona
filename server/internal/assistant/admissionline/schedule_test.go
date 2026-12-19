package admissionline

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func at(t *testing.T, zone string, y int, mo time.Month, d, h, mi int) time.Time {
	t.Helper()
	return time.Date(y, mo, d, h, mi, 0, 0, mustLoad(t, zone))
}

func TestMatchWindowPlainAndDays(t *testing.T) {
	utc := time.UTC
	windows := []assistantwire.AdmissionWindow{
		{Name: "work", Start: "09:00", End: "18:00", Days: []int{1, 2, 3, 4, 5}},
	}
	// 2026-01-05 is a Monday.
	cases := []struct {
		at   time.Time
		want bool
	}{
		{at(t, "UTC", 2026, 1, 5, 8, 59), false},
		{at(t, "UTC", 2026, 1, 5, 9, 0), true},
		{at(t, "UTC", 2026, 1, 5, 17, 59), true},
		{at(t, "UTC", 2026, 1, 5, 18, 0), false},
		{at(t, "UTC", 2026, 1, 10, 10, 0), false}, // Saturday
	}
	for _, c := range cases {
		_, ok := MatchWindow(windows, c.at, utc)
		if ok != c.want {
			t.Errorf("%s: matched=%v, want %v", c.at.Format(time.RFC3339), ok, c.want)
		}
	}
}

func TestMatchWindowWrapsOverMidnight(t *testing.T) {
	utc := time.UTC
	// Monday night through Tuesday morning only.
	windows := []assistantwire.AdmissionWindow{{Name: "night", Start: "22:00", End: "08:00", Days: []int{1}}}
	cases := []struct {
		at   time.Time
		want bool
	}{
		{at(t, "UTC", 2026, 1, 5, 21, 59), false}, // Monday before
		{at(t, "UTC", 2026, 1, 5, 22, 0), true},   // Monday night
		{at(t, "UTC", 2026, 1, 6, 3, 0), true},    // Tuesday, the day after Monday
		{at(t, "UTC", 2026, 1, 6, 8, 0), false},   // Tuesday morning ends
		{at(t, "UTC", 2026, 1, 6, 23, 0), false},  // Tuesday night: its start day is Tuesday, not listed
		{at(t, "UTC", 2026, 1, 7, 3, 0), false},   // Wednesday after Tuesday
	}
	for _, c := range cases {
		_, ok := MatchWindow(windows, c.at, utc)
		if ok != c.want {
			t.Errorf("%s: matched=%v, want %v", c.at.Format(time.RFC3339), ok, c.want)
		}
	}
}

func TestMatchWindowUsesItsTimezoneAndFallback(t *testing.T) {
	// 10:00 in Tokyo is 01:00 UTC; the fallback zone (UTC) would not match.
	windows := []assistantwire.AdmissionWindow{{Start: "09:00", End: "18:00", Timezone: "Asia/Tokyo"}}
	if _, ok := MatchWindow(windows, at(t, "UTC", 2026, 1, 5, 1, 0), time.UTC); !ok {
		t.Fatal("a window with its own zone must be evaluated in it")
	}
	// A window without one follows the fallback the caller resolved.
	plain := []assistantwire.AdmissionWindow{{Start: "09:00", End: "18:00"}}
	tokyo := mustLoad(t, "Asia/Tokyo")
	if _, ok := MatchWindow(plain, at(t, "UTC", 2026, 1, 5, 1, 0), tokyo); !ok {
		t.Fatal("a window without a zone must follow the fallback")
	}
}

func TestMatchWindowAcrossDaylightSaving(t *testing.T) {
	ny := mustLoad(t, "America/New_York")
	// Spring forward: 2026-03-08 02:00 EST becomes 03:00 EDT. A 01:00–04:00 window covers both sides.
	spring := []assistantwire.AdmissionWindow{{Start: "01:00", End: "04:00"}}
	if _, ok := MatchWindow(spring, time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC), ny); !ok { // 01:30 EST
		t.Fatal("before the spring-forward transition must match")
	}
	if _, ok := MatchWindow(spring, time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC), ny); !ok { // 03:30 EDT
		t.Fatal("after the spring-forward transition must match")
	}
	// Fall back: 2026-11-01 01:30 happens twice. Both instants are inside a 01:00–02:00 window.
	fall := []assistantwire.AdmissionWindow{{Start: "01:00", End: "02:00"}}
	for _, utc := range []time.Time{
		time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC), // 01:30 EDT
		time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC), // 01:30 EST
	} {
		if _, ok := MatchWindow(fall, utc, ny); !ok {
			t.Errorf("%s: both instants of the repeated hour must match", utc.Format(time.RFC3339))
		}
	}
}

func TestValidateWindows(t *testing.T) {
	neg := int64(-1)
	zeroProcs := 0
	zeroMemory := int64(0)
	zeroSwap := 0.0
	swap101 := 101.0
	tooMany := make([]assistantwire.AdmissionWindow, MaxWindowsPerLevel+1)
	for i := range tooMany {
		tooMany[i] = assistantwire.AdmissionWindow{Start: "01:00", End: "02:00"}
	}
	good := []assistantwire.AdmissionWindow{
		{Name: "day", Start: "09:00", End: "18:00", Days: []int{1, 2, 3, 4, 5}, Timezone: "Asia/Shanghai"},
		{Name: "night", Start: "22:00", End: "06:00", Timezone: "Asia/Shanghai"},
	}
	if err := ValidateWindows(good, "windows"); err != nil {
		t.Fatalf("valid windows refused: %v", err)
	}
	bad := []struct {
		name    string
		windows []assistantwire.AdmissionWindow
		says    string
	}{
		{"malformed start", []assistantwire.AdmissionWindow{{Start: "9:00", End: "10:00"}}, "start"},
		{"malformed end", []assistantwire.AdmissionWindow{{Start: "09:00", End: "24:00"}}, "end"},
		{"empty window", []assistantwire.AdmissionWindow{{Start: "09:00", End: "09:00"}}, "empty"},
		{"day zero", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", Days: []int{0}}}, "weekday"},
		{"day eight", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", Days: []int{8}}}, "weekday"},
		{"bad zone", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", Timezone: "Mars/Olympus"}}, "IANA"},
		{"negative memory", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", MinMemoryBytes: &neg}}, "min_memory_bytes"},
		{"zero memory", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", MinMemoryBytes: &zeroMemory}}, "min_memory_bytes"},
		{"zero procs", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", MaxClaudeProcs: &zeroProcs}}, "max_claude_procs"},
		{"zero swap", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", MaxSwapPercent: &zeroSwap}}, "max_swap_percent"},
		{"swap over 100", []assistantwire.AdmissionWindow{{Start: "09:00", End: "10:00", MaxSwapPercent: &swap101}}, "max_swap_percent"},
		{"too many", tooMany, "at most"},
		{"duplicate name", []assistantwire.AdmissionWindow{
			{Name: "x", Start: "01:00", End: "02:00"}, {Name: "x", Start: "03:00", End: "04:00"}}, "used twice"},
		{"plain overlap", []assistantwire.AdmissionWindow{
			{Start: "09:00", End: "17:00"}, {Start: "16:00", End: "18:00"}}, "overlap"},
		{"wrap overlap", []assistantwire.AdmissionWindow{
			{Start: "22:00", End: "08:00"}, {Start: "07:00", End: "09:00"}}, "overlap"},
		{"same wrap", []assistantwire.AdmissionWindow{
			{Start: "22:00", End: "08:00"}, {Start: "23:00", End: "02:00"}}, "overlap"},
	}
	for _, c := range bad {
		err := ValidateWindows(c.windows, "windows")
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: error %v, want one naming %q", c.name, err, c.says)
		}
	}
	// Adjacent windows do not overlap.
	if err := ValidateWindows([]assistantwire.AdmissionWindow{{Start: "09:00", End: "12:00"}, {Start: "12:00", End: "17:00"}}, "windows"); err != nil {
		t.Errorf("adjacent windows must be accepted: %v", err)
	}
}

func TestResolveLocationOrder(t *testing.T) {
	assistant := mustLoad(t, "Asia/Shanghai")
	loc, source := ResolveLocation("", "", "", "", assistant)
	if loc != assistant || source != TimezoneAssistant {
		t.Fatalf("assistant fallback = %s (%s)", loc, source)
	}
	if loc, source = ResolveLocation("", "", "Europe/Berlin", "", assistant); loc.String() != "Europe/Berlin" || source != TimezoneNode {
		t.Fatalf("node zone = %s (%s)", loc, source)
	}
	if loc, source = ResolveLocation("", "America/New_York", "Europe/Berlin", "", assistant); loc.String() != "America/New_York" || source != TimezoneMachine {
		t.Fatalf("machine zone = %s (%s)", loc, source)
	}
	if loc, source = ResolveLocation("Asia/Tokyo", "America/New_York", "", "", assistant); loc.String() != "Asia/Tokyo" || source != TimezoneWindow {
		t.Fatalf("window zone = %s (%s)", loc, source)
	}
	if loc, source = ResolveLocation("", "", "", "Europe/Paris", assistant); loc.String() != "Europe/Paris" || source != TimezoneSettings {
		t.Fatalf("settings zone = %s (%s)", loc, source)
	}
	if loc, source = ResolveLocation("", "", "", "", nil); source != TimezoneUTC {
		t.Fatalf("no zone = %s (%s)", loc, source)
	}
}

func TestEffectiveLimitsFallbackOrder(t *testing.T) {
	now := at(t, "UTC", 2026, 1, 5, 10, 0) // Monday, inside both windows below
	globalMemory, machineMemory, windowMemory := int64(1<<30), int64(2<<30), int64(6<<30)
	globalProcs, windowProcs := 8, 3
	cfg := assistantwire.AdmissionSettings{
		MinMemoryBytes: &globalMemory,
		MaxClaudeProcs: &globalProcs,
		Windows:        []assistantwire.AdmissionWindow{{Name: "day", Start: "09:00", End: "18:00", MaxClaudeProcs: &windowProcs}},
		Machines: map[string]assistantwire.MachineAdmission{
			"laptop": {MinMemoryBytes: &machineMemory},
		},
	}
	// The global window names agents; the computer's static memory beats the global line, and the window's agents
	// beat the global agents. Load and swap fall to the built-in defaults.
	eff := EffectiveLimits(cfg, "laptop", "linux", false, "", now, time.UTC)
	if eff.Limits().MinMemory() != machineMemory {
		t.Errorf("memory = %d, want the machine's static line %d", eff.Limits().MinMemory(), machineMemory)
	}
	if eff.Limits().MaxProcs() != windowProcs {
		t.Errorf("procs = %d, want the active window's %d", eff.Limits().MaxProcs(), windowProcs)
	}
	if eff.Limits().LoadPerCore() != DefaultLoadPerCore || eff.Limits().MaxSwap() != DefaultMaxSwapPercent {
		t.Errorf("load/swap = %v/%v, want the defaults", eff.Limits().LoadPerCore(), eff.Limits().MaxSwap())
	}
	if eff.Window() != "day" {
		t.Errorf("window = %q, want day", eff.Window())
	}
	if !eff.MinMemoryExplicit() {
		t.Error("a machine memory line must count as explicit")
	}
	// Outside the window the static lines apply again.
	off := EffectiveLimits(cfg, "laptop", "linux", false, "", at(t, "UTC", 2026, 1, 5, 20, 0), time.UTC)
	if off.Limits().MaxProcs() != globalProcs || off.Window() != "" {
		t.Errorf("outside the window: procs=%d window=%q", off.Limits().MaxProcs(), off.Window())
	}
	// A computer window wins over its static line and over the global window for the lines it names. A night window
	// is a lower floor, never "off": the lines it leaves nil still inherit the static floor.
	otherProcs := 1
	cfg.Machines = map[string]assistantwire.MachineAdmission{
		"laptop": {
			MinMemoryBytes: &machineMemory,
			Windows:        []assistantwire.AdmissionWindow{{Name: "mine", Start: "00:00", End: "23:59", MaxClaudeProcs: &otherProcs}},
		},
	}
	eff = EffectiveLimits(cfg, "laptop", "linux", false, "", now, time.UTC)
	if eff.Limits().MaxProcs() != otherProcs || eff.Window() != "mine" {
		t.Errorf("machine window: procs=%d window=%q, want %d/mine", eff.Limits().MaxProcs(), eff.Window(), otherProcs)
	}
	// A window naming memory counts as explicit, so recommendation must not raise it.
	cfg = assistantwire.AdmissionSettings{Windows: []assistantwire.AdmissionWindow{{Name: "day", Start: "09:00", End: "18:00", MinMemoryBytes: &windowMemory}}}
	eff = EffectiveLimits(cfg, "box", "linux", false, "", now, time.UTC)
	if eff.Limits().MinMemory() != windowMemory || !eff.MinMemoryExplicit() {
		t.Errorf("window memory: %d explicit=%v", eff.Limits().MinMemory(), eff.MinMemoryExplicit())
	}
	// No explicit line: the OS defaults and the 4 GiB recommendation floor are the caller's business.
	eff = EffectiveLimits(assistantwire.AdmissionSettings{}, "box", "darwin", false, "", now, time.UTC)
	if eff.Limits().MinMemory() != DefaultDarwinMinMemoryBytes || eff.MinMemoryExplicit() {
		t.Errorf("darwin default: %d explicit=%v", eff.Limits().MinMemory(), eff.MinMemoryExplicit())
	}
	// The hub's own computer takes the hub lines.
	hubMemory := int64(9 << 30)
	eff = EffectiveLimits(assistantwire.AdmissionSettings{HubMinMemoryBytes: &hubMemory}, "hub", "linux", true, "", now, time.UTC)
	if eff.Limits().MinMemory() != hubMemory || !eff.MinMemoryExplicit() {
		t.Errorf("hub line: %d explicit=%v", eff.Limits().MinMemory(), eff.MinMemoryExplicit())
	}
}
