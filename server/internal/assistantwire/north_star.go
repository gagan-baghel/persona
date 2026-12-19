package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// Parts of GET /api/v1/assistant/north-star's answer (docs/assistant/north-star.md "HTTP contract"). The manager
// derives them in assistant/northstar/north_star.go; the answer's older parts still live there.

// ProactiveSync is the answer's proactive_sync: an as-of gauge of active directions proactively reporting progress in
// the last 24 hours. Only a current-day read carries it, because only the latest progress state is stored.
type ProactiveSync struct {
	// Unknown says the assistant.directions setting has never existed; Rate is then nil (unknown never zero).
	Unknown     bool      `json:"unknown,omitempty"`
	WindowHours int       `json:"window_hours"`
	AsOf        time.Time `json:"as_of"`
	Directions  int       `json:"directions"`
	Covered     int       `json:"covered"`
	Rate        *float64  `json:"rate"`
	NeedsYou    int       `json:"needs_you"`
	// StuckReported24h counts assistant.leader_reports stuck timestamps inside the coverage window.
	StuckReported24h int             `json:"stuck_reported_24h"`
	Rows             []DirectionSync `json:"rows"`
}

// DirectionSync is one registered leader direction's coverage row. LastProgressAt is the zero time, and left out of
// the JSON, while the direction has reported no progress.
type DirectionSync struct {
	SessionID      wireids.SessionID `json:"session_id"`
	Covered24h     bool              `json:"covered_24h"`
	LastProgressAt time.Time         `json:"last_progress_at,omitzero"`
	NeedsYou       bool              `json:"needs_you"`
}

// PendingAuthBacklog is the answer's interruptions.pending_authorization: the permission and plan cards dispatched in
// the window and still awaiting the owner at its end.
type PendingAuthBacklog struct {
	Count             int   `json:"count"`
	OldestWaitSeconds int64 `json:"oldest_wait_seconds"`
}
