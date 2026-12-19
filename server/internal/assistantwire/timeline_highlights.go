package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// TimelineHighlightsEventType names the invalidation event emitted when background importance
// judgments commit for a conversation (#18813).
type TimelineHighlightsEventType string

const TimelineHighlightsChanged TimelineHighlightsEventType = "timeline_highlights"

// TimelineHighlightsEvent tells clients displaying timeline highlights to refresh the conversation's index.
type TimelineHighlightsEvent struct {
	Type         TimelineHighlightsEventType `json:"type"`
	Conversation wireids.ConversationID      `json:"conversation"`
}
