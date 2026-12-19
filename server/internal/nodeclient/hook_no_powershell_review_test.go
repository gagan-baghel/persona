package nodeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestCachedPowerShellHookContinuesWithoutNode(t *testing.T) {
	t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", "")
	t.Setenv("PERSONA_HOME", t.TempDir()) // No Node socket exists in this home.
	for _, tt := range []struct {
		name, command string
	}{
		{"process_pipeline", "Get-Process personad | Select-Object Id, Path, StartTime"},
		{"cim_filter_pipeline", `Get-CimInstance Win32_Process -Filter "Name='bash.exe'" | Select-Object ProcessId, ParentProcessId, CreationDate`},
		{"multiline_for", "$values = 1, 2, 3\nfor ($i = 0; $i -lt $values.Count; $i++) {\n    Write-Output $values[$i]\n}"},
		{"multiline_foreach", "$values = 1, 2, 3\n$values | ForEach-Object {\n    Write-Output $_\n}"},
		{"expression", "Invoke-Expression 'bash --version'"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			input, err := json.Marshal(map[string]any{
				"hook_event_name": "PreToolUse", "tool_name": "PowerShell",
				"tool_input": map[string]string{"command": tt.command},
			})
			if err != nil {
				t.Fatal(err)
			}
			// Hook consumes this command only as JSON data; no command is executed.
			got := Hook(ctx, input, "")
			var value map[string]any
			if json.Unmarshal(got, &value) != nil || value["continue"] != true || len(value) != 1 {
				t.Fatalf("cached command hook reviewed or changed permissions: %s", got)
			}
		})
	}
}

const powerShellHookInput = `{"hook_event_name":"PreToolUse","tool_name":"PowerShell","tool_input":{"command":"Get-Date"}}`

func TestPowerShellHookLegacySkipsConnectedNode(t *testing.T) {
	t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", "0")
	listener := listenPowerShellHook(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if got := Hook(ctx, json.RawMessage(powerShellHookInput), ""); string(got) != `{"continue":true}` {
		t.Fatalf("legacy PowerShell hook returned %s", got)
	}
	if err := listener.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.AcceptUnix()
	if err == nil {
		conn.Close()
		t.Fatal("legacy PowerShell hook connected to the node")
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestPowerShellHookWriteBoundaryForwardsNodeDecision(t *testing.T) {
	t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", "1")
	for _, test := range []struct {
		name, output string
	}{
		{"allow", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`},
		{"deny", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Delegate this write."}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener := listenPowerShellHook(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			const pane = "w1:p1"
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
				if req.Kind != "hook" || req.Pane != pane || req.Attempt == "" || string(req.Input) != powerShellHookInput {
					answered <- fmt.Errorf("unexpected PowerShell hook request: %+v", req)
					return
				}
				_, err = fmt.Fprintln(conn, `{"ok":true,"output":`+test.output+"}")
				answered <- err
			}()

			if got := Hook(ctx, json.RawMessage(powerShellHookInput), pane); string(got) != test.output {
				t.Fatalf("PowerShell hook returned %s, want %s", got, test.output)
			}
			select {
			case err := <-answered:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("the node did not receive the hook")
			}
		})
	}
}

func TestPowerShellHookWriteBoundaryDeniesWithoutNode(t *testing.T) {
	t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", "1")
	t.Setenv("PERSONA_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	got := Hook(ctx, json.RawMessage(powerShellHookInput), "")
	var reply struct {
		Output struct {
			Event    string `json:"hookEventName"`
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(got, &reply); err != nil || reply.Output.Event != "PreToolUse" ||
		reply.Output.Decision != "deny" || reply.Output.Reason != i18n.T(i18n.From(ctx), "node-write-boundary.unavailable") {
		t.Fatalf("PowerShell hook failed to deny without the node: %s (%v)", got, err)
	}
}

func listenPowerShellHook(t *testing.T) *net.UnixListener {
	t.Helper()
	dir, err := os.MkdirTemp("", "ph")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("PERSONA_HOME", dir)
	path := SocketPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}
