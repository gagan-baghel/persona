package overviewdigest

import "github.com/nwverse/persona/server/internal/assistantwire"

// The JSON contract types live in assistantwire (the contract package the hub and manager share). Aliasing them
// here gives the component its named Digest/Cluster/… surface while the domain ratchet counts the wire records in
// the contract package, as it does for every other assistant HTTP response.
type (
	// Digest is the GET /api/v1/assistant/overview-digest answer.
	Digest = assistantwire.OverviewDigest
	// PriorityItem is one ranked item.
	PriorityItem = assistantwire.OverviewPriorityItem
	// Cluster is one theme group.
	Cluster = assistantwire.OverviewCluster
	// Reason is one stable scoring signal.
	Reason = assistantwire.OverviewReason
	// Input is the root-wired scoring input.
	Input = assistantwire.OverviewDigestInput
	// Item is one wired to-do/ask/decision signal row.
	Item = assistantwire.OverviewDigestItem
	// TaskSignal is one wired scheduled-task backoff signal.
	TaskSignal = assistantwire.OverviewDigestTask
	// DeepLink is the click-through hint set.
	DeepLink = assistantwire.OverviewDeepLink
)

// RoutePattern is the ServeMux pattern the root registers; it is the same string assistantwire relays.
const RoutePattern = assistantwire.RouteOverviewDigest
