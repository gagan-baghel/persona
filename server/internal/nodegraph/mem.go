package nodegraph

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/clock"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/nodegraphwire"
)

type connTriplet struct {
	src  nodegraphwire.NodeID
	dst  nodegraphwire.NodeID
	kind nodegraphwire.ConnectionKind
}

// memState is one consistent view of the graph's nodes and connections. Values in the maps are never mutated in
// place, so a commit can stage its writes in shallow copies of the affected maps.
type memState struct {
	nodes     map[nodegraphwire.NodeID]nodegraphwire.Node
	conns     map[nodegraphwire.ConnectionID]nodegraphwire.Connection
	byTriplet map[connTriplet]nodegraphwire.ConnectionID
}

func newMemState() memState {
	return memState{
		nodes:     make(map[nodegraphwire.NodeID]nodegraphwire.Node),
		conns:     make(map[nodegraphwire.ConnectionID]nodegraphwire.Connection),
		byTriplet: make(map[connTriplet]nodegraphwire.ConnectionID),
	}
}

type clockBox struct{ c clock.Clock }

// MemGraph is a thread-safe in-memory implementation of Kernel and HookSink.
// It never holds its internal mutex across Subscriber, Decorator, or PolicyHook callbacks.
type MemGraph struct {
	mu          sync.RWMutex
	st          memState
	signals     map[nodegraphwire.SignalID]nodegraphwire.Signal
	sigByKey    map[nodegraphwire.IdempotencyKey]nodegraphwire.SignalID
	constraints []Constraint
	subscribers []Subscriber
	decorators  []Decorator
	policyHooks []PolicyHook
	clk         atomic.Pointer[clockBox]
	seq         atomic.Int64
}

// NewMemGraph constructs an empty thread-safe MemGraph reading the machine's clock.
func NewMemGraph() *MemGraph { return NewMemGraphWithClock(clock.System{}) }

// NewMemGraphWithClock constructs an empty thread-safe MemGraph reading c; a nil c is the machine's clock.
func NewMemGraphWithClock(c clock.Clock) *MemGraph {
	g := &MemGraph{
		st:       newMemState(),
		signals:  make(map[nodegraphwire.SignalID]nodegraphwire.Signal),
		sigByKey: make(map[nodegraphwire.IdempotencyKey]nodegraphwire.SignalID),
	}
	g.SetClock(c)
	return g
}

// SetClock replaces the graph's clock; a nil c is the machine's clock.
func (g *MemGraph) SetClock(c clock.Clock) {
	if c == nil {
		c = clock.System{}
	}
	g.clk.Store(&clockBox{c: c})
}

// Clock returns the graph's authoritative clock.
func (g *MemGraph) Clock() clock.Clock {
	if b := g.clk.Load(); b != nil {
		return b.c
	}
	return clock.System{}
}

func (g *MemGraph) graphNow() time.Time { return clockTime(g.Clock()) }

// RegisterConstraint registers c to validate connection puts and removals.
func (g *MemGraph) RegisterConstraint(c Constraint) {
	if c == nil {
		return
	}
	name := ""
	if named, ok := c.(interface{ Name() string }); ok {
		name = named.Name()
	}
	typeName := fmt.Sprintf("%T", c)
	g.mu.Lock()
	for _, existing := range g.constraints {
		if name != "" {
			if en, ok := existing.(interface{ Name() string }); ok && en.Name() == name {
				g.mu.Unlock()
				return
			}
			continue
		}
		if fmt.Sprintf("%T", existing) == typeName {
			g.mu.Unlock()
			return
		}
	}
	g.constraints = append(g.constraints, c)
	g.mu.Unlock()
}

// RegisterSubscriber registers s to receive graph events outside MemGraph.mu.
func (g *MemGraph) RegisterSubscriber(s Subscriber) {
	if s == nil {
		return
	}
	g.mu.Lock()
	for _, existing := range g.subscribers {
		if existing.Name() == s.Name() && s.Name() != "" {
			g.mu.Unlock()
			return
		}
	}
	g.subscribers = append(g.subscribers, s)
	g.mu.Unlock()
}

