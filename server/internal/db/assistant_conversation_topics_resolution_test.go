package db

import (
	"strings"
	"testing"
)

// #21118: the Web one-click resolve used to PATCH status=resolved with no resolution note, and the row validator rejects
// a resolved topic whose trimmed resolution is empty (the HTTP layer maps that to 400 conversation_topics_invalid).
// This pins the server-side contract the client now satisfies by collecting a nonblank note.
func TestValidAssistantConversationTopicRowResolvedRequiresResolution(t *testing.T) {
	key := conversationTopicTestKey()
	base := conversationTopicTestTopic("topic-resolve")

	// needs_action stays valid without a resolution.
	if err := validAssistantConversationTopicRow(base, key); err != nil {
		t.Fatalf("needs_action without resolution should be valid: %v", err)
	}

	resolvedEmpty := base
	resolvedEmpty.Status = "resolved"
	resolvedEmpty.Resolution = "   "
	if err := validAssistantConversationTopicRow(resolvedEmpty, key); err == nil ||
		!strings.Contains(err.Error(), "needs a resolution") {
		t.Fatalf("resolved with blank resolution: want 'needs a resolution' error, got %v", err)
	}

	resolvedWithNote := resolvedEmpty
	resolvedWithNote.Resolution = "The owner confirmed the wording in the review."
	if err := validAssistantConversationTopicRow(resolvedWithNote, key); err != nil {
		t.Fatalf("resolved with nonblank resolution should be valid: %v", err)
	}

	// A resolution over the rune limit is still rejected (the client caps the note at 240).
	resolvedTooLong := resolvedWithNote
	resolvedTooLong.Resolution = strings.Repeat("结", 1001)
	if err := validAssistantConversationTopicRow(resolvedTooLong, key); err == nil {
		t.Fatal("resolution over 1000 runes should be invalid")
	}
}
