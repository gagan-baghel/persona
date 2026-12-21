package relaypriority

import (
	"context"
	"testing"
	"time"
)

func TestIdleBackoffProgressionAndWake(t *testing.T) {
	b := NewIdleBackoff(time.Second, 10*time.Second)
	want := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 10 * time.Second, 10 * time.Second}
	for i, w := range want {
		if got := b.Next(false); got != w {
			t.Fatalf("idle step %d: got %v, want %v", i, got, w)
		}
	}
	if got := b.Next(true); got != time.Second {
		t.Fatalf("active reset: got %v, want 1s", got)
	}
	if got := b.Next(false); got != 2*time.Second {
		t.Fatalf("idle after active: got %v, want 2s", got)
	}
	if got := b.Reset(); got != time.Second {
		t.Fatalf("Reset: got %v, want 1s", got)
	}

	b = NewIdleBackoff(time.Hour, time.Hour)
	wake := make(chan struct{}, 1)
	wake <- struct{}{}
	if !b.Wait(t.Context(), wake) {
		t.Fatal("Wait returned false on wake signal")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if b.Wait(ctx, nil) {
		t.Fatal("Wait returned true on cancelled context")
	}
}
