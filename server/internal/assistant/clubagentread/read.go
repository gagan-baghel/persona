// Package clubagentread follows a personal Agent session (the club connector's club_agent_read result) as the run a
// Persona to-do follows on it: Observe reads what the connector says, else what the latest turn shows and which
// message it is; Follower moves each followed run on from those reads, and keeps reading a finished one for a while,
// as an Agent may acknowledge first and post its result from a background job later.
//
//persona:layer library
package clubagentread

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Turn is one read of a session. The zero Turn is a read of nothing; Observe never returns one with ok.
type Turn struct {
	status assistantwire.TodoExternalRunStatus
	reply  string    // the latest turn's text when it is not the owner's message
	mark   string    // which message is the latest: its id, else its time and text; a new message changes it
	at     time.Time // when that reply was posted, if the connector says
}

// Status is the run status the read means.
func (t Turn) Status() assistantwire.TodoExternalRunStatus { return t.status }

// Reply is the latest message's text when it is not the owner's, else "".
func (t Turn) Reply() string { return t.reply }

// Mark tells the latest message apart from any other: its id, else its time and text.
func (t Turn) Mark() string { return t.mark }

// At is when the latest reply was posted; zero when there is none or the connector gives no time it can be read as.
func (t Turn) At() time.Time { return t.at }

// Same: two reads show the same state of the same latest message.
func (t Turn) Same(o Turn) bool {
	return t.status == o.status && t.reply == o.reply && t.mark == o.mark
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// The connector's words for a session's state, by the run status each means.
var (
	runningStates   = []string{"running", "working", "busy", "active", "in_progress", "processing", "thinking", "generating", "streaming", "pending", "queued", "started"}
	waitingStates   = []string{"waiting", "needs_confirmation", "awaiting_confirmation", "needs_approval", "awaiting_approval", "needs_input", "awaiting_input"}
	doneStates      = []string{"idle", "done", "finished", "completed", "complete", "succeeded", "success"}
	failedStates    = []string{"failed", "error", "errored"}
	cancelledStates = []string{"cancelled", "canceled", "interrupted", "aborted", "stopped"}
)

// Observe reads a club_agent_read result: the session's state when the connector says it (explicit), else
// what its latest turn shows (a reply after since is done; the owner's message, or none newer, is still running). A
// failed send is failed. Work the connector says goes on (background jobs or subtasks, a reply still streaming) is
// running even when the session's own turn is idle. false: nothing could be read.
func Observe(res proto.ToolResult, since time.Time) (Turn, bool, bool) {
	var text strings.Builder
	for _, c := range res.Content {
		text.WriteString(c.Text)
	}
	raw := text.String()
	i := strings.IndexByte(raw, '{')
	if i < 0 {
		return Turn{}, false, false
	}
	// Fields beyond state and messages are optional and of no fixed type: one the connector shapes otherwise is
	// ignored, never a read that fails.
	var v struct {
		State        json.RawMessage `json:"state"`
		SessionState json.RawMessage `json:"session_state"`
		Status       json.RawMessage `json:"status"`
		Busy         json.RawMessage `json:"busy"`
		Running      json.RawMessage `json:"running"`
		Background   json.RawMessage `json:"background_tasks"`
		Subtasks     json.RawMessage `json:"subtasks"`
		ActiveTasks  json.RawMessage `json:"active_tasks"`
		PendingTasks json.RawMessage `json:"pending_tasks"`
		Messages     []struct {
			ID        json.RawMessage `json:"id"`
			MessageID json.RawMessage `json:"message_id"`
			Role      string          `json:"role"`
			At        string          `json:"at"`
			Text      string          `json:"text"`
			Status    json.RawMessage `json:"local_status"`
			Streaming json.RawMessage `json:"streaming"`
		} `json:"messages"`
	}
	if json.NewDecoder(bytes.NewReader([]byte(raw[i:]))).Decode(&v) != nil {
		return Turn{}, false, false
	}
	var obs Turn
	active := working(v.Busy) || working(v.Running) || working(v.Background) ||
		working(v.Subtasks) || working(v.ActiveTasks) || working(v.PendingTasks)
	n := len(v.Messages)
	ownerLast, sendFailed := false, false
	if n > 0 {
		m := v.Messages[n-1]
		id := firstOf(scalar(m.ID), scalar(m.MessageID))
		if id != "" {
			obs.mark = "id:" + id
		} else {
			obs.mark = m.At + "\x00" + m.Text
		}
		status := strings.ToLower(scalar(m.Status))
		if ownerLast = strings.EqualFold(m.Role, "user"); ownerLast {
			sendFailed = status == "failed"
		} else {
			obs.reply = m.Text
			if at, err := time.Parse(time.RFC3339Nano, m.At); err == nil {
				obs.at = at
			}
			if working(m.Streaming) || slices.Contains([]string{"streaming", "generating", "partial", "pending", "in_progress"}, status) {
				active = true
			}
		}
	}
	explicitly := func(status assistantwire.TodoExternalRunStatus) (Turn, bool, bool) {
		obs.status = status
		return obs, true, true
	}
	state := strings.ToLower(firstOf(scalar(v.State), scalar(v.SessionState), scalar(v.Status)))
	switch {
	case slices.Contains(runningStates, state):
		return explicitly(assistantwire.TodoExternalRunStatusRunning)
	case slices.Contains(waitingStates, state):
		return explicitly(assistantwire.TodoExternalRunStatusWaiting)
	case slices.Contains(failedStates, state):
		return explicitly(assistantwire.TodoExternalRunStatusFailed)
	case slices.Contains(cancelledStates, state):
		return explicitly(assistantwire.TodoExternalRunStatusCancelled)
	case active:
		// Idle with work still going on in the background (or no state at all): not done yet.
		return explicitly(assistantwire.TodoExternalRunStatusRunning)
	case slices.Contains(doneStates, state):
		return explicitly(assistantwire.TodoExternalRunStatusDone)
	}
	obs.status = assistantwire.TodoExternalRunStatusRunning
	switch {
	case sendFailed:
		obs.status = assistantwire.TodoExternalRunStatusFailed
	case n == 0, ownerLast, strings.TrimSpace(obs.reply) == "":
	// The reply must be newer than the stretch: an earlier answer read before the new message shows is not it. The
	// connector gives seconds, so the stretch's second counts.
	case obs.at.IsZero() || !obs.at.Before(since.Truncate(time.Second)):
		obs.status = assistantwire.TodoExternalRunStatusDone
	}
	return obs, false, true
}

// scalar is a string or number field as text; anything else (absent, null, an object) is "".
func scalar(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// working: a field saying work goes on: true, a positive count, or a list holding an item that has not
// finished (an item whose state or status is done, failed or cancelled has).
func working(raw json.RawMessage) bool {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return n > 0
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, item := range items {
		var it struct {
			State  json.RawMessage `json:"state"`
			Status json.RawMessage `json:"status"`
		}
		if json.Unmarshal(item, &it) != nil {
			return true // a list of names or ids: each one is going on
		}
		state := strings.ToLower(firstOf(scalar(it.State), scalar(it.Status)))
		if !slices.Contains(doneStates, state) && !slices.Contains(failedStates, state) &&
			!slices.Contains(cancelledStates, state) {
			return true
		}
	}
	return false
}
