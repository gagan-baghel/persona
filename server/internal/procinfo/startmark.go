package procinfo

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// filetimeEpochDiff is the number of 100 ns intervals between Windows FILETIME's
// epoch (1601-01-01T00:00:00Z) and the Unix epoch (1970-01-01T00:00:00Z).
const filetimeEpochDiff int64 = 116444736000000000

const (
	usecPerSecond  = 1_000_000
	ticksPerSecond = 10_000_000 // Windows FILETIME 100 ns intervals per second
)

// CanonicalStartMark validates raw and normalizes it into StartMark's canonical
// representation:
//   - Linux:   "linux:<ticks>" (clock ticks since boot)
//   - macOS:   "darwin:<sec>.<usec>" (p_starttime timeval, non-zero)
//   - Windows: "windows:<ticks>" (100 ns FILETIME ticks since 1601, non-zero)
//
// Legacy pre-upgrade osproc.ProcIdentity encodings ("ticks:<ticks>",
// "usec:<total_usec>", "ft:<unix_ns>") are translated strictly into the same
// canonical forms so in-flight upgrades keep verifying live processes without
// relaxing PID-reuse checks. Empty, malformed, negative, overflowed, or
// non-canonically padded strings return ("", false).
func CanonicalStartMark(raw string) (string, bool) {
	prefix, value, ok := strings.Cut(raw, ":")
	if !ok || value == "" {
		return "", false
	}
	switch prefix {
	case "linux", "ticks":
		if _, ok := parseCanonicalUint(value); !ok {
			return "", false
		}
		return "linux:" + value, true
	case "darwin":
		secStr, usecStr, hasDot := strings.Cut(value, ".")
		if !hasDot {
			return "", false
		}
		sec, ok1 := parseCanonicalInt(secStr)
		usec, ok2 := parseCanonicalInt(usecStr)
		if !ok1 || !ok2 || sec < 0 || usec < 0 || usec >= usecPerSecond || (sec == 0 && usec == 0) {
			return "", false
		}
		return "darwin:" + secStr + "." + usecStr, true
	case "usec":
		total, ok := parseCanonicalInt(value)
		if !ok || total <= 0 {
			return "", false
		}
		sec := total / usecPerSecond
		usec := total % usecPerSecond
		return "darwin:" + strconv.FormatInt(sec, 10) + "." + strconv.FormatInt(usec, 10), true
	case "windows":
		ticks, ok := parseCanonicalUint(value)
		if !ok || ticks == 0 {
			return "", false
		}
		return "windows:" + value, true
	case "ft":
		ns, ok := parseCanonicalInt(value)
		if !ok || ns%100 != 0 {
			return "", false
		}
		unix100ns := ns / 100
		if unix100ns <= -filetimeEpochDiff {
			return "", false
		}
		ticks := uint64(unix100ns + filetimeEpochDiff)
		return "windows:" + strconv.FormatUint(ticks, 10), true
	default:
		return "", false
	}
}

// WindowsStartMarkTime converts a Windows start mark ("windows:<ticks>" or legacy
// "ft:<unix_ns>") to its exact UTC wall-clock start time.
func WindowsStartMarkTime(raw string) (time.Time, bool) {
	canonical, ok := CanonicalStartMark(raw)
	if !ok {
		return time.Time{}, false
	}
	value, ok := strings.CutPrefix(canonical, "windows:")
	if !ok {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseUint(value, 10, 64)
	if err != nil || ticks == 0 || ticks > math.MaxInt64 {
		return time.Time{}, false
	}
	unix100ns := int64(ticks) - filetimeEpochDiff
	sec := unix100ns / ticksPerSecond
	rem := unix100ns % ticksPerSecond
	if rem < 0 {
		sec--
		rem += ticksPerSecond
	}
	return time.Unix(sec, rem*100), true
}

func parseCanonicalUint(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || strconv.FormatUint(n, 10) != s {
		return 0, false
	}
	return n, true
}

func parseCanonicalInt(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != s {
		return 0, false
	}
	return n, true
}
