package settings

import (
	"strings"
	"time"
)

type QuietWindow struct{ start, end int }

func ParseQuietHours(raw string) (QuietWindow, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) != 11 || raw[5] != '-' {
		return QuietWindow{}, false
	}
	start, startErr := time.Parse("15:04", raw[:5])
	end, endErr := time.Parse("15:04", raw[6:])
	if startErr != nil || endErr != nil || start.Equal(end) {
		return QuietWindow{}, false
	}
	return QuietWindow{start.Hour()*60 + start.Minute(), end.Hour()*60 + end.Minute()}, true
}

func (window QuietWindow) Minutes() (int, int) { return window.start, window.end }

func (window QuietWindow) Contains(at time.Time) bool {
	start, end := window.Minutes()
	minute := at.Hour()*60 + at.Minute()
	if start <= end {
		return minute >= start && minute < end
	}
	return minute >= start || minute < end
}
