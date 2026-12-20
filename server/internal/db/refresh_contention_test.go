package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// latencyStats records an operation latency distribution for the contention measurement.
type latencyStats struct {
	mu      sync.Mutex
	samples []time.Duration
}

func (s *latencyStats) add(d time.Duration) {
	s.mu.Lock()
	s.samples = append(s.samples, d)
	s.mu.Unlock()
}

func (s *latencyStats) report(t *testing.T, name string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.samples) == 0 {
		t.Logf("METRIC %s: no samples", name)
		return
	}
	xs := append([]time.Duration(nil), s.samples...)
	sort.Slice(xs, func(i, j int) bool { return xs[i] < xs[j] })
	var sum time.Duration
	for _, x := range xs {
		sum += x
	}
	p := func(q float64) time.Duration { return xs[int(float64(len(xs)-1)*q)] }
	t.Logf("METRIC %s: n=%d avg=%s p50=%s p95=%s max=%s",
		name, len(xs), sum/time.Duration(len(xs)), p(0.50), p(0.95), xs[len(xs)-1])
}

// measureRebuildRowLockWait holds a shared row lock and times a concurrent exclusive transition wait.
func measureRebuildRowLockWait(t *testing.T, d *DB) time.Duration {
	t.Helper()
	ctx := context.Background()
	if err := d.ResetSearch(ctx); err != nil {
		t.Fatal(err)
	}
	dsn := os.Getenv("PERSONA_TEST_DATABASE_URL")
	holder, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(ctx)
	contender, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer contender.Close(ctx)

	htx, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := htx.Exec(ctx, `SELECT 1 FROM assistant_search_rebuild WHERE id = true FOR SHARE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		_, _ = contender.Exec(ctx, `SELECT 1 FROM assistant_search_rebuild WHERE id = true FOR UPDATE`)
		done <- time.Since(start)
	}()
	// Hold the shared lock briefly; the contender's exclusive lock must wait for the commit.
	select {
	case <-time.After(60 * time.Millisecond):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := htx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case waited := <-done:
		return waited
	case <-time.After(10 * time.Second):
		t.Fatal("contender never acquired the rebuild row lock")
		return 0
	}
}

// TestSearchRefreshContentionMeasurement runs the search swap/stage/backfill paths against real PostgreSQL under
// concurrent sessions and records lock wait, connection-pool queue wait, operation latency and result consistency.
// It is a measurement/regression test for #32358: the swap reads deletion status once and backfill decodes under a
// byte budget, so contention stays bounded and the final index is coherent.
func TestSearchRefreshContentionMeasurement(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	dsn := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}

	const convs = 6
	const rowsPerConv = 12
	keys := make([]SearchConversationKey, 0, convs)
	for c := 0; c < convs; c++ {
		m, s := "srv", fmt.Sprintf("contend-%d", c)
		keys = append(keys, SearchConversationKey{MachineID: m, SessionID: s})
		chain := ""
		var rows []SearchItemRow
		for seq := 1; seq <= rowsPerConv; seq++ {
			r := fenceStageRow(seq, fmt.Sprintf("contend word c%d seq%d", c, seq), chain)
			chain = SearchPrefixHash(chain, r.Checksum)
			r.PrefixHash = chain
			rows = append(rows, r)
		}
		if err := d.PutSearchPage(ctx, m, s, "live-h1", rowsPerConv, chain, rows); err != nil {
			t.Fatal(err)
		}
	}

	lockWait := measureRebuildRowLockWait(t, d)
	t.Logf("METRIC rebuild-row exclusive-lock wait for a held shared writer: %s", lockWait)
	if lockWait < 40*time.Millisecond {
		t.Fatalf("lock-wait measurement too small (%s); the contender did not wait on the held lock", lockWait)
	}

	// Pool queue-wait measurement on a deliberately small pool.
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	poolCfg.MaxConns = 2
	small, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer small.Close()
	var poolWaits latencyStats
	var poolWg sync.WaitGroup
	poolStop := make(chan struct{})
	for w := 0; w < 6; w++ {
		poolWg.Add(1)
		go func() {
			defer poolWg.Done()
			for {
				select {
				case <-poolStop:
					return
				default:
				}
				start := time.Now()
				conn, err := small.Acquire(ctx)
				if err != nil {
					return
				}
				poolWaits.add(time.Since(start))
				var one int
				_ = conn.QueryRow(ctx, `SELECT 1`).Scan(&one)
				conn.Release()
			}
		}()
	}

	var swapLat, writeLat, backfillLat, readLat latencyStats
	var staleCount, okCount int64
	workers := 8
	var wg sync.WaitGroup
	var gen atomic.Int64
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				g := gen.Add(1)
				genName := fmt.Sprintf("contend-%d", g)
				start := time.Now()
				if err := d.BeginSearchRebuild(ctx, genName, g); err != nil {
					t.Errorf("begin rebuild: %v", err)
					return
				}
				swapLat.add(time.Since(start))
				for ci, k := range keys {
					chain := ""
					var rows []SearchItemRow
					for seq := 1; seq <= rowsPerConv; seq++ {
						r := fenceStageRow(seq, fmt.Sprintf("gen%d c%d word seq%d", g, ci, seq), chain)
						chain = SearchPrefixHash(chain, r.Checksum)
						r.PrefixHash = chain
						rows = append(rows, r)
					}
					start = time.Now()
					err := d.PutSearchStagePage(ctx, genName, k.MachineID, k.SessionID, "stage", rowsPerConv, chain, rows)
					writeLat.add(time.Since(start))
					if err != nil {
						if errors.Is(err, ErrSearchRebuildStale) {
							atomic.AddInt64(&staleCount, 1)
						} else {
							t.Errorf("stage write: %v", err)
							return
						}
					}
				}
				start = time.Now()
				err := d.SwapSearchStage(ctx, genName, g, keys)
				swapLat.add(time.Since(start))
				if err == nil {
					atomic.AddInt64(&okCount, 1)
				} else if !errors.Is(err, ErrSearchRebuildStale) {
					t.Errorf("swap: %v", err)
					return
				}
				start = time.Now()
				if _, err := d.SearchAssistantItems(ctx, []string{"srv"}, []string{"contend-0"}, []string{"word"}, 10); err != nil {
					t.Errorf("search read: %v", err)
					return
				}
				readLat.add(time.Since(start))
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		const m, s = "srv", "contend-backfill"
		_ = d.PutConversationPage(ctx, ConversationPage{MachineID: m, SessionID: s, History: "bh", Revision: 1, ThroughSeq: 20, Tail: true, Items: navBoundaryItems()})
		for i := 0; i < 20; i++ {
			start := time.Now()
			_, _ = d.BackfillConversationNavigation(ctx, m, s, "bh", 500)
			backfillLat.add(time.Since(start))
		}
	}()

	wg.Wait()
	close(poolStop)
	poolWg.Wait()

	swapLat.report(t, "rebuild begin/swap latency")
	writeLat.report(t, "stage write latency")
	backfillLat.report(t, "navigation backfill latency")
	readLat.report(t, "search read latency")
	poolWaits.report(t, "small-pool acquire wait")
	t.Logf("METRIC concurrent stale rejections=%d successful swaps=%d", atomic.LoadInt64(&staleCount), atomic.LoadInt64(&okCount))

	// Settle to one coherent final generation and verify result consistency.
	const finalGen = "final"
	if err := d.BeginSearchRebuild(ctx, finalGen, 9999); err != nil {
		t.Fatal(err)
	}
	for ci, k := range keys {
		chain := ""
		var rows []SearchItemRow
		for seq := 1; seq <= rowsPerConv; seq++ {
			r := fenceStageRow(seq, fmt.Sprintf("final c%d seq%d", ci, seq), chain)
			chain = SearchPrefixHash(chain, r.Checksum)
			r.PrefixHash = chain
			rows = append(rows, r)
		}
		if err := d.PutSearchStagePage(ctx, finalGen, k.MachineID, k.SessionID, "final-h", rowsPerConv, chain, rows); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.SwapSearchStage(ctx, finalGen, 9999, keys); err != nil {
		t.Fatal(err)
	}
	for ci, k := range keys {
		rows, err := d.SearchIndexRowsAfter(ctx, k.MachineID, k.SessionID, -1, "", 1000)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != rowsPerConv {
			t.Fatalf("conv %d live rows=%d want %d after settled swap", ci, len(rows), rowsPerConv)
		}
		for i, r := range rows {
			if r.Seq != i+1 {
				t.Fatalf("conv %d seq gap/order at %d: seq=%d", ci, i, r.Seq)
			}
		}
		hits, err := d.SearchAssistantItems(ctx, []string{k.MachineID}, []string{k.SessionID}, []string{"final"}, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != rowsPerConv {
			t.Fatalf("conv %d final search hits=%d want %d", ci, len(hits), rowsPerConv)
		}
	}
	if _, ok, err := d.SearchRebuildState(ctx); err != nil || ok {
		t.Fatalf("rebuild record after final swap ok=%v err=%v", ok, err)
	}
}
