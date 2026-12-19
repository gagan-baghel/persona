package proto

const (
	ClaudeTakeoverPrepare = "session.claude.takeover.prepare"
	ClaudeTakeoverCommit  = "session.claude.takeover.commit"
)

// ClaudeTakeoverReason explains why a session can only be forked. An unrecognized value is advisory only.
type ClaudeTakeoverReason string

const (
	ClaudeTakeoverDesktop     ClaudeTakeoverReason = "desktop"
	ClaudeTakeoverWriterBusy  ClaudeTakeoverReason = "writer_busy"
	ClaudeTakeoverUnavailable ClaudeTakeoverReason = "unavailable"
)

type ClaudeTakeover struct {
	Running   bool                 `json:"running"`
	CanResume bool                 `json:"can_resume"`
	Reason    ClaudeTakeoverReason `json:"reason,omitempty"`
}

type ClaudeTakeoverPlan struct {
	ClaudeTakeover
	Token string `json:"token,omitempty"`
}
