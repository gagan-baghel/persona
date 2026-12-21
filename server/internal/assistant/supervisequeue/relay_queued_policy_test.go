package supervisequeue

import (
	"context"
	"testing"
	"time"
)

func TestQueuedReceiptCompletesSupervision(t *testing.T) {
	for _, tc := range []struct {
		name                                        string
		supervision, queued, durable, inDoubt, want bool
	}{
		{"durable queue", true, true, true, false, true},
		{"legacy or memory queue", true, true, false, false, false},
		{"durability without queued", true, false, true, false, false},
		{"ordinary send", true, false, false, false, false},
		{"in doubt", true, true, true, true, false},
		{"standalone permission", false, true, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := QueuedReceiptCompletesSupervision(tc.supervision, tc.queued, tc.durable, tc.inDoubt); got != tc.want {
				t.Fatalf("settled = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPrepareRetryAttemptAndTranscriptCutoff(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(10*time.Minute + 30*time.Second)

	var triedAt, doubtedAt time.Time
	if PrepareRetryAttempt(&triedAt, &doubtedAt, t0) {
		t.Fatal("first attempt reported retry")
	}
	if !triedAt.Equal(t0) || !doubtedAt.IsZero() {
		t.Fatalf("after first attempt: triedAt=%v doubtedAt=%v", triedAt, doubtedAt)
	}
	if got := TranscriptCutoffSince(triedAt, doubtedAt); !got.Equal(t0) {
		t.Fatalf("cutoff after first attempt = %v, want %v", got, t0)
	}

	// Retry refreshes TriedAt to t1 (giving a fresh queued-wait clock) while preserving t0 in DoubtedAt for transcript scans.
	if !PrepareRetryAttempt(&triedAt, &doubtedAt, t1) {
		t.Fatal("second attempt did not report retry")
	}
	if !triedAt.Equal(t1) || !doubtedAt.Equal(t0) {
		t.Fatalf("after retry: triedAt=%v doubtedAt=%v, want %v and %v", triedAt, doubtedAt, t1, t0)
	}
	if got := TranscriptCutoffSince(triedAt, doubtedAt); !got.Equal(t0) {
		t.Fatalf("cutoff after retry = %v, want earliest %v", got, t0)
	}
	if since := DeliveryQueuedSince(triedAt, doubtedAt, t0, t0); !since.Equal(t1) {
		t.Fatalf("DeliveryQueuedSince after retry = %v, want fresh %v", since, t1)
	}
	if DeliveryQueuedExpired(DeliveryQueuedSince(triedAt, doubtedAt, t0, t0), t1.Add(time.Minute), 10*time.Minute) {
		t.Fatal("fresh retry attempt expired immediately against stale first-try timestamp")
	}
}

func TestAdvanceRelayLookQueuedWaitAndRelease(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	queued := true
	looks := 0
	var lookAfter time.Time

	wait, elapsed, released := AdvanceRelayLook(&queued, &looks, &lookAfter, t0, t0, t0, t0, t0.Add(2*time.Minute), 10*time.Second, 10*time.Minute, 3)
	if released || !queued || looks != 0 || wait != 30*time.Second || elapsed != 0 {
		t.Fatalf("within window: queued=%v looks=%d wait=%v elapsed=%v released=%v", queued, looks, wait, elapsed, released)
	}

	wait, elapsed, released = AdvanceRelayLook(&queued, &looks, &lookAfter, t0, t0, t0, t0, t0.Add(10*time.Minute+5*time.Second), 10*time.Second, 10*time.Minute, 3)
	if !released || queued || looks != 1 || wait != 10*time.Second || elapsed != 10*time.Minute+5*time.Second {
		t.Fatalf("past window: queued=%v looks=%d wait=%v elapsed=%v released=%v", queued, looks, wait, elapsed, released)
	}
}

func TestCheckTranscriptStopsAtConfirmationOrCancellation(t *testing.T) {
	calls := 0
	check := func() (bool, error) {
		calls++
		return calls == 2, nil
	}
	if ok, err := CheckTranscript(t.Context(), nil, check); ok || err != nil || calls != 1 {
		t.Fatalf("queued checks: ok=%v err=%v calls=%d", ok, err, calls)
	}
	calls = 0
	if ok, err := CheckTranscript(t.Context(), []time.Duration{0, 0}, check); !ok || err != nil || calls != 2 {
		t.Fatalf("ordinary checks: ok=%v err=%v calls=%d", ok, err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls = 0
	if ok, err := CheckTranscript(ctx, []time.Duration{time.Hour}, check); ok || err != context.Canceled || calls != 1 {
		t.Fatalf("canceled checks: ok=%v err=%v calls=%d", ok, err, calls)
	}
}
