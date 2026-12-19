package histguard

import (
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// agyHistorySessionRe matches Antigravity runtime companion session IDs whose transcript mapper
// numbers records from one and emits image items as lazy references ({lazy: true, data: ""}),
// serving bytes strictly via session.image: CLI (agy-<uuid>), Desktop (desktop-agy-<uuid>),
// and Remote (agyr-<uuid>).
var agyHistorySessionRe = lazyre.New(`^(?:agy|desktop-agy|agyr)-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// IsAgyHistorySession reports whether sid is an Antigravity companion session ID.
func IsAgyHistorySession(sid string) bool {
	return agyHistorySessionRe.MatchString(sid)
}

// NeedsLiveImageHydration reports whether a durable history row requires bypassing Postgres
// to read inline image bytes from the live source when the caller did not request lazy_images.
//
// Antigravity runtime sessions never inline image bytes in session.items (their transcript
// mapper always emits {lazy: true, data: ""} and serves bytes via session.image, and the node
// only runs transcript.File.WithImages for local Claude/Codex transcript files). Bypassing
// Postgres for an already-lazy Antigravity image row cannot hydrate it and only triggers an
// unnecessary live companion RPC. Any non-Antigravity session, or any row that is incomplete
// for a reason other than a lazy image (FullSize > 0, Fold != nil, non-image kind, non-lazy
// image, populated Data, or SourceBytes > maxItemBytes), still returns true.
func NeedsLiveImageHydration(sessionID string, lazyImages, complete bool, sourceBytes, maxItemBytes int, it proto.Item) bool {
	if lazyImages || complete || it.Image == nil {
		return false
	}
	if IsAgyHistorySession(sessionID) && isLazyImageOnlyItem(it, sourceBytes, maxItemBytes) {
		return false
	}
	return true
}

func isLazyImageOnlyItem(it proto.Item, sourceBytes, maxItemBytes int) bool {
	return it.Kind == proto.KindImage &&
		it.Image != nil && it.Image.Lazy && it.Image.Data == "" &&
		it.FullSize == 0 && it.Fold == nil &&
		maxItemBytes > 0 && sourceBytes > 0 && sourceBytes <= maxItemBytes
}
