package kbwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// AgentPlacement is the projects one Agent session works for, said by an extension in place of the projects of the
// session's working directory (GET and PUT /api/v1/kb/agent-projects).
type AgentPlacement struct {
	MachineID wireids.MachineID `json:"machine_id"`
	SessionID wireids.SessionID `json:"session_id"`
	Projects  []string          `json:"projects"` // project slugs
	Updated   time.Time         `json:"updated"`
}
