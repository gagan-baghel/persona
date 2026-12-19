package assistantwire

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// CapabilityConversationTopics is advertised by a manager that persists and serves conversation review boards.
const CapabilityConversationTopics = "conversation_topics"

var conversationTopicRoutes = []string{
	"GET /api/v1/assistant/conversations/{id}/topics",
	"POST /api/v1/assistant/conversations/{id}/topics/refresh",
	"POST /api/v1/assistant/conversations/{id}/topics/items",
	"PATCH /api/v1/assistant/conversations/{id}/topics/items/{item_id}",
}

func init() { Routes = append(Routes, conversationTopicRoutes...) }

// ConversationTopicsCapability distinguishes an older/unready manager from an empty board.
type ConversationTopicsCapability string

const (
	ConversationTopicsAvailable   ConversationTopicsCapability = "available"
	ConversationTopicsUnavailable ConversationTopicsCapability = "unavailable"
)

// ConversationTopicLabel is localized display text, not a stable state token.
type ConversationTopicLabel string

// ConversationTopicLabels localizes every user-facing enum label; state tokens remain stable.
type ConversationTopicLabels struct {
	NeedsAction     ConversationTopicLabel `json:"needs_action"`
	HandedOff       ConversationTopicLabel `json:"handed_off"`
	Resolved        ConversationTopicLabel `json:"resolved"`
	Fresh           ConversationTopicLabel `json:"fresh"`
	Stale           ConversationTopicLabel `json:"stale"`
	Incomplete      ConversationTopicLabel `json:"incomplete"`
	Error           ConversationTopicLabel `json:"error"`
	Unknown         ConversationTopicLabel `json:"unknown"`
	Unavailable     ConversationTopicLabel `json:"unavailable"`
	PendingDelivery ConversationTopicLabel `json:"pending_delivery"`
}

// ConversationTopicCounts is computed by the manager and includes live, non-deleted topics only.
type ConversationTopicCounts struct {
	NeedsAction int `json:"needs_action"`
	HandedOff   int `json:"handed_off"`
	Resolved    int `json:"resolved"`
	Total       int `json:"total"`
}

// ConversationTopicTodoState describes whether the canonical to-do projection is available.
type ConversationTopicTodoState string

const (
	ConversationTopicTodoAvailable   ConversationTopicTodoState = "available"
	ConversationTopicTodoMissing     ConversationTopicTodoState = "missing"
	ConversationTopicTodoUnavailable ConversationTopicTodoState = "unavailable"
)

// Valid reports whether s is a known to-do projection state.
func (s ConversationTopicTodoState) Valid() bool {
	return s == ConversationTopicTodoAvailable || s == ConversationTopicTodoMissing || s == ConversationTopicTodoUnavailable
}

// ConversationTopicTodoProjection carries the canonical to-do view without changing its topic.
type ConversationTopicTodoProjection struct {
	State   ConversationTopicTodoState `json:"state"`
	Summary *TodoSummary               `json:"summary,omitempty"`
}

// ConversationTopicID identifies one topic on a logical conversation's board.
type ConversationTopicID string

// ConversationItemID identifies one public item in a logical conversation's history.
type ConversationItemID string

// ConversationTopicStatus is the owner-visible lifecycle of one topic.
type ConversationTopicStatus string

const (
	ConversationTopicNeedsAction ConversationTopicStatus = "needs_action"
	ConversationTopicHandedOff   ConversationTopicStatus = "handed_off"
	ConversationTopicResolved    ConversationTopicStatus = "resolved"
)

// Valid reports whether s is a known topic status.
func (s ConversationTopicStatus) Valid() bool {
	return s == ConversationTopicNeedsAction || s == ConversationTopicHandedOff || s == ConversationTopicResolved
}

// ConversationTopicSourceState describes whether a topic's source item can be opened.
type ConversationTopicSourceState string

const (
	ConversationTopicSourceAvailable ConversationTopicSourceState = "available"
	ConversationTopicSourceMissing   ConversationTopicSourceState = "missing"
	ConversationTopicSourceUnknown   ConversationTopicSourceState = "unknown"
)

// Valid reports whether s is a known source state.
func (s ConversationTopicSourceState) Valid() bool {
	return s == ConversationTopicSourceAvailable || s == ConversationTopicSourceMissing || s == ConversationTopicSourceUnknown
}

// ConversationTopic is one live topic on the board.
type ConversationTopic struct {
	ID                   ConversationTopicID              `json:"id"`
	Title                string                           `json:"title"`
	Status               ConversationTopicStatus          `json:"status"`
	Resolution           string                           `json:"resolution,omitempty"`
	TodoID               wireids.TodoID                   `json:"todo_id,omitempty"`
	TargetConversationID wireids.ConversationID           `json:"target_conversation_id,omitempty"`
	SourceItemID         ConversationItemID               `json:"source_item_id,omitempty"`
	SourcePath           string                           `json:"source_path,omitempty"`
	SourceState          ConversationTopicSourceState     `json:"source_state"`
	UserOverride         bool                             `json:"user_override"`
	Todo                 *ConversationTopicTodoProjection `json:"todo,omitempty"`
	UpdatedAt            time.Time                        `json:"updated_at"`
}

// ConversationTopicFailure is a stable organization failure code; an empty value means no failure.
type ConversationTopicFailure string

