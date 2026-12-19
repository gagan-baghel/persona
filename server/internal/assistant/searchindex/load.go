package searchindex

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// Background rebuild pacing and overload protection (Google SRE handling overload): a page of indexing or prefix
// verification is bounded work, pages are paced cooperatively, and background catch-up yields both to interactive
// foreground history reads and to a database under pressure. Yielding leaves the persisted cursor (and the prefix
// verification checkpoint held in memory) intact, so the next sweep resumes without losing progress.

const (
	searchSweepBudget            = 150 * time.Millisecond // one sweep's total background work before it comes back
	searchReadBudget             = 80 * time.Millisecond  // one read's work before it yields with its cursor saved
	searchPageGap                = 10 * time.Millisecond  // between two ordinary indexed pages
	searchBackfillGap            = 100 * time.Millisecond // between backfill pages of a conversation not yet indexed
	searchRebuildGap             = 25 * time.Millisecond  // between staged-rebuild pages
	searchYieldAfter             = 250 * time.Millisecond // how soon a paused sweep looks again
	searchPressureHold           = 2 * time.Second        // a saturated/timed-out write holds background work this long
	searchMaxChunkItems          = 300                    // items per bounded write transaction
	searchVerifyRowsStep         = 400                    // stored/source rows compared per verification step
	searchVerifyPagesStep        = 4                      // source pages fetched per verification step
	searchIncrementalPagesPerRun = 32                     // pages one incremental read may fetch before yielding its budget
)

// errSearchYielded says background indexing stopped cooperatively because a foreground read is active or the
// database is under pressure. It is not a read failure: the persisted checkpoint is kept and the next sweep resumes.
var errSearchYielded = errors.New("searchindex: yielded background work")

// pressureHost is an optional Host capability: true while the database is under load that background index work
// should leave alone. It is optional so a minimal Host (tests) needs nothing and is never under pressure.
type pressureHost interface {
	SearchLoadPressure(ctx context.Context) bool
}

// ForegroundRead marks one interactive history read in flight until done is called. Background indexing and replay
// yield while any foreground read is active. It is safe to call on a zero Component.
func (c *Component) ForegroundRead() func() {
	c.search.mu.Lock()
	c.search.init()
	c.search.foreground++
	c.search.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			c.search.mu.Lock()
			if c.search.foreground > 0 {
				c.search.foreground--
			}
			c.search.mu.Unlock()
		})
	}
}

// ForegroundReadActive reports whether an interactive history read is currently in flight.
func (c *Component) ForegroundReadActive() bool {
	c.search.mu.Lock()
	defer c.search.mu.Unlock()
	return c.search.foreground > 0
}

// SetPressureCheck installs an additional database-pressure signal besides the optional Host's
// SearchLoadPressure: while it returns true background indexing yields before its next unit of work.
func (c *Component) SetPressureCheck(fn func(context.Context) bool) {
	c.search.mu.Lock()
	c.search.init()
	c.search.pressureCheck = fn
	c.search.mu.Unlock()
}

// paused reports whether background index work should yield now: a foreground history read is active, a
// pressure hold is in effect, or the Host's optional pressure signal (or a test hook) says the database is loaded.
func (c *Component) paused(ctx context.Context) bool {
	now := time.Now()
	c.search.mu.Lock()
	active := c.search.foreground > 0
	until := c.search.pressureUntil
	check := c.search.pressureCheck
	c.search.mu.Unlock()
	if active || now.Before(until) {
		return true
	}
	if check != nil && check(ctx) {
		return true
	}
	return c.searchLoadPressure(ctx)
}

// searchLoadPressure checks the optional Host pressure signal and, for a real database store, the background pool's
// saturation: a saturated foreground pool does not starve background work (it has its own pool), and interactive
// history reads yield through ForegroundRead instead.
func (c *Component) searchLoadPressure(ctx context.Context) bool {
	if h, ok := c.host.(pressureHost); ok && h.SearchLoadPressure(ctx) {
		return true
	}
	stats, ok := c.host.Store().(interface{ PoolStats() db.PoolStatsReport })
	if !ok {
		return false
	}
	for _, p := range stats.PoolStats().Pools {
		if p.Role != db.PoolBackground.String() && p.Role != "" {
			continue
		}
		if p.MaxConns > 0 && (p.Waiting > 0 || p.Acquired*100 >= p.MaxConns*80) {
			return true
		}
	}
	return false
}

// yieldNext returns how long a paused sweep waits before trying again.
func (c *Component) yieldNext() time.Duration {
	return searchYieldAfter
}

// notePressure records a database-pressure symptom from a background write: subsequent background work yields for
// searchPressureHold. Transient application errors (a node offline, a moved history) are not database pressure.
func (c *Component) notePressure(err error) {
	if err == nil {
		return
	}
	if errors.Is(err, db.ErrPoolSaturated) || errors.Is(err, context.DeadlineExceeded) {
		c.search.mu.Lock()
		c.search.pressureUntil = time.Now().Add(searchPressureHold)
		c.search.mu.Unlock()
	}
}

// writeCtx bounds one background store transaction and marks it for the database's background pool.
func backgroundWriteCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(db.Background(ctx), searchCallTimeout)
}

// pace waits gap between background units of work, stopping early when ctx ends. Zero gap only checks ctx.
func pace(ctx context.Context, gap time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if gap <= 0 {
		return nil
	}
	t := time.NewTimer(gap)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (x *searchIndex) pageGap(backfill, rebuilding bool) time.Duration {
	if rebuilding {
		if x.rebuildPace > 0 {
			return x.rebuildPace
		}
		return searchRebuildGap
	}
	if backfill {
		if x.backfillPace > 0 {
			return x.backfillPace
		}
		return searchBackfillGap
	}
	if x.pagePace > 0 {
		return x.pagePace
	}
	return searchPageGap
}

func (x *searchIndex) sweepBudget() time.Duration {
	if x.sweepBudgetOverride > 0 {
		return x.sweepBudgetOverride
	}
	return searchSweepBudget
}

func (x *searchIndex) readBudget() time.Duration {
	if x.readBudgetOverride > 0 {
		return x.readBudgetOverride
	}
	return searchReadBudget
}

func (c *Component) pacingGap(backfill, rebuilding bool, pages int) time.Duration {
	c.search.mu.Lock()
	gap := c.search.pageGap(backfill, rebuilding)
	c.search.mu.Unlock()
	return gap
}

func (c *Component) sweepBudgetDuration() time.Duration {
	c.search.mu.Lock()
	d := c.search.sweepBudget()
	c.search.mu.Unlock()
	return d
}

type backgroundCallKey struct{}

// WithBackgroundCall marks a node call made by the search index itself, so the manager's history-read tracker does
// not count the index's own source reads as interactive foreground reads.
func WithBackgroundCall(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundCallKey{}, true)
}

// IsBackgroundCall reports whether ctx carries WithBackgroundCall.
func IsBackgroundCall(ctx context.Context) bool {
	v, _ := ctx.Value(backgroundCallKey{}).(bool)
	return v
}
