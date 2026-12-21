package assistant

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwait"
	"github.com/nwverse/persona/server/internal/proto"
)

const supervisorFollowUpAfter = 15 * time.Minute

// supervisorFollowUpSignals uses the persisted assignment ledger, independently of report delivery and the judge.
// A fresh assignment does not settle the owner's outstanding verification, but its stopped worker still needs supervision.
func supervisorFollowUpSignals(t Todo, agents []proto.Session, now time.Time) []superviseSignal {
	v := t.Supervision
	if v == nil || t.DoneAt != nil {
		return nil
	}
	if p := v.parking(); p != nil && p.AgentWait != nil {
		return nil // the Agent explicitly yielded until its condition or timeout; this is not an unexplained idle stop
	}
	var signals []superviseSignal
	for _, c := range currentTaskAgents(agents, supersededAgents(t, agents)) {
		if c.Status != proto.StatusIdle && c.Status != proto.StatusDone && c.Status != proto.StatusBlocked && c.Status != proto.StatusInterrupted {
			continue
		}
		// A live owner card is the wait itself; the needs-you branch owns it, so do not re-nag.
		if ownerwait.LiveCardAwaits(c) {
			continue
		}
		assigned := taskRepositoryAgentLinkedAt(t, c.MachineID, c.SessionID)
		if w := v.ownerSessionWork(c.MachineID, c.SessionID); w != nil && w.AssignedAt.After(assigned) {
			assigned = w.AssignedAt
		}
		if assigned.IsZero() {
			continue
		}
		// Any supervisor review after this assignment already owns the outcome.
		reviewed := false
		for _, r := range v.Reviews {
			if !r.At.Before(assigned) {
				reviewed = true
				break
			}
		}
		if reviewed {
			continue
		}
		text := strings.ToLower(c.LastText)
		// An explicit request for a decision need not literally say "wait" or set a native question flag.
		decisionRequest := containsAny(text, []string{"请主管", "请主对话", "请上司", "please decide", "please approve", "please confirm"}) && containsAny(text, []string{"决定", "确认", "拍板", "批准", "decide", "approve", "confirm"})                                                                                                                                                                                                                                                                                                            // i18n-ignore: literal worker output, not UI copy.
		waiting := c.AwaitsReply || (reportedWaitIntent(text) || decisionRequest) && (strings.Contains(text, "supervisor") || strings.Contains(text, "主管") || strings.Contains(text, "主对话") || strings.Contains(text, "上司") || strings.Contains(text, "your decision") || strings.Contains(text, "your reply") || strings.Contains(text, "your approval")) || strings.Contains(text, "等主管") || strings.Contains(text, "等你回复") || strings.Contains(text, "等您回复") || strings.Contains(text, "等你确认") || strings.Contains(text, "等你拍板") // i18n-ignore: literal worker output, not UI copy.
		// The #22485 backstop: user_check/pending_review still lets a later quiet fresh assignment wake the supervisor
		// without a decision phrase; ownerwait applies the sole exception (a live owner card) and the age/review
		// guards below keep it bounded.
		if !waiting && !ownerwait.FreshCheckFollowUpReminds(v.state(t), c) {
			continue
		}
		since := assigned
		if c.UpdatedAt.After(since) {
			since = c.UpdatedAt
		}
		if now.Sub(since) < supervisorFollowUpAfter {
			continue
		}
		signals = append(signals, superviseSignal{Todo: t.ID, Machine: c.MachineID, Session: c.SessionID, Kind: sigIdle,
			Key:    "supervisor-follow-up:" + c.SessionID + "@" + assigned.UTC().Format(time.RFC3339Nano),
			Detail: c.LastText, At: since.Add(supervisorFollowUpAfter)})
	}
	return signals
}

// supervisorFollowUp is a decision backstop, not routine noise or a turn judgment.
func (g superviseSignal) supervisorFollowUp() bool {
	return g.Kind == sigIdle && strings.HasPrefix(g.Key, "supervisor-follow-up:")
}
