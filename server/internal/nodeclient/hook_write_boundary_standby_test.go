package nodeclient

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

// A resident node in standby (its manager is away) lets the terminal decide and says so. A main conversation that
// enforces the write boundary refuses its write tools then, as with no node; its reads, an online node's answer and
// a conversation without the boundary are unchanged.
func TestHookWriteBoundaryRefusesWritesInStandby(t *testing.T) {
	const standby = `{"output":null,"standby":true}`
	for _, tc := range []struct {
		name, boundary, tool, reply string
		deny                        bool
	}{
		{name: "bash in standby", boundary: "1", tool: "Bash", reply: standby, deny: true},
		{name: "edit in standby", boundary: "1", tool: "Edit", reply: standby, deny: true},
		{name: "read in standby", boundary: "1", tool: "Read", reply: standby},
		{name: "online node leaves it to the terminal", boundary: "1", tool: "Bash", reply: `{"output":null}`},
		{name: "no boundary in standby", tool: "Bash", reply: standby},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", tc.boundary)
			listener := listenPowerShellHook(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			answered := make(chan error, 1)
			go func() {
				conn, err := listener.AcceptUnix()
				if err != nil {
					answered <- err
					return
				}
				defer conn.Close()
				var req Request
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					answered <- err
					return
				}
				_, err = fmt.Fprintln(conn, tc.reply)
				answered <- err
			}()
			input, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tc.tool,
				"tool_input": map[string]any{"command": "touch notes.txt", "file_path": "notes.txt"}})
			got := Hook(ctx, input, "w1:p1")
			select {
			case err := <-answered:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("the hook never reached the node socket")
			}
			if !tc.deny {
				if got != nil {
					t.Fatalf("hook printed %s, want nothing (the terminal decides)", got)
				}
				return
			}
			var reply struct {
				Output struct {
					Event    string `json:"hookEventName"`
					Decision string `json:"permissionDecision"`
					Reason   string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(got, &reply); err != nil || reply.Output.Event != "PreToolUse" || reply.Output.Decision != "deny" ||
				reply.Output.Reason != i18n.T(i18n.From(ctx), "node-write-boundary.unavailable") {
				t.Fatalf("hook printed %s (%v), want the write boundary's refusal", got, err)
			}
		})
	}
}
