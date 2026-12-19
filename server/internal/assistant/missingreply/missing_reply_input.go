package missingreply

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/sharedelegation"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const replyInputPrefix = "assistant.reply_input/"

// replyInput records the most recent vouched app input of a conversation. The node's
// echo already ties that ID to the transcript line and survives a hub switch.
type replyInput struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Attempted bool      `json:"attempted,omitempty"`
	Revision  int64     `json:"revision"`
}

type replyInputStore interface {
	Setting(context.Context, string, any) (bool, error)
	CompareSetting(context.Context, string, int64, any) (bool, error)
}

// RememberInput records id, received at received, as the latest vouched app input of machine's conversation sid,
// unless the record holds it already or a later one.
func (c *Component) RememberInput(ctx context.Context, machine, sid, id string, received time.Time) {
	st, ok := c.host.Store().(replyInputStore)
	if !ok || id == "" {
		return
	}
	key := replyInputPrefix + machine + "/" + sid
	for {
		var current replyInput
		if _, err := st.Setting(ctx, key, &current); err != nil {
			c.host.Logf("assistant %s: could not read the direct input for reply recovery", textfmt.Short(sid))
			return
		}
		if current.ID == id || !received.After(current.At) {
			return
		}
		next := replyInput{ID: id, At: received.UTC(), Revision: current.Revision + 1}
		saved, err := st.CompareSetting(ctx, key, current.Revision, next)
		if err != nil {
			c.host.Logf("assistant %s: could not record the direct input for reply recovery", textfmt.Short(sid))
			return
		}
		if saved {
			return
		}
	}
}

// claimMissingReply arbitrates overlapping completions, newer owner input, and a
// replacement manager. For a first message (no app ID), retain the startup proof.
func (c *Component) claimMissingReply(ctx context.Context, machine, sid string, owner proto.Item) bool {
	st, durable := c.host.Store().(replyInputStore)
	if !durable || owner.ClientMsgID == "" {
		return c.host.ClaimReply(sid, owner)
	}
	key := replyInputPrefix + machine + "/" + sid
	var input replyInput
	if found, err := st.Setting(ctx, key, &input); err != nil {
		return false
	} else if !found { // an input sent before the durable record was added
		return c.host.ClaimReply(sid, owner)
	}
	if input.ID != owner.ClientMsgID || input.Attempted || time.Since(input.At) > sharedelegation.HumanSendsKeep {
		return false
	}
	revision := input.Revision
	input.Revision++
	input.Attempted = true
	saved, err := st.CompareSetting(ctx, key, revision, input)
	return err == nil && saved
}

// replyInputCurrent also guards notices, since a new app message may have been
// admitted while the follow-up was in flight and have no transcript line yet.
func (c *Component) replyInputCurrent(ctx context.Context, machine, sid string, owner proto.Item) bool {
	st, durable := c.host.Store().(replyInputStore)
	if !durable {
		return true
	}
	var input replyInput
	found, err := st.Setting(ctx, replyInputPrefix+machine+"/"+sid, &input)
	return err == nil && (!found || (input.ID == owner.ClientMsgID && input.Attempted))
}

// Recheck covers a manager that comes up after a node stopped
// reporting a live owner turn. Only recent recorded inputs are candidates: ownerTurnMax is the relay's
// longest owner turn, and an input recorded longer ago than that is none.
func (c *Component) Recheck(ctx context.Context, machine string, list []proto.Session, ownerTurnMax time.Duration) {
	st, ok := c.host.Store().(models.SettingsPrefixStore)
	if !ok {
		return
	}
	prefix := replyInputPrefix + machine + "/"
	records, err := st.SettingsPrefix(ctx, prefix)
	if err != nil || len(records) == 0 {
		return
	}
	for _, row := range list {
		raw := records[prefix+row.SessionID]
		var input replyInput
		if len(raw) == 0 || json.Unmarshal(raw, &input) != nil || time.Since(input.At) > ownerTurnMax {
			continue
		}
		c.host.AfterSettle(ctx, c.recheckMissingReply, machine, row.SessionID)
	}
}

func (c *Component) recheckMissingReply(ctx context.Context, machine, sid string) {
	sess, ok := c.host.DecoratedSession(machine, sid)
	if !ok || !sess.Assistant || sess.Starting || sess.Archived || sess.IsDeleted() {
		return
	}
	sess.TurnError, sess.TurnErrorKind = models.LatestTurnError(sess)
	c.Recover(ctx, machine, sess)
}

// Stopped is whether sess's turn was stopped rather than left without a reply: its error is a stop, or the owner
// stopped it or its process exited.
func Stopped(sess proto.Session) bool {
	return sess.TurnErrorKind == proto.TurnErrorStopped || sess.Capabilities != nil &&
		(sess.Capabilities.StopCause == proto.StopUser || sess.Capabilities.StopCause == proto.StopExit)
}
