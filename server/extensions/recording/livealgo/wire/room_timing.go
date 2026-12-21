package wire

import "time"

// RoomState is a meeting room conversation's lifecycle state. Closed,
// mirroring recordingwire's RoomNone / RoomStarting / RoomReady /
// RoomUnavailable / RoomEnded / RoomDeleted vocabulary; the timing rules only
// test the three live states.
type RoomState string

const (
	// RoomNone is the absent/never-started room (recordingwire.RoomNone).
	RoomNone RoomState = "none"
	// RoomStarting is a room whose conversation is being created.
	RoomStarting RoomState = "starting"
	// RoomReady is a room whose conversation is up.
	RoomReady RoomState = "ready"
	// RoomUnavailable is a room that cannot start or stay up.
	RoomUnavailable RoomState = "unavailable"
	// RoomEnded is a room whose meeting has ended.
	RoomEnded RoomState = "ended"
	// RoomDeleted is a room removed with the transcript cut or recording.
	RoomDeleted RoomState = "deleted"
)

// Valid reports whether s is one of the six room states.
func (s RoomState) Valid() bool {
	switch s {
	case RoomNone, RoomStarting, RoomReady, RoomUnavailable, RoomEnded, RoomDeleted:
		return true
	}
	return false
}

// MeetingEndInput is the pure snapshot MeetingEnd reads from a stored
// recording and its live log: whether the recording was trimmed, whether it
// carries an ended_at pointer, whether that upload was complete, the live
// log's own ended_at and the recording's last update. The caller maps the
// recording model onto it and supplies now; no IO or clock is read here.
//
// EndedAtSet preserves the original "r.EndedAt != nil" distinction: the
// pointed-to time itself is never read by the rule.
type MeetingEndInput struct {
	Trimmed     bool
	EndedAtSet  bool
	Complete    bool
	LiveEndedAt time.Time
	Updated     time.Time
}

// MeetingRunningInput is the pure snapshot MeetingRunning reads from a
// recording and its meeting record: whether trimmed, whether it has an
// ended_at, its last update, and the room state when a room exists
// (RoomPresent false for a nil m.Room).
type MeetingRunningInput struct {
	Trimmed     bool
	EndedAtSet  bool
	Updated     time.Time
	RoomPresent bool
	RoomState   RoomState
}
