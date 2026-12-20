package assistant

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/dbpools"
	"github.com/nwverse/persona/server/internal/db"
)

const (
	defaultWriterLeaseTTL            = 15 * time.Second
	defaultWriterLeaseRetry          = 250 * time.Millisecond
	writerLeaseWriteReclaimTimeout   = 250 * time.Millisecond
	defaultWriterLeaseReleaseTimeout = 3 * time.Second
	defaultShutdownDrainTimeout      = 5 * time.Second
)

type managerWriterLeaseStore = dbpools.WriterLeaseStore

// settingRevisionCAS is the row-revision compare-and-set interface exposed by *db.DB and repositorystore.Store.
type settingRevisionCAS interface {
	SettingWithRevision(ctx context.Context, key string, out any) (int64, bool, error)
	CompareSettingRevision(ctx context.Context, key string, expectedRev int64, value any) (int64, bool, error)
}

func writerLeaseHolderID(managerID string) string {
	return fmt.Sprintf("%s-%s", cmp.Or(managerID, "assistant"), randomHex(8))
}

func acquireManagerWriterLease(ctx context.Context, store managerWriterLeaseStore, holder string, ttl, retry time.Duration, logf func(string, ...any)) (*db.ManagerWriterLease, error) {
	lease, err := dbpools.AcquireWriterLease(db.Control(ctx), store.AcquireManagerWriterLease, holder, cmp.Or(ttl, defaultWriterLeaseTTL), cmp.Or(retry, defaultWriterLeaseRetry), logf)
	if err == nil {
		store.SetWriterLease(lease)
	}
	return lease, err
}

func startWriterLeaseRenewal(ctx context.Context, store managerWriterLeaseStore, lease *db.ManagerWriterLease, ttl time.Duration, onLost func(), logf func(string, ...any)) (func(), *dbpools.WriterLeaseFence) {
	return dbpools.RenewWriterLease(ctx, store.RenewManagerWriterLease, store.ReclaimManagerWriterLease, lease, cmp.Or(ttl, defaultWriterLeaseTTL), onLost, logf)
}

func releaseManagerWriterLease(store managerWriterLeaseStore, lease *db.ManagerWriterLease, logf func(string, ...any)) {
	dbpools.ReleaseWriterLease(store, lease, defaultWriterLeaseReleaseTimeout, logf)
}

func (s *Service) setWriterLeaseLostHandler(fn func()) { s.writerLease.SetOnLost(fn) }

// boundWriterLease is the writer lease the store's writes are fenced with now; nil when the store has none.
func (s *Service) boundWriterLease() *db.ManagerWriterLease {
	if store, ok := s.store().(managerWriterLeaseStore); ok {
		return store.WriterLease()
	}
	return nil
}

func sameWriterLease(a, b *db.ManagerWriterLease) bool {
	return a != nil && b != nil && a.Holder == b.Holder && a.Token == b.Token && a.Epoch == b.Epoch
}

func (s *Service) observeStoreWriteErr(err error) {
	if !errors.Is(err, db.ErrWriterLeaseLost) {
		return
	}
	onLost := s.writerLease.OnLost()
	store, ok := s.store().(managerWriterLeaseStore)
	ctx := s.runCtx()
	if onLost == nil || !ok || ctx.Err() != nil {
		return
	}
	lease := store.WriterLease()
	if lease == nil || !s.writerLease.BeginReclaim() {
		return
	}
	// Schedule and relay writes can report the fence error under their locks. Coalesce concurrent
	// reports and check the lease on a separate goroutine so those writes can return immediately.
	go func() {
		defer s.writerLease.EndReclaim()
		err := dbpools.ReclaimWriterLease(ctx, store.ReclaimManagerWriterLease, lease, defaultWriterLeaseTTL, writerLeaseWriteReclaimTimeout, s.logf)
		if err == nil || ctx.Err() != nil {
			return
		}
		if !errors.Is(err, db.ErrWriterLeaseLost) {
			s.logf("writer lease reclaim after state write failed (epoch %d): %v", lease.Epoch, err)
			return
		}
		// The result only applies to the binding this check used.
		if !sameWriterLease(store.WriterLease(), lease) {
			return
		}
		s.writerLease.LostOnce(func() {
			s.logf("writer lease lost during state write (epoch %d): stopping manager", lease.Epoch)
			onLost()
		})
	}()
}

func (s *Service) shutdownDrainBudget() time.Duration {
	return cmp.Or(s.shutdownDrain, defaultShutdownDrainTimeout)
}

// drainInflight marks stopping, disarms relay/supervise timers, and waits up to timeout for tracked work.
func (s *Service) drainInflight(timeout time.Duration) bool {
	s.stopping.Store(true)
	b := &s.relays
	b.mu.Lock()
	for id, t := range b.holds {
		if t != nil {
			t.Stop()
		}
		delete(b.holds, id)
	}
	b.mu.Unlock()
	s.supervise.mu.Lock()
	s.supervise.stopped = true
	if s.supervise.timer != nil {
		s.supervise.timer.Stop()
		s.supervise.timer, s.supervise.timerAt = nil, time.Time{}
	}
	s.supervise.mu.Unlock()
	timeout = cmp.Or(timeout, defaultShutdownDrainTimeout)
	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		wg.Go(s.schedule().WaitInflight)
		wg.Go(s.relays.inflight.Wait)
		wg.Go(s.supervise.sentinelWg.Wait) // off-loop sentinel resume/nudge deliveries (#19627 ARK R6 P2)
		wg.Go(s.stopSuperviseTimers)
		wg.Go(func() { s.parkWatchSweep.Lock(); s.parkWatchSweep.Unlock() })
		wg.Go(s.agentWaitWg.Wait)
		wg.Go(s.notifs.deliveryWG.Wait)
		wg.Go(s.waitInboxTaskTerminal)
		wg.Go(s.tasks.turns.judging.Wait) // the turn ends being judged: none writes after the next service has read the store
		wg.Go(s.tasks.turns.recover.Wait)
		wg.Go(s.approvals.Sends.Stop) // approval results under way, and no new ones: the next manager delivers those
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		s.logf("shutdown: timed out after %s waiting for in-flight work (%d scheduled task(s), %d relay handler(s) still running)",
			timeout, s.schedule().InflightCount(), s.relays.inflightCount.Load())
		return false
	}
}
