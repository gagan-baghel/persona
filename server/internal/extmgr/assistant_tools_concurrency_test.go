package extmgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

// slowMarketStore makes every failed initial market read take the same time. A failed read leaves loaded false,
// so without coalescing every concurrent tool list pays the delay again after waiting for the previous one.
type slowMarketStore struct {
	*marketTestStore
	delay   time.Duration
	failing atomic.Bool
	reads   atomic.Int32
}

func (s *slowMarketStore) ExtensionMarkets(ctx context.Context) ([]extension.MarketRecord, error) {
	s.reads.Add(1)
	if s.failing.Load() {
		timer := time.NewTimer(s.delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
		return nil, errors.New("market store is slow")
	}
	return s.marketTestStore.ExtensionMarkets(ctx)
}

func installOfficialMCPTools(t *testing.T, h *Manager, phone string) {
	t.Helper()
	dir := declarativePackage(t, mcpToolsTestManifest(runtime.GOOS+"-"+runtime.GOARCH))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launcher := fmt.Sprintf("#!/bin/sh\nPERSONA_TEST_PLUGIN=mcptools exec %q \"$@\"\n", self)
	if err := os.WriteFile(filepath.Join(dir, "mcptest"), []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	installOfficial(t, h, phone, dir, "mcptest")
	waitLong(t, "the official mcptest extension registered", func() bool {
		hp := h.extensions.get("mcptest")
		return hp != nil && hp.proc != nil
	})
}

func officialSharedTool(tools []proto.Tool) proto.Tool {
	for _, tool := range tools {
		if tool.Name == "mcptest_shared" {
			return tool
		}
	}
	return proto.Tool{}
}

func TestAgentToolsCoalescesConcurrentSlowMarketFailure(t *testing.T) {
	h, phone, _ := marketHub(t)
	installOfficialMCPTools(t, h, phone)
	before, _ := h.AgentTools(t.Context(), true)
	if officialSharedTool(before).Name == "" {
		t.Fatal("the official package's shared tool must be listed before the failure")
	}

	store := &slowMarketStore{marketTestStore: h.store.(*marketTestStore), delay: 200 * time.Millisecond}
	store.failing.Store(true)
	h.store = store
	reloadMarkets(h)

	const callers = 8
	var ready, done sync.WaitGroup
	ready.Add(callers)
	done.Add(callers)
	start := make(chan struct{})
	lists := make([][]proto.Tool, callers)
	for i := range callers {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			lists[i], _ = h.AgentTools(context.Background(), true)
		}()
	}
	ready.Wait()
	began := time.Now()
	close(start)
	done.Wait()
	took := time.Since(began)
	t.Logf("%d concurrent tool lists with a %v slow failed source took %v with %d store reads", callers, store.delay, took, store.reads.Load())
	for i, tools := range lists {
		if officialSharedTool(tools).Name != "" {
			t.Errorf("caller %d listed an unverified official tool while the market read failed", i)
		}
	}

	slowReads := store.reads.Load()
	store.failing.Store(false)
	after, _ := h.AgentTools(t.Context(), true)
	if !reflect.DeepEqual(officialSharedTool(after), officialSharedTool(before)) {
		t.Fatalf("the recovered tool definition changed:\nbefore: %+v\nafter:  %+v", officialSharedTool(before), officialSharedTool(after))
	}
	if slowReads != 1 {
		t.Fatalf("slow failed market reads = %d, want one shared read for %d concurrent tool lists", slowReads, callers)
	}
}
