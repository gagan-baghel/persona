package extension

import (
	"context"
	"testing"
	"time"
)

func TestRefreshLeaseReadinessDoesNotWaitForARunningRefresh(t *testing.T) {
	var reg Registry
	reg.readiness.refreshes = make(chan struct{})

	done := make(chan error, 1)
	go func() {
		done <- reg.RefreshLeaseReadiness(context.Background())
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RefreshLeaseReadiness: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the background refresh waited for another refresh to finish")
	}
}
