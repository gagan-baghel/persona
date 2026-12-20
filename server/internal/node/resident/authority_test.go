package resident

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// genConn stands in for the node-root *Node generation: one per hub Connection.
// Pointer identity is what Router.Load resolves to. It records the streaming
// deliveries and failures routed to it, exactly as a Node would handle them.
type genConn struct {
	gen      uint64
	mu       sync.Mutex
	failures []string
	streams  atomic.Int64
	stopped  atomic.Bool
}

func (c *genConn) deliverFailure(id string) {
	c.mu.Lock()
	c.failures = append(c.failures, id)
	c.mu.Unlock()
}

func (c *genConn) failureCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.failures)
}

// liveProc models one live assistant process: its stable identity key, the
// Owner handle every output/result path resolves, and a stop lifecycle for the
// standalone contrast (#4259).
type liveProc struct {
	id       string
	owner    Owner[*genConn]
	stopped  atomic.Bool
	reaped   atomic.Bool
	stopOnce sync.Once
	done     chan struct{}
}

func newLiveProc(id string) *liveProc {
	return &liveProc{id: id, done: make(chan struct{})}
}

func (p *liveProc) stop() {
	p.stopOnce.Do(func() {
		p.stopped.Store(true)
		close(p.done)
	})
}

// markStoppedUnreaped models the W6-2 production window: stop() signalled the
// process and flipped stopped, but Wait has not returned and the reap path has
// not closed the exit channel. The process is still attributable by the old
// predicate, which is exactly why the explicit stopped gate is required.
func (p *liveProc) markStoppedUnreaped() { p.stopped.Store(true) }

// exitedOpen mirrors the node process's open exited channel: it closes only once
// the Wait/reap completion runs, not when stop() signals.
func (p *liveProc) exitedOpen() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// attributable mirrors assistantProc.attributable: not reaped and still exiting.
func (p *liveProc) attributable() bool { return !p.reaped.Load() && p.exitedOpen() }

// adoptable is the exact keep/adopt/install authority predicate the node applies
// (#33387 W6-2): an intentional stop must be rejected even before reap.
func (p *liveProc) adoptable() bool { return !p.stopped.Load() && p.attributable() }

// TestSessionsIdentitySemantics pins the authority collection's identity rules:
// Ensure back-fills only when the entry differs, DeleteIf removes only the exact
// current entry, and Drain hands the whole table out and starts a fresh one.
func TestSessionsIdentitySemantics(t *testing.T) {
	s := NewSessions[*liveProc]()
	a, b := newLiveProc("a"), newLiveProc("b")
	s.Set("x", a)
	s.Ensure("x", a) // the same identity is a no-op
	if got, _ := s.Get("x"); got != a {
		t.Fatal("Ensure changed the current entry for the same identity")
	}
	s.Ensure("y", b) // absent: back-fill
	if got, _ := s.Get("y"); got != b {
		t.Fatal("Ensure did not back-fill an absent key")
	}
	c := newLiveProc("c")
	s.Ensure("x", c) // a different incoming identity adopts the key (keep's fresh view wins)
	if got, _ := s.Get("x"); got != c {
		t.Fatal("Ensure did not adopt a differing incoming entry")
	}
	if s.DeleteIf("x", a) {
		t.Fatal("DeleteIf with a non-matching identity must not claim removal")
	}
	if got, ok := s.Get("x"); !ok || got != c {
		t.Fatal("DeleteIf removed a non-matching entry")
	}
	if !s.DeleteIf("x", c) {
		t.Fatal("DeleteIf with the exact identity must remove")
	}
	drained := s.Drain()
	if len(drained) != 1 || drained["y"] != b {
		t.Fatalf("Drain = %v, want only y->b", drained)
	}
	if s.Len() != 0 {
		t.Fatal("Drain must empty the authority")
	}
	if _, ok := s.Get("y"); ok {
		t.Fatal("the post-Drain table must be fresh")
	}
	var visited []string
	s.Set("z", a)
	s.Range(func(id string, _ *liveProc) bool { visited = append(visited, id); return false })
	if len(visited) != 1 || visited[0] != "z" {
		t.Fatalf("Range early stop visited %v", visited)
	}
}

