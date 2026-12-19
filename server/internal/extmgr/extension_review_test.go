package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

func init() {
	if os.Getenv("PERSONA_TEST_REVIEW_TOOL") != "1" {
		return
	}
	var hub *ext.Hub
	ext.Main(ext.Program{ID: "reviewer", Version: "1.0.0",
		Init: func(_ context.Context, _ *ext.Init, client *ext.Hub) (map[string]any, error) {
			hub = client
			return nil, nil
		},
		Namespaces: map[string]ext.Handler{"mcp_tools": func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
			var call wire.MCPToolCallParams
			if err := json.Unmarshal(raw, &call); err != nil {
				return nil, err
			}
			if call.ReviewTicket == "" {
				call.ReviewTicket = "0123456789abcdef0123456789abcdef"
			}
			request := wire.ReviewRunParams{Ticket: call.ReviewTicket, Instructions: "Identify risks", MaxOutputTokens: 1024}
			for _, field := range []string{"session_id", "machine_id", "model", "context_files", "plan_id", "messages", "daily_limit"} {
				forged := map[string]any{"ticket": request.Ticket, "instructions": request.Instructions, "max_output_tokens": 1024, field: "other"}
				var failure *ext.Error
				if err := hub.Call(ctx, "review.run", forged, nil); !errors.As(err, &failure) || failure.Code != "invalid_params" {
					return nil, fmt.Errorf("accepted %s or wrong error: %v", field, err)
				}
			}
			result, err := hub.RunReview(ctx, request)
			if err != nil {
				return nil, err
			}
			var failure *ext.Error
			if _, err := hub.RunReview(ctx, request); !errors.As(err, &failure) || failure.Code != "permission_denied" {
				return nil, fmt.Errorf("replayed review: %v", err)
			}
			return wire.MCPToolCallResult{Text: result.Text}, nil
		}},
	})
	os.Exit(0)
}

type reviewProbe struct {
	calls atomic.Int32
	check func(context.Context, func() bool)
}

func (probe *reviewProbe) RunScopedReview(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, owner bool, source wire.ReviewSource, request wire.ReviewRunParams, current func() bool) (wire.ReviewRunResult, error) {
	probe.calls.Add(1)
	if !current() || !owner || machine != "local" || session != "conversation" || source.PlanID != "plan" || len(source.ContextFiles) != 1 || source.ContextFiles[0] != "file.txt" || request.Instructions != "Identify risks" || request.MaxOutputTokens != 1024 {
		return wire.ReviewRunResult{}, errors.New("wrong invocation")
	}
	if probe.check != nil {
		probe.check(ctx, current)
	}
	return wire.ReviewRunResult{Text: "reviewed", Model: "example", Provider: "provider", Used: 1, Limit: 10, ResetsAt: time.Now().UTC(),
		Snapshot: wire.ReviewSnapshot{Kind: wire.ReviewSourceKindPlan, ContentHash: "sha256:" + strings.Repeat("a", 64), Files: []wire.ReviewFileReceipt{}}}, nil
}

func startReviewTool(t *testing.T, grant string, probe *reviewProbe) *Manager {
	t.Helper()
	manager, _ := extensionTestHub(t)
	manager.opts.ScopedReview = probe
	dir := declarativePackage(t, fmt.Sprintf(`{
		"manifest_version":1,"id":"reviewer","name":"Reviewer","version":"1.0.0","engines":{"extension_protocol":1},
		"runtime":{"command":{%q:"program"}},"activation_events":["on_startup"],"permissions":%s,
		"contributes":{"mcp_tools":[{"id":"reviewer_check","description":"Check a plan.","access":"read","input_schema":{"type":"object"}}]}
	}`, runtime.GOOS+"-"+runtime.GOARCH, grant))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "program"), []byte(fmt.Sprintf("#!/bin/sh\nPERSONA_TEST_REVIEW_TOOL=1 exec %q\n", self)), 0755); err != nil {
		t.Fatal(err)
	}
	installForTest(t, manager, dir)
	waitLong(t, "review program", func() bool {
		program := manager.extensions.get("reviewer")
		return program != nil && program.proc != nil && program.proc.Ready()
	})
	return manager
}

