package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	ConversationTopicProgressChangedMax      = 280
	ConversationTopicProgressWhyMax          = 400
	ConversationTopicProgressNextMax         = 300
	ConversationTopicProgressEvidenceMax     = 6
	ConversationTopicProgressBlockersMax     = 6
	ConversationTopicProgressMilestonesMax   = 4
	ConversationTopicProgressBriefingMost    = 8
	ConversationTopicOrganizerProseTopicsMax = 4
)

// ConversationTopicModelTopic is the organizer's additive model-output shape. It is a wire contract, not domain authority.
type ConversationTopicModelTopic struct {
	ID                   ConversationTopicID     `json:"id"`
	Title                string                  `json:"title"`
	Status               ConversationTopicStatus `json:"status"`
	Resolution           string                  `json:"resolution,omitempty"`
	TodoID               wireids.TodoID          `json:"todo_id,omitempty"`
	TargetConversationID wireids.ConversationID  `json:"target_conversation_id,omitempty"`
	SourceItemID         ConversationItemID      `json:"source_item_id,omitempty"`
	Changed              string                  `json:"changed,omitempty"`
	Why                  string                  `json:"why,omitempty"`
	Next                 string                  `json:"next,omitempty"`
	EvidenceItemIDs      []ConversationItemID    `json:"evidence_item_ids,omitempty"`
	UserOverride         bool                    `json:"user_override"`
}

// ConversationTopicProgressBlocker is the bounded, active blocker fact carried by a topic briefing row.
// Attempt counters and observation timestamps deliberately stay out of this semantic summary.
type ConversationTopicProgressBlocker struct {
	ID        TodoJourneyID          `json:"id"`
	Kind      TodoJourneyBlockerKind `json:"kind"`
	TargetRef string                 `json:"target_ref,omitempty"`
}

// ConversationTopicProgressMilestone names one canonical Journey event supporting a topic's current progress.
type ConversationTopicProgressMilestone struct {
	Code TodoJourneyEventCode `json:"code"`
	At   time.Time            `json:"at,omitzero"`
	Ref  string               `json:"ref,omitempty"`
}

// ConversationTopicProgress is an additive, informational summary of one changed Conversation Topic.
// Changed, Why and Next (conversation-only topics) come from the organizer's existing model call and are
// evidence-grounded. NextAction and Blockers come only from the linked to-do's canonical Journey input.
// Fingerprint is manager-only briefing idempotence metadata and is never serialized to clients.
type ConversationTopicProgress struct {
	ConversationID       wireids.ConversationID               `json:"conversation_id"`
	MachineID            wireids.MachineID                    `json:"machine_id,omitempty"`
	ManagerID            ManagerID                            `json:"manager_id,omitempty"`
	TopicID              ConversationTopicID                  `json:"topic_id"`
	Title                string                               `json:"title"`
	Status               ConversationTopicStatus              `json:"status"`
	Resolution           string                               `json:"resolution,omitempty"`
	Changed              string                               `json:"changed,omitempty"`
	Why                  string                               `json:"why,omitempty"`
	Next                 string                               `json:"next,omitempty"`
	EvidenceItemIDs      []ConversationItemID                 `json:"evidence_item_ids,omitempty"`
	TodoID               wireids.TodoID                       `json:"todo_id,omitempty"`
	TargetConversationID wireids.ConversationID               `json:"target_conversation_id,omitempty"`
	SourceItemID         ConversationItemID                   `json:"source_item_id,omitempty"`
	NextAction           *TodoJourneyNextAction               `json:"next_action,omitempty"`
	Blockers             []ConversationTopicProgressBlocker   `json:"blockers,omitempty"`
	BlockerTotal         int                                  `json:"blocker_total,omitempty"`
	Milestones           []ConversationTopicProgressMilestone `json:"milestones,omitempty"`
	ReopenGeneration     string                               `json:"reopen_generation,omitempty"`
	Fingerprint          string                               `json:"-"`
}
