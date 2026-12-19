package meetingsessionapp

import (
	"context"
	"errors"
	"testing"
	"time"
)

// stallStore blocks the first Setting call until its context is done, mimicking a settings query that hangs.
type stallStore struct {
	gotCtx context.Context
	err    error
}

func (s *stallStore) Setting(ctx context.Context, _ string, _ any) (bool, error) {
	s.gotCtx = ctx
	<-ctx.Done()
	s.err = ctx.Err()
	return false, s.err
}

func (s *stallStore) PutSetting(context.Context, string, any) error { return nil }

// TestJustMeStalledFirstReadTimesOutConservatively proves the five-second bound (shortened here for speed) actually
// interrupts a stalled first read while the mutex is held and that JustMeNow then answers conservatively true.
func TestJustMeStalledFirstReadTimesOutConservatively(t *testing.T) {
	store := &stallStore{}
	s := NewService(store)
	s.loadTimeout = 25 * time.Millisecond

	start := time.Now()
	got := s.JustMeNow("m", "s")
	elapsed := time.Since(start)

	if !got {
		t.Fatal("a timed-out Just-me read must answer conservatively true")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("stalled first read blocked for %v; want it bounded by the load timeout", elapsed)
	}
	if elapsed < 15*time.Millisecond {
		t.Fatalf("read returned after %v, before the timeout fired", elapsed)
	}
	if store.gotCtx == nil {
		t.Fatal("the store never received the read context")
	}
	if _, ok := store.gotCtx.Deadline(); !ok {
		t.Fatal("the context handed to the store carries no deadline")
	}
	if !errors.Is(store.err, context.DeadlineExceeded) {
		t.Fatalf("store error = %v; want context.DeadlineExceeded", store.err)
	}
}