// TestAuthorityReconnectStorm64Generations is the W6-2 reconnect/no-handoff
// gate. Across 64 fast reconnect generations, every active streaming session keeps
// the SAME authority pointer (no delete/reinsert), every Owner resolves to the
// current generation, and concurrent map churn plus streaming readers never race.
// Run with -race.
func TestAuthorityReconnectStorm64Generations(t *testing.T) {
	const generations = 64
	const procCount = 24

	var tableMu sync.Mutex
	table := NewSessions[*liveProc]()
	router := NewRouter[*genConn]()
	conns := make([]*genConn, generations)
	for g := range generations {
		conns[g] = &genConn{gen: uint64(g)}
	}

	procs := make([]*liveProc, procCount)
	for i := range procCount {
		p := newLiveProc(fmt.Sprintf("session-%02d", i))
		procs[i] = p
		p.owner.Share(conns[0], router) // first birth binds the shared router to gen 0
		tableMu.Lock()
		table.Set(p.id, p)
		tableMu.Unlock()
	}

	// Active streaming readers: each output tick resolves the stable Owner. They
	// never cache a Node, so a rebind is observed on the next tick.
	var nilLoads atomic.Int64
	streamStop := make(chan struct{})
	var streamWG sync.WaitGroup
	for _, p := range procs {
		streamWG.Add(1)
		go func(p *liveProc) {
			defer streamWG.Done()
			for {
				select {
				case <-streamStop:
					return
				default:
				}
				c := p.owner.Load()
				if c == nil {
					nilLoads.Add(1)
					continue
				}
				c.streams.Add(1)
				runtime.Gosched()
			}
		}(p)
	}

	// Concurrent birth/exit churn on ephemeral ids exercises the same lock and
	// map while the stable sessions remain untouched.
	churnStop := make(chan struct{})
	var churnWG sync.WaitGroup
	churnWG.Add(1)
	go func() {
		defer churnWG.Done()
		i := 0
		for {
			select {
			case <-churnStop:
				return
			default:
			}
			id := fmt.Sprintf("temp-%d", i%8)
			p := newLiveProc(id)
			tableMu.Lock()
			table.Set(id, p)
			tableMu.Unlock()
			runtime.Gosched()
			tableMu.Lock()
			table.DeleteIf(id, p)
			tableMu.Unlock()
			i++
		}
	}()

	// Reconnects: adopt clones the authority once, then rebinds the ONE shared
	// router. A rendezvous proves each generation actually carried streaming
	// traffic before the next generation replaced it.
	for g := 1; g < generations; g++ {
		tableMu.Lock()
		kept := table.Clone()
		tableMu.Unlock()
		// Ephemeral churn entries may be present; every stable session must be
		// in the clone with its original identity.
		if len(kept) < procCount {
			t.Fatalf("generation %d: authority cloned %d sessions, want at least %d", g, len(kept), procCount)
		}
		for _, p := range procs {
			if got, ok := kept[p.id]; !ok || got != p {
				t.Fatalf("generation %d: stable session %s missing or replaced in clone", g, p.id)
			}
		}
		router.Bind(conns[g])

		deadline := time.Now().Add(5 * time.Second)
		for conns[g].streams.Load() == 0 && time.Now().Before(deadline) {
			runtime.Gosched()
		}
		if conns[g].streams.Load() == 0 {
			t.Fatalf("generation %d never observed an active streaming session", g)
		}

		// The install loop re-links every proc through the same Owner; Share must
		// not move the router backwards or rebind it a second generation.
		for _, p := range procs {
			p.owner.Share(conns[g], router)
			if got := p.owner.Load(); got != conns[g] {
				t.Fatalf("generation %d: %s resolved to gen %d, want %d", g, p.id, got.gen, g)
			}
			if p.owner.Router() != router {
				t.Fatalf("generation %d: %s lost the shared router", g, p.id)
			}
		}
	}

	close(churnStop)
	close(streamStop)
	churnWG.Wait()
	streamWG.Wait()

	if nilLoads.Load() != 0 {
		t.Fatalf("streaming readers observed %d nil owner loads after first bind", nilLoads.Load())
	}
	tableMu.Lock()
	defer tableMu.Unlock()
	if table.Len() != procCount {
		t.Fatalf("authority len = %d, want %d (no healthy session may be deleted)", table.Len(), procCount)
	}
	for i, p := range procs {
		got, ok := table.Get(p.id)
		if !ok || got != p {
			t.Fatalf("session %d was deleted and reinserted: ok=%v same=%v", i, ok, got == p)
		}
		if p.owner.Load() != conns[generations-1] {
			t.Fatalf("%s did not resolve to the final generation", p.id)
		}
	}
	for g := 1; g < generations; g++ {
		if conns[g].streams.Load() == 0 {
			t.Fatalf("generation %d carried no stream traffic", g)
		}
	}
}

