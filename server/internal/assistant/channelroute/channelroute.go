// Package channelroute picks the route key a channel message is bound by (#18002, #29174): from the channel's saved
// thread mode and the message's chat, topic and plugin thread identifiers. The assistant keeps one conversation per
// route key; a message without one goes to the channel's target.
//
//persona:layer library
package channelroute

import (
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/channel"
)

// Routing selects a route from the channel's saved choice and the message's available identifiers.
// An empty mode keeps the plugin's established thread routes, including groups with only an opaque thread key.
// A complete topic pair announces structured topic routing for a thread-capable plugin. Only per_chat_and_topic routes
// direct chats: each one, and each topic inside one, keeps its own conversation; the other modes send them to the
// channel's target. The zero Routing is the empty mode of a plugin without threads.
type Routing struct {
	mode          channel.ThreadMode
	legacyThreads bool
}

// For is the routing of the channel v with the saved thread mode configured.
func For(v channel.View, configured channel.ThreadMode) Routing {
	return Routing{mode: configured, legacyThreads: v.Capabilities.Threads}
}

// Keys are a message's route keys: the primary one, an alias that reaches the same conversation, and the structured
// topic key when it is one of those two. The zero Keys has no route: the message goes to the channel's target.
type Keys struct {
	primary, alias string
	topic          string
}

// Primary is the key the message's conversation is bound by; "" sends it to the channel's target.
func (k Keys) Primary() string { return k.primary }

// Alias is another key that reaches the same conversation, "" when there is none.
func (k Keys) Alias() string { return k.alias }

// Topic is the structured topic key when the primary key or the alias is one, else "".
func (k Keys) Topic() string { return k.topic }

// Keys are the route keys of the message m.
func (r Routing) Keys(m channel.Message) Keys {
	legacy := strings.TrimSpace(m.Thread)
	chatID, topicID := strings.TrimSpace(m.ChatID), strings.TrimSpace(m.TopicID)
	kind := m.ChatKind.Known()
	var topic string
	perChat := r.mode == channel.ThreadModePerChatAndTopic
	if (kind != channel.ChatKindDirect || perChat) && chatID != "" && topicID != "" {
		topic = TopicKey(chatID, topicID)
	}
	var primary string
	switch r.mode {
	case "":
		if r.legacyThreads {
			primary = legacy
			if topic != "" {
				primary = topic
			}
		}
	case channel.ThreadModePerGroupAndTopic, channel.ThreadModePerTopic:
		switch {
		case kind == channel.ChatKindDirect:
		case topic != "":
			primary = topic
		case kind == channel.ChatKindGroup && topicID == "":
			if r.mode == channel.ThreadModePerGroupAndTopic && chatID != "" {
				primary = GroupKey(chatID)
			}
		default:
			primary = legacy
		}
	case channel.ThreadModePerChatAndTopic:
		switch {
		case topic != "":
			primary = topic
		case topicID != "" || chatID == "":
			primary = legacy
		case kind == channel.ChatKindGroup:
			primary = GroupKey(chatID)
		case kind == channel.ChatKindDirect:
			primary = DirectKey(chatID)
		default:
			primary = legacy
		}
	}
	keys := Keys{primary: primary}
	if legacy != "" && topic != "" && legacy != topic {
		switch primary {
		case legacy:
			keys.alias = topic
		case topic:
			keys.alias = legacy
		}
	}
	if keys.primary == topic || keys.alias == topic {
		keys.topic = topic
	}
	return keys
}

// TopicKey is the route key of the topic topicID in the chat chatID. The length prefix keeps chat and topic identifiers
// unambiguous even when they contain colons.
func TopicKey(chatID, topicID string) string {
	return "v2:topic:" + strconv.Itoa(len(chatID)) + ":" + chatID + ":" + topicID
}

// GroupKey is the route key of the group chat chatID.
func GroupKey(chatID string) string { return "v2:group:" + chatID }

// DirectKey is the route key of the direct chat chatID.
func DirectKey(chatID string) string { return "v2:direct:" + chatID }
