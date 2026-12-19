package db

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
)

func TestNotifyOccurrenceAcrossHubUpgrade(test *testing.T) {
	database := open(test)
	other := connectTestDB(test)
	ctx := test.Context()
	for _, legacyFirst := range []bool{true, false} {
		installation := "fresh"
		if legacyFirst {
			installation = "upgraded"
		}
		const key = "ready:2026-W49"
		legacyID := extwire.NotifyHandOverID(installation, key)
		legacy := func() (bool, error) { return database.HandOverFirst(ctx, "manager", legacyID, 2*time.Hour) }
		modern := func() (bool, error) { return other.AcceptNotifyOccurrence(ctx, "manager", installation, key) }
		first, retry := modern, legacy
		if legacyFirst {
			first, retry = legacy, modern
		}
		if ok, err := first(); !ok || err != nil {
			test.Fatalf("first acceptance: %v, %v", ok, err)
		}
		if ok, err := retry(); ok || err != nil {
			test.Fatalf("duplicate across transports (legacy first: %v): %v, %v", legacyFirst, ok, err)
		}
		if err := database.HandOverForget(ctx, "manager", legacyID); err != nil {
			test.Fatal(err)
		}
		if ok, err := modern(); ok || err != nil {
			test.Fatalf("lost durable receipt: %v, %v", ok, err)
		}
	}
}

func TestConcurrentNotifyOccurrenceAcceptance(t *testing.T) {
	database := open(t)
	other := connectTestDB(t)
	var group sync.WaitGroup
	var accepted atomic.Int32
	start := make(chan struct{})
	for _, pool := range []*DB{database, other} {
		for range 4 {
			group.Go(func() {
				<-start
				won, err := pool.AcceptNotifyOccurrence(t.Context(), "manager", "installation", "ready:2026-W53")
				if err != nil {
					t.Error(err)
				}
				if won {
					accepted.Add(1)
				}
			})
		}
	}
	close(start)
	group.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted one occurrence %d times", accepted.Load())
	}
	for _, scope := range [][2]string{{"another", "installation"}, {"manager", "reinstalled"}} {
		if won, err := database.AcceptNotifyOccurrence(t.Context(), scope[0], scope[1], "ready:2026-W53"); err != nil || !won {
			t.Fatalf("unrelated occurrence suppressed for %v: %v", scope, err)
		}
	}
}
