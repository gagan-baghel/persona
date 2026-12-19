package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/mcpdedup"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/mcpserver"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
	"github.com/nwverse/persona/server/internal/toolschema"
)

// Use real manager discovery, stdio framing and the node's envelope builder.
// The local socket fixture substitutes only for process identity and transport.
func TestMCPSchemaSurfaceRoundTrip(t *testing.T) {
	node := grouptest.Inventory("server", "conv1")
	f := newEvidenceFixture(t, nil, "")
	cfg := assistant.Settings{MachineID: "server", Main: "conv1", ToolSurface: assistantwire.ToolSurfaceCompact}
	if err := f.store.PutSetting(t.Context(), "assistant", cfg); err != nil {
		t.Fatal(err)
	}
	svc := assistant.New(assistant.Options{Hub: node, Devices: node.Fleet(), Store: func() assistant.Store { return f.store }, Modules: kernel.Builtin(), Logf: func(string, ...any) {}})
	catalog := func(ctx context.Context, surface bool) (map[string]any, error) {
		raw, _ := json.Marshal(assistantwire.MCPToolsQuery{SessionID: "conv1", Assistant: true, WithSOTASurface: surface, WithSOTASurfaceScene: surface})
		out, ok, err := svc.NodeRequest(ctx, "server", "mcp.tools", raw)
		if err != nil || !ok {
			return nil, fmt.Errorf("discovery failed: %v", err)
		}
		return out.(map[string]any), nil
	}
	base, err := catalog(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := catalog(t.Context(), true)
	if err != nil || directory["sota_surface"] != true || directory["sota_scene"] != "main" {
		t.Fatalf("compact discovery: %v, %v, %v", err, directory["sota_surface"], directory["sota_scene"])
	}
	// Keep this test on one immutable catalog, without a revision watch.
	delete(directory, "revision")
	directory["session"] = "conv1"
	root, err := os.MkdirTemp("", "schema")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	t.Setenv("PERSONA_HOME", root)
	t.Setenv("PERSONA_ASSISTANT", "1")
	t.Setenv("PERSONA_SESSION_ID", "conv1")
	path := nodeclient.SocketPath()
	if filepath.Dir(path) != root {
		t.Fatalf("unexpected socket directory")
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	serve := func(conn net.Conn) {
		defer conn.Close()
		var req nodeclient.Request
		if err := json.NewDecoder(conn).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		enc := json.NewEncoder(conn)
		if req.Kind == "mcp.tools" {
			if !req.WithSOTASurface || !req.WithSOTASurfaceScene {
				t.Error("missing compact discovery flags")
			}
			_ = enc.Encode(directory)
			return
		}
		raw, _ := json.Marshal(req.MCPCallParams("conv1", true, false, req.OpID))
		p, err := mcpdedup.DecodeRequest(raw)
		if err != nil {
			t.Error(err)
			return
		}
		bound := p.WithSchema(ctx, "server", toolfold.SceneMain, func(context.Context, string, string, bool, bool) ([]proto.Tool, error) {
			return base["tools"].([]proto.Tool), nil
		}, func(context.Context) string { return "en" }, nil)
		if !req.ClientSchemaSOTA || toolschema.Status(bound, p.Name()) != toolschema.Current {
			t.Errorf("unexpected schema for %s (compact=%v)", p.Name(), req.ClientSchemaCompact)
		}
		_ = enc.Encode(proto.TextResult(fmt.Sprintf("%s/%t/%s", p.Name(), req.ClientSchemaCompact, req.ClientSchemaHash), false))
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			serve(conn)
		}
	}()
	defer func() { ln.Close(); <-done }()
	client, server := net.Pipe()
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	go func() { defer server.Close(); _ = mcpserver.Serve(ctx, "test", server, server) }()
	enc, dec := json.NewEncoder(client), json.NewDecoder(client)
	id := 0
	type tool struct {
		Name        string
		InputSchema json.RawMessage
	}
	type result struct {
		Tools   []tool
		Content []struct{ Text string }
	}
	request := func(method string, params any) result {
		t.Helper()
		id++
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for {
			var reply struct {
				ID     int
				Result result
				Error  json.RawMessage
			}
			if err := dec.Decode(&reply); err != nil {
				t.Fatal(err)
			}
			if reply.ID == 0 {
				continue
			}
			if reply.ID != id || len(reply.Error) > 0 {
				t.Fatalf("response %d: %s", reply.ID, reply.Error)
			}
			return reply.Result
		}
	}
	list := request("tools/list", map[string]any{})
	if len(list.Tools) == 0 {
		t.Fatal("empty list")
	}
	for _, name := range []string{"task_review", "ask_escalate"} {
		for _, compact := range []bool{false, true} {
			search := request("tools/call", map[string]any{"name": "persona_tools_search", "arguments": map[string]any{"names": []string{name}, "compact": compact}})
			var hits result
			if len(search.Content) == 0 || json.Unmarshal([]byte(search.Content[0].Text), &hits) != nil || len(hits.Tools) != 1 || hits.Tools[0].Name != name {
				t.Fatalf("missing %s in search: %+v", name, search.Content)
			}
			call := request("tools/call", map[string]any{"name": "persona_tool_call", "arguments": map[string]any{"name": name, "arguments": map[string]any{"client_schema_hash": "forged"}}})
			want := fmt.Sprintf("%s/%t/%s", name, compact, toolschema.Fingerprint(hits.Tools[0].InputSchema))
			if len(call.Content) == 0 || call.Content[0].Text != want {
				t.Fatalf("want %s, got %+v", want, call.Content)
			}
		}
	}
}
