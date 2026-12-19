package agy

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Automatic idle compaction timing and error classification for Antigravity
// sessions. After a transient failed automatic compaction a session waits
// RetryCooldown before the next try, doubling with each failure in a row up to
// RetryCooldownMax (#17260). Permanent unreadable/missing session errors are
// latched as uncompactable and persisted by the node root.
const (
	RetryCooldown    = 5 * time.Minute
	RetryCooldownMax = 4 * time.Hour

	// WarmCompactGrace allows an extra sweep while the last turn is still recent.
	WarmCompactGrace  = time.Minute
	WarmCompactMaxAge = 3 * time.Minute
)

// RetryDelay is the wait after failures failed attempts in a row.
func RetryDelay(failures int) time.Duration {
	d := RetryCooldown
	for i := 1; i < failures && d < RetryCooldownMax; i++ {
		d *= 2
	}
	return min(d, RetryCooldownMax)
}

// UnreadableError reports whether err indicates a permanently unreadable or
// missing Antigravity session that will not succeed on blind retries (both plain
// error text and structured not_found errors).
func UnreadableError(err error) bool {
	if err == nil {
		return false
	}
	var re *rpc.Error
	if errors.As(err, &re) {
		switch re.Code {
		case "not_found", "conversation_deleted":
			return true
		}
		if len(re.Data) > 0 {
			var data struct {
				Reason string `json:"reason"`
			}
			if json.Unmarshal(re.Data, &data) == nil {
				switch data.Reason {
				case "session_unreadable", proto.NotFoundNoTranscript, proto.NotFoundUnknownSession:
					return true
				}
			}
		}
		if UnreadableMessage(re.Message) {
			return true
		}
	}
	return UnreadableMessage(err.Error())
}

// UnreadableMessage recognizes the stable substrings of unreadable-session
// failures.
func UnreadableMessage(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	if lower == "" {
		return false
	}
	return strings.Contains(lower, "failed to read session") ||
		strings.Contains(lower, "session_unreadable") ||
		strings.Contains(lower, "invalidsession") ||
		strings.Contains(lower, "invalid session") ||
		strings.Contains(lower, "antigravity conversation not found") ||
		strings.Contains(lower, "antigravity session is closed") ||
		strings.Contains(lower, "conversation not found") ||
		strings.Contains(lower, "session not found")
}

// RowSafeIdle reports whether a session row itself is quiescent enough to
// compact (no working/needs-you state, pending interactions, background work,
// running subagents or workflows).
func RowSafeIdle(row proto.Session) bool {
	if row.SessionID == "" || row.Archived || row.IsSubagent || row.Starting || row.StartError != "" {
		return false
	}
	if row.Status != proto.StatusIdle && row.Status != proto.StatusDone {
		return false
	}
	if row.State == proto.StateWorking || row.State == proto.StateNeedsYou {
		return false
	}
	if row.PendingInteractions > 0 || len(row.Queued) > 0 {
		return false
	}
	if row.BackgroundWorking || row.BackgroundWaiting || len(row.Background) > 0 || row.WokeByTask || row.Loop != nil {
		return false
	}
	for _, sub := range row.Subagents {
		if sub.Running {
			return false
		}
	}
	for _, wf := range row.Workflows {
		if wf.Running {
			return false
		}
	}
	return true
}

// SkipPreInputCommand reports whether the pre-input text is a bare control
// command (/compact, /clear, …) or carries images, which must not trigger the
// idle compaction gate.
func SkipPreInputCommand(text string, images int) bool {
	if images > 0 {
		return false
	}
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return true
	}
	switch strings.ToLower(fields[0]) {
	case "/compact", "/clear", "/new", "/exit", "/quit", "/reset":
		return true
	default:
		return false
	}
}
