package outboundhook_test

import (
	"context"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// mutableSource is a concurrency-safe provider slice the test swaps between
// snapshots, standing in for the extension manager's live process set.
type mutableSource struct {
	mu        sync.Mutex
	providers []outboundhookwire.Provider
}

func (s *mutableSource) set(ps ...outboundhookwire.Provider) {
	s.mu.Lock()
	s.providers = ps
	s.mu.Unlock()
}

func (s *mutableSource) get() []outboundhookwire.Provider {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]outboundhookwire.Provider(nil), s.providers...)
}

// TestProviderSourceReResolvesLiveSet proves the source is consulted on every
// snapshot rather than pinned at construction: a provider added after the
// dispatcher is built is called, one removed is not, and nil entries are
// skipped. It also verifies static Register providers coexist with sourced
// ones. The test is race-safe because the source may be read concurrently.
func TestProviderSourceReResolvesLiveSet(t *testing.T) {
	src := &mutableSource{}
	d, _ := newDispatcher(t, outboundhook.WithProviderSource(src.get))

	static := &scriptedProvider{id: "static", prepareFn: func(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
		return outboundhookwire.PrepareResult{Text: "static-candidate"}, nil
	}}
	d.Register(static)

	// No sourced provider yet: only the static one runs.
	if got := d.PrepareShadow(context.Background(), sampleRequest()); len(got) != 1 || got[0].Text != "static-candidate" {
		t.Fatalf("empty source: results = %+v", got)
	}

	live := &scriptedProvider{id: "live", prepareFn: func(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
		return outboundhookwire.PrepareResult{Text: "live-candidate"}, nil
	}}
	src.set(live)
	got := d.PrepareShadow(context.Background(), sampleRequest())
	if len(got) != 2 {
		t.Fatalf("after add: want static+live candidates, got %+v", got)
	}
	if got[0].Text != "static-candidate" || got[1].Text != "live-candidate" {
		t.Fatalf("order must keep static first then sourced: %+v", got)
	}

	// A nil entry from a restarted process must be skipped, not panicked on.
	src.set(nil, live)
	if got := d.PrepareShadow(context.Background(), sampleRequest()); len(got) != 2 {
		t.Fatalf("nil source entry must be skipped: %+v", got)
	}

	// Removing the live provider drops it on the next snapshot.
	src.set()
	got = d.PrepareShadow(context.Background(), sampleRequest())
	if len(got) != 1 || got[0].Text != "static-candidate" {
		t.Fatalf("after remove: want only static, got %+v", got)
	}
	if n := live.prepareCount(); n != 2 {
		t.Fatalf("live provider prepare count = %d, want 2 (add + nil-entry snapshots)", n)
	}
}

// TestProviderSourceNilIsIgnored keeps a dispatcher usable when no source was
// supplied: only registered providers run.
func TestProviderSourceNilIsIgnored(t *testing.T) {
	d, _ := newDispatcher(t)
	p := &scriptedProvider{id: "only"}
	d.Register(p)
	if got := d.PrepareShadow(context.Background(), sampleRequest()); len(got) != 1 {
		t.Fatalf("registered provider should still run without a source: %+v", got)
	}
}