// RegisterDecorator registers d to annotate nodes on Decorate calls.
func (g *MemGraph) RegisterDecorator(d Decorator) {
	if d == nil {
		return
	}
	g.mu.Lock()
	for _, existing := range g.decorators {
		if existing.Key() == d.Key() && d.Key() != "" {
			g.mu.Unlock()
			return
		}
	}
	g.decorators = append(g.decorators, d)
	g.mu.Unlock()
}

type namedPolicyHook interface {
	Name() string
}

// RegisterPolicyHook registers p to evaluate authorization queries in Can.
func (g *MemGraph) RegisterPolicyHook(p PolicyHook) {
	if p == nil {
		return
	}
	g.mu.Lock()
	if np, ok := p.(namedPolicyHook); ok && np.Name() != "" {
		for _, existing := range g.policyHooks {
			if ep, ok := existing.(namedPolicyHook); ok && ep.Name() == np.Name() {
				g.mu.Unlock()
				return
			}
		}
	}
	g.policyHooks = append(g.policyHooks, p)
	g.mu.Unlock()
}

// GetNode returns a cloned copy of the node with id, or nil if absent.
func (g *MemGraph) GetNode(_ context.Context, id nodegraphwire.NodeID) (*nodegraphwire.Node, error) {
	g.mu.RLock()
	n, ok := g.st.nodes[id]
	g.mu.RUnlock()
	if !ok {
		return nil, nil
	}
	cp := cloneNode(n)
	return &cp, nil
}

// ListNodes returns all nodes matching filter in deterministic ID order.
func (g *MemGraph) ListNodes(_ context.Context, filter nodegraphwire.NodeFilter) ([]nodegraphwire.Node, error) {
	g.mu.RLock()
	out := listNodes(g.st, filter)
	g.mu.RUnlock()
	return out, nil
}

// ListConnections returns the connections matching filter in deterministic ID order. Connections whose ExpiresAt is
// at or before the graph clock's now are left out unless filter.IncludeExpired is set.
func (g *MemGraph) ListConnections(_ context.Context, filter nodegraphwire.ConnFilter) ([]nodegraphwire.Connection, error) {
	g.mu.RLock()
	now := g.graphNow()
	out := listConns(g.st, filter, now)
	g.mu.RUnlock()
	return out, nil
}

// Can evaluates action from src to dst against registered PolicyHooks; expired connections take no part.
func (g *MemGraph) Can(ctx context.Context, src, dst nodegraphwire.NodeID, action nodegraphwire.Action) (nodegraphwire.Decision, error) {
	return evalPolicyHooks(ctx, g, g.snapshotPolicyHooks(), src, dst, action)
}

// Decorate runs registered Decorators for ids outside MemGraph.mu.
func (g *MemGraph) Decorate(ctx context.Context, ids []nodegraphwire.NodeID) (map[nodegraphwire.NodeID][]nodegraphwire.NodeDecoration, error) {
	return runDecorators(ctx, g.snapshotDecorators(), ids)
}

// UpsertNode inserts or updates node, bumping its Revision, and notifies subscribers outside MemGraph.mu.
func (g *MemGraph) UpsertNode(ctx context.Context, node nodegraphwire.Node) (nodegraphwire.Node, error) {
	g.mu.Lock()
	now := g.graphNow()
	saved, ev, err := stageNode(g.st, node, now)
	if err != nil {
		g.mu.Unlock()
		return nodegraphwire.Node{}, err
	}
	subs := slices.Clone(g.subscribers)
	g.mu.Unlock()
	g.publish(ctx, subs, []nodegraphwire.Event{ev})
	return saved, nil
}

// PutConnection validates constraints, persists conn atomically, and notifies subscribers outside MemGraph.mu.
// For single-target functional edges (ConnParent, ConnBelongsTo), any previous edge of the same kind from conn.Src
// to a different Dst is validated for removal and replaced atomically. A non-zero conn.Epoch below the stored
// connection's Epoch is fenced (ErrFenced); a zero Epoch keeps the stored one.
func (g *MemGraph) PutConnection(ctx context.Context, conn nodegraphwire.Connection) (nodegraphwire.Connection, error) {
	g.mu.Lock()
	now := g.graphNow()
	next, evs, err := g.stagePutConn(ctx, g.st, conn, now)
	if err != nil {
		g.mu.Unlock()
		return nodegraphwire.Connection{}, err
	}
	subs := slices.Clone(g.subscribers)
	g.mu.Unlock()
	g.publish(ctx, subs, evs)
	return next, nil
}

