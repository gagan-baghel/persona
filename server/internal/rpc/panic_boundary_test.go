package rpc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A panicking OnRequest must answer that frame with an error instead of killing the peer process: the per-request
// handle goroutine is the bus/rpc boundary the manager's forwarded http.request runs on (#28744). The peer stays
// alive and answers later requests.
func TestHandlePanicAnswersErrorAndPeerSurvives(t *testing.T) {
	hub, node := pair(t)
	ctx := context.Background()
	calls := 0
	node.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		calls++
		if method == "boom" {
			panic("handler blew up")
		}
		return map[string]bool{"ok": true}, nil
	}

	var out map[string]bool
	err := hub.Call(ctx, "boom", nil, &out)
	if err == nil {
		t.Fatal("panicking handler must produce an error reply, got nil")
	}
	if !strings.Contains(err.Error(), "panicked") || !strings.Contains(err.Error(), "handler blew up") {
		t.Fatalf("error reply should name the panic, got %v", err)
	}

	if err := hub.Call(ctx, "fine", nil, &out); err != nil {
		t.Fatalf("the peer must survive a handler panic and answer later requests: %v", err)
	}
	if !out["ok"] || calls != 2 {
		t.Fatalf("later reply=%v calls=%d, want ok and 2 handler calls", out, calls)
	}
}
