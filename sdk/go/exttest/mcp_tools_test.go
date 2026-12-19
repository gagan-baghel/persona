package exttest_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

// mcpToolsManifest declares two read tools and one write tool under the mcp_tools point. The tool names follow the
// prefix rule (the extension id "mcptoolsdemo" without '-' plus '_').
var mcpToolsManifest = []byte(`{
  "manifest_version": 1, "id": "mcptoolsdemo", "name": "MCP Tools Demo", "version": "1.0.0",
  "engines": {"extension_protocol": 1},
  "runtime": {"command": "bin/mcptoolsdemo"},
  "activation_events": ["on_startup"],
  "contributes": {
    "mcp_tools": [
      {"id": "mcptoolsdemo_find", "description": "Find notes whose title or text has the words.",
       "input_schema": {"type": "object", "properties": {"query": {"type": "string"}}, "required": ["query"]},
       "access": "read"},
      {"id": "mcptoolsdemo_list", "description": "List the notes.",
       "input_schema": {"type": "object", "properties": {}}, "access": "read"},
      {"id": "mcptoolsdemo_save", "description": "Save a new note.",
       "input_schema": {"type": "object", "properties": {"title": {"type": "string"}, "text": {"type": "string"}},
        "required": ["title", "text"]}, "access": "write"}
    ]
  }
}`)

// mcpToolsProgram answers the three mcp_tools methods with the generated wire types and records every short method
// plus the tool it named, so the test can prove CheckMCPTools never drives mcp_tools.do.
type mcpToolsProgram struct {
	mu    sync.Mutex
	calls []string
}

func (p *mcpToolsProgram) record(call string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, call)
}

func (p *mcpToolsProgram) recorded() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

func (p *mcpToolsProgram) program() ext.Program {
	tools := []string{"mcptoolsdemo_find", "mcptoolsdemo_list", "mcptoolsdemo_save"}
	return ext.Program{
		ID: "mcptoolsdemo", Version: "1.0.0", Manifest: mcpToolsManifest,
		Namespaces: map[string]ext.Handler{
			ext.MCPToolsNamespace: ext.Methods{
				"call": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolCallResult, error) {
					p.record("call:" + string(req.Contribution))
					return wire.MCPToolCallResult{Text: "answer for " + string(req.Contribution)}, nil
				}),
				"describe": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolDescribeResult, error) {
					p.record("describe:" + string(req.Contribution))
					return wire.MCPToolDescribeResult{Summary: "Save the note with the given title and text."}, nil
				}),
				"do": ext.Method(func(ctx context.Context, req wire.MCPToolDoParams) (wire.MCPToolCallResult, error) {
					p.record("do:" + string(req.Contribution))
					return wire.MCPToolCallResult{Text: "saved " + string(req.RequestID)}, nil
				}),
			}.For(tools...),
		},
	}
}

// A program that answers every declared read and the write's describe passes CheckMCPTools; the kit makes exactly the
// read calls and the describe, and never calls do. The write method itself still works when the hub calls it after
// approval.
func TestCheckMCPToolsPassesForACompleteProgram(t *testing.T) {
	p := &mcpToolsProgram{}
	h := exttest.CheckMCPTools(t, mcpToolsManifest, exttest.Serve(t, p.program()))
	if h == nil {
		t.Fatal("CheckMCPTools returned no host")
	}
	want := []string{
		"call:mcptoolsdemo_find",
		"call:mcptoolsdemo_list",
		"describe:mcptoolsdemo_save",
	}
	if got := p.recorded(); !slices.Equal(got, want) {
		t.Fatalf("CheckMCPTools drove %v, want %v (and no mcp_tools.do)", got, want)
	}
	for _, call := range p.recorded() {
		if strings.HasPrefix(call, "do:") {
			t.Fatalf("CheckMCPTools called mcp_tools.do: %v", p.recorded())
		}
	}

	var done wire.MCPToolCallResult
	err := h.Call(ext.MCPToolsNamespace+".do", wire.MCPToolDoParams{
		Contribution: "mcptoolsdemo_save",
		Args:         wire.MCPToolArguments(json.RawMessage(`{"title":"Hi","text":"Hello"}`)),
		RequestID:    "req-1",
	}, &done)
	if err != nil || done.Text != "saved req-1" {
		t.Fatalf("mcp_tools.do after approval: %+v %v", done, err)
	}
	if got := p.recorded(); !slices.Equal(got[len(want):], []string{"do:mcptoolsdemo_save"}) {
		t.Fatalf("the direct do call was recorded as %v", got)
	}
}