// RemoveConnection validates removal constraints and deletes the connection with id.
func (g *MemGraph) RemoveConnection(ctx context.Context, id nodegraphwire.ConnectionID) error {
	g.mu.Lock()
	now := g.graphNow()
	ev, ok, err := g.stageRemoveConn(ctx, g.st, id, now)
	if err != nil || !ok {
		g.mu.Unlock()
		return err
	}
	subs := slices.Clone(g.subscribers)
	g.mu.Unlock()
	g.publish(ctx, subs, []nodegraphwire.Event{ev})
	return nil
}

// RemoveConnections validates removal constraints and deletes all connections matching filter, expired ones included.
func (g *MemGraph) RemoveConnections(ctx context.Context, filter nodegraphwire.ConnFilter) error {
	g.mu.Lock()
	now := g.graphNow()
	lr := g.readerOver(g.st, now)
	var targets []nodegraphwire.Connection
	for _, c := range g.st.conns {
		if matchesConnFilter(c, filter) {
			if err := g.validateRemoveLocked(ctx, lr, c); err != nil {
				g.mu.Unlock()
				return err
			}
			targets = append(targets, c)
		}
	}
	slices.SortFunc(targets, func(a, b nodegraphwire.Connection) int { return cmp.Compare(a.ID, b.ID) })
	evs := make([]nodegraphwire.Event, 0, len(targets))
	for _, c := range targets {
		g.st.dropConn(c)
		evs = append(evs, connEvent(nodegraphwire.ConnectionRemoved, c, now))
	}
	subs := slices.Clone(g.subscribers)
	g.mu.Unlock()
	g.publish(ctx, subs, evs)
	return nil
}

// Emit delivers ev to all registered Subscribers outside MemGraph.mu.
func (g *MemGraph) Emit(ctx context.Context, ev nodegraphwire.Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = g.graphNow()
	}
	g.publish(ctx, g.snapshotSubscribers(), []nodegraphwire.Event{ev})
}

// publish stamps each event with the next sequence number (and an ID when it has none) and notifies subs in order.
// Callers never hold MemGraph.mu.
func (g *MemGraph) publish(ctx context.Context, subs []Subscriber, evs []nodegraphwire.Event) {
	for _, ev := range evs {
		ev.Seq = g.seq.Add(1)
		if ev.ID == "" {
			ev.ID = nodegraphwire.EventID(fmt.Sprintf("gev_%d", ev.Seq))
		}
		g.notifySubscribers(ctx, subs, ev)
	}
}

func (g *MemGraph) nextEventID() nodegraphwire.EventID {
	return nodegraphwire.EventID(fmt.Sprintf("gev_%d", g.seq.Load()+1))
}

// cloneMemConnection returns a detached copy of c.
func cloneMemConnection(c Connection) Connection {
	return cloneConn(c)
}

func connEvent(kind nodegraphwire.EventKind, c nodegraphwire.Connection, now time.Time) nodegraphwire.Event {
	cp := cloneMemConnection(c)
	return nodegraphwire.Event{Kind: kind, Timestamp: now, NodeID: cp.Src, Conn: &cp}
}

// stageNode applies node to st (bumping its Revision) and returns the saved node and its event.
func stageNode(st memState, node nodegraphwire.Node, now time.Time) (nodegraphwire.Node, nodegraphwire.Event, error) {
	if err := CheckNode(node); err != nil {
		return nodegraphwire.Node{}, nodegraphwire.Event{}, err
	}
	prev, existed := st.nodes[node.ID]
	saved := cloneNode(node)
	if saved.Kind == "" {
		saved.Kind = saved.ID.Kind
	}
	if existed && !prev.CreatedAt.IsZero() {
		saved.CreatedAt = prev.CreatedAt
	} else if saved.CreatedAt.IsZero() {
		saved.CreatedAt = now
	}
	if saved.UpdatedAt.IsZero() {
		saved.UpdatedAt = now
	}
	if existed {
		if prev.Revision == math.MaxInt64 {
			return Node{}, Event{}, fmt.Errorf("%w: node revision exhausted", ErrConflict)
		}
		saved.Revision = prev.Revision + 1
	} else if saved.Revision <= 0 {
		saved.Revision = 1
	}
	st.nodes[saved.ID] = cloneNode(saved)
	kind := nodegraphwire.NodeUpserted
	if existed && prev.State != saved.State {
		kind = nodegraphwire.NodeStateChanged
	}
	return saved, nodegraphwire.Event{Kind: kind, Timestamp: now, NodeID: saved.ID}, nil
}

