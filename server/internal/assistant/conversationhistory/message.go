package conversationhistory

import (
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/pasted"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// SlashCommandRe matches a slash-only instruction (/compact, /clear, /model x…), not the user's words.
var SlashCommandRe = lazyre.New(`^/[A-Za-z][\w:-]*(\s[^\n]*)?$`)

// Message is what assistant.messages gives of an item: the user's and the assistant's text only; tools, thinking,
// notices, injected context and slash commands are left out. A user message a voice call passed on says so with the
// owner's own lines it carries, and one with pasted-looking parts names them with the message without them (#28296).
func Message(it proto.Item) (assistantwire.AssistantMessage, bool) {
	if it.Kind != proto.KindText {
		return assistantwire.AssistantMessage{}, false
	}
	msg := assistantwire.AssistantMessage{Seq: it.Seq, At: it.TS, Truncated: it.FullSize > 0}
	switch it.Role {
	case "user":
		if it.From != "" || it.Injected != nil || prompts.ItemSource(it) != nil || it.ClientMsgID == "" && !prompts.UserAuthoredContext(it.Text) && prompts.ParseInjected(it.Text) != nil {
			return msg, false
		}
		text := transcript.StripInjected(it.Text)
		if text == "" || SlashCommandRe.MatchString(text) {
			return msg, false
		}
		msg.Role, msg.Text = "user", text
		if spoken, voice := prompts.ParseVoiceMessage(it.Text); voice {
			msg.Via, msg.Spoken = assistantwire.AssistantMessageViaVoice, spoken
		}
		if own, kinds := pasted.Split(text); len(kinds) > 0 {
			msg.Pasted, msg.OwnText = kinds, own
		}
	case "assistant":
		text := strings.TrimSpace(wire.AssistantCardText(it.Text))
		if text == "" {
			return msg, false
		}
		msg.Role, msg.Text = "assistant", text
	default:
		return msg, false
	}
	return msg, true
}
