package notifygate

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/trackdispatch"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// How loud a track may be (#13472, docs/assistant/health.md "Tracks and kinds"): a push from a track's conversation
// that is not a card (notify_user, a turn's finished push) carries at most its track's push_cap (attention.push_cap
// of its effective config). The manager settles the level before the hub gets the push, so the hub needs nothing new.
// A card (a question, an approval, a decision) keeps its own level: what needs the owner is never held back by it.
// The levels' rules are trackdispatch's (PushLevelRank, CappedLevel, CardPush).

// Track is a registered track as the gate reads it (the root's trackRow: track_registry.go's trackEntry, as it is).
type Track interface {
	Slug() string
	Archived() bool
	// Config is the track's effective config, whose attention.push_cap caps its pushes.
	Config() assistantwire.TrackKindConfig
}

// AnyTrackCapped: some track that is not archived caps its pushes below P0, so a push may need its conversation's
// track looked up at all.
func (c *Component) AnyTrackCapped(ctx context.Context) bool {
	return slices.ContainsFunc(c.host.Tracks(ctx), func(t Track) bool {
		return !t.Archived() && trackdispatch.PushLevelRank(t.Config().Attention.PushCap) > 0
	})
}

// trackPushCap is the push_cap of the track conversation sid runs in: "" for the main space, a conversation whose track
// cannot be told, or a track the registry does not know (it keeps the level it was given).
func (c *Component) trackPushCap(ctx context.Context, sid string) string {
	if sid == "" {
		return ""
	}
	space, known := c.host.ConversationSpace(ctx, sid)
	if !known || space == "" {
		return ""
	}
	for _, t := range c.host.Tracks(ctx) {
		if t.Slug() == space {
			return t.Config().Attention.PushCap
		}
	}
	return ""
}

// CapPush holds push n, when it is no card, to its conversation's track's push_cap. With no track capped below P0
// (every built-in kind, the health space) it looks nothing up and changes nothing.
func (c *Component) CapPush(ctx context.Context, n *assistantwire.Notification) {
	if trackdispatch.CardPush(*n) || n.SessionID == "" || !c.AnyTrackCapped(ctx) {
		return
	}
	n.Level = trackdispatch.CappedLevel(n.Kind, n.Level, c.trackPushCap(ctx, n.SessionID))
}
