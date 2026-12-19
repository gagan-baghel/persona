package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/nodegraph"
	"github.com/nwverse/persona/server/internal/nodegraphwire"
)

// Open-vocabulary node and signal kinds owned by the schedule package.
// L0 nodegraph does not hardcode these names; schedule declares them locally.
const (
	GraphNodeKindScheduleWait nodegraphwire.NodeKind = "schedule.wait"

	GraphSignalScheduledRetry    nodegraphwire.SignalKind = "schedule.usage_limit_retry"
	GraphSignalScheduledDispatch nodegraphwire.SignalKind = "schedule.run_dispatch"
	GraphSignalReceiptRecheck    nodegraphwire.SignalKind = "schedule.receipt_recheck"
	GraphSignalFanoutWake        nodegraphwire.SignalKind = "schedule.fanout_wake"
)

// AllDelayedWaitSignalKinds lists the open-vocabulary signal kinds managed by DelayedWaitSignalStore.
func AllDelayedWaitSignalKinds() []nodegraphwire.SignalKind {
	return []nodegraphwire.SignalKind{
		GraphSignalScheduledRetry,
		GraphSignalScheduledDispatch,
		GraphSignalReceiptRecheck,
		GraphSignalFanoutWake,
	}
}

// DelayedWaitSignalStore backs durable DelayedWait items with L0 nodegraph.Kernel signals,
// replacing manual JSON blob CAS with atomic Commit enqueue, exclusive lease claims, and generation fencing.
type DelayedWaitSignalStore struct {
	kernel nodegraph.Kernel
	owner  nodegraphwire.LeaseOwner
}

// NewDelayedWaitSignalStore constructs a DelayedWaitSignalStore over kernel.
func NewDelayedWaitSignalStore(kernel nodegraph.Kernel, owner string) *DelayedWaitSignalStore {
	if owner == "" {
		owner = "schedule"
	}
	return &DelayedWaitSignalStore{
		kernel: kernel,
		owner:  nodegraphwire.LeaseOwner(owner),
	}
}

// DelayedWaitDelivery pairs a decoded DelayedWait with its fenced nodegraph Claim.
type DelayedWaitDelivery struct {
	wait       DelayedWait
	claim      nodegraphwire.Claim
	leaseUntil time.Time
}

func (d DelayedWaitDelivery) Wait() DelayedWait          { return d.wait }
func (d DelayedWaitDelivery) Claim() nodegraphwire.Claim { return d.claim }
func (d DelayedWaitDelivery) LeaseUntil() time.Time      { return d.leaseUntil }

// Enqueue persists w atomically as an idempotent L0 Signal keyed by w.ID and returns its SignalID.
func (s *DelayedWaitSignalStore) Enqueue(ctx context.Context, w DelayedWait) (nodegraphwire.SignalID, error) {
	kind, err := signalKindForDelayedWait(w.Kind)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(w)
	if err != nil {
		return "", fmt.Errorf("encode delayed wait %q: %w", w.ID, err)
	}
	sig := nodegraphwire.Signal{
		Kind:           kind,
		Dst:            delayedWaitNodeID(w),
		DeliverAt:      w.At,
		IdempotencyKey: nodegraphwire.IdempotencyKey("delayed_wait:" + w.ID),
		Payload:        payload,
	}
	receipt, err := s.kernel.Commit(ctx, nodegraphwire.CommitRequest{
		Signals: []nodegraphwire.Signal{sig},
	})
	if err != nil {
		return "", err
	}
	if len(receipt.Signals) == 0 {
		return "", fmt.Errorf("enqueue delayed wait %q returned no signal id", w.ID)
	}
	return receipt.Signals[0], nil
}

// ClaimDue leases up to limit due delayed waits for lease duration.
func (s *DelayedWaitSignalStore) ClaimDue(ctx context.Context, limit int, lease time.Duration) ([]DelayedWaitDelivery, error) {
	deliveries, err := s.kernel.ClaimDue(ctx, AllDelayedWaitSignalKinds(), s.owner, limit, lease)
	if err != nil {
		return nil, err
	}
	out := make([]DelayedWaitDelivery, 0, len(deliveries))
	for _, d := range deliveries {
		var w DelayedWait
		if err := json.Unmarshal(d.Signal.Payload, &w); err != nil {
			return nil, fmt.Errorf("decode delayed wait signal %s: %w", d.Signal.ID, err)
		}
		w.At = d.Signal.DeliverAt
		w.Claim = string(d.Signal.LeaseOwner)
		out = append(out, DelayedWaitDelivery{
			wait:       w,
			claim:      d.Claim,
			leaseUntil: d.LeaseUntil,
		})
	}
	return out, nil
}

// Ack atomically marks a claimed delayed wait as delivered.
func (s *DelayedWaitSignalStore) Ack(ctx context.Context, claim nodegraphwire.Claim) error {
	_, err := s.kernel.Commit(ctx, nodegraphwire.CommitRequest{
		Ack: &claim,
	})
	return err
}

// RetryAfter reschedules a claimed delayed wait after delay, fenced by claim.Generation.
func (s *DelayedWaitSignalStore) RetryAfter(ctx context.Context, claim nodegraphwire.Claim, delay time.Duration, lastErr string) error {
	return s.kernel.RetryAfter(ctx, claim, delay, lastErr)
}

// Cancel discards a claimed delayed wait without redelivery.
func (s *DelayedWaitSignalStore) Cancel(ctx context.Context, claim nodegraphwire.Claim, reason string) error {
	return s.kernel.Discard(ctx, claim, nodegraphwire.SignalCancelled, reason)
}

func signalKindForDelayedWait(k delayedWaitKind) (nodegraphwire.SignalKind, error) {
	switch k {
	case DelayedScheduledRetry:
		return GraphSignalScheduledRetry, nil
	case DelayedScheduledDispatch:
		return GraphSignalScheduledDispatch, nil
	case DelayedReceiptRecheck:
		return GraphSignalReceiptRecheck, nil
	case DelayedFanoutWake:
		return GraphSignalFanoutWake, nil
	default:
		return "", fmt.Errorf("unsupported delayed wait kind %q", k)
	}
}

func delayedWaitNodeID(w DelayedWait) nodegraphwire.NodeID {
	if w.Receipt != nil && w.Receipt.MachineID != "" && w.Receipt.SessionID != "" {
		return nodegraphwire.NewNodeID("session", nodegraphwire.ScopeID(w.Receipt.MachineID), nodegraphwire.EntityID(w.Receipt.SessionID))
	}
	if w.Fanout != nil && w.Fanout.Target != "" {
		return nodegraphwire.NewNodeID("conversation", nodegraphwire.ScopeID(w.Fanout.MachineID), nodegraphwire.EntityID(w.Fanout.Target))
	}
	return nodegraphwire.NewNodeID(GraphNodeKindScheduleWait, "", nodegraphwire.EntityID(w.ID))
}
