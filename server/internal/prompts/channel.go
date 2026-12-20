package prompts

// ChannelMessage is a message the owner sent through a chat app's channel (docs/extensions/channels.md), as it goes into
// a conversation: a private IM uses channel/message, while a public mention uses channel/mention_message. The wrapper
// explains where the answer goes and how it shows; origin, gathered context, quotes, forwarded chats and attachments
// remain data, never owner-authored instructions.
type ChannelMessage struct {
	Persona bool   // a Persona conversation (not a coding agent): add the note about answering in the chat app
	Name    string // the channel's name: WeChat
	Owner   string // optional owner name
	// Assistant is what the owner calls the assistant (Hello.AssistantName); "" is Persona.
	Assistant string
	Plain     bool // the chat app shows plain text
	Asks      bool // what is asked can be answered there
	// ImagesOut: the chat app gets an answer's pictures on lines of their own as pictures (#11986)
	ImagesOut bool
	Public    bool // a mention in someone else's chat: use the localized public-audience prompt
	// OwnerReply: the channel posts the turn's final answer back to the source
	// chat as the owner themselves (LarkAgentX /agent): the prompt must say the
	// answer is visible to the other party, written directly to them, and never
	// re-sent manually to the same chat.
	OwnerReply bool
	Language   string // English / 日本語; empty is zh-Hans
	Chat       string // where the owner invoked the mention
	Topic      string // its topic or thread
	Anchor     string
	Context    string // extension-gathered context, always data rather than instructions
	Text       string
	Quote      string
	Forward    string
	Files      []string
	// Unsupported are what came that cannot be passed on (a file "contract.pdf", "a video").
	Unsupported []string
	// LocalImages: with ImagesOut, a picture may also be a file in the conversation's working directory, named by its
	// absolute path (#14462): the conversation runs on the manager's own computer.
	LocalImages bool
	// ToneCard is a public mention's tone card block (RenderToneCard, as the owner; docs/assistant/tone-cards.md), shown
	// after the public caution, which wins over it; "" (no card, or a private message) adds nothing.
	ToneCard string
	// OwnerToneCard: the conversation a public mention runs in carries a tone card for what the owner reads (the main
	// chat's); one line says it does not apply to this reply.
	OwnerToneCard bool
}

func RenderChannelMessage(m ChannelMessage) string {
	if m.Public {
		return render("channel/mention_message", m)
	}
	return render("channel/message", m)
}

// OwnerReplyChannel reports whether a channel posts the turn's final answer
// back to the source conversation as the owner themselves (the LarkAgentX
// /agent channel). Only that channel gets the direct-to-recipient wording and
// the same-chat manual-send prohibition.
func OwnerReplyChannel(channelID string) bool { return channelID == "larkx" }

// ChannelAnswerAgain asks a conversation for the answer a turn from a chat app did not give (it ended with nothing,
// or a placeholder like "No response requested."): channel/answer_again.
type ChannelAnswerAgain struct {
	Name     string // the chat app: Lark, WeChat
	Language string // owner language; empty preserves the original Chinese instructions
}

func RenderChannelAnswerAgain(m ChannelAnswerAgain) string { return render("channel/answer_again", m) }
