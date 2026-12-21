package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/trackdispatch"
)

// How loud a track may be (#13472, docs/assistant/health.md "Tracks and kinds") is the decision-rights gate's
// (internal/assistant/notifygate's track_attention.go), and the levels' rules are trackdispatch's. The root keeps
// the names its callers read.

func cappedLevel(kind, level, limit string) string {
	return trackdispatch.CappedLevel(kind, level, limit)
}
func cardPush(n Notification) bool { return trackdispatch.CardPush(n) }

// anyTrackCapped says whether some track that is not archived caps its pushes below P0
// (notifygate.Component.AnyTrackCapped). Only the root's track_settings_test.go reads it.
func (s *Service) anyTrackCapped(ctx context.Context) bool { return s.notifyGate().AnyTrackCapped(ctx) }

// capTrackPush holds push n, when it is no card, to its conversation's track's push_cap (notifygate.Component.CapPush).
func (s *Service) capTrackPush(ctx context.Context, n *Notification) { s.notifyGate().CapPush(ctx, n) }
