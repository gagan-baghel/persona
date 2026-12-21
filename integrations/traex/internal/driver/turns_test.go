package driver

import (
	"context"
	"testing"
	"time"
)

func TestTurnTrackerWaitAfterComplete(t *testing.T) {
	tr := newTurnTracker()
	tr.register("t1")
	tr.complete("t1")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if !tr.wait(ctx, "t1") {
		t.Fatal("wait must return true after complete")
	}
}

func TestTurnTrackerCompleteBeforeRegister(t *testing.T) {
	tr := newTurnTracker()
	// Completion notification wins the race against the StartTurn response.
	tr.complete("early")
	tr.register("early")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if !tr.wait(ctx, "early") {
		t.Fatal("early completion must still settle the later wait")
	}
}

func TestTurnTrackerWaitTimeout(t *testing.T) {
	tr := newTurnTracker()
	tr.register("hung")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if tr.wait(ctx, "hung") {
		t.Fatal("wait must report false on timeout")
	}
}

func TestTurnTrackerUnknownTurnSettled(t *testing.T) {
	tr := newTurnTracker()
	ctx := context.Background()
	if !tr.wait(ctx, "never-registered") {
		t.Fatal("unknown turn is treated as already settled")
	}
}

func TestTurnTrackerConcurrent(t *testing.T) {
	tr := newTurnTracker()
	const n = 64
	done := make(chan bool, n)
	for i := 0; i < n; i++ {
		id := "turn-" + string(rune('a'+i%26)) + "-" + itoaTest(i)
		tr.register(id)
		go func(id string) {
			time.Sleep(time.Millisecond)
			tr.complete(id)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done <- tr.wait(ctx, id)
		}(id)
	}
	for i := 0; i < n; i++ {
		if !<-done {
			t.Fatal("concurrent turn did not settle")
		}
	}
}

func itoaTest(i int) string {
	if i == 0 {
		return "0"
	}
	var b [12]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
