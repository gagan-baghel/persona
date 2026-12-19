package devicewire

import "github.com/nwverse/persona/server/internal/wireids"

// UsageOwner is one destination of a manager's partition. Only registered
// direction IDs and the two reserved buckets can leave the manager.
type UsageOwner struct {
	DirectionID wireids.ConversationID `json:"direction_id"`
	Role        UsageRole              `json:"role"`
}

type UsageRole string

const (
	UsageLeader     UsageRole              = "leader"
	UsageWorker     UsageRole              = "worker"
	UsageUnknown    UsageRole              = "unknown"
	UsageMain       wireids.ConversationID = "main"
	UsageUnassigned wireids.ConversationID = "unassigned"
)

// UsageAllocation is one stored part of a machine_usage row. Local session
// keys are discarded after the manager has resolved the registered owner.
type UsageAllocation struct {
	UsageOwner
	UsageTokens
	// Locked marks an ambiguous balance that another replay cannot disambiguate.
	Locked bool `json:"locked,omitempty"`
	// Mixed tells the writer whether more than one session supplied this report.
	Mixed bool `json:"-"`
}

// Take subtracts only a disjoint, nonnegative part. Checking before subtraction
// also rejects a sum that would wrap if added first.
func (left *UsageTokens) Take(part UsageTokens) bool {
	if part.Input < 0 || part.Input > left.Input || part.Output < 0 || part.Output > left.Output ||
		part.CacheRead < 0 || part.CacheRead > left.CacheRead || part.CacheWrite < 0 || part.CacheWrite > left.CacheWrite ||
		part.Requests < 0 || part.Requests > left.Requests {
		return false
	}
	left.Input -= part.Input
	left.Output -= part.Output
	left.CacheRead -= part.CacheRead
	left.CacheWrite -= part.CacheWrite
	left.Requests -= part.Requests
	return true
}

type UsageRolePart struct {
	Role   UsageRole   `json:"role"`
	Tokens UsageTokens `json:"tokens"`
}

// UsageDirectionPart retains the exact reported key. Share counts every
// token kind once, relative to this direction, excluding request counts.
type UsageDirectionPart struct {
	Key    string      `json:"key"`
	Share  float64     `json:"share"`
	Tokens UsageTokens `json:"tokens"`
}

type UsageDirection struct {
	DirectionID wireids.ConversationID `json:"direction_id"`
	Total       UsageTokens            `json:"total"`
	Roles       []UsageRolePart        `json:"roles"`
	Models      []UsageDirectionPart   `json:"models"`
	Launchers   []UsageDirectionPart   `json:"launchers"`
	Agents      []UsageDirectionPart   `json:"agents"`
}

// UsageDirections covers [from, to) in Unix seconds. NotSplit is included
// in unassigned. Stored is false for the memory-only 26-hour fallback.
type UsageDirections struct {
	Range      string           `json:"range"`
	From       int64            `json:"from"`
	To         int64            `json:"to"`
	Stored     bool             `json:"stored"`
	Total      UsageTokens      `json:"total"`
	NotSplit   UsageTokens      `json:"not_split"`
	Directions []UsageDirection `json:"directions"`
}

type UsageDirectionsReply struct {
	Usage UsageDirections `json:"usage"`
}
