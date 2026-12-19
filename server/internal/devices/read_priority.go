package devices

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	machineBackfillLimit = 1
	devicesBackfillLimit = 2
)

// readPriorityGate serializes bulk history backfills and yields them to active
// foreground session reads and watches without polling or goroutine leaks.
// The zero value is ready to use.
type readPriorityGate struct {
	mu     sync.Mutex
	fg     int
	bg     int
	notify chan struct{}
}

func (g *readPriorityGate) wakeLocked() {
	if g.notify != nil {
		close(g.notify)
		g.notify = nil
	}
}

func (g *readPriorityGate) notifyLocked() <-chan struct{} {
	if g.notify == nil {
		g.notify = make(chan struct{})
	}
	return g.notify
}

func (g *readPriorityGate) enterForeground() func() {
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

func (g *readPriorityGate) tryAcquireBackfill(limit int) (func(), <-chan struct{}) {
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

func (g *readPriorityGate) acquireBackfill(ctx context.Context, limit int) (func(), error) {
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

func acquireBackfillPaired(ctx context.Context, local *readPriorityGate, localLimit int, global *readPriorityGate, globalLimit int) (func(), error) {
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

type backfillItemsCheck struct {
	AfterSeq   *int `json:"after_seq"`
	BeforeSeq  int  `json:"before_seq"`
	ThroughSeq int  `json:"through_seq"`
	Turns      int  `json:"turns"`
	Limit      int  `json:"limit"`
	FoldWork   bool `json:"fold_work"`
	UserInputs bool `json:"user_inputs"`
	StrictRead bool `json:"strict_read"`
}

func decodeItemsCheck(raw json.RawMessage) (backfillItemsCheck, bool) {
	if len(raw) == 0 {
		return backfillItemsCheck{}, false
	}
	var p backfillItemsCheck
	if json.Unmarshal(raw, &p) != nil {
		return backfillItemsCheck{}, false
	}
	return p, true
}

func isBackfillItemsParams(raw json.RawMessage) bool {
	p, ok := decodeItemsCheck(raw)
	if !ok {
		return false
	}
	return p.AfterSeq != nil && (*p.AfterSeq == 0 || p.Limit >= 200) &&
		p.Turns <= 0 && p.BeforeSeq <= 0 && p.ThroughSeq <= 0 &&
		!p.FoldWork && !p.UserInputs && !p.StrictRead
}

func isGenerationProbeParams(raw json.RawMessage) bool {
	p, ok := decodeItemsCheck(raw)
	return ok && p.BeforeSeq == 1 && p.Limit == 1 && p.AfterSeq == nil && p.Turns <= 0 && p.ThroughSeq <= 0
}

func isForegroundRelayMethod(method string, params json.RawMessage) bool {
	switch method {
	case "session.items":
		return !isGenerationProbeParams(params)
	case "session.item", "session.image", "session.watch", "session.unwatch",
		proto.MethodSessionItemsWindow, proto.MethodSessionInputPreviews:
		return true
	default:
		return false
	}
}

func isForegroundCallNodeRead(method string, params json.RawMessage) bool {
	switch method {
	case "session.watch", "session.unwatch", proto.MethodSessionItemsWindow, proto.MethodSessionInputPreviews:
		return true
	case "session.items":
		return !isBackfillItemsParams(params) && !isGenerationProbeParams(params)
	default:
		return false
	}
}

func (d *Devices) enterForegroundRead(m *Machine) func() {
	var releaseGlobal, releaseLocal func()
	if d != nil {
		releaseGlobal = d.backfillGate.enterForeground()
	}
	if m != nil {
		releaseLocal = m.readSched.enterForeground()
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

func (d *Devices) acquireBackfillRead(ctx context.Context, m *Machine) (func(), error) {
	if m == nil {
		if d == nil {
			return func() {}, nil
		}
		return d.backfillGate.acquireBackfill(ctx, devicesBackfillLimit)
	}
	var global *readPriorityGate
	if d != nil {
		global = &d.backfillGate
	}
	return acquireBackfillPaired(ctx, &m.readSched, machineBackfillLimit, global, devicesBackfillLimit)
}
