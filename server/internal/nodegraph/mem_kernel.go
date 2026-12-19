package nodegraph

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/nodegraphwire"
)

// Commit installs a graph transition and its outbox together. Subscribers can
// read the committed state or start another transition from their callback.
func (g *MemGraph) Commit(ctx context.Context, req CommitRequest) (CommitReceipt, error) {
	g.mu.Lock()
	receipt, err := g.commitLocked(ctx, req)
	subs := slices.Clone(g.subscribers)
	g.mu.Unlock()
	if err != nil {
		return CommitReceipt{}, err
	}
	for _, ev := range req.Events {
		if ev.Timestamp.IsZero() {
			ev.Timestamp = receipt.CommittedAt
		}
		g.publish(ctx, subs, []Event{ev})
	}
	return receipt, nil
}

func (g *MemGraph) commitLocked(ctx context.Context, req CommitRequest) (CommitReceipt, error) {
	if err := ctx.Err(); err != nil {
		return CommitReceipt{}, err
	}
	if err := g.st.checkVersions(req); err != nil {
		return CommitReceipt{}, err
	}
	now := g.graphNow()
	var ack Signal
	if req.Ack != nil {
		var err error
		ack, err = g.liveClaim(*req.Ack, now)
		if err != nil {
			return CommitReceipt{}, err
		}
		if err := g.checkSignalLease(ack, now); err != nil {
			return CommitReceipt{}, err
		}
	}

	// Staged maps share immutable values with the live graph. Queue-only
	// transitions need no graph copy and only newly enqueued keys are staged.
	next := g.st
	if len(req.PutNodes) > 0 {
		next.nodes = maps.Clone(next.nodes)
	}
	if len(req.PutEdges)+len(req.RemoveEdges)+len(req.BumpEpoch) > 0 {
		next.conns = maps.Clone(next.conns)
		next.byTriplet = maps.Clone(next.byTriplet)
	}
	receipt, err := g.stageGraph(ctx, next, req, now)
	if err != nil {
		return CommitReceipt{}, err
	}
	added := make(map[SignalID]Signal, len(req.Signals))
	keys := make(map[IdempotencyKey]SignalID, len(req.Signals))
	for _, s := range req.Signals {
		if err := CheckSignal(s); err != nil {
			return CommitReceipt{}, err
		}
		id := cmp.Or(g.sigByKey[s.IdempotencyKey], keys[s.IdempotencyKey])
		if id == "" {
			id = s.ID
			if id == "" {
				id = SignalID(rand.Text())
			}
			if g.signals[id].ID != "" || added[id].ID != "" {
				return CommitReceipt{}, fmt.Errorf("%w: signal ID %s is already in use", ErrDuplicateSignal, id)
			}
			s.ID, s.State = id, nodegraphwire.SignalPending
			s.CreatedAt, s.UpdatedAt = now, now
			s.LeaseOwner, s.LeaseUntil, s.Generation, s.DeliveredAt = "", time.Time{}, 0, time.Time{}
			if s.DeliverAt.IsZero() {
				s.DeliverAt = now
			}
			added[id], keys[s.IdempotencyKey] = cloneSignal(s), id
		}
		receipt.Signals = append(receipt.Signals, id)
	}
	if err := ctx.Err(); err != nil {
		return CommitReceipt{}, err
	}
	g.st = next
	maps.Copy(g.signals, added)
	maps.Copy(g.sigByKey, keys)
	if req.Ack != nil {
		ack.DeliveredAt = now
		g.finishClaim(ack, nodegraphwire.SignalDelivered, now)
	}
	if receipt.ID == "" {
		receipt.ID = CommitID(rand.Text())
	}
	return receipt, nil
}

func (st memState) checkVersions(req CommitRequest) error {
	for _, check := range req.CheckNodes {
		n, found := st.nodes[check.ID]
		if !revisionMatches(found, check.MustExist, n.Revision, check.ExpectedRevision) {
			return fmt.Errorf("%w: node %s", ErrConflict, check.ID)
		}
	}
	for _, check := range req.CheckEdges {
		id := check.ID
		if id == "" {
			id = st.byTriplet[connTriplet{src: check.Src, dst: check.Dst, kind: check.Kind}]
		}
		e, found := st.conns[id]
		if !revisionMatches(found, check.MustExist || check.ExpectedEpoch != nil, e.Revision, check.ExpectedRevision) {
			return fmt.Errorf("%w: edge %s", ErrConflict, id)
		}
		if check.ExpectedEpoch != nil && Epoch(e.Epoch) != *check.ExpectedEpoch {
			return fmt.Errorf("%w: edge %s", ErrFenced, id)
		}
	}
	return nil
}