// A program whose mcp_tools namespace has no methods answers unknown_method to every call; CheckMCPTools must report
// that instead of passing. The failing-T helper keeps the errors so the test can assert them.
func TestCheckMCPToolsFailsWhenTheProgramAnswersUnknownMethod(t *testing.T) {
	ft := &failures{TB: t}
	prog := ext.Program{
		ID:       "mcptoolsdemo",
		Version:  "1.0.0",
		Manifest: mcpToolsManifest,
		Namespaces: map[string]ext.Handler{
			ext.MCPToolsNamespace: ext.Methods{}.For("mcptoolsdemo_find", "mcptoolsdemo_list", "mcptoolsdemo_save"),
		},
	}
	exttest.CheckMCPTools(ft, mcpToolsManifest, exttest.Serve(t, prog))
	ft.runCleanups()
	joined := strings.Join(ft.errs, "\n")
	if len(ft.errs) == 0 || !strings.Contains(joined, wire.ErrorCodeUnknownMethod) {
		t.Fatalf("want conformance failures mentioning %s, got %v", wire.ErrorCodeUnknownMethod, ft.errs)
	}
}

// A program that knows the methods but not the tool the probe names answers no_contribution, and a declared read that
// refuses with a service code (not unknown_method/no_contribution) is accepted by the check.
func TestCheckMCPToolsAcceptsABackendRefusal(t *testing.T) {
	p := &mcpToolsProgram{}
	prog := p.program()
	prog.Namespaces[ext.MCPToolsNamespace] = ext.Methods{
		"call": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolCallResult, error) {
			if req.Contribution == "mcptoolsdemo_find" {
				return wire.MCPToolCallResult{}, &ext.Error{Code: "not_signed_in", Message: "Sign in to the notes service."}
			}
			p.record("call:" + string(req.Contribution))
			return wire.MCPToolCallResult{Text: "ok"}, nil
		}),
		"describe": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolDescribeResult, error) {
			return wire.MCPToolDescribeResult{Summary: "Save the note."}, nil
		}),
	}.For("mcptoolsdemo_find", "mcptoolsdemo_list", "mcptoolsdemo_save")
	exttest.CheckMCPTools(t, mcpToolsManifest, exttest.Serve(t, prog))
	if got := p.recorded(); !slices.Equal(got, []string{"call:mcptoolsdemo_list"}) {
		t.Fatalf("the reachable read was called and the refused one was not recorded: %v", got)
	}
}

// A declared read that refuses with an ordinary Go error carries no protocol code: ext/rpc.go serializes it as an
// *ext.Error with an empty Code, and the round trip through the process protocol keeps it empty. The slice requires
// a refusal to fail with a code other than unknown_method / no_contribution, so CheckMCPTools must reject an
// uncoded refusal instead of accepting it as a backend-unavailable answer.
func TestCheckMCPToolsRejectsAnUncodedRefusal(t *testing.T) {
	ft := &failures{TB: t}
	prog := (&mcpToolsProgram{}).program()
	prog.Namespaces[ext.MCPToolsNamespace] = ext.Methods{
		"call": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolCallResult, error) {
			if req.Contribution == "mcptoolsdemo_find" {
				return wire.MCPToolCallResult{}, errors.New("backend unavailable")
			}
			return wire.MCPToolCallResult{Text: "ok"}, nil
		}),
		"describe": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolDescribeResult, error) {
			return wire.MCPToolDescribeResult{Summary: "Save the note."}, nil
		}),
	}.For("mcptoolsdemo_find", "mcptoolsdemo_list", "mcptoolsdemo_save")
	exttest.CheckMCPTools(ft, mcpToolsManifest, exttest.Serve(t, prog))
	ft.runCleanups()
	joined := strings.Join(ft.errs, "\n")
	if len(ft.errs) == 0 || !strings.Contains(joined, "without an error code") {
		t.Fatalf("want a conformance failure for the uncoded refusal, got %v", ft.errs)
	}
	for _, e := range ft.errs {
		if strings.Contains(e, "does not hold to schema") {
			t.Fatalf("the probe and calls must validate against the schema via Host.Call, got a schema problem: %s", e)
		}
	}
}

// An explicit *ext.Error with an empty code is the same uncoded refusal on the wire and must be rejected too.
func TestCheckMCPToolsRejectsAnEmptyCodeExtError(t *testing.T) {
	ft := &failures{TB: t}
	prog := (&mcpToolsProgram{}).program()
	prog.Namespaces[ext.MCPToolsNamespace] = ext.Methods{
		"call": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolCallResult, error) {
			if req.Contribution == "mcptoolsdemo_find" {
				return wire.MCPToolCallResult{}, &ext.Error{Message: "backend unavailable"}
			}
			return wire.MCPToolCallResult{Text: "ok"}, nil
		}),
		"describe": ext.Method(func(ctx context.Context, req wire.MCPToolCallParams) (wire.MCPToolDescribeResult, error) {
			return wire.MCPToolDescribeResult{Summary: "Save the note."}, nil
		}),
	}.For("mcptoolsdemo_find", "mcptoolsdemo_list", "mcptoolsdemo_save")
	exttest.CheckMCPTools(ft, mcpToolsManifest, exttest.Serve(t, prog))
	ft.runCleanups()
	joined := strings.Join(ft.errs, "\n")
	if len(ft.errs) == 0 || !strings.Contains(joined, "without an error code") {
		t.Fatalf("want a conformance failure for the empty-code *ext.Error, got %v", ft.errs)
	}
}
