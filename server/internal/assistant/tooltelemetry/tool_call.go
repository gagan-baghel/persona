package tooltelemetry

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/mcpdedup"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

type activeCallKey struct{}

type activeCall struct {
	name       string
	recognized atomic.Bool
}

var builtinNames = sync.OnceValue(func() map[string]bool {
	names := make(map[string]bool)
	for _, name := range prompts.ToolNames() {
		names[name] = true
	}
	return names
})

// RecognizeTool marks a registered contribution that dispatch accepted, so its errors can be counted too.
func RecognizeTool(ctx context.Context, name string) {
	if call, ok := ctx.Value(activeCallKey{}).(*activeCall); ok && call.name == name {
		call.recognized.Store(true)
	}
}

// BeginTool tracks one execution, suppressing nested instrumentation when MCP dispatch delegates to Service.Tool.
func (c *Component) BeginTool(ctx context.Context, scene toolfold.Scene, name string) (context.Context, func(proto.ToolResult)) {
	return c.beginTool(ctx, scene, name, "")
}

func (c *Component) beginTool(ctx context.Context, scene toolfold.Scene, name string, via assistantwire.MCPCallVia) (context.Context, func(proto.ToolResult)) {
	if c == nil || ctx.Value(activeCallKey{}) != nil {
		return ctx, func(proto.ToolResult) {}
	}
	call := &activeCall{name: name}
	start := time.Now()
	return context.WithValue(ctx, activeCallKey{}, call), func(result proto.ToolResult) {
		if result.IsError && !builtinNames()[name] && !call.recognized.Load() {
			return // An unknown name can be arbitrary input. Keep it out of the aggregate.
		}
		at := time.Now()
		c.record(assistantwire.CapabilityTool, name, scene, via, result.IsError, at.Sub(start), at)
	}
}

// ObserveMCP wraps the callback inside mcp.call deduplication. Replayed receipts never run the callback.
func (c *Component) ObserveMCP(scene toolfold.Scene, req mcpdedup.Request, run func(context.Context) proto.ToolResult) func(context.Context) mcpdedup.Outcome {
	return func(ctx context.Context) mcpdedup.Outcome {
		ctx, complete := c.beginTool(ctx, scene, req.Name(), req.Via())
		result := run(ctx)
		complete(result)
		return mcpdedup.ClassifyResult(result)
	}
}
