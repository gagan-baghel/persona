package assistant

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// relayLeaseRig is a manager holding a writer lease, and expire makes it one that slept past that lease: the store's
// clock moves on and the binding the process holds is out of date, so the next relay write is fenced.
func relayLeaseRig(t *testing.T, reclaim func(context.Context) error) (s *Service, base *casTestStore, client *casTestClient, lost *atomic.Int32, expire func()) {
	t.Helper()
	base = newCASTestStore()
	client = &casTestClient{casTestStore: base, beforeReclaim: reclaim}
	if _, err := acquireManagerWriterLease(t.Context(), client, "mgr-1", defaultWriterLeaseTTL, 0, nil); err != nil {
		t.Fatal(err)
	}
	s = New(Options{Hub: readyHub(), Store: func() Store { return client }, Logf: testLogf(t)})
	lost = new(atomic.Int32)
	s.setWriterLeaseLostHandler(func() { lost.Add(1) })
	mustLoadRelay(t, s)
	expire = func() {
		base.mu.Lock()
		base.now = func() time.Time { return time.Now().Add(defaultWriterLeaseTTL) }
		base.mu.Unlock()
		l := client.WriterLease()
		l.ExpiresAt = time.Now().Add(-time.Second)
		client.SetWriterLease(l)
	}
	return s, base, client, lost, expire
}

// queueBestEffort adds a message to conversation to's queue and saves it the best-effort way.
func queueBestEffort(s *Service, to, text string) {
	s.relays.mu.Lock()
	defer s.relays.mu.Unlock()
	if s.relays.st.Queue == nil {
		s.relays.st.Queue = map[string][]relayMsg{}
	}
	s.relays.st.Queue[to] = append(s.relays.st.Queue[to], relayMsg{From: "src", Tool: "conversation_send", Text: text, At: time.Now().UTC()})
	s.saveRelayBestEffortLocked()
}

func storedRelayQueue(t *testing.T, st *casTestStore, to string) []relayMsg {
	t.Helper()
	var stored relayState
	if _, err := st.Setting(context.Background(), relayKey, &stored); err != nil {
		t.Fatal(err)
	}
	return stored.Queue[to]
}

// A best-effort relay save the lease fence refused (the manager slept past its writer lease) committed nothing. Once
// the lease is reclaimed the live state is written again, once, under the same binding, so the stored queue (what a
// restart loads) has the change.
func TestRelayBestEffortSaveIsWrittenAgainAfterLeaseReclaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, base, client, lost, expire := relayLeaseRig(t, func(context.Context) error { return nil })
		expire()
		queueBestEffort(s, "conv", "after sleep")
		if q := storedRelayQueue(t, base, "conv"); len(q) != 0 {
			t.Fatalf("the fenced write was stored: %+v", q)
		}
		<-time.After(db.BackgroundWriteTimeout)
		synctest.Wait()
		if q := storedRelayQueue(t, base, "conv"); len(q) != 1 || q[0].Text != "after sleep" {
			t.Fatalf("stored queue %+v, want the change written after the reclaim", q)
		}
		if got := client.relayWrites.Load(); got != 2 {
			t.Fatalf("relay writes = %d, want the fenced one and one retry", got)
		}
		if lost.Load() != 0 {
			t.Fatal("a reclaimed lease stopped the manager")
		}
	})
}