// TestCrossGenerationFailureRouting34694 reproduces the #34694 window: a result
// read on the old Connection just before adoption must, on forwarding, re-resolve
// the stable Owner and reach the NEW Resident generation rather than the captured
// old Node. The shared router makes the correct routing structural.
func TestCrossGenerationFailureRouting34694(t *testing.T) {
	router := NewRouter[*genConn]()
	oldConn := &genConn{gen: 0}
	newConn := &genConn{gen: 1}
	p := newLiveProc("turn-1")
	p.owner.Bind(oldConn, router) // birth binds the shared router to the old Connection

	captured := p.owner.Load() // the Node the result path was running on
	if captured != oldConn {
		t.Fatal("birth owner must resolve to the starting Connection")
	}

	// Reconnect: adopt rebinds the single router once for every session.
	router.Bind(newConn)

	// The failure forwarder re-resolves under the Resident lock instead of using
	// the captured Node (mirrors recoverAssistantResultFor's owner recheck).
	routed := p.owner.Load()
	if routed != newConn {
		t.Fatalf("failure routed to gen %d, want new gen 1", routed.gen)
	}
	if routed == captured {
		t.Fatal("failure was forwarded to the superseded owner")
	}
	routed.deliverFailure(p.id)

	if got := newConn.failureCount(); got != 1 {
		t.Fatalf("new owner received %d failures, want 1", got)
	}
	if got := oldConn.failureCount(); got != 0 {
		t.Fatalf("superseded owner received %d failures, want 0", got)
	}
}

// TestFailureForwardingStormNeverRoutesToStaleGeneration hammers the same
// re-resolution concurrently with reconnects under -race. Every forwarded
// failure is attributed to the immutable Binding generation it resolved from;
// the connection value and generation must always be the same atomic snapshot,
// so a cached/stale owner can never be delivered.
func TestFailureForwardingStormNeverRoutesToStaleGeneration(t *testing.T) {
	const generations = 32
	const forwarders = 8
	const iterations = 300

	router := NewRouter[*genConn]()
	conns := make([]*genConn, generations)
	for g := range generations {
		conns[g] = &genConn{gen: uint64(g)}
	}
	table := NewSessions[*liveProc]()
	var tableMu sync.Mutex
	procs := make([]*liveProc, 16)
	for i := range procs {
		p := newLiveProc(fmt.Sprintf("turn-%d", i))
		procs[i] = p
		p.owner.Share(conns[0], router)
		tableMu.Lock()
		table.Set(p.id, p)
		tableMu.Unlock()
	}

	type delivery struct {
		connGen    uint64
		bindingGen uint64
		session    string
	}
	var logMu sync.Mutex
	var deliveries []delivery

	route := func(p *liveProc) {
		// One atomic snapshot pairs the Connection value with its generation.
		binding := p.owner.Router().Snapshot()
		if binding == nil {
			return
		}
		c := binding.Value()
		if c == nil {
			return
		}
		tableMu.Lock()
		current, ok := table.Get(p.id)
		tableMu.Unlock()
		if !ok || current != p {
			return // the Resident Session was replaced or exited
		}
		c.deliverFailure(p.id)
		logMu.Lock()
		deliveries = append(deliveries, delivery{connGen: c.gen, bindingGen: binding.Generation(), session: p.id})
		logMu.Unlock()
	}

	var reconnectWG sync.WaitGroup
	reconnectWG.Add(1)
	go func() {
		defer reconnectWG.Done()
		for g := 1; g < generations; g++ {
			router.Bind(conns[g])
			runtime.Gosched()
		}
	}()

	var forwardWG sync.WaitGroup
	for f := range forwarders {
		forwardWG.Add(1)
		go func(f int) {
			defer forwardWG.Done()
			for i := range iterations {
				p := procs[(f+i)%len(procs)]
				route(p)
				if i%16 == 0 {
					runtime.Gosched()
				}
			}
		}(f)
	}
	forwardWG.Wait()
	reconnectWG.Wait()

	// A final forward after quiescence must reach the final generation.
	route(procs[0])
	if got := conns[generations-1].failureCount(); got == 0 {
		t.Fatal("final generation received no post-quiescence failure")
	}

	logMu.Lock()
	defer logMu.Unlock()
	if len(deliveries) == 0 {
		t.Fatal("no failures were forwarded")
	}
	for _, d := range deliveries {
		// conns[g] is published by the (g+1)-th Bind (the initial birth bind is
		// generation 1), so the two halves of the snapshot must agree exactly.
		if d.bindingGen != d.connGen+1 {
			t.Fatalf("stale/mismatched routing: conn gen %d under binding gen %d", d.connGen, d.bindingGen)
		}
	}
}