// stagePutConn validates conn against st and applies it there; st is unchanged when it returns an error.
func (g *MemGraph) stagePutConn(ctx context.Context, st memState, conn nodegraphwire.Connection, now time.Time) (nodegraphwire.Connection, []nodegraphwire.Event, error) {
	if err := CheckConnection(conn); err != nil {
		return nodegraphwire.Connection{}, nil, err
	}
	if conn.Epoch < 0 {
		return Connection{}, nil, fmt.Errorf("%w: negative edge epoch", ErrFenced)
	}
	lr := g.readerOver(st, now)
	var replaced []nodegraphwire.Connection

	next := cloneMemConnection(conn)
	triplet := connTriplet{src: next.Src, dst: next.Dst, kind: next.Kind}
	if prevID, ok := st.byTriplet[triplet]; ok {
		prev := st.conns[prevID]
		if next.ID == "" {
			next.ID = prev.ID
		} else if next.ID != prev.ID {
			// An explicit replacement retires the old ID and its grants.
			if err := g.validateRemoveLocked(ctx, lr, prev); err != nil {
				return Connection{}, nil, err
			}
			replaced = append(replaced, prev)
		}
		if prev.CreatedAt.IsZero() {
			next.CreatedAt = now
		} else {
			next.CreatedAt = prev.CreatedAt
		}
		if prev.Revision == math.MaxInt64 {
			return Connection{}, nil, fmt.Errorf("%w: edge revision exhausted", ErrConflict)
		}
		next.Revision = prev.Revision + 1
		switch {
		case next.Epoch == 0:
			next.Epoch = prev.Epoch
		case next.Epoch < prev.Epoch:
			return nodegraphwire.Connection{}, nil, fmt.Errorf("%w: connection %s epoch %d is behind %d", ErrFenced, prev.ID, next.Epoch, prev.Epoch)
		}
	} else {
		if next.ID == "" {
			next.ID = defaultConnectionID(next.Src, next.Kind, next.Dst)
		}
		if next.CreatedAt.IsZero() {
			next.CreatedAt = now
		}
		if next.Revision <= 0 {
			next.Revision = 1
		}
	}
	if other, ok := st.conns[next.ID]; ok && (other.Src != next.Src || other.Dst != next.Dst || other.Kind != next.Kind) {
		return Connection{}, nil, fmt.Errorf("%w: connection id %s belongs to another edge", ErrConflict, next.ID)
	}
	if next.UpdatedAt.IsZero() {
		next.UpdatedAt = now
	}
	if err := g.validatePutLocked(ctx, lr, next); err != nil {
		return nodegraphwire.Connection{}, nil, err
	}
	evs := make([]nodegraphwire.Event, 0, len(replaced)+1)
	for _, old := range replaced {
		st.dropConn(old)
		evs = append(evs, connEvent(nodegraphwire.ConnectionRemoved, old, now))
	}
	st.conns[next.ID] = cloneMemConnection(next)
	st.byTriplet[triplet] = next.ID
	evs = append(evs, connEvent(nodegraphwire.ConnectionPut, next, now))
	return next, evs, nil
}

// stageRemoveConn validates and removes the connection id from st; ok is false when it is absent.
func (g *MemGraph) stageRemoveConn(ctx context.Context, st memState, id nodegraphwire.ConnectionID, now time.Time) (nodegraphwire.Event, bool, error) {
	prev, ok := st.conns[id]
	if !ok {
		return nodegraphwire.Event{}, false, nil
	}
	if err := g.validateRemoveLocked(ctx, g.readerOver(st, now), prev); err != nil {
		return nodegraphwire.Event{}, false, err
	}
	st.dropConn(prev)
	return connEvent(nodegraphwire.ConnectionRemoved, prev, now), true, nil
}

func (s memState) dropConn(c nodegraphwire.Connection) {
	delete(s.conns, c.ID)
	triplet := connTriplet{src: c.Src, dst: c.Dst, kind: c.Kind}
	if s.byTriplet[triplet] == c.ID {
		delete(s.byTriplet, triplet)
	}
}

