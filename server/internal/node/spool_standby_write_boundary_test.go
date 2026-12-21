package node

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/hooks"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

// End to end through the socket: while the manager is away and standby answers, a main conversation that enforces the
// write boundary is refused a shell write, as with no node at all; without the boundary the terminal still decides.
func TestStandbyKeepsTheWriteBoundaryClosed(t *testing.T) {
	for _, tc := range []struct {
		name, boundary string
		malformed      bool
		deny           bool
	}{
		{name: "write boundary", boundary: "1", deny: true},
		{name: "no write boundary", boundary: ""},
		// Metadata standby cannot decode (the client reads only the event and tool) still says nothing checked it.
		{name: "write boundary, undecodable metadata", boundary: "1", malformed: true, deny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "sb")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			t.Setenv("PERSONA_HOME", dir)
			t.Setenv("HOME", dir)
			t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", tc.boundary)
			path := nodeclient.SocketPath()
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			l, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Close() })
			sp := hooks.OpenSpool(filepath.Join(dir, hooks.SpoolFile))
			sb := newStandby(sp, t.Logf)
			sb.healthy = time.Now().Add(-time.Hour) // away for longer than the hold: nothing is told to retry
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					go sb.serve(t.Context(), c)
				}
			}()

			in, _ := json.Marshal(hookInput{HookEventName: "PreToolUse", SessionID: reportSession, ToolName: "Bash", Cwd: "/work/project",
				ToolInput: hookFixturePayload(map[string]string{"command": "touch /work/project/notes.txt"})})
			if tc.malformed {
				in = []byte(`{"hook_event_name":"PreToolUse","session_id":7,"tool_name":"Bash","cwd":"/work/project","tool_input":{"command":"touch /work/project/notes.txt"}}`)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			out := nodeclient.Hook(ctx, in, "w1:p1")
			if !tc.malformed && len(sp.Load()) != 1 {
				t.Fatalf("standby kept %d hook events, want the one it answered", len(sp.Load()))
			}
			if !tc.deny {
				if out != nil {
					t.Fatalf("hook printed %s, want nothing (the terminal decides)", out)
				}
				return
			}
			var reply struct {
				Output struct {
					Decision string `json:"permissionDecision"`
					Reason   string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(out, &reply); err != nil || reply.Output.Decision != "deny" ||
				reply.Output.Reason != i18n.T(i18n.From(ctx), "node-write-boundary.unavailable") {
				t.Fatalf("hook printed %s (%v), want the write boundary's refusal", out, err)
			}
		})
	}
}
