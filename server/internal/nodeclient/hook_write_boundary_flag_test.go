package nodeclient

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// The hook tells the node when its conversation enforces the write boundary, so the node can refuse a write it cannot
// check; other hooks, and conversations without the boundary, do not say so.
func TestHookTellsTheNodeAboutTheWriteBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, boundary, event string
		want                  bool
	}{
		{name: "protected PreToolUse", boundary: "1", event: "PreToolUse", want: true},
		{name: "protected PostToolUse", boundary: "1", event: "PostToolUse"},
		{name: "unprotected PreToolUse", event: "PreToolUse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", tc.boundary)
			listener := listenPowerShellHook(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			got := make(chan Request, 1)
			go func() {
				conn, err := listener.AcceptUnix()
				if err != nil {
					return
				}
				defer conn.Close()
				var req Request
				if json.NewDecoder(conn).Decode(&req) == nil {
					got <- req
				}
				_, _ = fmt.Fprintln(conn, `{"output":null}`)
			}()
			input, _ := json.Marshal(map[string]any{"hook_event_name": tc.event, "tool_name": "Edit", "tool_input": map[string]any{"file_path": "notes.txt"}})
			_ = Hook(ctx, input, "w1:p1")
			select {
			case req := <-got:
				if req.WriteBoundary != tc.want {
					t.Fatalf("write_boundary = %v, want %v", req.WriteBoundary, tc.want)
				}
			case <-ctx.Done():
				t.Fatal("the hook never reached the node socket")
			}
		})
	}
}
