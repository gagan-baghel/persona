// Package exttools owns the assistant-side boundary for extension-declared
// mcp_tools (slice T13401-5 of #13401): an enabled extension's switched-on read
// tools are offered in the main conversation space only, and their availability
// is read live from the extension manager (internal/extmgr). The root assistant
// Service wires these pure decisions into its tool listing and call routing; the
// manager-side registry, shadowing and mcp_tools.call relay stay in
// internal/extmgr. The MCP discovery change cursor this package also owns is the
// signal the manager's MCPToolsChanged callback rotates.
//
//persona:layer library
package exttools

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

type Provider interface {
	ConnectorOwner
	AgentTools(ctx context.Context, assistant bool) (agents, assistantOnly []proto.Tool)
	CallTool(ctx context.Context, machine, session, name string, args json.RawMessage, assistant bool) (proto.ToolResult, bool)
	ToolAccess(name string) (known, readOnly bool)
}

func GuestTools(all []proto.Tool, allowed []string) []proto.Tool {
	out := []proto.Tool{}
	for _, tool := range all {
		if slices.Contains(allowed, tool.Name) {
			out = append(out, tool)
		}
	}
	return out
}

func GuestConnectors(ctx context.Context, provider Provider) []proto.Tool {
	if provider == nil {
		return nil
	}
	agents, assistantOnly := provider.AgentTools(ctx, true)
	var tools []proto.Tool
	for _, tool := range append(agents, assistantOnly...) {
		if provider.ConnectorTool(tool.Name) {
			tools = append(tools, tool)
		}
	}
	return tools
}

// Offered is the manager's live view of the extension mcp_tools it currently
// offers (internal/extmgr.Manager.ExtensionAssistantTool). The production
// manager and test fakes satisfy it structurally.
type Offered interface {
	ExtensionAssistantTool(name string) bool
}

// ownerOffered asserts the manager predicate from the root Service's extension
// seam (static type ExtensionTools, which does not name this optional method).
// A nil or unrelated owner yields nil, so callers fail closed to "no extension
// tools" rather than panicking.
func ownerOffered(owner any) Offered {
	o, _ := owner.(Offered)
	return o
}

// FilterMainSpace removes extension tools from a listed tool set for a
// conversation whose caller space is not the main space. callerSpace is "" for
// the main track (s.agentCallerSpace returns "" there); a health, domain or
// other space passes its space id and the extension tools are dropped. When the
// owner does not offer the predicate or the space is main, tools is returned
// unchanged.
func FilterMainSpace(tools []proto.Tool, owner any, callerSpace string) []proto.Tool {
	if callerSpace == "" {
		return tools
	}
	offered := ownerOffered(owner)
	if offered == nil {
		return tools
	}
	return slices.DeleteFunc(tools, func(t proto.Tool) bool {
		return offered.ExtensionAssistantTool(t.Name)
	})
}

// IsExtensionTool reports whether name is an offered extension tool for an
// assistant caller. Coding-Agent calls (assistant=false) do not take this
// main-space boundary; the manager's own agents eligibility governs that path.
func IsExtensionTool(owner any, assistant bool, name string) bool {
	if !assistant {
		return false
	}
	offered := ownerOffered(owner)
	return offered != nil && offered.ExtensionAssistantTool(name)
}

// NotOfferedResult is the model-facing refusal for an extension tool called
// from a non-main space. The sentence is part of the slice's acceptance and is
// asserted by the assistant tests.
func NotOfferedResult(name string) proto.ToolResult {
	return proto.TextResult(name+" is not offered in this conversation", true)
}

// RefuseCall returns the refusal result and true when an extension tool is
// called from a non-main space. It returns the zero result and false otherwise;
// the caller then proceeds to the manager dispatch.
func RefuseCall(owner any, assistant bool, name, callerSpace string) (proto.ToolResult, bool) {
	if IsExtensionTool(owner, assistant, name) && callerSpace != "" {
		return NotOfferedResult(name), true
	}
	return proto.ToolResult{}, false
}

// BeforeCall is the one-stop seam for mcpCallWithOrigin: it reports whether the
// call is an offered extension tool (so the root attaches the call context as for
// connectors) and, when that tool is called from a non-main space, the refusal
// result to return.
func BeforeCall(owner any, assistant bool, name, callerSpace string) (extTool bool, result proto.ToolResult, refuse bool) {
	extTool = IsExtensionTool(owner, assistant, name)
	if extTool && callerSpace != "" {
		return true, NotOfferedResult(name), true
	}
	return extTool, proto.ToolResult{}, false
}

// ConnectorOwner is the manager's current connector-ownership predicate
// (internal/extmgr.Manager.ConnectorTool and the root ExtensionTools seam). It
// lets guest authorization check the live registry rather than a persisted name.
type ConnectorOwner interface {
	ConnectorTool(name string) bool
}

// PlainGuestConnectorOnly authorizes a plain guest's allowlisted tool name by
// CURRENT connector ownership, not the persisted name alone. A plain guest
// (guest record Kind == "") may use only connector tools it was granted; if the
// connector behind a granted name was removed and the name is now an extension
// mcp_tools tool (or nothing), the call is denied. Non-plain guest kinds
// (bot_group, bot_handoff, meeting) have their own reply/module dispatchers and
// return true here; their allowlist and handlers govern them separately.
func PlainGuestConnectorOnly(owner any, kind, name string) bool {
	if kind != "" {
		return true
	}
	co, _ := owner.(ConnectorOwner)
	return co != nil && co.ConnectorTool(name)
}
