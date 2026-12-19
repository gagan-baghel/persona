package outboundonce

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The same hand-off asked twice while its card waits is one card, answered for both; once allowed it goes again
// without a card; a refusal or a different hand-off asks again.
func TestOutboundOnceAsksOncePerHandOff(t *testing.T) {
	var o Once
	ctx := context.Background()
	var asked atomic.Int32
	release := make(chan bool)
	ask := func() (bool, string, error) { asked.Add(1); return <-release, "allowed", nil }
	key := Key("lead", "agent_send", "words", "to an Agent")
	var wg sync.WaitGroup
	got := make([]bool, 2)
	for i := range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); got[i], _, _ = o.Confirm(ctx, key, ask) }()
	}
	waitFor(t, "the first card", func() bool { return asked.Load() == 1 })
	waitFor(t, "the second call to join the card", func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		f := o.flight[key]
		return f != nil && f.joined == 1
	})
	release <- true
	wg.Wait()
	if asked.Load() != 1 || !got[0] || !got[1] {
		t.Fatalf("asked %d times, answers %v", asked.Load(), got)
	}
	if ok, _, err := o.Confirm(ctx, key, func() (bool, string, error) { return false, "", errors.New("asked again") }); !ok || err != nil {
		t.Fatalf("an allowed hand-off was asked about again: %v %v", ok, err)
	}
	other := Key("lead", "agent_send", "other words", "to an Agent")
	if ok, _, _ := o.Confirm(ctx, other, func() (bool, string, error) { return false, "declined", nil }); ok {
		t.Fatal("a refused hand-off went")
	}
	if ok, _, _ := o.Confirm(ctx, other, func() (bool, string, error) { return true, "allowed", nil }); !ok {
		t.Fatal("a refusal was remembered")
	}
}

// waitFor waits up to 30 seconds for ok, yielding to the goroutines it waits on.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
