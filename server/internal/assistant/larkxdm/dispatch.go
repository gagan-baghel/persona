package larkxdm

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// WorkspacePrefix marks the bounded scoped workspace read tools.
const WorkspacePrefix = "workspace_"

// UniversalToolCap is the node's ordinary guest tool-count ceiling (assistant maxGuestTools / node maxGuestTools).
const UniversalToolCap = 8

// StartGuestParam builds the node guest-start parameter map. The larkx_dm kind (which raises the node cap to 24) is
// sent only for a private-DM guest whose list exceeds the universal cap, so reply-only guests still start on nodes
// that do not know the kind yet.
func StartGuestParam(larkxKey string, tools []string) map[string]any {
	guest := map[string]any{"tools": tools}
	if larkxKey != "" && len(tools) > UniversalToolCap {
		guest["kind"] = GuestKind
	}
	return guest
}

// StandardCall runs one curated standard read-only tool through the root-owned assistant MCP path. The root
// supplies it because mcpCallWithOrigin and the in-turn A2A attach stay in the assistant root package.
type StandardCall func(ctx context.Context, session, name string, args json.RawMessage, origin string) proto.ToolResult

// Dispatch routes one private-DM guest tool call to its bounded handler. Reply and workspace calls stay in this
// component's budget/revision gates; the curated read-only tier goes through the root assistant path as the guest
// session itself (the guest book is keyed by that session id, so it must not be runtime-remapped).
func (s *Service) Dispatch(ctx context.Context, key, session, name string, args json.RawMessage, origin string, standard StandardCall) proto.ToolResult {
	switch {
	case name == ReplyTool:
		return s.ReplyCall(ctx, key, session, name, args)
	case strings.HasPrefix(name, WorkspacePrefix):
		return s.WorkspaceRead(ctx, key, session, name, args)
	case IsReadOnlyTool(name):
		return standard(ctx, session, name, args, origin)
	default:
		// Any other name is outside this guest kind's surface; guestRefuses normally rejects it first.
		return proto.TextResult("unknown tool "+name, true)
	}
}
