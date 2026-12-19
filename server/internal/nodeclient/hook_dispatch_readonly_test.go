package nodeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func decodePreToolDeny(t *testing.T, raw json.RawMessage) (decision, reason string) {
	t.Helper()
	if len(raw) == 0 {
		return "", ""
	}
	var reply struct {
		Continue bool `json:"continue"`
		Output   struct {
			Event    string `json:"hookEventName"`
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatalf("decode hook output %q: %v", raw, err)
	}
	if reply.Output.Event != "" && reply.Output.Event != "PreToolUse" {
		t.Fatalf("unexpected hookEventName %q in %s", reply.Output.Event, raw)
	}
	if reply.Output.Decision == "" && reply.Continue {
		return "continue", ""
	}
	return reply.Output.Decision, reply.Output.Reason
}

func TestDispatchReadonlyPowerShellForwardsToNode(t *testing.T) {
	t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", "")
	t.Setenv(DispatchReadonlyEnv, "1")
	listener := listenPowerShellHook(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	const wantOut = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"readonly blocked PowerShell"}}`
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
		if req.Kind != "hook" || !req.DispatchReadonly || req.WriteBoundary {
			answered <- fmt.Errorf("unexpected readonly hook request: %+v", req)
			return
		}
		_, err = fmt.Fprintln(conn, `{"ok":true,"output":`+wantOut+`}`)
		answered <- err
	}()

	got := Hook(ctx, json.RawMessage(powerShellHookInput), "w1:p1")
	if string(got) != wantOut {
		t.Fatalf("readonly PowerShell hook returned %s, want %s", got, wantOut)
	}
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
}

func TestDispatchReadonlyUnavailableDeniesWithoutNodeAndInStandby(t *testing.T) {
	t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", "")
	t.Setenv(DispatchReadonlyEnv, "1")

	deniedTools := []string{
		"PowerShell", "Bash", "Write", "Edit", "MultiEdit", "NotebookEdit",
		"EnterPlanMode", "ExitPlanMode", "mcp__github__create_issue", "mcp__cua-driver__click",
		"Agent", "Task", "KillShell", "FutureTool", "",
	}
	allowedTools := []string{
		"Read", "Grep", "Glob", "LS", "NotebookRead", "WebFetch", "WebSearch", "ToolSearch", "AskUserQuestion",
	}

	t.Run("no_node", func(t *testing.T) {
		t.Setenv("PERSONA_HOME", t.TempDir())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		for _, tool := range deniedTools {
			in, _ := json.Marshal(map[string]any{
				"hook_event_name": "PreToolUse",
				"tool_name":       tool,
				"tool_input":      map[string]any{"command": "Get-Date"},
			})
			dec, reason := decodePreToolDeny(t, Hook(ctx, in, "w1:p1"))
			subject := tool
			if subject == "" {
				subject = "unknown"
			}
			wantReason := i18n.T(i18n.From(ctx), "node-dispatch-readonly.unavailable", i18n.Args{"subject": subject})
			if dec != "deny" || reason != wantReason {
				t.Fatalf("no_node tool=%q: got (%q, %q), want (deny, %q)", tool, dec, reason, wantReason)
			}
		}
		for _, tool := range allowedTools {
			in, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool})
			if got := Hook(ctx, in, "w1:p1"); got != nil {
				t.Fatalf("no_node allowed tool=%q returned %s, want nil", tool, got)
			}
		}
		// Malformed JSON fails closed on readonly dispatches.
		if dec, reason := decodePreToolDeny(t, Hook(ctx, json.RawMessage(`{bad`), "w1:p1")); dec != "deny" || reason == "" {
			t.Fatalf("no_node malformed input = (%q, %q), want deny", dec, reason)
		}
		// Non-PreToolUse events are not denied when the node is away.
		if got := Hook(ctx, json.RawMessage(`{"hook_event_name":"Stop","session_id":"s1"}`), "w1:p1"); got != nil {
			t.Fatalf("no_node Stop returned %s, want nil", got)
		}
	})

	t.Run("standby", func(t *testing.T) {
		listener := listenPowerShellHook(t)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		cases := append([]string{}, deniedTools...)
		cases = append(cases, allowedTools...)
		done := make(chan error, 1)
		go func() {
			for range cases {
				conn, err := listener.AcceptUnix()
				if err != nil {
					done <- err
					return
				}
				var req Request
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					conn.Close()
					done <- err
					return
				}
				if !req.DispatchReadonly {
					conn.Close()
					done <- fmt.Errorf("standby request missing DispatchReadonly: %+v", req)
					return
				}
				_, err = fmt.Fprintln(conn, `{"output":null,"standby":true}`)
				conn.Close()
				if err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()

		for _, tool := range deniedTools {
			in, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool})
			dec, reason := decodePreToolDeny(t, Hook(ctx, in, "w1:p1"))
			if dec != "deny" || reason == "" {
				t.Fatalf("standby tool=%q: got (%q, %q), want deny", tool, dec, reason)
			}
		}
		for _, tool := range allowedTools {
			in, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool})
			if got := Hook(ctx, in, "w1:p1"); got != nil {
				t.Fatalf("standby allowed tool=%q returned %s, want nil", tool, got)
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestRunHookDispatchReadonlyFlagAndInvalidJSON(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// Invalid JSON with PERSONA_DISPATCH_READONLY=1 fails closed.
	t.Run("invalid_json_with_env", func(t *testing.T) {
		t.Setenv(DispatchReadonlyEnv, "1")
		var out bytes.Buffer
		RunHook(ctx, nil, strings.NewReader("{bad"), &out)
		dec, reason := decodePreToolDeny(t, out.Bytes())
		if dec != "deny" || reason == "" {
			t.Fatalf("RunHook invalid JSON with env = (%q, %q), want deny", dec, reason)
		}
	})

	// Invalid JSON with --dispatch-readonly flag fails closed even without env.
	t.Run("invalid_json_with_flag", func(t *testing.T) {
		t.Setenv(DispatchReadonlyEnv, "")
		var out bytes.Buffer
		RunHook(ctx, []string{DispatchReadonlyFlag}, strings.NewReader("{bad"), &out)
		dec, reason := decodePreToolDeny(t, out.Bytes())
		if dec != "deny" || reason == "" {
			t.Fatalf("RunHook invalid JSON with flag = (%q, %q), want deny", dec, reason)
		}
	})

	// Invalid JSON on ordinary session without readonly markers stays silent.
	t.Run("invalid_json_ordinary_silent", func(t *testing.T) {
		t.Setenv(DispatchReadonlyEnv, "")
		var out bytes.Buffer
		RunHook(ctx, nil, strings.NewReader("{bad"), &out)
		if out.Len() != 0 {
			t.Fatalf("ordinary RunHook invalid JSON wrote %q, want empty", out.String())
		}
	})

	// --dispatch-readonly flag forwards PowerShell with DispatchReadonly+ReadonlyOnly even without env.
	t.Run("flag_forwards_powershell_and_marks_readonly_only", func(t *testing.T) {
		t.Setenv("PERSONA_MAIN_WRITE_BOUNDARY", "")
		t.Setenv(DispatchReadonlyEnv, "")
		listener := listenPowerShellHook(t)
		const wantOut = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"flag blocked"}}`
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
			if !req.DispatchReadonly || !req.ReadonlyOnly {
				answered <- fmt.Errorf("expected DispatchReadonly+ReadonlyOnly, got %+v", req)
				return
			}
			_, err = fmt.Fprintln(conn, `{"ok":true,"output":`+wantOut+`}`)
			answered <- err
		}()
		var out bytes.Buffer
		RunHook(ctx, []string{DispatchReadonlyFlag}, strings.NewReader(powerShellHookInput), &out)
		if strings.TrimSpace(out.String()) != wantOut {
			t.Fatalf("RunHook(--dispatch-readonly) = %q, want %q", out.String(), wantOut)
		}
		if err := <-answered; err != nil {
			t.Fatal(err)
		}
	})
}
