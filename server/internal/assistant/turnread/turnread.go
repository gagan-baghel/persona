// Package turnread reads the final exchange of a settled Agent turn and compares session rows.
//
//persona:layer library
package turnread

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/transcript"
)

// UserStoppedNotice is the transcript notice for a turn the user stopped.
const UserStoppedNotice = transcript.InterruptedNotice

// Last reads the latest turn through the owning computer. It retains the exact items so a later asynchronous step
// cannot mistake a newer turn for this one.
func Last(ctx context.Context, base platform.Base, machine, session string) (ask, answer string, items []proto.Item, err error) {
	var res struct {
		Items []proto.Item `json:"items"`
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := base.Call(cctx, machine, assistantwire.DeviceSessionItems,
		map[string]any{"session_id": session, "turns": 1, "lazy_images": true}, &res); err != nil {
		return "", "", nil, err
	}
	ask, answer = Exchange(res.Items)
	return ask, answer, res.Items, nil
}

// Exchange is what a turn's items say: the user's ask (its first user message; "" when none) and the agent's last
// reply ("" when none).
func Exchange(items []proto.Item) (ask, answer string) {
	for _, it := range items {
		if it.Kind == proto.KindText && it.Role == "user" && strings.TrimSpace(it.Text) != "" {
			ask = strings.TrimSpace(it.Text)
			break
		}
	}
	reply := ReplyItem(items)
	return ask, ReplyText(reply.Text, reply.FullSize > 0)
}

// ReplyItem is the last nonempty assistant text item.
func ReplyItem(items []proto.Item) proto.Item {
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it.Kind == proto.KindText && it.Role == "assistant" && strings.TrimSpace(it.Text) != "" {
			return it
		}
	}
	return proto.Item{}
}

// ReplyText restores the final report's marker when a node clipped the item for a page.
func ReplyText(text string, clipped bool) string {
	if !strings.Contains(text, "### Persona ") {
		return strings.TrimSpace(text)
	}
	if clipped {
		if _, ok := textfmt.FinalWorkReport(text); ok {
			return text + "\n…"
		}
	}
	return text
}

// Silent reports whether a readable turn produced no reply or tool call and was not stopped by the user.
func Silent(items []proto.Item) bool {
	none, stopped := WithoutOutput(items)
	return none && !stopped
}

// WithoutOutput reports whether a readable turn had no assistant output, and whether its transcript records a user
// stop. An empty item list is unknown, not silent.
func WithoutOutput(items []proto.Item) (none, stopped bool) {
	if len(items) == 0 {
		return false, false
	}
	for _, it := range items {
		if it.Kind == proto.KindNotice && it.Text == UserStoppedNotice {
			stopped = true
		}
		if it.Role != "assistant" {
			continue
		}
		switch it.Kind {
		case proto.KindToolUse, proto.KindImage:
			return false, stopped
		case proto.KindText:
			if strings.TrimSpace(it.Text) != "" {
				return false, stopped
			}
		}
	}
	return true, stopped
}

// SameRow reports whether now is the row last still: nothing was written to its transcript since (the same Rev, or
// the same time where the node gives no Rev).
func SameRow(now, last proto.Session) bool {
	if now.Status == proto.StatusWorking || now.Starting {
		return false
	}
	if now.Rev != 0 || last.Rev != 0 {
		return now.Rev == last.Rev
	}
	return now.UpdatedAt.Equal(last.UpdatedAt)
}

// OwnerQueuedInput reports whether a stopped row's queue contains anything besides the assistant manager's own
// relayed messages. Those messages wait for the turn to end and go behind an automatic continuation; the owner's
// typed-ahead input takes over and cancels it. A mixed or inconsistent relayed count yields to cancellation.
func OwnerQueuedInput(c proto.Session) bool {
	if len(c.Queued) == 0 {
		return false
	}
	return int(c.QueuedRelayed) != len(c.Queued)
}

// MechanicalWakeSurvivesIdle reports whether an idle row is only passive observation of a mechanical wait rather
// than the owner taking over. An open task Agent's transient or usage-limit continuation survives; a protected
// assistant conversation's usage-limit continuation survives without a linked to-do. Every other wake yields.
func MechanicalWakeSurvivesIdle(w proto.WorkState, protectedQuota, openTodo bool) bool {
	if !w.ResetsAt.IsZero() && protectedQuota {
		return true
	}
	if w.On != proto.WaitTransient && w.ResetsAt.IsZero() {
		return false
	}
	return openTodo
}

// LastOf returns only the ask and final reply, for callers that do not need the items.
func LastOf(ctx context.Context, base platform.Base, machine, session string) (ask, answer string, err error) {
	ask, answer, _, err = Last(ctx, base, machine, session)
	return ask, answer, err
}