// The retry waits for the lease to be reclaimed and belongs to the binding the write failed under.
func TestRelayLeaseRetryStaysWithItsBinding(t *testing.T) {
	t.Run("another manager took over", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, base, client, lost, expire := relayLeaseRig(t, func(context.Context) error { return nil })
			expire()
			queueBestEffort(s, "conv", "stale")
			synctest.Wait() // reclaimed
			if _, err := base.client().TakeoverManagerWriterLease(t.Context(), "mgr-2", defaultWriterLeaseTTL); err != nil {
				t.Fatal(err)
			}
			<-time.After(db.BackgroundWriteTimeout)
			synctest.Wait()
			if got := client.relayWrites.Load(); got != 2 {
				t.Fatalf("relay writes = %d, want the fenced one and the one retry the fence refused", got)
			}
			if q := storedRelayQueue(t, base, "conv"); len(q) != 0 {
				t.Fatalf("a write after the takeover was stored: %+v", q)
			}
			if lost.Load() != 1 {
				t.Fatalf("onLost calls = %d, want the takeover to stop the manager once", lost.Load())
			}
		})
	})
	t.Run("binding released", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, base, client, _, expire := relayLeaseRig(t, func(context.Context) error { return nil })
			expire()
			queueBestEffort(s, "conv", "stale")
			synctest.Wait()
			client.SetWriterLease(nil) // the manager let go of its lease: an unfenced write must not follow
			<-time.After(db.BackgroundWriteTimeout)
			synctest.Wait()
			if got := client.relayWrites.Load(); got != 1 {
				t.Fatalf("relay writes = %d, want none after the binding was released", got)
			}
			if q := storedRelayQueue(t, base, "conv"); len(q) != 0 {
				t.Fatalf("a released binding's retry stored %+v", q)
			}
		})
	})
	t.Run("never reclaimed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, base, client, lost, expire := relayLeaseRig(t, func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			})
			expire()
			queueBestEffort(s, "conv", "pending")
			<-time.After(db.BackgroundWriteTimeout)
			synctest.Wait()
			if got := client.relayWrites.Load(); got != 1 {
				t.Fatalf("relay writes = %d, want no retry while the lease is not reclaimed", got)
			}
			if q := storedRelayQueue(t, base, "conv"); len(q) != 0 {
				t.Fatalf("a write under an expired lease was stored: %+v", q)
			}
			if lost.Load() != 0 {
				t.Fatal("a reclaim that timed out stopped the manager")
			}
		})
	})
	t.Run("a transient retry meets the fence", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, base, client, lost, expire := relayLeaseRig(t, func(context.Context) error { return nil })
			client.transientOnce.Store(true)
			queueBestEffort(s, "conv", "after a timeout")
			expire() // the process sleeps before the transient retry
			<-time.After(db.BackgroundWriteTimeout)
			synctest.Wait()
			if q := storedRelayQueue(t, base, "conv"); len(q) != 1 || q[0].Text != "after a timeout" {
				t.Fatalf("stored queue %+v, want the change", q)
			}
			if got := client.relayWrites.Load(); got != 3 {
				t.Fatalf("relay writes = %d, want the timed-out one, the fenced retry and one more after the reclaim", got)
			}
			if lost.Load() != 0 {
				t.Fatal("a reclaimed lease stopped the manager")
			}
		})
	})
	t.Run("the retry after the reclaim times out", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, base, client, lost, expire := relayLeaseRig(t, func(context.Context) error { return nil })
			client.transientAt.Store(2) // the retry after the reclaim meets a database timeout
			expire()
			queueBestEffort(s, "conv", "after sleep")
			<-time.After(db.BackgroundWriteTimeout)
			synctest.Wait()
			if q := storedRelayQueue(t, base, "conv"); len(q) != 1 || q[0].Text != "after sleep" {
				t.Fatalf("stored queue %+v, want the change", q)
			}
			if got := client.relayWrites.Load(); got != 3 {
				t.Fatalf("relay writes = %d, want the fenced one, the timed-out retry and one more", got)
			}
			if lost.Load() != 0 {
				t.Fatal("a reclaimed lease stopped the manager")
			}
		})
	})
	t.Run("a fenced save replaces a pending transient retry", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, base, client, _, expire := relayLeaseRig(t, func(context.Context) error { return nil })
			client.transientOnce.Store(true)
			queueBestEffort(s, "conv", "first") // a timeout: a transient retry is pending
			expire()
			queueBestEffort(s, "conv", "second") // fenced while that retry waits
			<-time.After(db.BackgroundWriteTimeout)
			synctest.Wait()
			if q := storedRelayQueue(t, base, "conv"); len(q) != 2 {
				t.Fatalf("stored queue %+v, want both changes", q)
			}
			if got := client.relayWrites.Load(); got != 3 {
				t.Fatalf("relay writes = %d, want the timed-out one, the fenced one and one retry", got)
			}
		})
	})
}
