package mcpserver

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestListAdvertisementFirstSnapshotAfterFailedList(t *testing.T) {
	var ad listAdvertisement
	if ad.changed(toolSnapshot{}) {
		t.Fatal("an empty recovered directory is not a list change")
	}
	if ad.last != nil {
		t.Fatal("an empty snapshot must leave the first-change state pending")
	}
	first := toolSnapshot{Tools: []map[string]any{{"name": "kb_search"}}}
	if !ad.changed(first) {
		t.Fatal("the first non-empty recovery snapshot must notify the client")
	}
	if ad.changed(first) {
		t.Fatal("the same snapshot must not notify twice")
	}
	second := first
	second.Tools = []map[string]any{{"name": "kb_search"}, {"name": "kb_get"}}
	if !ad.changed(second) {
		t.Fatal("a tool added after recovery must notify")
	}
}

func TestServeFailedFirstListRecoversWithToolsChanged(t *testing.T) {
	oldDial, oldRetry, oldTimeout, oldBackoff := dialNode, retryEvery, toolsListTimeout, watchBootstrapBackoff
	oldCleanup, oldWatchStarted := afterInflightCleanup, watchStarted
	t.Cleanup(func() {
		dialNode, retryEvery, toolsListTimeout, watchBootstrapBackoff = oldDial, oldRetry, oldTimeout, oldBackoff
		afterInflightCleanup, watchStarted = oldCleanup, oldWatchStarted
	})
	retryEvery = time.Millisecond
	toolsListTimeout = 60 * time.Millisecond
	watchBootstrapBackoff = []time.Duration{time.Millisecond, 2 * time.Millisecond, 5 * time.Millisecond}

	cleaned := make(chan struct{}, 8)
	afterInflightCleanup = func(key string) {
		if oldCleanup != nil {
			oldCleanup(key)
		}
		cleaned <- struct{}{}
	}
	starts := make(chan struct{}, 8)
	watchStarted = func() { starts <- struct{}{} }

	var mu sync.Mutex
	recovered := false
	fullListsAfterRecovery := 0
	dialNode = func(ctx context.Context, req any) ([]byte, error) {
		cursor, _ := req.(map[string]any)["input"].(map[string]string)
		if cursor["revision"] != "" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		mu.Lock()
		ready := recovered
		mu.Unlock()
		if !ready {
			return nil, context.DeadlineExceeded
		}
		mu.Lock()
		fullListsAfterRecovery++
		mu.Unlock()
		return []byte(`{"revision":"r1","session":"s1","tools":[{"name":"kb_search"},{"name":"kb_get"}]}`), nil
	}

	serveCtx, cancelServe := context.WithCancel(context.Background())
	in, input := io.Pipe()
	out := &syncBuf{}
	done := make(chan error, 1)
	go func() { done <- Serve(serveCtx, "test", in, out) }()
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			cancelServe()
			_ = input.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("Serve did not stop: the recovery watcher leaked")
			}
		})
	}
	t.Cleanup(stop)

	for _, line := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	} {
		if _, err := io.WriteString(input, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "both first lists to fail", func() bool {
		return strings.Count(out.String(), `"code":-32603`) == 2
	})
	failed := out.String()
	if !strings.Contains(failed, "tool discovery timed out") {
		t.Fatalf("first-list error should describe the discovery timeout: %s", failed)
	}
	if strings.Contains(failed, "node closed connection") || strings.Contains(failed, "not reachable") {
		t.Fatalf("a deadline was misreported as a node transport failure: %s", failed)
	}
	// Both request handlers have now run their watcher-start decision and returned. Any duplicate start has already
	// signalled the buffered channel, so this checks the concurrent case without a timing-dependent sleep.
	for range 2 {
		select {
		case <-cleaned:
		case <-time.After(3 * time.Second):
			t.Fatal("failed list handlers did not finish")
		}
	}
	select {
	case <-starts:
	case <-time.After(time.Second):
		t.Fatal("failed first list did not start a recovery watcher")
	}
	select {
	case <-starts:
		t.Fatal("concurrent failed lists started duplicate recovery watchers")
	default:
	}

	mu.Lock()
	recovered = true
	mu.Unlock()
	waitFor(t, "one recovery list_changed notification", func() bool {
		return strings.Count(out.String(), `"method":"notifications/tools/list_changed"`) == 1
	})
	mu.Lock()
	lists := fullListsAfterRecovery
	mu.Unlock()
	if lists != 1 {
		t.Fatalf("successful bootstrap full lists = %d, want exactly one watcher", lists)
	}

	if _, err := io.WriteString(input, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the recovered tools/list response", func() bool {
		text := out.String()
		return strings.Contains(text, `"id":3`) && strings.Contains(text, `"name":"kb_search"`) &&
			strings.Contains(text, `"name":"kb_get"`)
	})
	stop()
}
