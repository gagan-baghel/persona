package nodegraph

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/clock"
	"github.com/nwverse/persona/server/internal/nodegraphwire"
)

// GraphIndexBacking is the minimal Postgres storage port implemented by *db.NodeGraphStore.
type GraphIndexBacking interface {
	GetGraphNode(ctx context.Context, id nodegraphwire.NodeID) (*nodegraphwire.Node, error)
	ListGraphNodes(ctx context.Context, filter nodegraphwire.NodeFilter) ([]nodegraphwire.Node, error)
	UpsertGraphNode(ctx context.Context, node nodegraphwire.Node) (nodegraphwire.Node, error)
	ListGraphConnections(ctx context.Context, filter nodegraphwire.ConnFilter) ([]nodegraphwire.Connection, error)
	PutGraphConnection(ctx context.Context, conn nodegraphwire.Connection) (nodegraphwire.Connection, error)
	RemoveGraphConnection(ctx context.Context, id nodegraphwire.ConnectionID) error
	RemoveGraphConnections(ctx context.Context, filter nodegraphwire.ConnFilter) error
	GraphGrantEdges(ctx context.Context, ids []nodegraphwire.ConnectionID) ([]nodegraphwire.Connection, error)
	CommitGraph(ctx context.Context, req nodegraphwire.CommitRequest, now time.Time) (nodegraphwire.CommitReceipt, error)
	ClaimDueSignals(ctx context.Context, kinds []nodegraphwire.SignalKind, owner nodegraphwire.LeaseOwner, limit int, lease time.Duration, now time.Time) ([]nodegraphwire.Delivery, error)
	RetrySignalAfter(ctx context.Context, claim nodegraphwire.Claim, delay time.Duration, reason string, now time.Time) error
	DiscardSignal(ctx context.Context, claim nodegraphwire.Claim, state nodegraphwire.SignalState, reason string, now time.Time) error
	ListGraphSignals(ctx context.Context, filter nodegraphwire.SignalFilter) ([]nodegraphwire.Signal, error)
}

// StoreAdapter implements Kernel over a GraphIndexBacking (e.g. *db.NodeGraphStore),
// falling back to MemGraph when backing is nil.
type StoreAdapter struct {
	clock   clock.Clock
	backing GraphIndexBacking
	mem     *MemGraph
}

// NewStoreAdapter constructs a StoreAdapter using the system clock.
func NewStoreAdapter(backing GraphIndexBacking) *StoreAdapter {
	return NewStoreAdapterWithClock(backing, clock.System{})
}

// NewStoreAdapterWithClock constructs a StoreAdapter with an explicit clock.
func NewStoreAdapterWithClock(backing GraphIndexBacking, c clock.Clock) *StoreAdapter {
	if c == nil {
		c = clock.System{}
	}
	return &StoreAdapter{clock: c, backing: backing, mem: NewMemGraphWithClock(c)}
}

var _ Kernel = (*StoreAdapter)(nil)

func (s *StoreAdapter) Clock() clock.Clock { return s.clock }
func (s *StoreAdapter) now() time.Time     { return s.mem.graphNow() }

func (s *StoreAdapter) GetNode(ctx context.Context, id nodegraphwire.NodeID) (*nodegraphwire.Node, error) {
	if s.backing == nil {
		return s.mem.GetNode(ctx, id)
	}
	return s.backing.GetGraphNode(ctx, id)
}

func (s *StoreAdapter) ListNodes(ctx context.Context, filter nodegraphwire.NodeFilter) ([]nodegraphwire.Node, error) {
	if s.backing == nil {
		return s.mem.ListNodes(ctx, filter)
	}
	return s.backing.ListGraphNodes(ctx, filter)
}

func (s *StoreAdapter) ListConnections(ctx context.Context, filter nodegraphwire.ConnFilter) ([]nodegraphwire.Connection, error) {
	if s.backing == nil {
		return s.mem.ListConnections(ctx, filter)
	}
	return s.backing.ListGraphConnections(ctx, filter)
}

