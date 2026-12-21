package formats

import (
	"strconv"
	"strings"
	"time"
)

// CLI 1.0.99 prints local wall times without an offset. The caller supplies
// the CLI process's zone. A missing seconds field matters to the Inbox cursor.
func parseClock(value string, zone *time.Location) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t, false
	}
	const wallMinute = "2006-01-02 15:04"
	for _, layout := range []string{wallMinute + ":05", wallMinute} {
		if t, err := time.ParseInLocation(layout, value, zone); err == nil {
			return t, layout == wallMinute
		}
	}
	return time.Time{}, false
}

// ConversationTime retains the displayed offset and distinguishes seconds
// from milliseconds by magnitude.
func ConversationTime(value string, zone *time.Location) time.Time {
	if n, err := strconv.ParseInt(value, 10, 64); err == nil && n > 0 {
		if n >= 1e12 {
			return time.UnixMilli(n).UTC()
		}
		return time.Unix(n, 0).UTC()
	}
	t, _ := parseClock(value, zone)
	return t
}

// MessageTime returns UTC and minute precision for Inbox reads. Historically
// this path trims whitespace and chooses epoch units by input length.
func MessageTime(value string, zone *time.Location) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if n, err := strconv.ParseInt(value, 10, 64); err == nil && n > 0 {
		if len(value) >= 13 {
			return time.UnixMilli(n).UTC(), false
		}
		return time.Unix(n, 0).UTC(), false
	}
	t, minute := parseClock(value, zone)
	return t.UTC(), minute
}
