package assistant

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// PhysicalCtx is the only way to reach logicalPhysical, the raw boundary that sends a call to a logical
// conversation's physical segment (#18578). A plain context.Context does not compile there: a caller has to say on
// what basis it may reach the node, and the three constructors below are the only bases there are. A test
// (TestPhysicalCtxIsTheOnlyRouteToANode) keeps composite literals of PhysicalCtx inside this file, so new code cannot
// mint one that skips the lease or the epoch check.
//
// The zero PhysicalCtx is no basis at all; logicalPhysical refuses it.
type PhysicalCtx struct {
	ctx   context.Context
	basis physicalBasis
	// epoch is the logical epoch the call acts at, sent to the node as segment_epoch for its monotonic fence
	// (RetiredAtEpoch / MinSegmentEpoch); 0 sends none.
	epoch int64
	// lease is the execution lease a leased call runs under; its local validity is checked before dispatch.
	lease *heldLease
}

type physicalBasis struct{ kind uint8 }

var (
	physicalNoBasis = physicalBasis{}
	// physicalLeased: the caller holds a live execution lease at epoch.
	physicalLeased = physicalBasis{1}
	// physicalSwitchProtocol: a step of the durable switch protocol, fenced by its conversation_switches row and the
	// node's segment fence (check, prepare, retire, restore, close).
	physicalSwitchProtocol = physicalBasis{2}
	// physicalReadOnly: a call that changes nothing a lease guards (history pages, receipts, watches).
	physicalReadOnly = physicalBasis{3}
)

var errNoPhysicalBasis = errors.New("logical physical call without a basis")

// physical is the PhysicalCtx of a call made under h.
func (h *heldLease) physical() PhysicalCtx {
	return PhysicalCtx{ctx: h.ctx, basis: physicalLeased, epoch: h.lease.Epoch, lease: h}
}

// switchProtocolPhysical is the PhysicalCtx of a switch-protocol step at epoch (0 when it names none).
func switchProtocolPhysical(ctx context.Context, epoch int64) PhysicalCtx {
	return PhysicalCtx{ctx: ctx, basis: physicalSwitchProtocol, epoch: epoch}
}

// readOnlyPhysical is the PhysicalCtx of a call that changes no execution state.
func readOnlyPhysical(ctx context.Context) PhysicalCtx {
	return PhysicalCtx{ctx: ctx, basis: physicalReadOnly}
}

// physicalMethods is what each basis may call besides a leased call, which may call anything.
var physicalMethods = map[physicalBasis]map[string]bool{
	physicalSwitchProtocol: {
		"assistant.segment.check": true, "assistant.segment.prepare": true, "assistant.segment.receipt": true,
		"assistant.segment.retire": true, "assistant.segment.restore": true, "session.close": true,
		"session.watch": true, "session.unwatch": true,
	},
	physicalReadOnly: {
		DeviceSessionItems: true, "session.item": true, "session.image": true, DeviceAssistantHandoff: true,
		"assistant.execution":            true,
		"assistant.segment.turn":         true,
		proto.MethodSessionInputPreviews: true, proto.MethodSessionItemsWindow: true, "assistant.segment.input": true,
		"session.watch": true, "session.unwatch": true,
		assistantwire.DeviceSessionBranches: true, assistantwire.DeviceSessionBranchSubtree: true,
	},
}

// admit checks pc may carry method, returning the context to call with.
func (pc PhysicalCtx) admit(method string) (context.Context, error) {
	if pc.ctx == nil || pc.basis == physicalNoBasis {
		return nil, errNoPhysicalBasis
	}
	if pc.basis == physicalLeased {
		if pc.lease == nil || !pc.lease.validNow() {
			return nil, errLogicalLeaseLost
		}
		if err := context.Cause(pc.ctx); err != nil {
			return nil, err
		}
		return pc.ctx, nil
	}
	if !physicalMethods[pc.basis][method] {
		return nil, errNoPhysicalBasis
	}
	return pc.ctx, nil
}

// fenceParams adds the node's optional monotonic fence: segment_epoch on the calls a late duplicate could harm.
// A node from before ignores it.
func (pc PhysicalCtx) fenceParams(method string, params any) any {
	if pc.epoch <= 0 {
		return params
	}
	if method != "assistant.segment.restore" && method != "assistant.segment.retire" && !logicalSendMethod(method) {
		return params
	}
	p, ok := params.(map[string]any)
	if !ok {
		return params
	}
	if _, set := p["segment_epoch"]; set {
		return params
	}
	out := make(map[string]any, len(p)+1)
	for k, v := range p {
		out[k] = v
	}
	out["segment_epoch"] = pc.epoch
	return out
}

// leaseClock is the holder's local view of its lease: a monotonic deadline a GC pause cannot stretch. It is set
// from the local clock at the start of each acquire or renewal, which is never later than the database's expiry.
type leaseClock struct {
	mu    sync.Mutex
	until time.Time
}

func (c *leaseClock) extend(from time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := from.Add(logicalLeaseTTL - logicalLeaseOpTimeout); t.After(c.until) {
		c.until = t
	}
}

func (c *leaseClock) valid(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return now.Before(c.until)
}