// A version implies existence. With no version, MustExist selects an
// existence check or an absence check (create if missing).
func revisionMatches(found, mustExist bool, revision int64, expected *int64) bool {
	if expected != nil {
		return found && revision == *expected
	}
	return found == mustExist
}

func (g *MemGraph) stageGraph(ctx context.Context, st memState, req CommitRequest, now time.Time) (CommitReceipt, error) {
	r := CommitReceipt{ID: req.ID, CommittedAt: now}
	seenNodes := make(map[NodeID]bool, len(req.PutNodes))
	for _, node := range req.PutNodes {
		node.UpdatedAt = now
		saved, _, err := stageNode(st, node, now)
		if err != nil {
			return CommitReceipt{}, err
		}
		if !seenNodes[saved.ID] {
			seenNodes[saved.ID] = true
			r.Nodes = append(r.Nodes, NodeCheck{ID: saved.ID, MustExist: true})
		}
	}

	seenEdges := make(map[ConnectionID]bool, len(req.PutEdges))
	recordEdge := func(id ConnectionID) {
		if !seenEdges[id] {
			seenEdges[id] = true
			r.Edges = append(r.Edges, EdgeCheck{ID: id})
		}
	}
	for _, edge := range req.PutEdges {
		edge.UpdatedAt = now
		saved, _, err := g.stagePutConn(ctx, st, edge, now)
		if err != nil {
			return CommitReceipt{}, err
		}
		recordEdge(saved.ID)
	}
	for _, id := range req.BumpEpoch {
		e, ok := st.conns[id]
		if !ok {
			return CommitReceipt{}, fmt.Errorf("%w: edge %s", ErrNotFound, id)
		}
		if e.Epoch == math.MaxInt64 || e.Revision == math.MaxInt64 {
			return CommitReceipt{}, fmt.Errorf("%w: edge %s version exhausted", ErrConflict, id)
		}
		e.Epoch++
		e.Revision++
		e.UpdatedAt = now
		st.conns[id] = e
		recordEdge(id)
	}
	for _, id := range req.RemoveEdges {
		if _, _, err := g.stageRemoveConn(ctx, st, id, now); err != nil {
			return CommitReceipt{}, err
		}
		recordEdge(id)
	}
	// A receipt is itself a set of checks for the final state, even when a
	// batch changes the same edge more than once or puts and removes it.
	for i, n := range r.Nodes {
		rev := st.nodes[n.ID].Revision
		r.Nodes[i].ExpectedRevision = &rev
	}
	for i, check := range r.Edges {
		if e, ok := st.conns[check.ID]; ok {
			rev := e.Revision
			ep := Epoch(e.Epoch)
			r.Edges[i] = EdgeCheck{ID: e.ID, Src: e.Src, Dst: e.Dst, Kind: e.Kind, MustExist: true,
				ExpectedRevision: &rev, ExpectedEpoch: &ep}
		}
	}
	return r, nil
}

func cloneSignal(s Signal) Signal {
	s.Payload = slices.Clone(s.Payload)
	s.Authority = cloneAuthority(s.Authority)
	return s
}

// checkSignalLease checks a signal's graph grant at both claim and ack. A
// worker may lose that grant while it holds an otherwise current queue claim.
func (g *MemGraph) checkSignalLease(s Signal, now time.Time) error {
	if s.LeaseEdge == "" {
		return nil
	}
	e, ok := g.st.conns[s.LeaseEdge]
	if !ok || Epoch(e.Epoch) != s.Epoch {
		return ErrFenced
	}
	if !connAlive(e, now) {
		return ErrExpired
	}
	return nil
}

func (g *MemGraph) liveClaim(claim Claim, now time.Time) (Signal, error) {
	s, ok := g.signals[claim.SignalID]
	if !ok || s.State != nodegraphwire.SignalLeased || s.Generation != claim.Generation ||
		s.LeaseUntil.IsZero() || !now.Before(s.LeaseUntil) {
		return Signal{}, ErrInvalidClaim
	}
	return s, nil
}

func (g *MemGraph) finishClaim(s Signal, state SignalState, now time.Time) {
	s.State, s.LeaseOwner, s.LeaseUntil, s.UpdatedAt = state, "", time.Time{}, now
	g.signals[s.ID] = s
}

