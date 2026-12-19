package formats

import (
	"encoding/json"
	"fmt"
	"strings"
)

const chatPrefix = "larkcli:chat:"

// ConversationKey encodes the chat or topic before any event-specific suffix.
func ConversationKey(chat, topic string) string {
	key := chatPrefix + chat
	if topic != "" {
		key += ":thread:" + topic
	}
	return key
}

// ChatIDFromThread also accepts release keys used by the Inbox.
func ChatIDFromThread(thread string) (string, bool) {
	rest, ok := strings.CutPrefix(thread, chatPrefix)
	if !ok || rest == "" {
		return "", false
	}
	rest, _, _ = strings.Cut(rest, ":release:")
	rest, _, _ = strings.Cut(rest, ":handoff:")
	rest, _, _ = strings.Cut(rest, ":thread:")
	return rest, rest != ""
}

// ValidChatID checks the strict chat target used for titles and sends.
func ValidChatID(chatID string) bool {
	if !strings.HasPrefix(chatID, "oc_") || len(chatID) < 4 || len(chatID) > 200 {
		return false
	}
	for _, ch := range chatID[3:] {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_') {
			return false
		}
	}
	return true
}

// ConversationIDs reads a page key, including legacy IDs and handoffs.
func ConversationIDs(thread string) (chat, topic string, err error) {
	thread, _, _ = strings.Cut(thread, ":handoff:")
	rest, ok := strings.CutPrefix(thread, chatPrefix)
	if !ok {
		return "", "", fmt.Errorf("invalid lark-cli conversation")
	}
	chat, topic, split := strings.Cut(rest, ":thread:")
	if chat == "" || strings.ContainsAny(chat, ":\r\n\t ") || split && (topic == "" || strings.ContainsAny(topic, ":\r\n\t ")) {
		return "", "", fmt.Errorf("invalid lark-cli conversation")
	}
	return chat, topic, nil
}

// ConversationText unwraps the shortcut's optional JSON string around a text
// object and keeps unknown structures in their original order.
func ConversationText(raw json.RawMessage) string {
	var object struct {
		Text *string `json:"text"`
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if json.Unmarshal([]byte(text), &object) == nil && object.Text != nil {
			return *object.Text
		}
		return text
	}
	if json.Unmarshal(raw, &object) == nil && object.Text != nil {
		return *object.Text
	}
	return string(raw)
}
