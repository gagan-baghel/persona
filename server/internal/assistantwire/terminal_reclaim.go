package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

const NodeTerminalReclaim = "agent.terminal_reclaim"

type TerminalReclaimQuery struct {
	SessionID     wireids.SessionID `json:"session_id"`
	GraceSeconds  int64             `json:"grace_seconds"`
	GraceOverride bool              `json:"grace_override,omitempty"`
	IdleSeconds   *int64            `json:"idle_seconds,omitempty"`
}

type TerminalReclaimReply struct {
	Allowed     bool `json:"allowed"`
	IdleChecked bool `json:"idle_checked,omitempty"`
}