func (s *StoreAdapter) Can(ctx context.Context, src, dst nodegraphwire.NodeID, action nodegraphwire.Action) (nodegraphwire.Decision, error) {
	return evalPolicyHooks(ctx, s, s.mem.snapshotPolicyHooks(), src, dst, action)
}

func (s *StoreAdapter) Decorate(ctx context.Context, ids []nodegraphwire.NodeID) (map[nodegraphwire.NodeID][]nodegraphwire.NodeDecoration, error) {
	return runDecorators(ctx, s.mem.snapshotDecorators(), ids)
}

func (s *StoreAdapter) UpsertNode(ctx context.Context, node nodegraphwire.Node) (nodegraphwire.Node, error) {
	if s.backing == nil {
		return s.mem.UpsertNode(ctx, node)
	}
	prev, err := s.backing.GetGraphNode(ctx, node.ID)
	if err != nil {
		return nodegraphwire.Node{}, err
	}
	saved, err := s.backing.UpsertGraphNode(ctx, node)
	if err != nil {
		return nodegraphwire.Node{}, err
	}
	kind := nodegraphwire.NodeUpserted
	if prev != nil && prev.State != saved.State {
		kind = nodegraphwire.NodeStateChanged
	}
	s.Emit(ctx, nodegraphwire.Event{Kind: kind, Timestamp: s.now(), NodeID: saved.ID})
	return saved, nil
}

func (s *StoreAdapter) PutConnection(ctx context.Context, conn nodegraphwire.Connection) (nodegraphwire.Connection, error) {
	if s.backing == nil {
		return s.mem.PutConnection(ctx, conn)
	}
	if err := CheckConnection(conn); err != nil {
		return nodegraphwire.Connection{}, err
	}
	existing, err := s.backing.ListGraphConnections(ctx, nodegraphwire.ConnFilter{
		Src:            &conn.Src,
		Dst:            &conn.Dst,
		Kind:           conn.Kind,
		IncludeExpired: true,
	})
	if err != nil {
		return nodegraphwire.Connection{}, err
	}
	var replaced *nodegraphwire.Connection
	if len(existing) > 0 && conn.ID != "" && conn.ID != existing[0].ID {
		if err := s.mem.validateRemoveWithReader(ctx, s, existing[0]); err != nil {
			return nodegraphwire.Connection{}, err
		}
		cp := existing[0]
		replaced = &cp
	}
	if err := s.mem.validatePutWithReader(ctx, s, conn); err != nil {
		return nodegraphwire.Connection{}, err
	}
	saved, err := s.backing.PutGraphConnection(ctx, conn)
	if err != nil {
		return nodegraphwire.Connection{}, err
	}
	now := s.now()
	if replaced != nil {
		s.Emit(ctx, connEvent(nodegraphwire.ConnectionRemoved, *replaced, now))
	}
	s.Emit(ctx, connEvent(nodegraphwire.ConnectionPut, saved, now))
	return saved, nil
}

func (s *StoreAdapter) RemoveConnection(ctx context.Context, id nodegraphwire.ConnectionID) error {
	if s.backing == nil {
		return s.mem.RemoveConnection(ctx, id)
	}
	existing, err := s.backing.GraphGrantEdges(ctx, []nodegraphwire.ConnectionID{id})
	if err != nil {
		return err
	}
	for _, c := range existing {
		if err := s.mem.validateRemoveWithReader(ctx, s, c); err != nil {
			return err
		}
	}
	if err := s.backing.RemoveGraphConnection(ctx, id); err != nil {
		return err
	}
	now := s.now()
	for _, c := range existing {
		s.Emit(ctx, connEvent(nodegraphwire.ConnectionRemoved, c, now))
	}
	return nil
}

func (s *StoreAdapter) RemoveConnections(ctx context.Context, filter nodegraphwire.ConnFilter) error {
	if s.backing == nil {
		return s.mem.RemoveConnections(ctx, filter)
	}
	query := filter
	query.IncludeExpired = true
	targets, err := s.backing.ListGraphConnections(ctx, query)
	if err != nil {
		return err
	}
	for _, c := range targets {
		if err := s.mem.validateRemoveWithReader(ctx, s, c); err != nil {
			return err
		}
	}
	if err := s.backing.RemoveGraphConnections(ctx, filter); err != nil {
		return err
	}
	now := s.now()
	for _, c := range targets {
		s.Emit(ctx, connEvent(nodegraphwire.ConnectionRemoved, c, now))
	}
	return nil
}

