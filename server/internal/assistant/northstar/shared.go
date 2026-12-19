package northstar

import "time"

// What the north star reads of the root package's own words and records, here so it does not reach back for them.
// Each is a copy of the root's (named after it), which keeps its own. The records are the parts of the root's stored
// JSON the readout reads, decoded on their own as the roles (convRoles) always were: the root's tests write the
// root's own records and read them back through the component.

// settingsKey is the assistant's settings record, whose main and leader conversations and time zone the readout reads
// (the root's profile.go).
const settingsKey = "assistant"

// direction is what the proactive-sync gauge reads of one direction in the directions setting
// (settings.DirectionsKey): when it ended, and its leader's latest progress (the root's directions.go).
type direction struct {
	EndedAt  *time.Time      `json:"ended_at,omitempty"`
	Progress *leaderProgress `json:"progress,omitempty"`
}

// leaderProgress is what the gauge reads of a leader's latest own summary: what it needs of the owner, and when (the
// root's direction_progress.go).
type leaderProgress struct {
	NeedsYou string    `json:"needs_you,omitempty"`
	At       time.Time `json:"at"`
}

// leaderReportsKey is the setting the leader reports keep what they told under (the root's leader_reports.go).
const leaderReportsKey = "assistant.leader_reports"

// leaderReportsTold is what the gauge reads of that setting: when each stuck task was last reported (the root's
// leader_reports.go).
type leaderReportsTold struct {
	Stuck map[string]time.Time `json:"stuck"`
}
