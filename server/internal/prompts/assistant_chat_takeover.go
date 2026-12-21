package prompts

// ChatTakeover tells a conversation that wrote into a chat as the user that the owner spoke there in person, so a
// question it was holding for the owner about that chat is answered already (#31915).
type ChatTakeover struct {
	Title string
	Group bool
	At    string
}

func RenderChatTakeover(d ChatTakeover) string { return render("assistant/chat_takeover", d) }
