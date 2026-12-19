package schedule

import (
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/nodegraph"
)

func TestDelayedWaitSignalStoreLifecycleAndFencing(t *testing.T) {
	start := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	clk := clocktest.NewFake(start)
	k := nodegraph.NewMemGraphWithClock(clk)
	store := NewDelayedWaitSignalStore(k, "manager-a")
	ctx := t.Context()

	wait := DelayedWait{
		ID:      "receipt-1",
		Kind:    DelayedReceiptRecheck,
		At:      start.Add(30 * time.Second),
		Receipt: ReceiptRecheckFor("mac-1", "sess-1"),
	}
	sigID, err := store.Enqueue(ctx, wait)
	if err != nil || sigID == "" {
		t.Fatalf("Enqueue first: id=%q err=%v", sigID, err)
	}
	// Idempotent duplicate enqueue replays the same SignalID without creating a second signal.
	sigIDAgain, err := store.Enqueue(ctx, wait)
	if err != nil || sigIDAgain != sigID {
		t.Fatalf("Enqueue duplicate: id=%q want=%q err=%v", sigIDAgain, sigID, err)
	}

	// Not due yet.
	if got, err := store.ClaimDue(ctx, 10, time.Minute); err != nil || len(got) != 0 {
		t.Fatalf("ClaimDue before deadline: got=%d err=%v", len(got), err)
	}

	// Advance clock to deadline and claim.
	clk.Advance(30 * time.Second)
	claimed, err := store.ClaimDue(ctx, 10, time.Minute)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimDue at deadline: got=%d err=%v", len(claimed), err)
	}
	if claimed[0].Wait().ID != "receipt-1" || claimed[0].Wait().Receipt.SessionID != "sess-1" {
		t.Fatalf("unexpected claimed wait: %+v", claimed[0].Wait())
	}

	// Lease expires -> another worker claims with a newer generation -> old worker is fenced.
	clk.Advance(2 * time.Minute)
	storeB := NewDelayedWaitSignalStore(k, "manager-b")
	reclaimed, err := storeB.ClaimDue(ctx, 10, time.Minute)
	if err != nil || len(reclaimed) != 1 {
		t.Fatalf("ClaimDue after lease expiry: got=%d err=%v", len(reclaimed), err)
	}
	if err := store.Ack(ctx, claimed[0].Claim()); !errors.Is(err, nodegraph.ErrInvalidClaim) {
		t.Fatalf("expected ErrInvalidClaim for stale claim, got %v", err)
	}

	// New owner retries with backoff, then completes.
	if err := storeB.RetryAfter(ctx, reclaimed[0].Claim(), 45*time.Second, "temporary busy"); err != nil {
		t.Fatalf("RetryAfter: %v", err)
	}
	clk.Advance(45 * time.Second)
	final, err := storeB.ClaimDue(ctx, 10, time.Minute)
	if err != nil || len(final) != 1 {
		t.Fatalf("ClaimDue after retry: got=%d err=%v", len(final), err)
	}
	if err := storeB.Ack(ctx, final[0].Claim()); err != nil {
		t.Fatalf("Ack final: %v", err)
	}
}
