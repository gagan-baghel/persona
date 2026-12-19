package node

import (
	"context"
	"sync"
)

const (
	runtimeBackfillLimit = 1
	nodeBackfillLimit    = 2
)

// runtimeReadGate serializes bulk runtime history backfills and yields them to
// active foreground reads and watches without polling or goroutine leaks.
// The zero value is ready to use.
type runtimeReadGate struct {
	mu     sync.Mutex
	fg     int
	bg     int
	notify chan struct{}
}

func (g *runtimeReadGate) wakeLocked() {
	if g.notify != nil {
		close(g.notify)
		g.notify = nil
	}
}

func (g *runtimeReadGate) notifyLocked() <-chan struct{} {
	if g.notify == nil {
		g.notify = make(chan struct{})
	}
	return g.notify
}

func (g *runtimeReadGate) enterForeground() func() {
	g.mu.Lock()
	g.fg++
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			g.fg--
			if g.fg == 0 {
				g.wakeLocked()
			}
			g.mu.Unlock()
		})
	}
}

func (g *runtimeReadGate) tryAcquireBackfill(limit int) (func(), <-chan struct{}) {
	if limit <= 0 {
		limit = 1
	}
	g.mu.Lock()
	if g.fg == 0 && g.bg < limit {
		g.bg++
		g.mu.Unlock()
		var once sync.Once
		return func() {
			once.Do(func() {
				g.mu.Lock()
				g.bg--
				g.wakeLocked()
				g.mu.Unlock()
			})
		}, nil
	}
	ch := g.notifyLocked()
	g.mu.Unlock()
	return nil, ch
}

func (g *runtimeReadGate) acquireBackfill(ctx context.Context, limit int) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if release, waitCh := g.tryAcquireBackfill(limit); release != nil {
			return release, nil
		} else {
			select {
			case <-waitCh:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
}

func acquireRuntimeBackfillPaired(ctx context.Context, local *runtimeReadGate, localLimit int, global *runtimeReadGate, globalLimit int) (func(), error) {
	if global == nil {
		return local.acquireBackfill(ctx, localLimit)
	}
	for {
		releaseLocal, err := local.acquireBackfill(ctx, localLimit)
		if err != nil {
			return nil, err
		}
		releaseGlobal, waitGlobal := global.tryAcquireBackfill(globalLimit)
		if releaseGlobal != nil {
			var once sync.Once
			return func() {
				once.Do(func() {
					releaseGlobal()
					releaseLocal()
				})
			}, nil
		}
		releaseLocal()
		select {
		case <-waitGlobal:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func isRuntimeBackfillItems(p runtimeCallParams) bool {
	return p.AfterSeq != nil && (*p.AfterSeq == 0 || p.Limit >= 200) &&
		p.Turns <= 0 && p.BeforeSeq <= 0 && p.ThroughSeq <= 0 &&
		!p.FoldWork && !p.UserInputs && !p.StrictRead
}

func isRuntimeGenerationProbe(p runtimeCallParams) bool {
	return p.BeforeSeq == 1 && p.Limit == 1 && p.AfterSeq == nil && p.Turns <= 0 && p.ThroughSeq <= 0
}

func (n *Node) enterRuntimeForeground(h *runtimeConn) func() {
	var releaseGlobal, releaseLocal func()
	if n != nil {
		releaseGlobal = n.runtimeBackfillGate.enterForeground()
	}
	if h != nil {
		releaseLocal = h.readSched.enterForeground()
	}
	return func() {
		if releaseLocal != nil {
			releaseLocal()
		}
		if releaseGlobal != nil {
			releaseGlobal()
		}
	}
}

func (n *Node) acquireRuntimeBackfill(ctx context.Context, h *runtimeConn) (func(), error) {
	if h == nil {
		if n == nil {
			return func() {}, nil
		}
		return n.runtimeBackfillGate.acquireBackfill(ctx, nodeBackfillLimit)
	}
	var global *runtimeReadGate
	if n != nil {
		global = &n.runtimeBackfillGate
	}
	return acquireRuntimeBackfillPaired(ctx, &h.readSched, runtimeBackfillLimit, global, nodeBackfillLimit)
}