// TestRouterBindOnceConcurrent proves the shared router's first binding is
// exactly one generation even when many owners Share it concurrently; all of
// them resolve to the single winning Connection.
func TestRouterBindOnceConcurrent(t *testing.T) {
	router := NewRouter[*genConn]()
	winner := &genConn{gen: 0}
	const n = 64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var o Owner[*genConn]
			o.Share(winner, router)
		}()
	}
	close(start)
	wg.Wait()
	if got := router.Load(); got != winner {
		t.Fatalf("concurrent first bind resolved to %v, want winner", got)
	}
	if gen := router.Snapshot().Generation(); gen != 1 {
		t.Fatalf("first bind generation = %d, want exactly 1", gen)
	}
	// A later reconnect is an explicit generation.
	next := &genConn{gen: 1}
	router.Bind(next)
	if gen := router.Snapshot().Generation(); gen != 2 || router.Load() != next {
		t.Fatalf("reconnect bind = gen %d conn %v, want gen 2 / next", gen, router.Load())
	}
}

// TestBindIfCurrentKeepsTheDirectBirthGeneration pins the W6-3a startup path:
// the direct publish already bound the first Node once, so the follow-up adopt
// must not bump the generation; a different reconnect Node still rebinds once.
func TestBindIfCurrentKeepsTheDirectBirthGeneration(t *testing.T) {
	router := NewRouter[*genConn]()
	first := &genConn{gen: 0}
	BindIfCurrent(router, first)
	if got := router.Load(); got != first || router.Snapshot().Generation() != 1 {
		t.Fatalf("first bind = %v gen %d", got, router.Snapshot().Generation())
	}
	BindIfCurrent(router, first) // same Node: no second generation
	if gen := router.Snapshot().Generation(); gen != 1 {
		t.Fatalf("same-Node adopt bumped generation to %d", gen)
	}
	second := &genConn{gen: 1}
	BindIfCurrent(router, second) // reconnect: one fresh generation
	if got := router.Load(); got != second || router.Snapshot().Generation() != 2 {
		t.Fatalf("reconnect bind = %v gen %d", got, router.Snapshot().Generation())
	}
	var nilRouter *Router[*genConn]
	BindIfCurrent(nilRouter, first) // nil-safe no-op
}