func reviewToolContext(ctx context.Context) context.Context {
	ctx = connector.WithOwnerCaller(connector.WithToolCallScope(ctx, true, false))
	return connector.WithCallContext(ctx, connector.CallContext{ConversationID: "conversation"})
}

const reviewToolArgs = `{"plan_id":"plan","context_files":["file.txt"]}`

func invokeReview(ctx context.Context, manager *Manager, args string) proto.ToolResult {
	result, _ := manager.CallTool(ctx, "local", "conversation", "reviewer_check", json.RawMessage(args), true)
	return result
}

func TestScopedReviewProcess(t *testing.T) {
	for _, grant := range []string{`{}`, `{"hub_api":true}`, `{"hub":["models"]}`, `{"hub":["review.run"]}`} {
		t.Run(grant, func(t *testing.T) {
			probe := new(reviewProbe)
			manager := startReviewTool(t, grant, probe)
			ctx := reviewToolContext(t.Context())
			for _, args := range []string{`{}`, `{"plan_id":"plan","todo_id":"other"}`, `{"plan_id":"plan","todo_id":null}`, `{"PLAN_ID":"plan"}`, `{"plan_id":"plan","context_files":["a","b","c","d","e","f","g","h","i"]}`} {
				if result := invokeReview(ctx, manager, args); !result.IsError {
					t.Fatalf("accepted source %s: %+v", args, result)
				}
			}
			for _, bad := range []context.Context{t.Context(), connector.WithToolCallScope(ctx, true, true), connector.WithoutOwnerCaller(ctx), connector.WithCallContext(ctx, connector.CallContext{ConversationID: "other"})} {
				if result := invokeReview(bad, manager, reviewToolArgs); !result.IsError {
					t.Fatalf("accepted invalid caller: %+v", result)
				}
			}
			if probe.calls.Load() != 0 {
				t.Fatal("invalid request reached reviewer")
			}
			result := invokeReview(ctx, manager, reviewToolArgs)
			if grant == `{"hub":["review.run"]}` {
				if result.IsError || mcpToolResultText(result) != "reviewed" || probe.calls.Load() != 1 {
					t.Fatalf("review: %+v, calls=%d", result, probe.calls.Load())
				}
			} else if !result.IsError || !strings.Contains(mcpToolResultText(result), "explicit access") || probe.calls.Load() != 0 {
				t.Fatalf("unauthorized: %+v, calls=%d", result, probe.calls.Load())
			}
		})
	}
}

func TestScopedReviewRetiredDuringCall(t *testing.T) {
	for _, change := range []string{"disable", "restart"} {
		t.Run(change, func(t *testing.T) {
			entered := make(chan context.Context, 1)
			release := make(chan struct{})
			fenced := make(chan bool, 1)
			probe := &reviewProbe{check: func(ctx context.Context, current func() bool) {
				entered <- context.WithoutCancel(ctx)
				select {
				case <-release:
				case <-ctx.Done():
				}
				fenced <- !current()
			}}
			manager := startReviewTool(t, `{"hub":["review.run"]}`, probe)
			program := manager.extensions.get("reviewer")
			done := make(chan proto.ToolResult, 1)
			go func() { done <- invokeReview(reviewToolContext(t.Context()), manager, reviewToolArgs) }()
			var prior context.Context
			select {
			case prior = <-entered:
			case result := <-done:
				t.Fatalf("review not reached: %+v", result)
			case <-time.After(10 * time.Second):
				t.Fatal("review timed out")
			}
			if change == "restart" {
				generation := program.proc.Generation()
				program.proc.Restart()
				waitLong(t, "new generation", func() bool { return program.proc.Generation() > generation })
			} else if err := manager.extensions.reg.SetEnabled(t.Context(), "reviewer", false, "app"); err != nil {
				t.Fatal(err)
			}
			close(release)
			if result := <-done; !result.IsError || !<-fenced {
				t.Fatalf("retired reviewer delivered a result: %+v", result)
			}
			out, err := program.proc.Spec().Handle(prior, "review.run", json.RawMessage(`{"ticket":"0123456789abcdef0123456789abcdef","instructions":"check","max_output_tokens":1024}`))
			var failure *rpc.Error
			if out != nil || !errors.As(err, &failure) || failure.Code != extension.CodePermissionDenied {
				t.Fatalf("stale callback: %v, %v", out, err)
			}
		})
	}
}
