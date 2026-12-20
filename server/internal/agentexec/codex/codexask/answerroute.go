package codexask

// Answer routing for a Codex answer once the card has been resolved. The node
// owns the write locks, screen/rollout IO and the peer calls; these functions
// are the single classification the route switch uses (#33387 W9-A5b).
//
// Routes are plain string constants rather than a named enum so the library
// package adds no named-primitive ratchet entry; callers switch on them.
const (
	// RouteUnknown means the id is not a Codex card route.
	RouteUnknown = "unknown"
	// RouteOutside is a Claude/outside AskUserQuestion card (clq_).
	RouteOutside = "outside"
	// RouteRuntimeInput is a runtime command-input card.
	RouteRuntimeInput = "runtime-input"
	// RouteCommandInput is an agy command-input card (ci_).
	RouteCommandInput = "command-input"
	// RouteCursor is a Cursor approval box.
	RouteCursor = "cursor"
	// RouteApproval is a screen approval dialog (cxa_).
	RouteApproval = "approval"
	// RouteDesktop is a Codex desktop/App async question.
	RouteDesktop = "desktop"
	// RouteQueued is an async rollout question delivered in-turn.
	RouteQueued = "queued"
	// RouteRemote is an async question answered through the joined app-server.
	RouteRemote = "remote"
	// RouteAsync is a terminal async rollout reply typed as a message.
	RouteAsync = "async"
	// RouteOverlay is a synchronous request_user_input overlay.
	RouteOverlay = "overlay"
)

// IDRoute classifies the card id prefixes the node routes before card lookup.
// The caller supplies the node-owned prefixes so this package keeps no node
// constants; the Codex-native prefixes are known here.
func IDRoute(id, outsidePrefix, runtimePrefix, commandPrefix, cursorPrefix string) string {
	switch {
	case hasPrefix(id, outsidePrefix):
		return RouteOutside
	case hasPrefix(id, runtimePrefix):
		return RouteRuntimeInput
	case hasPrefix(id, commandPrefix):
		return RouteCommandInput
	case hasPrefix(id, cursorPrefix):
		return RouteCursor
	default:
		return RouteUnknown
	}
}

// DispatchRoute applies the exact order of codexAnswerAtDelivery's final
// switch: approval, desktop, in-turn queued (only when waitUntilIdle), joined
// remote async, plain async, and finally the overlay.
func DispatchRoute(hasApproval, hasDesktop, canQueueAnswer, async, joined, waitUntilIdle bool) string {
	switch {
	case hasApproval:
		return RouteApproval
	case hasDesktop:
		return RouteDesktop
	case canQueueAnswer && waitUntilIdle:
		return RouteQueued
	case async && joined:
		return RouteRemote
	case async:
		return RouteAsync
	default:
		return RouteOverlay
	}
}
