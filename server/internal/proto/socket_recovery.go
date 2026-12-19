package proto

import "github.com/nwverse/persona/server/internal/wireids"

type SocketRecoveryCode string

const (
	SocketFrameUnavailable     SocketRecoveryCode = "ws_frame_unavailable"
	SocketItemsPageRequired    SocketRecoveryCode = "ws_items_page_required"
	SocketSessionsPageRequired SocketRecoveryCode = "ws_sessions_page_required"
	SocketHelloTooLarge        SocketRecoveryCode = "ws_hello_too_large"
)

type socketRecoveryEventType string

type SocketRecoveryHint struct {
	Code      SocketRecoveryCode      `json:"code"`
	EventSeq  int64                   `json:"event_seq,omitempty"`
	MachineID wireids.MachineID       `json:"machine_id,omitempty"`
	Retryable bool                    `json:"retryable"`
	SessionID wireids.SessionID       `json:"session_id,omitempty"`
	Type      socketRecoveryEventType `json:"type"`
}

func NewSocketRecoveryHint(code SocketRecoveryCode) SocketRecoveryHint {
	return SocketRecoveryHint{Type: "error", Code: code}
}