func listNodes(st memState, filter nodegraphwire.NodeFilter) []nodegraphwire.Node {
	var out []nodegraphwire.Node
	for _, n := range st.nodes {
		if matchesNodeFilter(n, filter) {
			out = append(out, cloneNode(n))
		}
	}
	slices.SortFunc(out, func(a, b nodegraphwire.Node) int {
		return cmp.Compare(a.ID.String(), b.ID.String())
	})
	return out
}

func listConns(st memState, filter nodegraphwire.ConnFilter, now time.Time) []nodegraphwire.Connection {
	var out []nodegraphwire.Connection
	for _, c := range st.conns {
		if matchesConnFilter(c, filter) && (filter.IncludeExpired || connAlive(c, now)) {
			out = append(out, cloneMemConnection(c))
		}
	}
	slices.SortFunc(out, func(a, b nodegraphwire.Connection) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func (g *MemGraph) validatePutLocked(ctx context.Context, r Reader, next nodegraphwire.Connection) error {
	for _, c := range g.constraints {
		if slices.Contains(c.Kinds(), next.Kind) {
			if err := c.ValidatePut(ctx, r, cloneMemConnection(next)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *MemGraph) validateRemoveLocked(ctx context.Context, r Reader, prev nodegraphwire.Connection) error {
	for _, c := range g.constraints {
		if slices.Contains(c.Kinds(), prev.Kind) {
			if err := c.ValidateRemove(ctx, r, cloneMemConnection(prev)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *MemGraph) validatePutWithReader(ctx context.Context, r Reader, next nodegraphwire.Connection) error {
	g.mu.RLock()
	constraints := slices.Clone(g.constraints)
	g.mu.RUnlock()
	for _, c := range constraints {
		if slices.Contains(c.Kinds(), next.Kind) {
			if err := c.ValidatePut(ctx, r, cloneMemConnection(next)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *MemGraph) validateRemoveWithReader(ctx context.Context, r Reader, prev nodegraphwire.Connection) error {
	g.mu.RLock()
	constraints := slices.Clone(g.constraints)
	g.mu.RUnlock()
	for _, c := range constraints {
		if slices.Contains(c.Kinds(), prev.Kind) {
			if err := c.ValidateRemove(ctx, r, cloneMemConnection(prev)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *MemGraph) snapshotSubscribers() []Subscriber {
	g.mu.RLock()
	subs := slices.Clone(g.subscribers)
	g.mu.RUnlock()
	return subs
}

func (g *MemGraph) snapshotDecorators() []Decorator {
	g.mu.RLock()
	decs := slices.Clone(g.decorators)
	g.mu.RUnlock()
	return decs
}

func (g *MemGraph) snapshotPolicyHooks() []PolicyHook {
	g.mu.RLock()
	hooks := slices.Clone(g.policyHooks)
	g.mu.RUnlock()
	return hooks
}

func (g *MemGraph) notifySubscribers(ctx context.Context, subs []Subscriber, ev nodegraphwire.Event) {
	for _, s := range subs {
		copy := ev
		copy.Payload = slices.Clone(ev.Payload)
		if ev.Conn != nil {
			cp := cloneMemConnection(*ev.Conn)
			copy.Conn = &cp
		}
		s.OnGraphEvent(ctx, copy)
	}
}

func (g *MemGraph) readerOver(st memState, now time.Time) *lockedMemReader {
	return &lockedMemReader{g: g, st: st, now: now}
}

// lockedMemReader serves Reader queries over st while MemGraph.mu is already held by the caller; st may be a
// Commit's staged state.
type lockedMemReader struct {
	g   *MemGraph
	st  memState
	now time.Time
}

func (r *lockedMemReader) GetNode(_ context.Context, id nodegraphwire.NodeID) (*nodegraphwire.Node, error) {
	n, ok := r.st.nodes[id]
	if !ok {
		return nil, nil
	}
	cp := cloneNode(n)
	return &cp, nil
}

func (r *lockedMemReader) ListNodes(_ context.Context, filter nodegraphwire.NodeFilter) ([]nodegraphwire.Node, error) {
	return listNodes(r.st, filter), nil
}

func (r *lockedMemReader) ListConnections(_ context.Context, filter nodegraphwire.ConnFilter) ([]nodegraphwire.Connection, error) {
	return listConns(r.st, filter, r.now), nil
}

func (r *lockedMemReader) Can(ctx context.Context, src, dst nodegraphwire.NodeID, action nodegraphwire.Action) (nodegraphwire.Decision, error) {
	return evalPolicyHooks(ctx, r, r.g.policyHooks, src, dst, action)
}

func (r *lockedMemReader) Decorate(ctx context.Context, ids []nodegraphwire.NodeID) (map[nodegraphwire.NodeID][]nodegraphwire.NodeDecoration, error) {
	return runDecorators(ctx, r.g.decorators, ids)
}

func evalPolicyHooks(ctx context.Context, r Reader, hooks []PolicyHook, src, dst nodegraphwire.NodeID, action nodegraphwire.Action) (nodegraphwire.Decision, error) {
	for _, h := range hooks {
		if !slices.Contains(h.Actions(), action) {
			continue
		}
		d, handled, err := h.Evaluate(ctx, r, src, dst, action)
		if err != nil {
			return nodegraphwire.Decision{}, err
		}
		if handled {
			return d, nil
		}
	}
	return nodegraphwire.Decision{Allowed: true}, nil
}

func runDecorators(ctx context.Context, decs []Decorator, ids []nodegraphwire.NodeID) (map[nodegraphwire.NodeID][]nodegraphwire.NodeDecoration, error) {
	out := make(map[nodegraphwire.NodeID][]nodegraphwire.NodeDecoration)
	if len(ids) == 0 || len(decs) == 0 {
		return out, nil
	}
	for _, d := range decs {
		byID, err := d.DecorateNodes(ctx, ids)
		if err != nil {
			return nil, err
		}
		key := d.Key()
		for id, payload := range byID {
			out[id] = append(out[id], nodegraphwire.NodeDecoration{
				Key:     key,
				Payload: append(nodegraphwire.OpaqueJSON(nil), payload...),
			})
		}
	}
	return out, nil
}

func matchesNodeFilter(n nodegraphwire.Node, filter nodegraphwire.NodeFilter) bool {
	if filter.Kind != "" && n.Kind != filter.Kind {
		return false
	}
	if filter.Scope != "" && n.ID.Scope != filter.Scope {
		return false
	}
	for k, v := range filter.Labels {
		got, ok := n.Labels[k]
		if !ok || got != v {
			return false
		}
	}
	return true
}

// matchesConnFilter matches Kind, Src, Dst and MinEpoch; expiry needs a clock and is checked by connAlive.
func matchesConnFilter(c nodegraphwire.Connection, filter nodegraphwire.ConnFilter) bool {
	if filter.Kind != "" && c.Kind != filter.Kind {
		return false
	}
	if filter.Src != nil && c.Src != *filter.Src {
		return false
	}
	if filter.Dst != nil && c.Dst != *filter.Dst {
		return false
	}
	if filter.MinEpoch > 0 && c.Epoch < filter.MinEpoch {
		return false
	}
	return true
}

// connAlive reports whether c has not expired at now: a zero ExpiresAt never expires, and ExpiresAt <= now has.
func connAlive(c nodegraphwire.Connection, now time.Time) bool {
	return c.ExpiresAt.IsZero() || now.Before(c.ExpiresAt)
}

func defaultConnectionID(src nodegraphwire.NodeID, kind nodegraphwire.ConnectionKind, dst nodegraphwire.NodeID) nodegraphwire.ConnectionID {
	return nodegraphwire.ConnectionID(src.String() + "|" + string(kind) + "|" + dst.String())
}

// clockTime converts the single reading through the public ordering on Instant.
func clockTime(c clock.Clock) time.Time {
	stamp := c.Now().Stamp()
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	for lo < hi {
		// The unsigned distance also fits when the interval spans the epoch.
		mid := lo + int64((uint64(hi)-uint64(lo))/2)
		if stamp.Before(instant.At(time.Unix(0, mid+1))) {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return time.Unix(0, lo).UTC()
}

var (
	_ Kernel   = (*MemGraph)(nil)
	_ HookSink = (*MemGraph)(nil)
)

// CloneLabels returns a shallow copy of labels.
func CloneLabels(labels map[string]string) map[string]string {
	return maps.Clone(labels)
}
