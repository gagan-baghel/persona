package hub

import (
	"io"
	"log"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/errreport"
)

// The count covers the hour under way and the 23 before it; an hour's slot used again a day later starts at zero.
func TestErrorCountByTheHour(t *testing.T) {
	var c errorCount
	now := time.Date(2026, 11, 30, 8, 15, 0, 0, time.UTC)
	key := errorBucketKey{category: errorOther}
	c.add(now.Add(-25*time.Hour), key)                // 07:15 the day before: out
	c.add(now.Add(-23*time.Hour-10*time.Minute), key) // 09:05 the day before: the first hour in
	c.add(now.Add(-time.Minute), key)
	c.add(now, key)
	if n := c.last(now); n != 3 {
		t.Fatalf("now: %d", n)
	}
	if n := c.last(now.Add(time.Hour)); n != 2 {
		t.Fatalf("an hour later: %d", n)
	}
	c.add(now.Add(24*time.Hour), key) // the same slot as now's, a day later
	if n := c.last(now.Add(24 * time.Hour)); n != 1 {
		t.Fatalf("a day later: %d", n)
	}
	if n := c.last(now.Add(48 * time.Hour)); n != 0 {
		t.Fatalf("two days later: %d", n)
	}
}

// GET /api/v1/hub/update tells when the process started and how many errors its log had (error lines and recovered
// panics), whether or not an extension takes error reports, and nothing of what they said.
func TestHubUpdateTellsTheProcess(t *testing.T) {
	h := newTestHub(t)
	h.upd.loaded = true
	h.logger = log.New(io.Discard, "", log.LstdFlags)
	h.teeErrors()
	h.logf("relay: dial failed: connection refused")
	h.logf("all good")
	h.logf("%s handler GET /api/v1/x: boom\nstack error", errreport.Reported)
	v, raw := getUpdate(t, h.upd)
	if !v.Process.StartedAt.Equal(processStart) || v.Process.Errors != 2 || v.Process.ErrorsHours != hubErrorHours {
		t.Fatalf("process = %+v", v.Process)
	}
	p, ok := raw["process"].(map[string]any)
	if !ok || len(p) != 3 || p["errors"] != float64(2) || p["errors_hours"] != float64(24) || p["started_at"] == "" {
		t.Fatalf("process = %v", raw["process"])
	}
}
