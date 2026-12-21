package larkxdm

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestDispatchRoutesReadOnlyToStandardCall(t *testing.T) {
	s := &Service{}
	called := false
	standard := func(_ context.Context, session, name string, _ json.RawMessage, origin string) proto.ToolResult {
		called = true
		if session != "sess-1" || name != "kb_search" || origin != "larkx" {
			t.Fatalf("standard call = %q %q %q", session, name, origin)
		}
		return proto.TextResult("ok", false)
	}
	res := s.Dispatch(context.Background(), "key-1", "sess-1", "kb_search", json.RawMessage(`{}`), "larkx", standard)
	if !called {
		t.Fatal("standard call was not invoked for a read-only tool")
	}
	if res.IsError || res.Content[0].Text != "ok" {
		t.Fatalf("unexpected result %+v", res)
	}
}

func TestDispatchUnknownToolFailsClosed(t *testing.T) {
	s := &Service{}
	called := false
	standard := func(context.Context, string, string, json.RawMessage, string) proto.ToolResult {
		called = true
		return proto.TextResult("should not run", false)
	}
	res := s.Dispatch(context.Background(), "k", "s", "bash", nil, "", standard)
	if called {
		t.Fatal("standard call must not run for a non-listed tool")
	}
	if !res.IsError {
		t.Fatalf("unknown tool must be an error result, got %+v", res)
	}
}

func TestStartGuestParamKindOnlyAboveUniversalCap(t *testing.T) {
	small := StartGuestParam("visitor-key", []string{ReplyTool, "kb_search"})
	if _, ok := small["kind"]; ok {
		t.Fatalf("reply/read-only list within 8 tools must omit kind, got %+v", small)
	}
	tools := make([]string, 0, 9)
	tools = append(tools, ReplyTool)
	for i := 0; i < 8; i++ {
		tools = append(tools, ReadOnlyToolNames[i%len(ReadOnlyToolNames)])
	}
	big := StartGuestParam("visitor-key", tools)
	if big["kind"] != GuestKind {
		t.Fatalf("list over 8 must carry kind=%q, got %v", GuestKind, big["kind"])
	}
	if StartGuestParam("", tools)["kind"] != nil {
		t.Fatal("empty larkx key must not set the kind")
	}
}