const (
	ConversationTopicOrganizationFailed ConversationTopicFailure = "organization_failed"
	ConversationTopicReadHistoryFailed  ConversationTopicFailure = "read_history"
	ConversationTopicModelTruncated     ConversationTopicFailure = "model_truncated"
	ConversationTopicModelError         ConversationTopicFailure = "model_error"
	ConversationTopicInvalidSource      ConversationTopicFailure = "invalid_source"
	ConversationTopicReconcileFailed    ConversationTopicFailure = "reconcile"
	ConversationTopicBoardInvalid       ConversationTopicFailure = "board_invalid"
)

// Valid reports whether f is a known organization failure.
func (f ConversationTopicFailure) Valid() bool {
	switch f {
	case ConversationTopicOrganizationFailed,
		ConversationTopicReadHistoryFailed,
		ConversationTopicModelTruncated,
		ConversationTopicModelError,
		ConversationTopicInvalidSource,
		ConversationTopicReconcileFailed,
		ConversationTopicBoardInvalid:
		return true
	default:
		return false
	}
}

// ConversationTopicBoard is the authoritative thin-client projection.
type ConversationTopicBoard struct {
	LogicalConversationID wireids.ConversationID   `json:"logical_conversation_id"`
	Goal                  string                   `json:"goal"`
	Version               int64                    `json:"version"`
	CoveredThroughItemID  ConversationItemID       `json:"covered_through_item_id,omitempty"`
	Freshness             string                   `json:"freshness"`
	LastError             ConversationTopicFailure `json:"last_error,omitempty"`
	Persistent            bool                     `json:"persistent"`
	UpdatedAt             time.Time                `json:"updated_at"`
	Counts                ConversationTopicCounts  `json:"counts"`
	Topics                []ConversationTopic      `json:"topics"`
}

// ConversationTopicsRead has no zero counts when the capability or board is unavailable.
type ConversationTopicsRead struct {
	Capability ConversationTopicsCapability `json:"capability"`
	Board      *ConversationTopicBoard      `json:"board"`
	Labels     ConversationTopicLabels      `json:"labels"`
}

// ConversationTopicAddInput adds an owner-authored topic without a model call. Version zero creates the first board.
type ConversationTopicAddInput struct {
	ExpectedVersion      int64                   `json:"expected_version"`
	ID                   ConversationTopicID     `json:"id,omitempty"`
	Title                string                  `json:"title"`
	Status               ConversationTopicStatus `json:"status"`
	Resolution           string                  `json:"resolution,omitempty"`
	TodoID               wireids.TodoID          `json:"todo_id,omitempty"`
	TargetConversationID wireids.ConversationID  `json:"target_conversation_id,omitempty"`
	SourceItemID         ConversationItemID      `json:"source_item_id,omitempty"`
}

// ConversationTopicDeletion is a three-state patch: unchanged, restore, or delete.
// Its JSON representation remains the original optional boolean.
type ConversationTopicDeletion string

const (
	ConversationTopicDeletionUnchanged ConversationTopicDeletion = ""
	ConversationTopicDeletionRestore   ConversationTopicDeletion = "restore"
	ConversationTopicDeletionDelete    ConversationTopicDeletion = "delete"
)

// Valid reports whether d is a known deletion patch.
func (d ConversationTopicDeletion) Valid() bool {
	return d == ConversationTopicDeletionUnchanged || d == ConversationTopicDeletionRestore || d == ConversationTopicDeletionDelete
}

// MarshalJSON keeps deletion patches compatible with the original optional boolean.
func (d ConversationTopicDeletion) MarshalJSON() ([]byte, error) {
	switch d {
	case ConversationTopicDeletionUnchanged:
		return []byte("null"), nil
	case ConversationTopicDeletionRestore:
		return []byte("false"), nil
	case ConversationTopicDeletionDelete:
		return []byte("true"), nil
	default:
		return nil, fmt.Errorf("unknown conversation topic deletion %q", d)
	}
}

// UnmarshalJSON distinguishes an omitted or null deletion from an explicit restore.
func (d *ConversationTopicDeletion) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		*d = ConversationTopicDeletionUnchanged
		return nil
	}
	var deleted bool
	if err := json.Unmarshal(raw, &deleted); err != nil {
		return err
	}
	*d = ConversationTopicDeletionRestore
	if deleted {
		*d = ConversationTopicDeletionDelete
	}
	return nil
}

// ConversationTopicPatchInput is an owner's partial correction. Nil pointer fields and an unchanged deletion keep their stored values.
type ConversationTopicPatchInput struct {
	ExpectedVersion      int64                     `json:"expected_version"`
	Title                *string                   `json:"title,omitempty"`
	Status               *string                   `json:"status,omitempty"`
	Resolution           *string                   `json:"resolution,omitempty"`
	TodoID               *wireids.TodoID           `json:"todo_id,omitempty"`
	TargetConversationID *wireids.ConversationID   `json:"target_conversation_id,omitempty"`
	SourceItemID         *ConversationItemID       `json:"source_item_id,omitempty"`
	Deleted              ConversationTopicDeletion `json:"deleted,omitempty"`
}

// ConversationTopicsEventType names the invalidation event for one conversation's board.
type ConversationTopicsEventType string

const ConversationTopicsChanged ConversationTopicsEventType = "conversation_topics"

// ConversationTopicsEvent tells clients to reread the authoritative board at version.
type ConversationTopicsEvent struct {
	Conversation wireids.ConversationID      `json:"conversation"`
	Type         ConversationTopicsEventType `json:"type"`
	Version      int64                       `json:"version"`
}
