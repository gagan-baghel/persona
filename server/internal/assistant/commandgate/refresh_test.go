package commandgate

import (
	"context"
	"fmt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

type gateInvalidateDevices struct {
	mu    sync.Mutex
	ids   []string
	calls []string
	errs  map[string]error
}

func (d *gateInvalidateDevices) ConnectedNodeIDs() []string { return append([]string(nil), d.ids...) }

func (d *gateInvalidateDevices) CallNode(_ context.Context, id, method string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, id+" "+method)
	if err := d.errs[id]; err != nil {
		return err
	}
	return nil
}

func TestAssistantGateInvalidateBroadcastsAndIgnoresOldNodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "legacy text", err: fmt.Errorf("unknown method assistant.lark.invalidate")},
		{name: "structured code", err: &rpc.Error{Code: bus.CodeUnknownMethod, Message: "unsupported"}},
		{name: "wrapped legacy text", err: fmt.Errorf("node request: %w", &rpc.Error{Message: "unknown method assistant.lark.invalidate"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &gateInvalidateDevices{ids: []string{"new-node", "old-node"}, errs: map[string]error{"old-node": tc.err}}
			err := InvalidateNodes(context.Background(), d.ids, func(ctx context.Context, id string) error {
				return d.CallNode(ctx, id, assistantwire.MethodAssistantLarkInvalidate)
			})
			if err != nil {
				t.Fatalf("invalidate with an older node: %v", err)
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			sort.Strings(d.calls)
			want := []string{"new-node assistant.lark.invalidate", "old-node assistant.lark.invalidate"}
			if !reflect.DeepEqual(d.calls, want) {
				t.Fatalf("node calls = %v, want %v", d.calls, want)
			}
		})
	}
}

func TestCommandGateReloadTriggersInvalidateAssistantLark(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "manager.json")
	t0 := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.WriteFile(cfgFile, []byte(`{"assistant":{"command_gate":{"allow_local_download_paths":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cfgFile, t0, t0)

	hit := make(chan string, 8)
	host := &fakeGateHost{file: cfgFile, invalidateFn: func(context.Context) error {
		hit <- "node-a " + assistantwire.MethodAssistantLarkInvalidate
		return nil
	}}
	component := New(host)
	component.UseInterval(15 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		component.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	waitInvalidate := func(label string) {
		t.Helper()
		select {
		case call := <-hit:
			want := "node-a " + assistantwire.MethodAssistantLarkInvalidate
			if call != want {
				t.Fatalf("%s: call = %q, want %q", label, call, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: timed out waiting for %s", label, assistantwire.MethodAssistantLarkInvalidate)
		}
	}

	// Flip to true -> reload loop detects change and broadcasts invalidation.
	t1 := t0.Add(2 * time.Second)
	if err := os.WriteFile(cfgFile, []byte(`{"assistant":{"command_gate":{"allow_local_download_paths":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cfgFile, t1, t1)
	waitInvalidate("enable allow_local_download_paths")

	got := component.MachineProfile(ctx, proto.AssistantLark{}, false, nil)
	if !got.Policy.AllowLocalDownloadPaths {
		t.Fatalf("after enable: got=%+v", got)
	}

	// Flip back to false -> reload loop broadcasts invalidation again.
	t2 := t1.Add(2 * time.Second)
	if err := os.WriteFile(cfgFile, []byte(`{"assistant":{"command_gate":{"allow_local_download_paths":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cfgFile, t2, t2)
	waitInvalidate("disable allow_local_download_paths")

	got = component.MachineProfile(ctx, proto.AssistantLark{}, false, nil)
	if got.Policy.AllowLocalDownloadPaths {
		t.Fatalf("after disable: got=%+v", got)
	}

	// Force reload (as on SIGHUP) picks up a change even when mtime and size are held identical.
	const sameLenTrue = `{"assistant":{"command_gate":{"allow_local_download_paths":true }}}`
	if len(sameLenTrue) != len(`{"assistant":{"command_gate":{"allow_local_download_paths":false}}}`) {
		t.Fatalf("test fixture length mismatch")
	}
	if err := os.WriteFile(cfgFile, []byte(sameLenTrue), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cfgFile, t2, t2)
	if !component.Sync(ctx, true) {
		t.Fatal("force reload should detect same-mtime same-size change")
	}
	waitInvalidate("force reload SIGHUP")
}
