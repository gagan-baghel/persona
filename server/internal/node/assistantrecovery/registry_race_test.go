package assistantrecovery_test

import (
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/assistantrecovery"
)

// entry stands in for the node root's *assistantTurnRecovery.
type entry struct {
	id      string
	running atomic.Bool
	done    chan struct{}
}

// The registry is constructed with its empty table already published: a handover that publishes before it drains the
// processes never hands a next generation a nil/private map, so the first gap failure lands in the shared table.
func TestRegistryPublishesEmptyTable(t *testing.T) {
	r := assistantrecovery.NewRegistry[*entry]()
	if r.Table() == nil {
		t.Fatal("the registry starts with a nil table; the empty-table-before-handover invariant is lost")
	}
	if r.Len() != 0 {
		t.Fatalf("fresh registry has %d entries", r.Len())
	}
}

// A table that survives many generations keeps every entry each generation wrote, including entries written in the gap
// between a handover and adoption.
func TestRegistryCrossGenerationKeepsEntries(t *testing.T) {
	r := assistantrecovery.NewRegistry[*entry]()
	const generations = 12
	const idsPerGen = 20

	for g := range generations {
		// Each generation writes its own entries and the previous gap's entries remain visible.
		for i := range idsPerGen {
			id := "conv-" + strconv.Itoa(g) + "-" + strconv.Itoa(i)
			r.Set(id, &entry{id: id})
		}
		// Simulate the next generation adopting: it reads the same table, never a copy.
		if r.Len() == 0 {
			t.Fatalf("generation %d saw an empty table", g)
		}
	}
	if got := r.Len(); got != generations*idsPerGen {
		t.Fatalf("cross-generation table lost entries: %d, want %d", got, generations*idsPerGen)
	}
}

// High-frequency concurrent writers, readers and deleters across the shared registry must not race or lose updates.
func TestRegistryConcurrentReadWriteDelete(t *testing.T) {
	r := assistantrecovery.NewRegistry[int]()
	const workers = 16
	const iterations = 2000
	var wg sync.WaitGroup
	var writes atomic.Int64

	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := range iterations {
				id := "k-" + strconv.Itoa((w*iterations+i)%64)
				switch i % 4 {
				case 0:
					r.Set(id, i)
					writes.Add(1)
				case 1:
					_, _ = r.Get(id)
				case 2:
					r.Lock()
					_ = r.Table()[id]
					r.Unlock()
				case 3:
					r.Delete(id)
				}
			}
		}(w)
	}
	// A range visitor runs alongside the mutation storm.
	wg.Add(1)
	go func() {
		defer wg.Done()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			r.Range(func(id string, v int) bool { return true })
		}
	}()
	wg.Wait()
	if writes.Load() == 0 {
		t.Fatal("no writes recorded")
	}
}

// Lock/Unlock under the master lock serializes a compound read-modify-write the way a cross-generation adopt does.
func TestRegistryCompoundUpdateSerializes(t *testing.T) {
	r := assistantrecovery.NewRegistry[*counter]()
	r.Set("c", &counter{})
	const workers = 32
	const iterations = 500
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				r.Lock()
				c := r.Table()["c"]
				c.n++
				r.Unlock()
			}
		}()
	}
	wg.Wait()
	c, ok := r.Get("c")
	if !ok || c.n != workers*iterations {
		t.Fatalf("counter=%v ok=%v want %d", c, ok, workers*iterations)
	}
}

type counter struct{ n int }
