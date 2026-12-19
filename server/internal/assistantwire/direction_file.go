package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// MethodDirectionFile is the local node.sock and manager RPC method for `personad file-session` (#22440).
const MethodDirectionFile = "direction.file"

// DirectionFileStatus is the closed outcome status returned by direction.file.
type DirectionFileStatus string

const (
	DirectionFileOK          DirectionFileStatus = "ok"
	DirectionFileInvalid     DirectionFileStatus = "invalid"
	DirectionFileFailed      DirectionFileStatus = "failed"
	DirectionFileUnavailable DirectionFileStatus = "unavailable"
)

// DirectionFileRequest is `personad file-session`'s wire payload. MachineID may be omitted so the local node fills its
// own canonical machine id. Direction is a direction id, "" for explicitly on its own, or nil (JSON null) to remove
// the session's filing entry.
type DirectionFileRequest struct {
	MachineID wireids.MachineID `json:"machine_id,omitempty"`
	SessionID wireids.SessionID `json:"session_id"`
	Direction *string           `json:"direction"`
}

// DirectionFileReply is the node/manager answer to direction.file.
type DirectionFileReply struct {
	Status    DirectionFileStatus `json:"status"`
	Direction *string             `json:"direction,omitempty"`
	Previous  *string             `json:"previous,omitempty"`
	Changed   bool                `json:"changed,omitempty"`
	Code      string              `json:"code,omitempty"`
	Message   string              `json:"error,omitempty"`
}

// MethodDirectionFiling is the local node.sock and manager RPC method for `personad file-session --get` (#33333): it
// reads the session's entry in the filing book and writes nothing. It is its own method rather than a flag on
// direction.file so that a node or manager without it refuses it as an unknown kind instead of reading a missing
// direction as "remove".
const MethodDirectionFiling = "direction.filing"

// DirectionFilingRequest is `personad file-session --get`'s wire payload. MachineID may be omitted so the local node
// fills its own canonical machine id, as for direction.file.
type DirectionFilingRequest struct {
	MachineID wireids.MachineID `json:"machine_id,omitempty"`
	SessionID wireids.SessionID `json:"session_id"`
}

// DirectionFilingReply is the node/manager answer to direction.filing. On ok, Direction is always present: the
// direction id the session is filed under, "" when it is explicitly on its own, or null when the book holds no live
// entry for it (never filed, or its entry was taken out). Project is the direction's project, when it has one.
type DirectionFilingReply struct {
	Status    DirectionFileStatus `json:"status"`
	Direction *string             `json:"direction"`
	Project   string              `json:"project,omitempty"`
	Code      string              `json:"code,omitempty"`
	Message   string              `json:"error,omitempty"`
}
