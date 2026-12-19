package appserver

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestConcurrentCallsCorrelateUnderRace fires many simultaneous requests with
// unique tags and verifies every response reaches its own caller (the -race
// run is the point).
func TestConcurrentCallsCorrelateUnderRace(t *testing.T) {
	tr := newScriptedTransport()
	c := NewClient(tr)
	go func() { _ = c.Run() }()
	defer c.Close()

	const n = 32
	go func() {
		for i := 0; i < n; i++ {
			line := <-tr.in
			var req struct {
				ID     ID              `json:"id"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal(line, &req); err != nil {
				t.Errorf("server decode: %v", err)
				return
			}
			var p struct {
				Tag int `json:"tag"`
			}
			_ = json.Unmarshal(req.Params, &p)
			resp := Response{
				JSONRPC: JSONRPCVersion, ID: req.ID,
				Result: json.RawMessage(fmt.Sprintf(`{"tag":%d}`, p.Tag)),
			}
			b, _ := json.Marshal(resp)
			tr.WriteServer(b)
		}
	}()

	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var res struct {
				Tag int `json:"tag"`
			}
			if err := c.Call(ctx, "turn/start", map[string]any{"tag": i + 1}, &res); err != nil {
				errs <- err
				return
			}
			if res.Tag != i+1 {
				errs <- fmt.Errorf("tag mismatch: sent %d got %d (crossed response)", i+1, res.Tag)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// TestApprovalConcurrencyDoesNotBlockReadLoop ensures approval handlers run
// off the read goroutine: many slow approvals still allow responses through.
func TestApprovalConcurrencyDoesNotBlockReadLoop(t *testing.T) {
	tr := newScriptedTransport()
	c := NewClient(tr, WithApprovalHandler(func(ctx context.Context, req *ServerRequest, p *ApprovalRequest) (any, error) {
		time.Sleep(20 * time.Millisecond)
		return Accept(), nil
	}))
	go func() { _ = c.Run() }()
	defer c.Close()

	for i := 0; i < 16; i++ {
		tr.WriteServer(serverLine(t, map[string]any{
			"jsonrpc": "2.0", "id": i + 1, "method": RequestCommandApproval,
			"params": map[string]any{"threadId": "t", "command": "ls"},
		}))
	}
	deadline := time.Now().Add(5 * time.Second)
	got := 0
	for got < 16 && time.Now().Before(deadline) {
		select {
		case <-tr.in:
			got++
		case <-time.After(100 * time.Millisecond):
		}
	}
	if got != 16 {
		t.Fatalf("approval answers = %d/16", got)
	}
}
