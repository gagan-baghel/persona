package connectorwire

import "context"

// MessageChatReader is an optional read-only interface implemented by built-in
// connectors that can resolve which chat owns a message ID under an explicit
// sender identity (for example, to prevent cross-chat reply_to bypasses under
// standing group grants). Like ChatTitleReader it is not a declared manifest
// capability; the hub discovers it with MessageChatReaderOf. Implementations
// must fail closed and never perform writes.
type MessageChatReader interface {
	MessageChat(ctx context.Context, identity, messageID string) (chatID string, found bool, err error)
}

// MessageChatReaderOf returns c as a MessageChatReader when it implements it.
// A proxy (an external program's connector, which implements every interface)
// does not opt into this built-in lookup.
func MessageChatReaderOf(c Connector) (MessageChatReader, bool) {
	if c == nil || c.Manifest().Proxy {
		return nil, false
	}
	r, ok := c.(MessageChatReader)
	return r, ok
}
