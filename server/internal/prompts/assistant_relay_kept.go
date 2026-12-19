package prompts

// RelayKept tells a conversation about messages conversation_send kept without waking their receiver (wake: false, or
// a wake the per-sender cap deferred) that need a look (#22428): one still unread past its look-by time (Why "unread",
// told to the conversation that answers for the receiver), a deferred wake the relay refused ("wake_refused"), and one
// that left unread when it expired ("expired") or when too many waited ("overflow"), told to its sender. Language is
// the owner's (answerLanguage: "" Chinese, "English", "日本語").
type RelayKept struct {
	Language string
	Items    []RelayKeptItem
}

// RelayKeptItem is one kept message: why it is told, its receiver's id and title, its sender's title, when it was sent
// and its look-by time (the owner's local time), the relay's reason for a refused wake, and how its words began.
type RelayKeptItem struct {
	Why, To, ToTitle, FromTitle, At, LookBy, Reason, Excerpt string
}

func RenderRelayKept(d RelayKept) string { return render("assistant/relay_kept", d) }

// RelayQueueTimeout tells a conversation_send sender once that its queued wake-intended
// message has waited past the configured timeout threshold without delivery.
type RelayQueueTimeout struct {
	Language, To, ToTitle, At, Waited, Reason, Excerpt string
}

func RenderRelayQueueTimeout(d RelayQueueTimeout) string {
	return render("assistant/relay_queue_timeout", d)
}