func (s *StoreAdapter) Emit(ctx context.Context, ev nodegraphwire.Event) { s.mem.Emit(ctx, ev) }
func (s *StoreAdapter) RegisterSubscriber(sub Subscriber)                { s.mem.RegisterSubscriber(sub) }
func (s *StoreAdapter) RegisterConstraint(c Constraint)                  { s.mem.RegisterConstraint(c) }
func (s *StoreAdapter) RegisterDecorator(d Decorator)                    { s.mem.RegisterDecorator(d) }
func (s *StoreAdapter) RegisterPolicyHook(h PolicyHook)                  { s.mem.RegisterPolicyHook(h) }

func (s *StoreAdapter) Commit(ctx context.Context, req CommitRequest) (CommitReceipt, error) {
	if s.backing == nil {
		return s.mem.Commit(ctx, req)
	}
	for _, edge := range req.PutEdges {
		if err := CheckConnection(edge); err != nil {
			return CommitReceipt{}, err
		}
		if err := s.mem.validatePutWithReader(ctx, s, edge); err != nil {
			return CommitReceipt{}, err
		}
	}
	if len(req.RemoveEdges) > 0 {
		existing, err := s.backing.GraphGrantEdges(ctx, req.RemoveEdges)
		if err != nil {
			return CommitReceipt{}, err
		}
		for _, c := range existing {
			if err := s.mem.validateRemoveWithReader(ctx, s, c); err != nil {
				return CommitReceipt{}, err
			}
		}
	}
	receipt, err := s.backing.CommitGraph(ctx, req, s.now())
	if err != nil {
		return CommitReceipt{}, err
	}
	for _, ev := range req.Events {
		if ev.Timestamp.IsZero() {
			ev.Timestamp = receipt.CommittedAt
		}
		s.Emit(ctx, ev)
	}
	return receipt, nil
}

func (s *StoreAdapter) ClaimDue(ctx context.Context, kinds []SignalKind, owner LeaseOwner, limit int, lease time.Duration) ([]Delivery, error) {
	if s.backing == nil {
		return s.mem.ClaimDue(ctx, kinds, owner, limit, lease)
	}
	return s.backing.ClaimDueSignals(ctx, kinds, owner, limit, lease, s.now())
}

func (s *StoreAdapter) RetryAfter(ctx context.Context, claim Claim, delay time.Duration, reason string) error {
	if s.backing == nil {
		return s.mem.RetryAfter(ctx, claim, delay, reason)
	}
	return s.backing.RetrySignalAfter(ctx, claim, delay, reason, s.now())
}

func (s *StoreAdapter) Discard(ctx context.Context, claim Claim, state SignalState, reason string) error {
	if s.backing == nil {
		return s.mem.Discard(ctx, claim, state, reason)
	}
	return s.backing.DiscardSignal(ctx, claim, state, reason, s.now())
}

func (s *StoreAdapter) ListSignals(ctx context.Context, filter SignalFilter) ([]Signal, error) {
	if s.backing == nil {
		return s.mem.ListSignals(ctx, filter)
	}
	return s.backing.ListGraphSignals(ctx, filter)
}

func (s *StoreAdapter) Verify(ctx context.Context, auth Authority) (Decision, error) {
	if s.backing == nil {
		return s.mem.Verify(ctx, auth)
	}
	ids := make([]ConnectionID, 0, len(auth.Chain))
	for _, hop := range auth.Chain {
		ids = append(ids, hop.Edge)
	}
	edges, err := s.backing.GraphGrantEdges(ctx, ids)
	if err != nil {
		return Decision{}, err
	}
	byID := make(map[ConnectionID]Connection, len(edges))
	for _, e := range edges {
		byID[e.ID] = e
	}
	return verifyGrantChain(auth, byID, s.now())
}
