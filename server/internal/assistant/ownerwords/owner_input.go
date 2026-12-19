package ownerwords

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/source"
)

// The owner-input record (#22076) is source's (source.OwnerInput, source.OwnerInputEvent, source.OwnerInputText): the
// work event the manager writes for each message the owner sent their Agents from their own app. The queue adds one key
// to its detail, the send's client message id, so the backfill names a send as the writer at arrival does (AgentSend).
// An event from before the queue has no such key and still reads.

// inputClientMsgID is the key of the send's client message id in an owner-input event's detail.
const inputClientMsgID = "client_msg_id"

// WithClientMsgID is an owner-input event's detail (source.OwnerInput) with the send's client message id added when it
// has one.
func WithClientMsgID(detail map[string]any, clientMsgID string) map[string]any {
	if clientMsgID != "" && detail != nil {
		detail[inputClientMsgID] = clientMsgID
	}
	return detail
}

// OwnerInputClientMsgID is the client message id an owner-input event's detail holds; "" when it has none (an event
// from before the queue, or a send without one).
func OwnerInputClientMsgID(detail map[string]any) string {
	id, _ := detail[inputClientMsgID].(string)
	return id
}

// AgentInput is the owner-input record of a message the owner's app sent an Agent (source.OwnerInput's detail, with
// the send's client message id) and its time in UTC, now when at is zero; false when source.OwnerInput does not keep
// it.
func AgentInput(text, inputSource, clientMsgID string, at time.Time) (map[string]any, time.Time, bool) {
	detail, ok := source.OwnerInput(text, inputSource)
	if !ok {
		return nil, time.Time{}, false
	}
	if at.IsZero() {
		at = time.Now()
	}
	return WithClientMsgID(detail, clientMsgID), at.UTC(), true
}
