package settings

import (
	"testing"
	"time"
)

func TestQuietWindow(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 26, 22, 0, 0, 0, zone)
	window, ok := ParseQuietHours("22:00-08:00")
	end := start.Add(10 * time.Hour)
	if !ok || window.Contains(start.Add(-time.Nanosecond)) || !window.Contains(start) || !window.Contains(end.Add(-time.Nanosecond)) || window.Contains(end) {
		t.Fatal("overnight quiet hours must include their start and exclude their end")
	}
	for _, raw := range []string{"", "12:00-12:00", "24:00-08:00", "12:60-14:00", "8:00-14:00"} {
		if window, ok := ParseQuietHours(raw); ok || window.Contains(start) {
			t.Errorf("invalid quiet window accepted: %q", raw)
		}
	}
}
