package turnresume

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

// channelState is the narrow slice of the assistant's persisted channels.state
// the interruption notice needs: the durable reply anchors. It is read through
// the platform Store so this component stays in its own package and the
// assistant root package keeps its line ratchet.
type channelState struct {
	Runs          []channelRun             `json:"runs,omitempty"`
	ChannelAnchor map[string]channelAnchor `json:"channel_anchor,omitempty"`
}

type channelRun struct {
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
	Recalled  bool   `json:"recalled,omitempty"`
}

type channelAnchor struct {
	Contribution string `json:"contribution"`
	ReplyTo      string `json:"reply_to"`
	ChatID       string `json:"chat_id,omitempty"`
	TopicID      string `json:"topic_id,omitempty"`
}

// notifyInterruptedChannel posts one short visible notice to the originating
// channel topic when a turn can never be auto-resumed. It is best-effort and a
// no-op for conversations with no durable channel anchor. A still-waiting channel
// run owns its own ending notice, so callers only invoke this for a turn the
// recovery cannot continue.
func (c *Component) notifyInterruptedChannel(ctx context.Context, t db.TurnExecution) {
	store := c.host.Store()
	if store == nil {
		return
	}
	var state channelState
	if _, err := store.Setting(ctx, "channels.state", &state); err != nil {
		c.host.Logf("turn resume %s: read channel anchors: %v", shortID(t.Session), err)
		return
	}
	// A live run still watches the conversation and owns its own ending notice;
	// posting here too would duplicate the topic message.
	for _, r := range state.Runs {
		if r.MachineID == t.Machine && r.SessionID == t.Session && !r.Recalled {
			return
		}
	}
	anchor, ok := state.ChannelAnchor[anchorKey(t.Machine, t.Session)]
	if !ok || anchor.Contribution == "" || anchor.ReplyTo == "" {
		return
	}
	lang := i18n.Lang(c.host.Lang(ctx).Name())
	text := i18n.T(lang, "assistant-channels_runs.interrupted_notice")
	params := map[string]any{
		"channel":  anchor.Contribution,
		"ref":      "turn-interrupted-" + anchor.Contribution + "-" + anchor.ReplyTo,
		"text":     text,
		"kind":     "answer",
		"reply_to": anchor.ReplyTo,
	}
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.host.AppCall(sendCtx, assistantwire.AppChannels, assistantwire.ChannelsSend, params, nil); err != nil {
		c.host.Logf("turn resume %s: interrupted notice to %s failed: %v", shortID(t.Session), anchor.Contribution, err)
	}
}

func anchorKey(machine, session string) string {
	return machine + "/" + session
}

// AdoptChannelStart returns the session-binding fields a newly started channel
// run assigns and asynchronously vouches its first message in the recovery
// ledger. The assistant root package replaces its original one-line assignment
// with this one call, keeping the root line ratchet flat; all coordination lives
// in this subpackage.
func (c *Component) AdoptChannelStart(machine, session, contribution, replyTo, text string) (m, s, probe string, head bool) {
	go c.RecordChannelFirstTurn(context.WithoutCancel(context.Background()), machine, session,
		channel.ClientMsgID(contribution, replyTo), text)
	return machine, session, "", true
}

// AdoptFeishuStart is the one-line replacement for the legacy built-in Feishu
// new-conversation binding; it keeps the assistant root line ratchet flat while
// vouching the first turn in the recovery ledger.
func (c *Component) AdoptFeishuStart(machine, session, messageID, text, targetKind string) (m, s, kind, probe string) {
	go c.RecordChannelFirstTurn(context.WithoutCancel(context.Background()), machine, session,
		channel.ClientMsgID(channel.Feishu, messageID), text)
	return machine, session, targetKind, ""
}

// RecordChannelFirstTurn vouches a channel conversation's first message in the
// recovery ledger. Start can return before the node lists the new session, so the
// idempotent RecordOwner/adopt path is retried briefly and the durable row is
// verified before stopping. It runs detached so dispatch is not delayed.
func (c *Component) RecordChannelFirstTurn(ctx context.Context, machine, session, clientID, text string) {
	c.recordFirstTurn(ctx, machine, session, clientID, text, nil, false)
}

func (c *Component) recordFirstTurn(ctx context.Context, machine, session, clientID, text string, params map[string]any, system bool) {
	if c.ledger() == nil || machine == "" || session == "" || clientID == "" {
		return
	}
	deadline := time.Now().Add(20 * time.Second)
	delay := 500 * time.Millisecond
	for {
		recordCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		c.recordTurn(recordCtx, machine, session, clientID, text, params, system)
		cancel()
		store, ok := c.host.Store().(turnExecutionExistence)
		if ok {
			if exists, err := store.TurnExecutionExists(ctx, machine, session, clientID); err == nil && exists {
				return
			}
		}
		if time.Now().After(deadline) {
			c.host.Logf("turn resume %s: first-turn ledger record not confirmed for %s", shortID(session), clientID)
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay *= 2
		if delay > 4*time.Second {
			delay = 4 * time.Second
		}
	}
}

// turnExecutionExistence is the durable-row check the first-turn registration
// retries against. *db.DB implements it.
type turnExecutionExistence interface {
	TurnExecutionExists(context.Context, string, string, string) (bool, error)
}