func deliveryOrder(a, b Signal) int {
	return cmp.Or(a.DeliverAt.Compare(b.DeliverAt), cmp.Compare(a.ID, b.ID))
}

// ClaimDue leases pending signals and redelivers expired attempts in delivery order.
func (g *MemGraph) ClaimDue(ctx context.Context, kinds []SignalKind, owner LeaseOwner, limit int, leaseTTL time.Duration) ([]Delivery, error) {
	if owner == "" || leaseTTL <= 0 {
		return nil, fmt.Errorf("nodegraph: a lease requires an owner and a positive duration")
	}
	if limit <= 0 {
		return nil, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := g.graphNow()
	var due []Signal
	for _, s := range g.signals {
		if len(kinds) > 0 && !slices.Contains(kinds, s.Kind) {
			continue
		}
		if (s.State == nodegraphwire.SignalPending && !s.DeliverAt.After(now)) ||
			(s.State == nodegraphwire.SignalLeased && !s.LeaseUntil.IsZero() && !s.LeaseUntil.After(now)) {
			due = append(due, s)
		}
	}
	slices.SortFunc(due, deliveryOrder)
	until := now.Add(leaseTTL)
	var deliveries []Delivery
	for _, s := range due {
		if err := g.checkSignalLease(s, now); err != nil {
			g.finishClaim(s, nodegraphwire.SignalFenced, now)
			continue
		}
		if s.MaxAttempts > 0 && s.Attempts >= s.MaxAttempts {
			g.finishClaim(s, nodegraphwire.SignalDead, now)
			continue
		}
		s.Generation++
		s.Attempts++
		s.State, s.LeaseOwner, s.LeaseUntil, s.UpdatedAt = nodegraphwire.SignalLeased, owner, until, now
		g.signals[s.ID] = s
		deliveries = append(deliveries, Delivery{Signal: cloneSignal(s), LeaseUntil: until,
			Claim: Claim{SignalID: s.ID, Generation: s.Generation}})
		if len(deliveries) == limit {
			break
		}
	}
	return deliveries, nil
}

// RetryAfter releases the current claim and makes it due again after delay.
func (g *MemGraph) RetryAfter(ctx context.Context, claim Claim, delay time.Duration, reason string) error {
	if delay < 0 {
		return fmt.Errorf("nodegraph: negative retry delay")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	now := g.graphNow()
	s, err := g.liveClaim(claim, now)
	if err != nil {
		return err
	}
	state := nodegraphwire.SignalPending
	if s.MaxAttempts > 0 && s.Attempts >= s.MaxAttempts {
		state = nodegraphwire.SignalDead
	}
	s.DeliverAt = now.Add(delay)
	s.LastError = nodegraphwire.SignalFailure{Code: nodegraphwire.SignalFailureRetry, Message: reason}
	g.finishClaim(s, state, now)
	return nil
}

// Discard ends a live claim with a terminal failure or cancellation.
func (g *MemGraph) Discard(ctx context.Context, claim Claim, state SignalState, reason string) error {
	switch state {
	case nodegraphwire.SignalDead, nodegraphwire.SignalCancelled, nodegraphwire.SignalFenced:
	default:
		return fmt.Errorf("nodegraph: invalid discard state %q", state)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	now := g.graphNow()
	s, err := g.liveClaim(claim, now)
	if err != nil {
		return err
	}
	s.LastError = nodegraphwire.SignalFailure{Code: nodegraphwire.SignalFailureDiscard, Message: reason}
	g.finishClaim(s, state, now)
	return nil
}

// ListSignals returns detached copies ordered by delivery time, then signal ID.
func (g *MemGraph) ListSignals(ctx context.Context, f SignalFilter) ([]Signal, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var rows []Signal
	for _, s := range g.signals {
		if (f.Dst != nil && s.Dst != *f.Dst) || (f.Kind != "" && s.Kind != f.Kind) ||
			(f.State != "" && s.State != f.State) || (f.IdempotencyKey != "" && s.IdempotencyKey != f.IdempotencyKey) ||
			(!f.DueBefore.IsZero() && s.DeliverAt.After(f.DueBefore)) {
			continue
		}
		rows = append(rows, s)
	}
	slices.SortFunc(rows, deliveryOrder)
	if f.Limit > 0 && len(rows) > f.Limit {
		rows = rows[:f.Limit]
	}
	for i, s := range rows {
		rows[i] = cloneSignal(s)
	}
	return rows, nil
}
