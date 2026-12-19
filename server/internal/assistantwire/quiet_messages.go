package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// CapabilityExternalQuietMessages: the manager accepts quiet external bookkeeping notes on
// POST /api/v1/assistant/conversations/{id}/quiet-messages and over node.sock (conversation.quiet_send),
// keeping them in relayState.Later without waking the receiver. The hub lists quiet_external_messages only
// while the default manager names this capability.
const CapabilityExternalQuietMessages = "quiet_external_messages"

// RouteConversationQuietMessages is the HTTP route pattern for posting a quiet bookkeeping note into a
// managed assistant conversation. Registered from its domain's own file so bus.go's central Routes literal
// takes no new name (TestCentralListsTakeNoNewName).
const RouteConversationQuietMessages = "POST /api/v1/assistant/conversations/{id}/quiet-messages"

// MethodConversationQuietSend is the node.sock and manager RPC method for `personad quiet-send`.
const MethodConversationQuietSend = "conversation.quiet_send"

func init() { Routes = append(Routes, RouteConversationQuietMessages) }

// QuietSendStatus is the outcome status of a local node.sock `conversation.quiet_send` request.
type QuietSendStatus string

const (
	QuietSendOK          QuietSendStatus = "ok"
	QuietSendInvalid     QuietSendStatus = "invalid"
	QuietSendFailed      QuietSendStatus = "failed"
	QuietSendUnavailable QuietSendStatus = "unavailable"
)

// Valid reports whether s is a known quiet-send reply status.
func (s QuietSendStatus) Valid() bool {
	switch s {
	case QuietSendOK, QuietSendInvalid, QuietSendFailed, QuietSendUnavailable:
		return true
	default:
		return false
	}
}

// QuietMessageFromSession is an optional read-only session reference attached to an external quiet note.
// It is never treated as an internal Persona conversation id and does not require the session to still be online.
type QuietMessageFromSession struct {
	MachineID wireids.MachineID `json:"machine_id"`
	SessionID wireids.SessionID `json:"session_id"`
}

// QuietMessageRequest is the JSON body accepted by POST /api/v1/assistant/conversations/{id}/quiet-messages.
type QuietMessageRequest struct {
	Text           string                   `json:"text"`
	FromTitle      string                   `json:"from_title,omitempty"`
	FromSession    *QuietMessageFromSession `json:"from_session,omitempty"`
	IdempotencyKey string                   `json:"idempotency_key,omitempty"`
}

// QuietMessageReceipt is the JSON body returned by POST /api/v1/assistant/conversations/{id}/quiet-messages
// and printed to stdout by `personad quiet-send`.
type QuietMessageReceipt struct {
	Kept           bool                   `json:"kept"`
	Deduplicated   bool                   `json:"deduplicated"`
	ConversationID wireids.ConversationID `json:"conversation_id"`
	QueuedCount    int                    `json:"queued_count"`
	ExpiresAt      string                 `json:"expires_at,omitempty"`
}

// QuietSendRequest is `personad quiet-send`'s input over node.sock (`conversation.quiet_send`).
type QuietSendRequest struct {
	ConversationID wireids.ConversationID `json:"conversation_id"`
	Text           string                 `json:"text"`
	FromTitle      string                 `json:"from_title,omitempty"`
	FromMachineID  wireids.MachineID      `json:"from_machine_id,omitempty"`
	FromSessionID  wireids.SessionID      `json:"from_session_id,omitempty"`
	IdempotencyKey string                 `json:"idempotency_key,omitempty"`
}

// QuietSendReply is the node's answer to a `conversation.quiet_send` request.
type QuietSendReply struct {
	Status         QuietSendStatus        `json:"status"`
	Code           string                 `json:"code,omitempty"`
	Reason         string                 `json:"error,omitempty"`
	Kept           bool                   `json:"kept,omitempty"`
	Deduplicated   bool                   `json:"deduplicated,omitempty"`
	ConversationID wireids.ConversationID `json:"conversation_id,omitempty"`
	QueuedCount    int                    `json:"queued_count,omitempty"`
	ExpiresAt      string                 `json:"expires_at,omitempty"`
	RetryAfter     int                    `json:"retry_after,omitempty"`
}
