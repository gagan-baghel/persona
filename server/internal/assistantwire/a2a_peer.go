package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A2ASessionPeer is one discoverable A2A peer session as the a2a_sessions tool returns it.
// It is the wire/contract shape shared by the assistant root discovery projection and the
// pure a2adirectory filtering/budget package; the JSON tags match the historical anonymous
// peer object (machine_id/session_id plus the decorated session fields).
type A2ASessionPeer struct {
	MachineID string           `json:"machine_id"`
	SessionID string           `json:"session_id"`
	Title     string           `json:"title"`
	Agent     string           `json:"agent,omitempty"`
	Status    A2ASessionStatus `json:"status"`
	Assistant bool             `json:"assistant,omitempty"`
	// Space is the peer conversation's Space slug (empty for ordinary/main conversations),
	// used by the default Space scope of a2a_sessions.
	Space string `json:"space,omitempty"`
	// UpdatedAt and MachineOffline are local ordering hints for a2adirectory and never go on the wire.
	UpdatedAt      time.Time `json:"-"`
	MachineOffline bool      `json:"-"`
}

// A2ASessionStatus is a peer session's status as its node reports it (proto.Session's status: herdr's agent states,
// plus offline and interrupted). The peer carries it as reported, so a newer node's status passes through.
type A2ASessionStatus string

const (
	A2ASessionIdle        A2ASessionStatus = proto.StatusIdle
	A2ASessionWorking     A2ASessionStatus = proto.StatusWorking
	A2ASessionBlocked     A2ASessionStatus = proto.StatusBlocked
	A2ASessionDone        A2ASessionStatus = proto.StatusDone
	A2ASessionUnknown     A2ASessionStatus = proto.StatusUnknown
	A2ASessionOffline     A2ASessionStatus = proto.StatusOffline
	A2ASessionInterrupted A2ASessionStatus = proto.StatusInterrupted
)
