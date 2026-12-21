package storage

import (
	"errors"
	"testing"
	"time"
)

func TestQueueHostDispatchClaimSettleAndExpiryFreeze(t *testing.T) {
	state, scope := NewState(), testScope()
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	early, _, err := call(t, &state, scope, "storage.queue.enqueue", Enqueue{
		RequestID: NewRequestID(t0), Key: "queue/jobs", Dedup: "early", Data: encoded("e"), NotBefore: t0.Add(10 * time.Second).UnixMilli(),
	}, t0)
	if err != nil {
		t.Fatal(err)
	}
	earlyID := early.(map[string]string)["id"]

	late, _, err := call(t, &state, scope, "storage.queue.enqueue", Enqueue{
		RequestID: NewRequestID(t0), Key: "queue/jobs", Dedup: "late", Data: encoded("l"), NotBefore: t0.Add(20 * time.Second).UnixMilli(),
	}, t0)
	if err != nil {
		t.Fatal(err)
	}
	lateID := late.(map[string]string)["id"]

	nextDue, ok, err := NextPendingDue(&state, "queue/jobs")
	if err != nil || !ok || !nextDue.Equal(t0.Add(10*time.Second)) {
		t.Fatalf("NextPendingDue() = (%v, %v, %v), want %v", nextDue, ok, err, t0.Add(10*time.Second))
	}

	// Not due at t0.
	if _, claimed, changed, err := ClaimDuePending(&state, "queue/jobs", "host-1", 30, t0); err != nil || claimed || changed {
		t.Fatalf("pre-due ClaimDuePending() = (claimed=%v, changed=%v, err=%v), want none", claimed, changed, err)
	}

	// Due at t0+10s -> claims earlyID.
	t1 := t0.Add(10 * time.Second)
	got, claimed, changed, err := ClaimDuePending(&state, "queue/jobs", "host-1", 30, t1)
	if err != nil || !claimed || !changed || got.ID != earlyID || got.State != "leased" || got.Attempts != 1 {
		t.Fatalf("ClaimDuePending(t1) = (%+v, %v, %v, %v), want leased %s", got, claimed, changed, err, earlyID)
	}

	// Releasing unstarted lease returns it to pending with attempts restored.
	if changed, err := ReleaseUnstartedLease(&state, "queue/jobs", got.ID, got.Lease, "host-1", t1.Add(time.Second)); err != nil || !changed {
		t.Fatalf("ReleaseUnstartedLease() = (%v, %v), want (true, nil)", changed, err)
	}
	if job := state.Queues["queue/jobs"][earlyID]; job.State != "pending" || job.Attempts != 0 || job.Lease != "" {
		t.Fatalf("after ReleaseUnstartedLease job = %+v, want pending attempts=0", job)
	}

	// Re-claim and ack completes earlyID.
	got, claimed, _, err = ClaimDuePending(&state, "queue/jobs", "host-1", 10, t1.Add(time.Second))
	if err != nil || !claimed || got.ID != earlyID {
		t.Fatalf("re-ClaimDuePending() = (%+v, %v, %v)", got, claimed, err)
	}
	if changed, err := AckDispatched(&state, "queue/jobs", got.ID, got.Lease, "host-1", t1.Add(2*time.Second)); err != nil || !changed {
		t.Fatalf("AckDispatched() = (%v, %v), want (true, nil)", changed, err)
	}
	if job := state.Queues["queue/jobs"][earlyID]; job.State != "completed" || job.Lease != "" || job.Run != "" {
		t.Fatalf("after AckDispatched job = %+v, want completed", job)
	}

	// Claim lateID and let its lease expire -> FreezeExpiredLeases & ClaimDuePending turn it unknown, never pending.
	t2 := t0.Add(20 * time.Second)
	gotLate, claimed, _, err := ClaimDuePending(&state, "queue/jobs", "host-1", 5, t2)
	if err != nil || !claimed || gotLate.ID != lateID {
		t.Fatalf("ClaimDuePending(late) = (%+v, %v, %v)", gotLate, claimed, err)
	}
	if changed, err := AckDispatched(&state, "queue/jobs", gotLate.ID, gotLate.Lease, "host-1", t2.Add(6*time.Second)); !errors.Is(err, ErrStale) || !changed {
		t.Fatalf("expired AckDispatched() = (%v, %v), want (true, ErrStale)", changed, err)
	}
	if job := state.Queues["queue/jobs"][lateID]; job.State != "unknown" {
		t.Fatalf("expired late job state = %q, want unknown", job.State)
	}
	if _, hasPending, err := NextPendingDue(&state, "queue/jobs"); err != nil || hasPending {
		t.Fatalf("NextPendingDue(after unknown) = (%v, %v), want (false, nil)", hasPending, err)
	}
	if _, claimed, changed, err := ClaimDuePending(&state, "queue/jobs", "host-2", 30, t2.Add(time.Hour)); err != nil || claimed || changed {
		t.Fatalf("ClaimDuePending(unknown) = (claimed=%v, changed=%v, err=%v), want none", claimed, changed, err)
	}
}
