package modeladapt

import (
	"testing"
	"time"

	w "github.com/nwverse/persona/server/internal/bgjobwire"
)

func TestUnavailableAfterRunningStartsAtFirstUnavailableAndStallsAfterStep(t *testing.T) {
	base := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	freshCursor := base.Add(-time.Minute)
	j := w.Job{UpdatedAt: base, ObservedState: w.StateRunning, AlertState: "healthy",
		CursorChangedAt: &freshCursor, LastProgressAt: &freshCursor,
		StepTimeoutSec: 900, MaxRestSec: 86400, PollIntervalSec: 60}
	s := w.JobSnapshot{State: w.StateUnavailable, ReasonCode: "extension_unavailable"}

	first := Observe(j, s)
	if first.AlertState != "healthy" || first.StoppedAt == nil || !first.StoppedAt.Equal(base) || first.IncidentOpenedAt != nil {
		t.Fatalf("first unavailable must arm without an incident: %+v", first)
	}

	after := base.Add(16 * time.Minute)
	first.UpdatedAt = after
	got := Observe(first, s)
	if got.AlertState != "stalled" || got.ReasonCode != "extension_unavailable" {
		t.Fatalf("alert=%q reason=%q", got.AlertState, got.ReasonCode)
	}
	if got.IncidentOpenedAt == nil || !got.IncidentOpenedAt.Equal(after) {
		t.Fatalf("incident start must be the real opening time, got %v want %v", got.IncidentOpenedAt, after)
	}
	if got.StoppedAt == nil || !got.StoppedAt.Equal(base) {
		t.Fatalf("stopped interval must remain the first unavailable time: %v", got.StoppedAt)
	}

	got.UpdatedAt = after.Add(time.Minute)
	again := Observe(got, s)
	if again.AlertState != "stalled" || again.IncidentOpenedAt == nil || !again.IncidentOpenedAt.Equal(after) {
		t.Fatalf("incident did not latch: %+v", again)
	}
}

func TestUnavailableDoesNotArmForRestingOrStartupGrace(t *testing.T) {
	base := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	old := base.Add(-24 * time.Hour)
	j := w.Job{UpdatedAt: base, ObservedState: w.StateResting, AlertState: "healthy",
		CursorChangedAt: &old, StepTimeoutSec: 900, MaxRestSec: 86400, PollIntervalSec: 60}
	resting := Observe(j, w.JobSnapshot{State: w.StateUnavailable, ReasonCode: "extension_unavailable"})
	if resting.AlertState != "healthy" || resting.StoppedAt != nil {
		t.Fatalf("resting line armed an outage: %+v", resting)
	}

	running := j
	running.ObservedState = w.StateRunning
	running.StoppedAt = nil
	armed := ObserveStartup(running, w.JobSnapshot{State: w.StateUnavailable, ReasonCode: "extension_unavailable"})
	if armed.StoppedAt == nil {
		t.Fatal("grace must preserve the first-unavailable timestamp for later")
	}
	armed.UpdatedAt = base.Add(16 * time.Minute)
	held := ObserveStartup(armed, w.JobSnapshot{State: w.StateUnavailable, ReasonCode: "extension_unavailable"})
	if held.AlertState != "healthy" {
		t.Fatalf("startup grace opened an incident: %+v", held)
	}
	opened := Observe(held, w.JobSnapshot{State: w.StateUnavailable, ReasonCode: "extension_unavailable"})
	if opened.AlertState != "stalled" {
		t.Fatalf("grace over, want stalled: %+v", opened)
	}
}

func TestUnexpectedStopAndFailureRecordStoppedAt(t *testing.T) {
	now := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	stoppedSince := now.Add(-10 * time.Minute)
	base := w.Job{UpdatedAt: now, ObservedState: w.StateRunning, AlertState: "healthy",
		StepTimeoutSec: 900, MaxRestSec: 86400, PollIntervalSec: 60}

	paused := Observe(base, w.JobSnapshot{State: w.StatePaused, ReasonCode: "driver_self_stop", Since: &stoppedSince})
	if paused.StoppedAt == nil || !paused.StoppedAt.Equal(stoppedSince) {
		t.Fatalf("unexpected pause must persist its stop time: %+v", paused)
	}

	failed := Observe(base, w.JobSnapshot{State: w.StateFailed, ReasonCode: "error"})
	if failed.StoppedAt == nil || !failed.StoppedAt.Equal(now) {
		t.Fatalf("failure without a provider timestamp must use the observation time: %+v", failed)
	}

	running := Observe(failed, w.JobSnapshot{State: w.StateRunning, ReasonCode: "running"})
	if running.StoppedAt != nil {
		t.Fatalf("running recovery must clear stopped_at: %+v", running)
	}
}

func TestExpectedStopStaysHealthy(t *testing.T) {
	now := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	changed := now.Add(-time.Minute)
	j := w.Job{UpdatedAt: now, ObservedState: w.StateRunning, AlertState: "healthy",
		CursorChangedAt: &changed, StepTimeoutSec: 900, MaxRestSec: 86400, PollIntervalSec: 60}
	got := Observe(j, w.JobSnapshot{State: w.StatePaused, Expected: true, ReasonCode: "intentional_stop"})
	if got.AlertState != "healthy" || got.ReasonCode != "intentional_stop" || got.IncidentOpenedAt != nil || got.StoppedAt != nil {
		t.Fatalf("expected stop raised an incident: %+v", got)
	}
}

func TestRunningStalledToUnavailableKeepsTheSameEpisode(t *testing.T) {
	now := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	opened := now.Add(-10 * time.Minute)
	staleStop := now.Add(-24 * time.Hour)
	j := w.Job{UpdatedAt: now, ObservedState: w.StateRunning, AlertState: "stalled", ReasonCode: "stalled",
		IncidentSeq: 3, IncidentOpenedAt: &opened, StoppedAt: &staleStop,
		CursorChangedAt: &opened, StepTimeoutSec: 900, MaxRestSec: 86400, PollIntervalSec: 60}
	got := Observe(j, w.JobSnapshot{State: w.StateUnavailable, ReasonCode: "extension_unavailable"})
	if got.AlertState != "stalled" || got.IncidentSeq != 3 || got.IncidentOpenedAt == nil || !got.IncidentOpenedAt.Equal(opened) {
		t.Fatalf("stalled episode was reset: %+v", got)
	}
	if got.StoppedAt == nil || !got.StoppedAt.Equal(now) {
		t.Fatalf("running→unavailable must reset stale stopped_at to now: %v", got.StoppedAt)
	}
}
