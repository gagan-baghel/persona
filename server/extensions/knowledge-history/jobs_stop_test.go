package kbhistory

import (
	"testing"
	"time"
)

func TestJobSnapshotWithoutSTOPReadsLastStopCode(t *testing.T) {
	now := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	at := now.Add(-10 * time.Minute)
	for _, tc := range []struct {
		code     string
		expected bool
		reason   string
	}{
		{"plan_save_failed", false, "driver_self_stop:plan_save_failed"},
		{"asked", true, "intentional_stop"},
	} {
		st := sourceStatus{State: "stopped", LastStop: &statusEvent{At: at, historyReason: historyReason{Code: tc.code}}}
		j := jobSnapshot("", st, false, time.Time{}, now)
		if j.Expected != tc.expected || j.ReasonCode != tc.reason {
			t.Fatalf("%s: expected=%t reason=%q", tc.code, j.Expected, j.ReasonCode)
		}
	}
}

func TestHistoryDisabledSnapshotIsIntentional(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	ht.cfg.Enabled = false
	jobs := ht.driver.JobSnapshots(t.Context())
	if len(jobs) != 1 || !jobs[0].Expected || jobs[0].ReasonCode != "intentional_stop" {
		t.Fatalf("disabled history snapshots: %+v", jobs)
	}
}

func TestJobSnapshotDistinguishesEngineSelfStopFromIntentionalStop(t *testing.T) {
	now := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	stoppedAt := now.Add(-30 * time.Minute)
	st := sourceStatus{State: "stopped"}

	driver := stopRecord{At: stoppedAt, By: "driver", historyReason: historyReason{Code: "engine_halt"}}
	j := jobSnapshot("", st, true, time.Time{}, now, driver)
	if j.Expected || string(j.State) != "paused" || j.ReasonCode != "driver_self_stop:engine_halt" {
		t.Fatalf("driver self-stop: %+v", j)
	}
	if j.Since == nil || !j.Since.Equal(stoppedAt) {
		t.Fatalf("stop time: %+v", j.Since)
	}

	for _, by := range []string{"tool", ""} {
		expected := stopRecord{At: stoppedAt, By: by}
		j := jobSnapshot("", st, true, time.Time{}, now, expected)
		if !j.Expected || j.ReasonCode != "intentional_stop" {
			t.Fatalf("intentional stop by %q: %+v", by, j)
		}
	}
}
