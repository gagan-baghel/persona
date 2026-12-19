package historywire

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Source names (Row.Source, SourceState.Source).
const (
	SourceClaude  = "claude"  // Claude Code transcripts the node reads itself
	SourceCodex   = "codex"   // Codex rollouts the node reads itself (codex_history and Codex app-server threads)
	SourceRuntime = "runtime" // a connected runtime's listHistory (Row.Runtime / SourceState.Runtime: its id)
)

// Reasons a source was not honored (SourceState.Reason).
const (
	ReasonUnsupported     = "unsupported"      // the runtime does not declare caps.history
	ReasonFailed          = "failed"           // asking it failed or timed out
	ReasonNodeUnsupported = "node_unsupported" // the machine's node predates sessions.history
	ReasonOffline         = "offline"          // the machine is not connected
)

// SourceState says how one source answered.
type SourceState struct {
	Machine  string `json:"machine,omitempty"` // the hub's; a node leaves it out
	Source   string `json:"source"`
	Runtime  string `json:"runtime,omitempty"`
	Honored  bool   `json:"honored"`
	Complete bool   `json:"complete"`
	Reason   string `json:"reason,omitempty"`
}

// Row is a session row of a history page: a session as listed, and the source it came from. The session is a named
// field, not embedded: an embedded one would lend Row its own JSON methods, and the source would not be written.
//
// ActiveAt is when the session was last active (its last message), which archiving does not move as it may move
// updated_at; the window and the order go by it, else updated_at, else StartedAt. Origin is "user" or "automation"
// (a scheduled run) when the source can tell; UserMessages how many messages the user wrote in it, when it can count.
type Row struct {
	Session      proto.Session
	Source       string
	Runtime      string
	ActiveAt     time.Time
	StartedAt    time.Time
	Origin       string
	UserMessages *int
}

// Origin values (Row.Origin).
const (
	OriginUser       = "user"
	OriginAutomation = "automation"
)

// rowExtra is what a history row says beyond a listed session.
type rowExtra struct {
	Source       string    `json:"history_source"`
	Runtime      string    `json:"history_runtime,omitempty"`
	ActiveAt     time.Time `json:"active_at,omitzero"`
	StartedAt    time.Time `json:"started_at,omitzero"`
	Origin       string    `json:"origin,omitempty"`
	UserMessages *int      `json:"user_messages,omitempty"`
}

// At is the row's time in the window and the order: ActiveAt, else updated_at, else StartedAt.
func (r *Row) At() time.Time {
	switch {
	case !r.ActiveAt.IsZero():
		return r.ActiveAt
	case !r.Session.UpdatedAt.IsZero():
		return r.Session.UpdatedAt
	}
	return r.StartedAt
}

// RuntimeRow reads a row as a runtime's listHistory gives it: the session, and the history fields beyond it. deleted:
// the runtime says the session was deleted (status "deleted", or deleted: true), which no history lists.
func RuntimeRow(raw []byte) (r Row, deleted bool, err error) {
	if err = json.Unmarshal(raw, &r.Session); err != nil {
		return Row{}, false, err
	}
	var x struct {
		rowExtra
		Status  string `json:"status"`
		Deleted bool   `json:"deleted"`
	}
	if err = json.Unmarshal(raw, &x); err != nil {
		return Row{}, false, err
	}
	r.ActiveAt, r.StartedAt, r.UserMessages = x.ActiveAt, x.StartedAt, x.UserMessages
	if x.Origin == OriginUser || x.Origin == OriginAutomation {
		r.Origin = x.Origin
	}
	if r.UserMessages != nil && *r.UserMessages < 0 {
		r.UserMessages = nil
	}
	return r, x.Status == "deleted" || x.Deleted, nil
}

// MarshalJSON writes the session's own JSON with the history fields added (history_source, history_runtime,
// active_at, started_at, origin, user_messages; the empty ones left out).
func (r Row) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(r.Session)
	if err != nil {
		return nil, err
	}
	extra, err := json.Marshal(rowExtra{r.Source, r.Runtime, r.ActiveAt, r.StartedAt, r.Origin, r.UserMessages})
	if err != nil {
		return nil, err
	}
	b = bytes.TrimRight(b, " \n")
	if len(b) < 2 || b[len(b)-1] != '}' {
		return nil, errors.New("session is not a JSON object")
	}
	out := append(b[:len(b)-1:len(b)-1], ',')
	if len(b) == 2 { // {}
		out = out[:1]
	}
	return append(out, extra[1:]...), nil
}

// UnmarshalJSON reads what MarshalJSON writes.
func (r *Row) UnmarshalJSON(b []byte) error {
	var x rowExtra
	if err := json.Unmarshal(b, &x); err != nil {
		return err
	}
	if err := json.Unmarshal(b, &r.Session); err != nil {
		return err
	}
	r.Source, r.Runtime, r.ActiveAt, r.StartedAt, r.Origin, r.UserMessages = x.Source, x.Runtime, x.ActiveAt, x.StartedAt, x.Origin, x.UserMessages
	return nil
}

// NodeKey is a row's name within one machine.
func (r *Row) NodeKey() string { return r.Source + "\x00" + r.Runtime + "\x00" + r.Session.SessionID }

// Answer is sessions.history's result.
type Answer struct {
	Rows       []Row         `json:"rows"`
	NextCursor string        `json:"next_cursor"`
	Complete   bool          `json:"complete"`
	Sources    []SourceState `json:"sources,omitempty"`
}