// TestStandalonePrivateRoutersEndWithConnection is the #4259 contrast: a
// Node without a Resident keeper gives every process a PRIVATE router bound to
// that one Connection. When the Connection ends, stopAtConnectionEnd stops
// exactly its own processes; another standalone Connection's processes are
// untouched. Resident sessions instead survive a generation change (storm test).
func TestStandalonePrivateRoutersEndWithConnection(t *testing.T) {
	connA := &genConn{gen: 0}
	connB := &genConn{gen: 1}

	spawn := func(c *genConn, n int, prefix string) []*liveProc {
		ps := make([]*liveProc, n)
		for i := range n {
			p := newLiveProc(fmt.Sprintf("%s-%d", prefix, i))
			ps[i] = p
			p.owner.Bind(c, nil) // nil shared router -> a fresh private router
			if got := p.owner.Load(); got != c {
				t.Fatal("standalone owner must resolve to its own Connection")
			}
			ps[i] = p
		}
		return ps
	}

	aProcs := spawn(connA, 6, "a")
	bProcs := spawn(connB, 3, "b")

	// Every standalone process owns a distinct private Router; there is no
	// shared handle a reconnect could rebind.
	seen := map[*Router[*genConn]]bool{}
	for _, p := range aProcs {
		r := p.owner.Router()
		if r == nil || seen[r] {
			t.Fatal("standalone processes must each get a private router")
		}
		seen[r] = true
	}
	for _, p := range bProcs {
		if seen[p.owner.Router()] {
			t.Fatal("Connection B must not share Connection A's private router")
		}
	}

	// Connection A ends: the stdio Node returns only after every process exits.
	connA.stopped.Store(true)
	for _, p := range aProcs {
		p.stop()
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, p := range aProcs {
		select {
		case <-p.done:
		case <-time.After(time.Until(deadline)):
			t.Fatalf("standalone process %s outlived its ended Connection", p.id)
		}
	}
	for _, p := range aProcs {
		if !p.stopped.Load() {
			t.Fatalf("%s not marked stopped", p.id)
		}
	}

	// Connection B and its processes keep running and still route to B.
	for _, p := range bProcs {
		if p.stopped.Load() {
			t.Fatalf("Connection A's end stopped B's process %s", p.id)
		}
		if p.owner.Load() != connB {
			t.Fatalf("B process %s lost its owner", p.id)
		}
	}
}

// TestResidentSharedRouterSurvivesConnectionEnd contrasts the standalone path:
// with a shared Resident router, ending one Connection generation (the old Node
// is discarded) never stops the sessions; the replacement generation serves them.
func TestResidentSharedRouterSurvivesConnectionEnd(t *testing.T) {
	router := NewRouter[*genConn]()
	oldConn := &genConn{gen: 0}
	newConn := &genConn{gen: 1}
	p := newLiveProc("resident-1")
	p.owner.Share(oldConn, router)

	// The old Connection goes away without stopping the process: keep() transfers
	// the authority, and adopt rebinds the router to the replacement.
	router.Bind(newConn)
	if p.stopped.Load() {
		t.Fatal("a resident session must not stop when its Connection generation ends")
	}
	if got := p.owner.Load(); got != newConn {
		t.Fatalf("resident session routed to %v, want replacement generation", got)
	}
	p.stop() // only a real exit/reap removes it
	<-p.done
}

// retireForget mirrors assistantKeeper.forget's identity-gated authority removal:
// it only removes the entry when the table still holds this exact pointer, so an
// old generation can never delete a same-id successor. Caller holds mu.
func retireForget(s *Sessions[*liveProc], id string, p *liveProc) bool {
	return s.DeleteIf(id, p)
}

// adoptClaim mirrors assistantKeeper.adopt's claim gate and its skip cleanup. It
// returns the procs the new generation may install; a stopped-unreaped or
// non-attributable entry is rejected and removed by identity. Caller holds mu.
func adoptClaim(s *Sessions[*liveProc], id string, p *liveProc) bool {
	cur, ok := s.Get(id)
	if !ok || cur != p || !p.adoptable() {
		if ok && cur == p {
			retireForget(s, id, p) // exact identity cleanup only
		}
		return false
	}
	return true
}

// TestW62StoppedUnreapedRetiredBeforeReap is scenario (a)/(b) at the authority
// contract. A process that stop() signalled but whose Wait has not been reaped is
// still "attributable" by the exit-channel predicate; the explicit stopped gate
// and the synchronous identity retire must remove it before a new generation
// clones/adopts, so reconnect can never resurrect and present the stopped proc.
func TestW62StoppedUnreapedRetiredBeforeReap(t *testing.T) {
	s := NewSessions[*liveProc]()
	var mu sync.Mutex

	// (a) Intentional removal retires authority synchronously, before reap.
	old := newLiveProc("sess-1")
	mu.Lock()
	s.Set(old.id, old)
	mu.Unlock()
	old.markStoppedUnreaped() // stopped=true, done still open (Wait pending)
	if !old.attributable() {
		t.Fatal("fixture should remain attributable before reap; the stopped gate is the new guard")
	}

	// The removal path retires by pointer identity immediately (the node's
	// retireAuthority -> forget), well before the reap completion closes done.
	mu.Lock()
	if !retireForget(s, old.id, old) {
		t.Fatal("identity retire must remove the exact stopped entry")
	}
	// A new connection clones the authority and adopts whatever survives.
	kept := s.Clone()
	mu.Unlock()
	if _, ok := kept[old.id]; ok {
		t.Fatal("stopped-unreaped proc survived into the reconnect clone: reconnect would resurrect it")
	}
	if _, ok := s.Get(old.id); ok {
		t.Fatal("authority still holds the retired stopped proc")
	}

	// (b) Extreme ordering: authority still points at the stopped-unreaped proc
	// when adopt runs. The claim gate rejects it and cleans the exact entry.
	stranded := newLiveProc("sess-2")
	mu.Lock()
	s.Set(stranded.id, stranded)
	mu.Unlock()
	stranded.markStoppedUnreaped()
	mu.Lock()
	accepted := adoptClaim(s, stranded.id, stranded)
	mu.Unlock()
	if accepted {
		t.Fatal("adopt accepted a stopped-unreaped process")
	}
	if _, ok := s.Get(stranded.id); ok {
		t.Fatal("adopt rejection must clean the stopped entry by identity")
	}
}

// TestW62IdentityRetireKeepsSameIDSuccessor is scenario (c): normal active
// handover keeps the live proc, and an old process's late retire must not delete
// a same-id replacement that now owns the authority.
func TestW62IdentityRetireKeepsSameIDSuccessor(t *testing.T) {
	s := NewSessions[*liveProc]()
	var mu sync.Mutex

	old := newLiveProc("sess-3")
	succ := newLiveProc("sess-3")
	mu.Lock()
	s.Set(old.id, old)
	mu.Unlock()

	// A reconnect handover replaces the authority pointer with the successor
	// while the old process is still draining.
	mu.Lock()
	s.Ensure(old.id, succ) // fresh view wins, same id
	mu.Unlock()

	// The old generation's synchronous retire arrives late. Identity gating must
	// refuse to remove the successor.
	mu.Lock()
	removed := retireForget(s, old.id, old)
	cur, ok := s.Get(old.id)
	mu.Unlock()
	if removed {
		t.Fatal("old proc identity retire removed the successor entry")
	}
	if !ok || cur != succ {
		t.Fatalf("successor authority lost: ok=%v cur=%v, want successor", ok, cur == succ)
	}

	// The live successor is adoptable and survives a normal handover.
	mu.Lock()
	accepted := adoptClaim(s, succ.id, succ)
	mu.Unlock()
	if !accepted {
		t.Fatal("active same-id successor must be adopted")
	}
}

// TestW62RetireAdoptConcurrentNeverDeadlocks hammers identity retirement against
// adopt claims and same-id replacement under -race. Every claim/delete is taken
// under the same authority lock contract; a wrong lock ordering or a missing
// identity gate would surface as a race, a deadlock, or a clobbered successor.
func TestW62RetireAdoptConcurrentNeverDeadlocks(t *testing.T) {
	s := NewSessions[*liveProc]()
	var mu sync.Mutex
	const ids = 16
	const iterations = 200

	procs := make([]*liveProc, ids)
	for i := range ids {
		p := newLiveProc(fmt.Sprintf("id-%02d", i))
		procs[i] = p
		mu.Lock()
		s.Set(p.id, p)
		mu.Unlock()
	}

	var workerWG sync.WaitGroup
	for w := range 8 {
		workerWG.Add(1)
		go func(w int) {
			defer workerWG.Done()
			for i := range iterations {
				id := fmt.Sprintf("id-%02d", (w+i)%ids)
				mu.Lock()
				cur, ok := s.Get(id)
				if !ok {
					mu.Unlock()
					continue
				}
				if i%3 == 0 {
					// Retire the current pointer by identity.
					retireForget(s, id, cur)
				} else if i%3 == 1 {
					// Adopt claim with the stopped gate; every fourth claim is
					// stopped-unreaped, so rejection and identity cleanup run.
					if i%12 == 1 {
						cur.markStoppedUnreaped()
					}
					adoptClaim(s, id, cur)
				} else {
					// A same-id replacement takes the authority.
					next := newLiveProc(id)
					s.Ensure(id, next)
				}
				mu.Unlock()
				if i%16 == 0 {
					runtime.Gosched()
				}
			}
		}(w)
	}

	// A reconnect clone/iteration reader races the writers the way adopt does.
	stopReader := make(chan struct{})
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-stopReader:
				return
			default:
			}
			mu.Lock()
			clone := s.Clone()
			// Inspect under mu: every stop+identity-delete is one critical section,
			// so at a lock boundary no table entry is stopped. Reading the atomic
			// flag after unlock could observe a pointer a writer just marked and
			// removed, which is not a violating clone.
			for id, p := range clone {
				if p.stopped.Load() {
					mu.Unlock()
					t.Errorf("clone of %s carried a stopped proc", id)
					return
				}
			}
			mu.Unlock()
			runtime.Gosched()
		}
	}()

	workersDone := make(chan struct{})
	go func() { workerWG.Wait(); close(workersDone) }()
	select {
	case <-workersDone:
	case <-time.After(20 * time.Second):
		t.Fatal("retire/adopt writer concurrency deadlocked")
	}
	close(stopReader)
	readerDone := make(chan struct{})
	go func() { readerWG.Wait(); close(readerDone) }()
	select {
	case <-readerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("adopt clone reader did not stop")
	}
}
