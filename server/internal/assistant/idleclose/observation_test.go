package idleclose

import (
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func idleTestSession(id string, at time.Time) proto.Session {
	return proto.Session{
		SessionID:        id,
		Status:           proto.StatusIdle,
		State:            proto.StateIdle,
		PaneID:           "pane-" + id,
		UpdatedAt:        at,
		StartedByPersona: true,
	}
}

func TestFingerprintOfMapsEveryField(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	updated := connected.Add(time.Minute)
	activityAt := connected.Add(2 * time.Minute)
	s := proto.Session{
		Status:              proto.StatusIdle,
		State:               proto.StateIdle,
		PaneID:              "pane",
		Host:                "host",
		Rev:                 7,
		UpdatedAt:           updated,
		LastText:            "hello",
		Activity:            "thinking",
		ActivityAt:          &activityAt,
		PendingInteractions: 2,
		Queued:              []string{"q1", "q2"},
		Background:          []proto.BackgroundTask{{}, {Daemon: true}},
		Subagents:           []proto.Subagent{{Running: true}, {Running: false}},
		Workflows:           []proto.Workflow{{Running: true}, {Running: false}},
		Loop:                &proto.LoopInfo{},
		Ports:               []proto.Port{{}, {}},
		Starting:            true,
		WokeByTask:          true,
	}

	got := FingerprintOf(connected, s)
	want := liveFingerprint{
		connNano:  connected.UTC().UnixNano(),
		status:    proto.StatusIdle,
		state:     proto.StateIdle,
		pane:      "pane",
		host:      "host",
		rev:       7,
		updatedAt: updated.UnixNano(),
		lastText:  "hello",
		activity:  "thinking",
		actAt:     activityAt.UnixNano(),
		pendingIx: 2,
		queuedLen: 2,
		bgLen:     1, // only the non-daemon task blocks
		subRun:    1,
		wfRun:     1,
		hasLoop:   true,
		portsLen:  2,
		starting:  true,
		woke:      true,
	}
	if got != want {
		t.Fatalf("FingerprintOf mismatch:\n got %+v\nwant %+v", got, want)
	}
}

func TestObservationVerifyMeasuresElapsed(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t0 := connected.Add(time.Minute)
	s := idleTestSession("s1", t0)

	b := &ObservationBook{}
	b.Observe("m", []proto.Session{s}, connected, t0)

	elapsed, fromConnect, verified := b.Verify("m", s, connected, t0.Add(30*time.Minute))
	if !verified {
		t.Fatal("identical fingerprint on a stable window should verify")
	}
	if elapsed != 30*time.Minute {
		t.Fatalf("elapsed = %v, want 30m", elapsed)
	}
	if !fromConnect {
		t.Fatal("first sighting on a new connection is from-connect")
	}
}

func TestObservationVerifyZeroConnectionFailsClosed(t *testing.T) {
	b := &ObservationBook{}
	s := idleTestSession("s1", time.Now())
	elapsed, fromConnect, verified := b.Verify("m", s, time.Time{}, time.Now())
	if verified || !fromConnect || elapsed != 0 {
		t.Fatalf("zero connection => (%v,%v,%v), want (0,true,false)", elapsed, fromConnect, verified)
	}
}

func TestObservationDisconnectDropsAndRearms(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t0 := connected
	s := idleTestSession("s1", t0)
	b := &ObservationBook{}
	b.Observe("m", []proto.Session{s}, connected, t0)

	// Disconnect: zero connected time clears the machine book.
	b.Observe("m", nil, time.Time{}, t0)

	reconnected := connected.Add(time.Hour)
	_, fromConnect, verified := b.Verify("m", s, reconnected, t0.Add(time.Hour))
	if verified {
		t.Fatal("after disconnect the session must fail closed until re-observed")
	}
	if !fromConnect {
		t.Fatal("reconnect must mark the window from-connect")
	}
}

func TestObservationFingerprintChangeRearms(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t0 := connected
	s := idleTestSession("s1", t0)
	b := &ObservationBook{}
	b.Observe("m", []proto.Session{s}, connected, t0)

	// The session's revision/updated time changes (still idle and safe).
	changed := s
	changed.Rev = 9
	changed.UpdatedAt = t0.Add(time.Minute)
	elapsed, fromConnect, verified := b.Verify("m", changed, connected, t0.Add(2*time.Minute))
	if verified || elapsed != 0 {
		t.Fatalf("changed fingerprint => verified=%v elapsed=%v, want false/0", verified, elapsed)
	}
	// A failed verification always reports the connect-grace marker fail-closed;
	// the stored marker distinguishes a same-connection change on the next hit.
	if !fromConnect {
		t.Fatal("failed verification must report fromConnect=true fail-closed")
	}

	// The rearmed window now verifies against the new fingerprint: the first hit
	// is at +2m (the rearm clock), so +3m yields one minute and the stored
	// same-connection marker is false.
	elapsed, fromConnect, verified = b.Verify("m", changed, connected, t0.Add(3*time.Minute))
	if !verified || elapsed != time.Minute {
		t.Fatalf("rearmed window => verified=%v elapsed=%v, want true/1m", verified, elapsed)
	}
	if fromConnect {
		t.Fatal("a same-connection fingerprint change must not carry the connect marker on the stable hit")
	}
}

func TestObservationNewSessionOnSameConnectionFromConnect(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t0 := connected
	b := &ObservationBook{}
	b.Observe("m", []proto.Session{idleTestSession("s1", t0)}, connected, t0)

	// Second push on the same connection adds s2; it is new on this connection.
	t1 := t0.Add(time.Minute)
	b.Observe("m", []proto.Session{idleTestSession("s1", t0), idleTestSession("s2", t1)}, connected, t1)

	_, fromConnectS2, ok := b.Verify("m", idleTestSession("s2", t1), connected, t1)
	if !ok || !fromConnectS2 {
		t.Fatalf("new same-conn session => ok=%v fromConnect=%v, want true/true", ok, fromConnectS2)
	}

	// s1 keeps its original from-connect marker and accumulated window.
	_, fromConnectS1, ok := b.Verify("m", idleTestSession("s1", t0), connected, t1)
	if !ok || !fromConnectS1 {
		t.Fatalf("existing s1 => ok=%v fromConnect=%v, want true/true", ok, fromConnectS1)
	}
}

func TestObservationResetMarksActive(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t0 := connected
	s := idleTestSession("s1", t0)
	b := &ObservationBook{}
	b.Observe("m", []proto.Session{s}, connected, t0)

	// Hook activity between pushes resets the window to the new clock.
	b.Reset("m", "s1", t0.Add(5*time.Minute))
	_, _, verified := b.Verify("m", s, connected, t0.Add(6*time.Minute))
	if verified {
		t.Fatal("Reset must arm an inactive window that fails the first verify")
	}

	// The first verify after Reset fails closed and re-arms the window at its
	// own clock (+6m); the next verify at +8m therefore measures two minutes.
	elapsed, _, verified := b.Verify("m", s, connected, t0.Add(8*time.Minute))
	if !verified || elapsed != 2*time.Minute {
		t.Fatalf("post-reset window => verified=%v elapsed=%v, want true/2m", verified, elapsed)
	}

	// Unknown / empty ids are no-ops and must not panic.
	b.Reset("m", "missing", t0)
	b.Reset("m", "", t0)
}

func TestObservationBusySessionNotIdle(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := idleTestSession("s1", connected)
	s.Status = proto.StatusWorking

	b := &ObservationBook{}
	b.Observe("m", []proto.Session{s}, connected, connected)
	_, _, verified := b.Verify("m", s, connected, connected.Add(time.Hour))
	if verified {
		t.Fatal("a busy session must not accumulate an idle window")
	}
}

func TestObservationBareOfflineSkipped(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := proto.Session{SessionID: "off", Status: proto.StatusOffline}
	b := &ObservationBook{}
	b.Observe("m", []proto.Session{s}, connected, connected)
	_, _, verified := b.Verify("m", s, connected, connected.Add(time.Hour))
	if verified {
		t.Fatal("a bare offline session is not observed and must fail closed")
	}
}

func TestObservationVerifyClampsNegativeElapsed(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := idleTestSession("s1", connected)
	b := &ObservationBook{}
	b.Observe("m", []proto.Session{s}, connected, connected.Add(time.Hour))
	// Clock went backwards; elapsed must clamp to zero rather than go negative.
	elapsed, _, ok := b.Verify("m", s, connected, connected.Add(time.Minute))
	if !ok || elapsed != 0 {
		t.Fatalf("negative clock skew => ok=%v elapsed=%v, want true/0", ok, elapsed)
	}
}

func TestObservationConcurrent(t *testing.T) {
	connected := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	b := &ObservationBook{}
	var wg sync.WaitGroup
	for g := 0; g < 12; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			machine := "m" + string(rune('a'+g%3))
			for i := 0; i < 100; i++ {
				now := connected.Add(time.Duration(i) * time.Second)
				s := idleTestSession("s1", now)
				b.Observe(machine, []proto.Session{s}, connected, now)
				b.Reset(machine, "s1", now)
				_, _, _ = b.Verify(machine, s, connected, now)
			}
		}(g)
	}
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				b.ResetAll()
			}
		}()
	}
	wg.Wait()
}
