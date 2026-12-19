package rpc

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/netshape"
)

func TestCloseStopsResumeWindowTimer(t *testing.T) {
	l := newResumeLink(t, netshape.Config{}, time.Hour, true, true, nil)
	l.cutAndWait()

	l.h.mu.Lock()
	armed := l.h.resume != nil && l.h.resume.timer != nil
	l.h.mu.Unlock()
	require(t, armed, "expected resume window timer to be armed after transport loss")

	l.h.Close(ErrClosed)

	l.h.mu.Lock()
	stillArmed := l.h.resume != nil && l.h.resume.timer != nil
	l.h.mu.Unlock()
	require(t, !stillArmed, "resume window timer stayed armed after Peer.Close")
}

func TestResumeWindowTimerDoesNotKillResumedPeerRace(t *testing.T) {
	// Exercise concurrent timer expiration and resume handover with a short window:
	// whenever resume succeeds (returns nil), a stale window timer must never close the peer afterwards.
	for range 30 {
		l := newResumeLink(t, netshape.Config{}, 2*time.Millisecond, true, true, nil)
		l.cutAndWait()
		if err := l.resume(); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := l.h.Call(ctx, "ping", map[string]any{}, nil)
		cancel()
		if err != nil {
			t.Fatalf("peer died after successful resume (h.Err=%v, n.Err=%v): %v", l.h.Err(), l.n.Err(), err)
		}
	}
}

func TestResumeWindowTimerFiredBeforeResumeDoesNotKillResumedPeer(t *testing.T) {
	checkStaleWindowTimer(t, false)
}

func TestResumeWindowTimerFromPriorLossDoesNotKillNextLossWindow(t *testing.T) {
	checkStaleWindowTimer(t, true)
}

func checkStaleWindowTimer(t *testing.T, loseAgain bool) {
	fired, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	l := newResumeLink(t, netshape.Config{}, 5*time.Millisecond, true, true, func(h, n *Peer) {
		n.EnableResume(time.Hour)
		var once sync.Once
		h.resume.testWindowExpire = func(expire func()) {
			once.Do(func() { close(fired); <-release; expire(); close(done) })
		}
	})
	l.cutAndWait()
	receiveWithin(t, fired, 2*time.Second, "window timer did not fire")
	if loseAgain {
		l.h.mu.Lock()
		l.h.resume.window, l.h.resume.testWindowExpire = time.Hour, nil
		l.h.mu.Unlock()
	}
	requireOK(t, l.resume())
	if loseAgain {
		l.cutAndWait()
	}
	unblock()
	receiveWithin(t, done, 2*time.Second, "stale timer did not finish")
	if loseAgain {
		requireOK(t, l.resume())
	}
	requireOK(t, l.h.Call(testTimeout(t, 2*time.Second), "ping", map[string]any{}, nil))
	requireOK(t, l.h.Err())
}
