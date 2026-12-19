package inboxsend

import (
	"sync"
	"testing"
	"time"
)

func TestLeaseAcquireReleaseSerializes(t *testing.T) {
	l := NewLease(nil)
	l.Acquire()
	done := make(chan struct{})
	entered := make(chan struct{})
	go func() {
		close(entered)
		l.Acquire()
		l.Release()
		close(done)
	}()
	<-entered
	select {
	case <-done:
		t.Fatal("second Acquire proceeded while the lease was held")
	case <-time.After(20 * time.Millisecond):
	}
	l.Release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("queued Acquire did not proceed after Release")
	}
}

func TestLeaseBeforeLockHook(t *testing.T) {
	called := make(chan struct{}, 1)
	l := NewLease(func() { called <- struct{}{} })
	l.Acquire()
	defer l.Release()
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("beforeLock hook not invoked")
	}
}

func TestLeaseRepeatAndLedgerState(t *testing.T) {
	l := NewLease(nil)
	l.SetClientID("cid")
	l.SetKeptOpen(true)
	l.SetUnsaved(true)
	if !l.Repeated("cid", false, true) {
		t.Fatal("same client kept-open and open must repeat")
	}
	if l.Repeated("other", true, false) {
		t.Fatal("different client must not repeat")
	}
	if !l.Unsaved() || !l.KeptOpen() || l.ClientID() != "cid" {
		t.Fatal("lease ledger state accessors")
	}
	// A fresh lease starts zeroed.
	if NewLease(nil).Unsaved() {
		t.Fatal("fresh lease must not be unsaved")
	}
}

func TestLeaseConcurrentAcquireIsRaceFree(t *testing.T) {
	l := NewLease(nil)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.Acquire()
			l.SetClientID("cid")
			_ = l.Repeated("cid", true, false)
			l.Release()
		}()
	}
	wg.Wait()
}
