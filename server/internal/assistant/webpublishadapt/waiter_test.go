package webpublishadapt

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaiterConcurrentSettlementAndWithdrawal(t *testing.T) {
	s := newWaiters[string, string]()
	w := s.register("draft", "card")
	start := make(chan struct{})
	var calls sync.WaitGroup
	calls.Go(func() {
		<-start
		s.settle("draft", "", "published")
	})
	calls.Go(func() {
		<-start
		s.settle("", "card", "declined")
	})
	calls.Go(func() {
		<-start
		s.active("draft").resolve("withdrawn")
	})
	close(start)
	first, ok := w.wait(t.Context(), true)
	calls.Wait()
	if !ok || first == "" {
		t.Fatal("no settlement")
	}
	if got, ok := w.wait(t.Context(), false); !ok || got != first {
		t.Fatalf("first settlement %q changed to %q", first, got)
	}
}

func TestWaiterUnregisterPreservesReplacement(t *testing.T) {
	s := newWaiters[string, string]()
	old := s.register("pending", "card")
	current := s.register("pending", "card")
	s.unregister(old)
	if s.active("pending") != current || s.settle("", "card", "applied") != "card" {
		t.Fatal("old cleanup removed a replacement index")
	}
	if got, ok := current.result(); !ok || got != "applied" {
		t.Fatalf("interaction-only receipt = %q, %v", got, ok)
	}
	s.unregister(current)
	if s.active("pending") != nil || s.settle("", "card", "late") != "" {
		t.Fatal("unregistered waiter still reachable")
	}
}

func TestWaiterSettlementGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newWaiters[string, string]()
		w := s.register("draft", "card")
		start := time.Now()
		if _, ok := w.wait(t.Context(), false); ok || time.Since(start) != 0 {
			t.Fatal("dismissed card waited for a receipt")
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(time.Second, cancel)
		if _, ok := w.wait(ctx, true); ok || time.Since(start) != time.Second {
			t.Fatal("context cancellation did not interrupt the grace period")
		}
		start = time.Now()
		if _, ok := w.wait(t.Context(), true); ok || time.Since(start) != settlementWaitGrace {
			t.Fatal("unsettled answer did not time out at the grace period")
		}
		start = time.Now()
		time.AfterFunc(time.Second, func() { s.settle("draft", "", "published") })
		if got, ok := w.wait(t.Context(), true); !ok || got != "published" || time.Since(start) != time.Second {
			t.Fatalf("receipt during grace period = %q, %v", got, ok)
		}
	})
}
