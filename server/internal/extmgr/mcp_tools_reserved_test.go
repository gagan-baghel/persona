package extmgr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The manager reserves the hub's own assistant tool names (prompts.ToolNames) under mcp_tools when it attaches the
// extension registry, and the registry refuses every family of them too. An extension whose id is "ask" declaring
// "ask_more" shares the ask_ family with the built-in ask_user (and ask_escalate, ask_user_withdraw), so its preview
// is refused with the English family error.
func TestMCPToolsManagerReservesHubFamilies(t *testing.T) {
	// Pin the premise: ask_user is one of the hub's own tool names the manager reserves.
	if !slices.Contains(prompts.ToolNames(), "ask_user") {
		t.Fatal("prompts.ToolNames no longer contains ask_user; update this test's family example")
	}
	h, _ := extensionTestHub(t)
	reg := h.extensions.reg
	if reg == nil {
		t.Fatal("the manager's extension registry was not attached")
	}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "bin", "ask")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	manifest := fmt.Sprintf(`{
  "manifest_version": 1,
  "id": "ask",
  "name": "Ask More Tools",
  "version": "1.0.0",
  "engines": {"plugin_protocol": 1},
  "runtime": {"command": {%q: "bin/ask"}},
  "activation_events": ["on_call"],
  "contributes": {"mcp_tools": [
    {"id": "ask_more", "description": "Ask one more question.", "access": "read",
     "input_schema": {"type": "object", "properties": {}}}
  ]}
}`, platform)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := reg.Preview(context.Background(), "dir:"+dir, "")
	if err == nil {
		t.Fatal("the manager registry must refuse ask/ask_more: it shares the ask_ family of the hub's own tools")
	}
	if !strings.Contains(err.Error(), `mcp_tools: "ask_more" starts like the hub's own tools`) {
		t.Fatalf("want the English reserved-family refusal for ask_more, got: %v", err)
	}
	if !strings.Contains(err.Error(), "(ask_") {
		t.Fatalf("the refusal must name a reserved ask_ family tool, got: %v", err)
	}
}
