package tonecards

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// reached is place with its reach filled in where its caller did not say it: internal when its channel is a source
// the owner marked internal (Chats.InternalSources, folded as places name channels: Lark's family is lark). Every place
// resolves through here (Resolve), so an Inbox draft, a tone rewrite, the AI twin, a public mention and an extension's
// style.resolve read the owner's word the same way. A reach the caller said (external included) stays; a place for the
// owner or an Agent, one with no channel and one whose setting is given are left as they are, since no setting is
// derived for them.
func (c *Component) reached(ctx context.Context, place assistantwire.TonePlace) assistantwire.TonePlace {
	switch {
	case c.chats == nil, place.Signals.Reach != "", place.Setting != "", place.Channel == "":
		return place
	case place.Audience != assistantwire.ToneAudienceContact && place.Audience != assistantwire.ToneAudienceGroup:
		return place
	}
	ch := toneChannel(string(place.Channel))
	if ch != "" && slices.ContainsFunc(c.chats.InternalSources(ctx), func(src string) bool { return toneChannel(src) == ch }) {
		place.Signals.Reach = assistantwire.ToneReachInternal
	}
	return place
}

// ExtensionSources are the internal sources the extensions in this process keep (extmgr's ToneInternalSources, which
// reads the internal_sources setting of the extensions granted style.write), none when ext is not such a manager.
func ExtensionSources(ctx context.Context, ext any) []string {
	if m, ok := ext.(interface {
		ToneInternalSources(context.Context) []string
	}); ok {
		return m.ToneInternalSources(ctx)
	}
	return nil
}
