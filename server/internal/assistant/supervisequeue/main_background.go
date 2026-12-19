package supervisequeue

import (
	"encoding/json"
	"slices"
)

// Which messages into the main conversation may wait for the owner instead of starting a round there. With
// assistant.main_background_holds_turn on (off by default) a background message into the main conversation waits
// beside the chat (relayState.Later, as a conversation_send with wake: false is kept) and goes in with the owner's own
// next message there. Nothing is lost: the message is delivered, only not on a turn of its own.
//
// The policy is a pure function of what the message says of itself — no store, no clock — so the caller decides before
// it sends anything. Everything a hold would cost the owner is sent at once:
//
//   - a message that waits on a decision (relayMsg.Urgent: needs_you, an ask, an escalated or failed start, a stuck
//     task), an urgent conversation_send relay (relaypriority.IsUrgent(msg.Priority, false)), a quiet task's needs /
//     interrupted / failed notice, and a spawned conversation's failed notice: the supervisor has to act on it whether
//     the owner is there or not;
//   - a message carrying the owner's own words (relayMsg.Quote, Handover) or answering them (Answers, Interject);
//   - the owner's own answer to a card (relayMsg.Owner);
//   - a card relay (relayMsg.Card, routed or standalone): an agent is blocked on that card, and its rung's ladder
//     reminders race the hold, so a card keeps today's delivery;
//   - a delivery-tracked supervision digest (relayMsg.TodoDeliveryID != "", or structured signals with todo_deliveries
//     or task_result_id, exempted in holdMainBackground via HasDeliveryTrackedSignal): it stays on the durable
//     queue/transcript path so outbox replay fencing and deferred task-result delivery outcomes are recorded accurately;
//   - and any tool not named here, so a message kind added later reaches the owner as it does today.
var heldBackgroundTools = []string{
	"supervise",         // a supervision digest with no decision in it (#5732: main supervises its own tasks)
	"task_notice",       // a quiet task's done / needs / interrupted / failed notice (quiet.go)
	"spawn_notice",      // a conversation this main chat opened reporting back (spawned.go)
	"task_end",          // the record that a task planned here was accepted or cancelled (spawned.go)
	"pr_followup",       // a taken-over delivery PR's later news (pr_followup.go)
	"conversation_send", // another conversation's message (conversations.go)
	"conversation_new",  // the same, opening the conversation instead
}

// HoldsMainTurn reports whether a message into the main conversation is background work that may wait for the owner:
// tool, state and card are relayMsg.Tool, .State and .Card, and the flags are relayMsg's Urgent, whether it carries the
// owner's own words (Quote, Handover), whether it answers them (Answers) or is a decision reply to them (Interject),
// and whether it is the owner's own answer (Owner).
func HoldsMainTurn(tool, state, card string, urgent, ownerWords, answers, interject, owner bool) bool {
	if urgent || ownerWords || answers || interject || owner || card != "" {
		return false
	}
	// A quiet task's needs / interrupted / failed notice, or a spawned conversation's failed notice, waits on the
	// supervisor's action and must reach the owner as it does today.
	if (tool == "task_notice" || tool == "spawn_notice") && (state == "needs" || state == "interrupted" || state == "failed") {
		return false
	}
	return slices.Contains(heldBackgroundTools, tool)
}

type deliveryTrackedSignal struct {
	TaskResultID string            `json:"task_result_id,omitempty"`
	Deliveries   []json.RawMessage `json:"todo_deliveries,omitempty"`
}

// HasDeliveryTrackedSignal reports whether an encoded supervision digest carries any signal owned by a durable
// delivery state machine (to-do outbox deliveries or a deferred task-result report) that must stay on the durable
// queue/transcript path so receipts and outcomes are recorded accurately. Malformed non-empty payloads fail closed.
func HasDeliveryTrackedSignal(signalsJSON string) bool {
	if signalsJSON == "" {
		return false
	}
	var list []deliveryTrackedSignal
	if json.Unmarshal([]byte(signalsJSON), &list) != nil {
		return true
	}
	return slices.ContainsFunc(list, func(g deliveryTrackedSignal) bool {
		return g.TaskResultID != "" || len(g.Deliveries) > 0
	})
}
