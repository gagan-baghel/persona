package connector

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
)

type workspaceDiscovery struct{ machine, session string }

func WithWorkspaceDiscovery(ctx context.Context, machine, session string) context.Context {
	return context.WithValue(ctx, workspaceDiscovery{}, workspaceDiscovery{machine, session})
}

func WorkspaceDiscovery(ctx context.Context) (string, string) {
	caller, _ := ctx.Value(workspaceDiscovery{}).(workspaceDiscovery)
	return caller.machine, caller.session
}

func WorkspaceOperation(name string) wire.WorkspaceOperation {
	_, method, _ := strings.Cut(name, "_")
	switch method {
	case "workspace_read":
		return wire.WorkspaceOperationRead
	case "workspace_apply":
		return wire.WorkspaceOperationProposeUpdate
	}
	return ""
}

type workspaceWriter struct {
	provider Connector
	request  wire.WorkspaceRequestID
}

func WithWorkspaceWriter(ctx context.Context, provider Connector, request wire.WorkspaceRequestID) context.Context {
	return context.WithValue(ConfirmEach(ctx), workspaceWriter{}, workspaceWriter{provider, request})
}

func WorkspaceWriteID(ctx context.Context, provider Connector) string {
	writer, _ := ctx.Value(workspaceWriter{}).(workspaceWriter)
	if writer.provider != provider {
		return ""
	}
	return string(writer.request)
}

func permittedWriter(ctx context.Context, provider Connector, name string) bool {
	operation := WorkspaceOperation(name)
	return operation == "" || operation == wire.WorkspaceOperationProposeUpdate && WorkspaceWriteID(ctx, provider) != "" && ConfirmsEach(ctx)
}

// CallContext is where a connector call comes from (#13246, docs/protocol/connector-protocol.md "Call context"): the
// calling conversation's track, the track's kind, and the information categories the conversation carries. A
// connector may refuse a call by them; whether the phone confirms a write stays the platform's decision.
type CallContext struct {
	// Track is the track's slug, "main" for the main track.
	Track string
	// TrackKind is the track's kind ("" when not known).
	TrackKind string
	// Categories are the conversation's information categories (none is general); nil when they are not known, which
	// a connector takes for sensitive.
	Categories []string
	// ConversationID is the calling assistant conversation's canonical logical id ("" when not known or not an
	// owner assistant conversation).
	ConversationID string
	// OriginDeviceID is the hub-authenticated paired device ID (for example "dev_...") that originated the current
	// user turn, or "" when the turn was not initiated by a paired user device (scheduled task, channel, extension,
	// or legacy master token). Set exclusively by the hub/manager from verified credentials; never client-supplied.
	OriginDeviceID string
}

type callContextKey struct{}

// WithCallContext is ctx for a call from c.
func WithCallContext(ctx context.Context, c CallContext) context.Context {
	c.Categories = slices.Clone(c.Categories)
	return context.WithValue(ctx, callContextKey{}, c)
}

// CallContextOf is where ctx's call comes from (WithCallContext); ok false when nobody said.
func CallContextOf(ctx context.Context) (CallContext, bool) {
	c, ok := ctx.Value(callContextKey{}).(CallContext)
	return c, ok
}

// toolCallScope is the unexported context payload for the extension mcp_tools caller-space authorization (slice
// T13401-5 of #13401). It is kept unexported with primitive accessors so the shared connector package adds no new
// exported record to the domain-layers count; the policy itself is the assistant's conversation classification.
type toolCallScope struct {
	mainSpace bool
	guest     bool
}

type toolCallScopeKey struct{}

// WithToolCallScope attaches the caller-space policy to a manager tool dispatch context. mainSpace is true for an
// authenticated owner conversation in the main track (caller space ""), the only assistant callers that may use
// extension read tools; guest is true for a guest conversation, which may use connector tools it was granted but
// never an extension mcp_tools tool. The manager enforces the policy atomically with its live offer resolution.
func WithToolCallScope(ctx context.Context, mainSpace, guest bool) context.Context {
	return context.WithValue(ctx, toolCallScopeKey{}, toolCallScope{mainSpace: mainSpace, guest: guest})
}

// ToolCallScopeOf returns the attached caller policy; ok false when the dispatch came from a path that did not attach
// one (for example a direct manager test or an in-process caller other than the assistant route). The manager then
// applies only its offer-level assistant/agents eligibility, as before.
func ToolCallScopeOf(ctx context.Context) (mainSpace, guest bool, ok bool) {
	scope, ok := ctx.Value(toolCallScopeKey{}).(toolCallScope)
	return scope.mainSpace, scope.guest, ok
}
