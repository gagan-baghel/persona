package tonecards

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistant/tonecard/tonecardadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// MentionBlock is the tone card block a turn answering a public mention carries in its message (channel/
// mention_message, after the public caution, which wins over it), "" when the turn is not public or no card applies.
// The channel says the chat's kind (direct, group or topic; anything else is unknown), its id and its members, the
// owner included (0: not said). The owner writes in someone else's chat, so the place is channel_reply as the owner:
// the channel id as a binding names it (Lark's family is lark), the chat as <channel>:<chat id>, a group or topic chat
// as the group audience and any other (a direct chat, or one the channel did not name) as a contact. The setting is
// derived from the signals an Inbox draft's is: the chat's shape and members as the channel said them, its reach from
// the sources the owner marked internal (reached), and, where they can make it familiar (an internal direct chat or
// small group), the days the owner wrote there (Chats.OwnerDays, under chatSources). Whatever is not known reads as the
// more formal setting, so a chat nothing says stays inside the organisation is public_professional. The message is
// pinned when the turn is checkpointed, so a changed card speaks from the next mention on. card is the card in the
// block (outboundvoice.ToneCardOf), which the turn keeps so the ledger rows of its answer name it.
func (c *Component) MentionBlock(ctx context.Context, public bool, channelID, chatKind, chatID string, members int) (block string, card proto.ToneCardRef) {
	if !public || !c.HasCards(ctx) {
		return "", proto.ToneCardRef{}
	}
	ch, id := toneChannel(channelID), strings.TrimSpace(chatID)
	place := assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceChannelReply, Audience: assistantwire.ToneAudienceContact, Channel: ch}
	switch shape := assistantwire.ToneChatShape(strings.TrimSpace(chatKind)); shape {
	case assistantwire.ToneChatGroup, assistantwire.ToneChatTopic:
		place.Audience, place.Signals.Chat = assistantwire.ToneAudienceGroup, shape
	case assistantwire.ToneChatDirect:
		place.Signals.Chat = shape
	}
	if members > 0 {
		place.Signals.Members = &members
	}
	// A chat a binding cannot name leaves the conversation out rather than making the whole place invalid.
	if ref := string(ch) + ":" + id; ch != "" && id != "" && refValid(ref) {
		place.Conversation = assistantwire.ToneConversation(ref)
	}
	place = c.reached(ctx, place)
	if c.couldBeFamiliar(place) && id != "" {
		place.Signals.OwnerDays = c.chats.OwnerDays(ctx, chatSources(channelID, ch), id, place.Signals.Chat)
	}
	res := c.Resolve(ctx, place)
	return res.Block, outboundvoice.ToneCardOf(res)
}

// chatSources are the sources the knowledge base may keep a chat of channel id under: the channel's own id, where a
// connector of that id archives its chats (larkx does), and, when the id folds into a family as places name channels
// (ch: Lark's family is lark), the family's, which the owner style lookup reads as every connector of the family and
// the chats its crosswalk pairs with theirs (ownerstyle.ResolveChats).
func chatSources(id string, ch assistantwire.ToneChannel) []string {
	if id = strings.TrimSpace(id); ch == "" || id == string(ch) {
		return []string{id}
	}
	return []string{id, string(ch)}
}

// couldBeFamiliar says whether the days the owner wrote in place's chat can decide its setting: it would be familiar
// had the owner written there every day of the 30, so it is not read for a chat that is formal whatever they are.
func (c *Component) couldBeFamiliar(place assistantwire.TonePlace) bool {
	all := 30
	place.Signals.OwnerDays = &all
	return c.chats != nil && tonecardadapt.Setting(place.Signals) == assistantwire.ToneSettingFamiliar
}
