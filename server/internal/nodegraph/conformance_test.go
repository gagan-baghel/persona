package nodegraph

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/clock"
	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/nodegraphwire"
)

func TestMemGraphKernelConformance(t *testing.T) {
	runKernelConformance(t, func(_ *testing.T, c clock.Clock) Kernel { return NewMemGraphWithClock(c) })
}

// Each factory call supplies a fresh kernel using the given clock. A persistent
// implementation can use t.Cleanup to release its database after the subtest.
func runKernelConformance(t *testing.T, factory func(*testing.T, clock.Clock) Kernel) {
	start := time.Unix(1700000000, 0).UTC()
	setup := func(t *testing.T) (Kernel, *clocktest.Fake) {
		c := clocktest.NewFake(start)
		return factory(t, c), c
	}
	kindTask := nodegraphwire.NodeKind("task")
	sigRetry := nodegraphwire.SignalKind("retry_due")
	connLease := nodegraphwire.ConnectionKind("lease")
	a := nodegraphwire.NewNodeID(kindTask, "", "a")
	b := nodegraphwire.NewNodeID(kindTask, "", "b")
	c := nodegraphwire.NewNodeID(kindTask, "", "c")
	signal := Signal{Kind: sigRetry, Dst: a, IdempotencyKey: "retry-a"}
	edge := Connection{ID: "lease", Src: a, Dst: b, Kind: connLease}

	t.Run("node and edge compare-and-swap", func(t *testing.T) {
		k, _ := setup(t)
		first := mustKernelCommit(t, k, CommitRequest{CheckNodes: []NodeCheck{{ID: a}},
			PutNodes: []Node{{ID: a}}, PutEdges: []Connection{edge}})
		if len(first.Nodes) != 1 || first.Nodes[0].ExpectedRevision == nil || len(first.Edges) != 1 ||
			first.Edges[0].ExpectedEpoch == nil || *first.Edges[0].ExpectedEpoch != 0 {
			t.Fatalf("initial versions = %+v", first)
		}
		startWriters := make(chan struct{})
		results := make(chan error, 2)
		for range 2 {
			go func() {
				<-startWriters
				_, err := k.Commit(t.Context(), CommitRequest{CheckNodes: first.Nodes, PutNodes: []Node{{ID: a}}})
				results <- err
			}()
		}
		close(startWriters)
		x, y := <-results, <-results
		if !((x == nil && errors.Is(y, ErrConflict)) || (y == nil && errors.Is(x, ErrConflict))) {
			t.Fatalf("concurrent writers = %v, %v", x, y)
		}
		check := first.Edges[0]
		check.ID = "" // Resolve by the directed triplet.
		bumped := mustKernelCommit(t, k, CommitRequest{CheckEdges: []EdgeCheck{check}, BumpEpoch: []ConnectionID{edge.ID}})
		if len(bumped.Edges) != 1 || bumped.Edges[0].ExpectedEpoch == nil || *bumped.Edges[0].ExpectedEpoch != 1 {
			t.Fatalf("bumped versions = %+v", bumped)
		}
		if _, err := k.Commit(t.Context(), CommitRequest{CheckEdges: []EdgeCheck{check}}); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale revision = %v", err)
		}
		check.ExpectedRevision = nil
		if _, err := k.Commit(t.Context(), CommitRequest{CheckEdges: []EdgeCheck{check}, RemoveEdges: []ConnectionID{edge.ID}}); !errors.Is(err, ErrFenced) {
			t.Fatalf("stale epoch = %v", err)
		}
		removed := mustKernelCommit(t, k, CommitRequest{CheckEdges: bumped.Edges, RemoveEdges: []ConnectionID{edge.ID}})
		mustKernelCommit(t, k, CommitRequest{CheckEdges: removed.Edges})
		edges, err := k.ListConnections(t.Context(), ConnFilter{IncludeExpired: true})
		if err != nil || len(edges) != 0 {
			t.Fatalf("remaining edges = %+v, %v", edges, err)
		}
	})

	t.Run("open vocabularies", func(t *testing.T) {
		k, _ := setup(t)
		// No build lists these names. The kernel stores, filters and delivers them as it does Persona's own.
		page := nodegraphwire.NewNodeID("ext.wiki-page", "space", "home")
		bot := nodegraphwire.NewNodeID("ext.bot", "", "indexer")
		link := Connection{Src: bot, Dst: page, Kind: "ext.indexes", Source: "ext.sync", Perms: []Perm{"ext.crawl"}}
		due := Signal{Kind: "ext.reindex_due", Src: bot, Dst: page, IdempotencyKey: "reindex-home"}
		mustKernelCommit(t, k, CommitRequest{
			PutNodes: []Node{{ID: page, State: "ext.stale"}, {ID: bot}},
			PutEdges: []Connection{link}, Signals: []Signal{due},
		})
		nodes, err := k.ListNodes(t.Context(), NodeFilter{Kind: "ext.wiki-page"})
		if err != nil || len(nodes) != 1 || nodes[0].ID != page || nodes[0].Kind != page.Kind || nodes[0].State != "ext.stale" {
			t.Fatalf("nodes of an unlisted kind = %+v, %v", nodes, err)
		}
		edges, err := k.ListConnections(t.Context(), ConnFilter{Src: &bot, Kind: "ext.indexes"})
		if err != nil || len(edges) != 1 || edges[0].Dst != page || edges[0].Source != "ext.sync" || !slices.Equal(edges[0].Perms, link.Perms) {
			t.Fatalf("edges of an unlisted kind = %+v, %v", edges, err)
		}
		if ds, err := k.ClaimDue(t.Context(), []SignalKind{sigRetry}, "worker", 1, time.Minute); err != nil || len(ds) != 0 {
			t.Fatalf("claim of another kind = %+v, %v", ds, err)
		}
		ds, err := k.ClaimDue(t.Context(), []SignalKind{"ext.reindex_due"}, "worker", 1, time.Minute)
		if err != nil || len(ds) != 1 || ds[0].Signal.Kind != due.Kind || ds[0].Signal.Src != bot || ds[0].Signal.Dst != page {
			t.Fatalf("claim of an unlisted kind = %+v, %v", ds, err)
		}

		// A name outside the grammar is refused, with the whole commit it came in.
		canary := nodegraphwire.NewNodeID(kindTask, "", "canary")
		colon, upper := nodegraphwire.NewNodeID("ext:page", "", "x"), nodegraphwire.NewNodeID("Page", "", "x")
		for _, bad := range []struct {
			name string
			req  CommitRequest
		}{
			{"node id kind", CommitRequest{PutNodes: []Node{{ID: upper}}}},
			{"node kind", CommitRequest{PutNodes: []Node{{ID: page, Kind: "wiki page"}}}},
			{"node state", CommitRequest{PutNodes: []Node{{ID: page, State: "stale|fresh"}}}},
			{"edge kind", CommitRequest{PutEdges: []Connection{{Src: bot, Dst: page, Kind: "ext|indexes"}}}},
			{"edge endpoint kind", CommitRequest{PutEdges: []Connection{{Src: bot, Dst: colon, Kind: "ext.indexes"}}}},
			{"edge source", CommitRequest{PutEdges: []Connection{{Src: bot, Dst: page, Kind: "ext.indexes", Source: "Sync"}}}},
			{"edge permission", CommitRequest{PutEdges: []Connection{{Src: bot, Dst: page, Kind: "ext.indexes", Perms: []Perm{"read", ""}}}}},
			{"signal kind", CommitRequest{Signals: []Signal{{Kind: "reindex due", Dst: page, IdempotencyKey: "bad-kind"}}}},
			{"signal missing dst", CommitRequest{Signals: []Signal{{Kind: "ext.reindex_due", IdempotencyKey: "no-dst"}}}},
			{"signal dst kind", CommitRequest{Signals: []Signal{{Kind: "ext.reindex_due", Dst: colon, IdempotencyKey: "bad-dst"}}}},
			{"node scope separator", CommitRequest{PutNodes: []Node{{ID: nodegraphwire.NewNodeID("ext.page", "host:8080", "home")}}}},
			{"node entity separator", CommitRequest{PutNodes: []Node{{ID: nodegraphwire.NewNodeID("ext.page", "s", "a:b")}}}},
			{"node empty entity", CommitRequest{PutNodes: []Node{{ID: nodegraphwire.NewNodeID("ext.page", "s", "")}}}},
			{"node kind mismatch", CommitRequest{PutNodes: []Node{{ID: page, Kind: "other"}}}},
			{"signal negative max attempts", CommitRequest{Signals: []Signal{{Kind: "ext.reindex_due", Dst: page, IdempotencyKey: "neg-max", MaxAttempts: -1}}}},
		} {
			bad.req.PutNodes = append([]Node{{ID: canary}}, bad.req.PutNodes...)
			if _, err := k.Commit(t.Context(), bad.req); !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s: commit = %v, want ErrInvalid", bad.name, err)
			}
			if n, err := k.GetNode(t.Context(), canary); err != nil || n != nil {
				t.Fatalf("%s: refused commit installed %+v, %v", bad.name, n, err)
			}
		}
		if _, err := k.UpsertNode(t.Context(), Node{ID: upper}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("upsert of a malformed kind = %v", err)
		}
		if _, err := k.PutConnection(t.Context(), Connection{Src: bot, Dst: page, Kind: "Indexes"}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("put of a malformed kind = %v", err)
		}
		if _, err := k.PutConnection(t.Context(), Connection{Src: bot, Dst: page}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("put without a kind = %v", err)
		}
		signals, err := k.ListSignals(t.Context(), SignalFilter{})
		if err != nil || len(signals) != 1 || signals[0].Kind != due.Kind {
			t.Fatalf("signals after refused commits = %+v, %v", signals, err)
		}
	})

	t.Run("atomic enqueue and replay", func(t *testing.T) {
		k, _ := setup(t)
		s := signal
		s.ID = "first"
		first := mustKernelCommit(t, k, CommitRequest{Signals: []Signal{s, s}})
		if !slices.Equal(first.Signals, []SignalID{"first", "first"}) {
			t.Fatalf("signal IDs = %v", first.Signals)
		}
		other := s
		other.IdempotencyKey = "other"
		if _, err := k.Commit(t.Context(), CommitRequest{PutNodes: []Node{{ID: a}}, PutEdges: []Connection{edge},
			Signals: []Signal{other}}); !errors.Is(err, ErrDuplicateSignal) {
			t.Fatalf("conflicting signal ID = %v", err)
		}
		if n, err := k.GetNode(t.Context(), a); err != nil || n != nil {
			t.Fatalf("rolled-back node = %+v, %v", n, err)
		}
		if edges, err := k.ListConnections(t.Context(), ConnFilter{}); err != nil || len(edges) != 0 {
			t.Fatalf("rolled-back edges = %+v, %v", edges, err)
		}
		d := mustKernelClaim(t, k)
		mustKernelCommit(t, k, CommitRequest{Ack: &d.Claim})
		s.ID = "replayed"
		replay := mustKernelCommit(t, k, CommitRequest{Signals: []Signal{s}})
		if !slices.Equal(replay.Signals, []SignalID{"first"}) {
			t.Fatalf("replayed signal = %v", replay.Signals)
		}
		rows, err := k.ListSignals(t.Context(), SignalFilter{})
		if err != nil || len(rows) != 1 || rows[0].State != nodegraphwire.SignalDelivered {
			t.Fatalf("after replay = %+v, %v", rows, err)
		}
	})

	t.Run("exclusive claim and redelivery at deadline", func(t *testing.T) {
		k, clk := setup(t)
		mustKernelCommit(t, k, CommitRequest{Signals: []Signal{signal}})
		type result struct {
			rows []Delivery
			err  error
		}
		startWorkers := make(chan struct{})
		results := make(chan result, 8)
		for worker := range cap(results) {
			go func() {
				<-startWorkers
				owner := LeaseOwner("worker-" + strconv.Itoa(worker))
				rows, err := k.ClaimDue(t.Context(), nil, owner, 1, time.Minute)
				results <- result{rows, err}
			}()
		}
		close(startWorkers)
		var leased []Delivery
		for range cap(results) {
			r := <-results
			if r.err != nil {
				t.Fatal(r.err)
			}
			leased = append(leased, r.rows...)
		}
		if len(leased) != 1 || !leased[0].LeaseUntil.Equal(start.Add(time.Minute)) {
			t.Fatalf("initial deliveries = %+v", leased)
		}
		old := leased[0].Claim
		clk.Advance(time.Minute)
		if _, err := k.Commit(t.Context(), CommitRequest{Ack: &old}); !errors.Is(err, ErrInvalidClaim) {
			t.Fatalf("ack at expiry = %v", err)
		}
		fresh := mustKernelClaim(t, k)
		if fresh.Claim.SignalID != old.SignalID || fresh.Claim.Generation <= old.Generation || fresh.Signal.Attempts != 2 {
			t.Fatalf("reclaimed = %+v, previous claim = %+v", fresh, old)
		}
		if _, err := k.Commit(t.Context(), CommitRequest{Ack: &old, PutNodes: []Node{{ID: b}}}); !errors.Is(err, ErrInvalidClaim) {
			t.Fatalf("superseded ack = %v", err)
		}
		if n, err := k.GetNode(t.Context(), b); n != nil || err != nil {
			t.Fatalf("superseded writer installed node = %+v, %v", n, err)
		}
		if err := k.RetryAfter(t.Context(), old, 0, "stale"); !errors.Is(err, ErrInvalidClaim) {
			t.Fatalf("superseded retry = %v", err)
		}
		if err := k.Discard(t.Context(), old, nodegraphwire.SignalDead, "stale"); !errors.Is(err, ErrInvalidClaim) {
			t.Fatalf("superseded discard = %v", err)
		}
		if _, err := k.Commit(t.Context(), CommitRequest{Ack: &fresh.Claim, BumpEpoch: []ConnectionID{"missing"}}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing bump after ack = %v", err)
		}
		mustKernelCommit(t, k, CommitRequest{Ack: &fresh.Claim, PutNodes: []Node{{ID: b}}})
	})

	t.Run("revoked lease fences side effects", func(t *testing.T) {
		k, clk := setup(t)
		s := signal
		s.LeaseEdge = edge.ID
		mustKernelCommit(t, k, CommitRequest{PutEdges: []Connection{edge}, Signals: []Signal{s}})
		d := mustKernelClaim(t, k)
		mustKernelCommit(t, k, CommitRequest{BumpEpoch: []ConnectionID{edge.ID}})
		if _, err := k.Commit(t.Context(), CommitRequest{Ack: &d.Claim, PutNodes: []Node{{ID: c}}}); !errors.Is(err, ErrFenced) {
			t.Fatalf("ack after epoch bump = %v", err)
		}
		if n, err := k.GetNode(t.Context(), c); n != nil || err != nil {
			t.Fatalf("fenced side effect = %+v, %v", n, err)
		}
		clk.Advance(time.Minute)
		if ds, err := k.ClaimDue(t.Context(), nil, "worker", 1, time.Minute); len(ds) != 0 || err != nil {
			t.Fatalf("fenced redelivery = %+v, %v", ds, err)
		}
		rows, err := k.ListSignals(t.Context(), SignalFilter{State: nodegraphwire.SignalFenced})
		if err != nil || len(rows) != 1 || !rows[0].LeaseUntil.IsZero() {
			t.Fatalf("fenced signals = %+v, %v", rows, err)
		}
	})

	t.Run("ordered authority attenuation expiry and removal", func(t *testing.T) {
		k, clk := setup(t)
		expires := start.Add(time.Minute)
		read := nodegraphwire.PermRead
		one := Connection{ID: "one", Src: a, Dst: b, Kind: nodegraphwire.ConnectionKind("grant"), Perms: []Perm{read}}
		two := Connection{ID: "two", Src: b, Dst: c, Kind: nodegraphwire.ConnectionKind("grant"), Epoch: 3, Perms: []Perm{read}, ExpiresAt: expires}
		mustKernelCommit(t, k, CommitRequest{PutEdges: []Connection{one, two}})
		auth := Authority{Principal: a, Target: c, Action: nodegraphwire.ActionRead, Perms: []Perm{read},
			Chain: []GrantHop{{Edge: one.ID}, {Edge: two.ID, Epoch: 3}}}
		verify := func(a Authority, allow bool, code string, wantErr error) {
			t.Helper()
			d, err := k.Verify(t.Context(), a)
			if d.Allowed != allow || d.Code != code || !errors.Is(err, wantErr) {
				t.Fatalf("Verify(%+v) = %+v, %v", a, d, err)
			}
		}
		verify(auth, true, "", nil)
		bad := auth
		bad.Chain = []GrantHop{auth.Chain[1], auth.Chain[0]}
		verify(bad, false, "invalid_chain", nil)
		bad = auth
		bad.Action = nodegraphwire.ActionManage
		verify(bad, false, "permission_denied", nil)
		two.Perms = []Perm{read, nodegraphwire.PermManage}
		mustKernelCommit(t, k, CommitRequest{PutEdges: []Connection{two}})
		verify(auth, false, "permission_escalation", nil)
		two.Perms = []Perm{read}
		mustKernelCommit(t, k, CommitRequest{PutEdges: []Connection{two}})
		bad = auth
		bad.ExpiresAt = start
		verify(bad, false, "expired", ErrExpired)
		mustKernelCommit(t, k, CommitRequest{BumpEpoch: []ConnectionID{one.ID}})
		verify(auth, false, "fenced", ErrFenced)
		auth.Chain[0].Epoch++
		verify(auth, true, "", nil)
		clk.Advance(time.Minute)
		verify(auth, false, "expired", ErrExpired)
		mustKernelCommit(t, k, CommitRequest{RemoveEdges: []ConnectionID{one.ID}})
		verify(auth, false, "revoked", ErrNotFound)
	})
}

func mustKernelCommit(t *testing.T, k Kernel, req CommitRequest) CommitReceipt {
	t.Helper()
	r, err := k.Commit(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mustKernelClaim(t *testing.T, k Kernel) Delivery {
	t.Helper()
	ds, err := k.ClaimDue(t.Context(), nil, "worker", 1, time.Minute)
	if err != nil || len(ds) != 1 {
		t.Fatalf("ClaimDue = %+v, %v", ds, err)
	}
	return ds[0]
}
