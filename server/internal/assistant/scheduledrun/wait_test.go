package scheduledrun

import (
	"context"
	"testing"
	"time"
)

func TestWaitForDeadline(t *testing.T) {
	if !WaitForDeadline(context.Background(), time.Now().Add(-time.Second)) {
		t.Fatal("an overdue deadline did not fire")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if WaitForDeadline(ctx, time.Now().Add(time.Hour)) {
		t.Fatal("cancellation did not release the deadline wait")
	}
}
