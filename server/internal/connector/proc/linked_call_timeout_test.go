package proc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// serveRawHangItems is the test binary as a raw protocol extension whose connector.items.put handler never
// answers: it blocks until the host gives up and the test cleanup kills the process. It is selected with
// PERSONA_PROC_KIND=raw-hang-items from TestMain.
func serveRawHangItems() {
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{ID: "example-plugin", Version: "1.0.0",
		Namespaces: map[string]pserve.Handler{"connector": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case "status":
				return map[string]string{"state": "ok"}, nil
			case serve.MItemsPut:
				// The hub's timeout never reaches this handler (no rpc.cancel is negotiated); block like a stuck
				// program until the host stops the process.
				select {}
			default:
				return nil, pserve.UnknownMethod(method)
			}
		}},
	})
}

// linkedTimeoutObservation is one Observer.Call record.
type linkedTimeoutObservation struct {
	method string
	code   string
	took   time.Duration
}

// linkedTimeoutObserver records host call observations; its other Observer methods are no-ops.
type linkedTimeoutObserver struct {
	mu    sync.Mutex
	calls []linkedTimeoutObservation
}

func (o *linkedTimeoutObserver) Call(method string, took time.Duration, code string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, linkedTimeoutObservation{method: method, code: code, took: took})
}

func (o *linkedTimeoutObserver) Run(string, string) {}
func (o *linkedTimeoutObserver) Log(string, string) {}
func (o *linkedTimeoutObserver) snapshot() []linkedTimeoutObservation {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]linkedTimeoutObservation(nil), o.calls...)
}

// TestLinkedCallTimeoutReturnsStructuredHostTimeout is the regression for the stacked-timeout attribution defect:
// the proc Link path used to wrap the call with its own 2m context deadline while host.Proc.call bounded the same
// call with the connector spec's 2m timer. When the equal bounds elapsed, the host's `ctx.Err() == nil` guard was
// false (its parent deadline had already fired), so newCallTimeout and p.strike() were skipped and the caller saw
// a bare context deadline exceeded instead of host.ErrCallTimeout and the timeout observation code.
//
// The test reproduces the equal-bound condition with a short duration (the same code path as the production 2m)
// against a real linked plugin whose items.put never answers.
func TestLinkedCallTimeoutReturnsStructuredHostTimeout(t *testing.T) {
	oldCallTimeout := callTimeout
	const bound = 250 * time.Millisecond
	callTimeout = bound // the outer proc bound the old code stacked; equal to the host spec bound below
	t.Cleanup(func() { callTimeout = oldCallTimeout })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	obs := &linkedTimeoutObserver{}
	p := host.Start(context.Background(), host.Spec{
		ID: "example-plugin", Name: "Example", Command: exe, RPC: true, Startup: true,
		Env:         []string{"PERSONA_PROC_CHILD=1", "PERSONA_PROC_KIND=raw-hang-items"},
		CallTimeout: bound, Logf: t.Logf, Observe: obs,
		Init: func(context.Context) (extension.InitializeParams, error) {
			return extension.InitializeParams{Extension: extension.ExtensionInfo{ID: "example-plugin", Version: "1.0.0"},
				Active: map[string][]string{"connectors": {"example"}}}, nil
		},
		Handle: func(context.Context, string, json.RawMessage) (any, error) {
			return nil, errors.New("not asked")
		},
	})
	t.Cleanup(p.Stop)
	waitUntil(t, "the hanging extension to be up", p.Ready)

	c := New(Config{ID: "example", Name: "Example",
		Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapItems}},
		Logf:     t.Logf,
		Link:     &Link{Proc: p, ID: "example"}})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out serve.ItemsPutResult
	err = c.call(ctx, serve.MItemsPut, serve.ItemsPutParams{
		Items: []kbwire.Item{{Kind: kb.KindEvent, ID: "e1", Title: "Example event"}},
	}, &out)
	if err == nil {
		t.Fatal("expected the hanging connector.items.put to time out")
	}
	if !host.IsCallTimeout(err) {
		t.Fatalf("the linked call timeout must carry host.ErrCallTimeout (structured attribution), got %v", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the host deadline must be converted to the structured callFailure, not a bare context deadline: %v", err)
	}
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != extension.CodeTimeout {
		t.Fatalf("the structured timeout must carry the extension timeout rpc code for observers, got %v", err)
	}

	wantMethod := serve.InPlugin(serve.MItemsPut)
	sawTimeoutObservation := false
	for _, call := range obs.snapshot() {
		if call.method == wantMethod && call.code == extension.CodeTimeout {
			sawTimeoutObservation = true
		}
	}
	if !sawTimeoutObservation {
		t.Fatalf("the host observer did not record %s with code %q: %+v", wantMethod, extension.CodeTimeout, obs.snapshot())
	}
}
