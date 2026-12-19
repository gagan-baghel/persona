//go:build !assistant_shard || assistant_conversation

package topics

import (
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// The root's test helpers the moved tests use, copied (the root's conversation_topics_test.go keeps its own).

var conversationTopicTestAt = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func conversationTopicRow(id, title, status string) db.AssistantConversationTopicRow {
	return db.AssistantConversationTopicRow{LogicalConversationID: "conversation-a", ID: id, Title: title, Status: status,
		SourceItemID: "item-1", UpdatedAt: conversationTopicTestAt}
}
