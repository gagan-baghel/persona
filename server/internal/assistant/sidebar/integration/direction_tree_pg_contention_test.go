package integration_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

// TestDirectionTreeRefreshUnderSearchContentionPG measures the real direction-tree HTTP refresh against
// PostgreSQL while concurrent search rebuild/swap transactions contend for the same pool and rebuild row (#32358).
// It lives in the sidebar integration component so the heavily ratcheted assistant root package gains no test files
// or lines. The tree implementation itself is unchanged.
func TestDirectionTreeRefreshUnderSearchContentionPG(t *testing.T) {
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	dsn, done, err := dbtest.Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	store, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	repo := repositorystore.New(store)

	now := time.Now().UTC()
	for i := 0; i < 5; i++ {
		if err := store.CreateTodo(ctx, db.TodoRow{
			ID: fmt.Sprintf("dt-contend-%d", i), Title: fmt.Sprintf("contention task %d", i),
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	h := &hub{}
	h.rows = []proto.Session{{MachineID: "box", SessionID: "dt-session", Title: "tree title"}}
	newSvc := func() *assistant.Service {
		return assistant.New(assistant.Options{ID: "assistant", Hub: h, Store: func() assistant.Store { return repo }})
	}
	// Warm the cache and load the seeded tasks on one service.
	w := httptest.NewRecorder()
	newSvc().ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, conversationTreePath, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("warm tree GET status=%d body=%s", w.Code, w.Body.String())
	}

	// Concurrent search refresh contention on the same database.
	const convs = 4
	keys := make([]db.SearchConversationKey, 0, convs)
	for c := 0; c < convs; c++ {
		keys = append(keys, db.SearchConversationKey{MachineID: "srv", SessionID: fmt.Sprintf("dt-c%d", c)})
	}
	var contendWg sync.WaitGroup
	stopContend := make(chan struct{})
	for worker := 0; worker < 4; worker++ {
		contendWg.Add(1)
		go func(id int) {
			defer contendWg.Done()
			for i := 0; i < 40; i++ {
				select {
				case <-stopContend:
					return
				default:
				}
				gen := fmt.Sprintf("dtgen-%d-%d", id, i)
				_ = store.BeginSearchRebuild(ctx, gen, int64(id*100+i))
				for _, k := range keys {
					_ = store.PutSearchStagePage(ctx, gen, k.MachineID, k.SessionID, "h", 1, "p",
						[]db.SearchItemRow{{Seq: 1, ItemID: "x#0", Role: "user", Body: "word", Folded: "word",
							Checksum: db.SearchRowChecksum(1, "x#0", "user", "word", "word"), PrefixHash: "p"}})
				}
				_ = store.SwapSearchStage(ctx, gen, int64(id*100+i), keys)
			}
		}(worker)
	}

	// Time cold direction-tree refreshes (a fresh service has no tree cache) while contention is active.
	var latencies []time.Duration
	for i := 0; i < 12; i++ {
		start := time.Now()
		rec := httptest.NewRecorder()
		newSvc().ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, conversationTreePath, nil))
		latencies = append(latencies, time.Since(start))
		if rec.Code != http.StatusOK {
			t.Fatalf("tree GET %d status=%d body=%s", i, rec.Code, rec.Body.String())
		}
	}
	close(stopContend)
	contendWg.Wait()

	xs := append([]time.Duration(nil), latencies...)
	sort.Slice(xs, func(i, j int) bool { return xs[i] < xs[j] })
	var sum time.Duration
	for _, x := range xs {
		sum += x
	}
	t.Logf("METRIC direction_tree cold refresh under search contention: n=%d avg=%s p50=%s p95=%s max=%s",
		len(xs), sum/time.Duration(len(xs)), xs[len(xs)/2], xs[int(float64(len(xs)-1)*0.95)], xs[len(xs)-1])

	// After contention settles the tree is consistent and still contains every seeded task.
	rec := httptest.NewRecorder()
	newSvc().ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, conversationTreePath+"?conversation_homes=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("final tree GET status=%d", rec.Code)
	}
	body := rec.Body.String()
	for i := 0; i < 5; i++ {
		if !strings.Contains(body, fmt.Sprintf("contention task %d", i)) {
			t.Fatalf("final direction tree missing contention task %d", i)
		}
	}
}
