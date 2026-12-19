package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/turnread"
	"github.com/nwverse/persona/server/internal/proto"
)

// ---- plans and permissions answered in the terminal ----

// A plan or a tool's permission answered in the terminal can outlive its PermissionRequest hook: Claude Code does not
// end the hook when its own dialog is answered, so the card stayed on the phone until the hook's timeout (#3563).
// Reconcile the pending card with the completed tool call, not the agent's status or words: working is not proof
// that anyone approved anything.
func (s *Service) syncPlanInteractions(machine string) {
	now := time.Now()
	s.fleet.mu.Lock()
	var check []*pending
	for _, p := range s.fleet.interactions {
		if p.ix.MachineID != machine || !terminalReconciled(p) || p.checking || now.Sub(p.checkedAt) < 2*time.Second {
			continue
		}
		p.checking, p.checkedAt = true, now
		check = append(check, p)
	}
	s.fleet.mu.Unlock()
	for _, p := range check {
		go s.checkPlanInteraction(machine, p)
	}
}

// terminalReconciled: p is a hook's card whose tool call's end the transcript shows: a plan, or a Claude Code hook's
// permission. Prepared approvals (detached command gates and clarifying cards) belong to their own coordinator: their
// hooks return non-final WaitingText / ClarifyingText results into the transcript while the card stays pending for
// approvalWaitingWindow (#12918). A permission without an id needs its exact tool input to identify a unique call;
// Codex's and a runtime's cards end through their own sources. Callers hold s.fleet.mu.
func terminalReconciled(p *pending) bool {
	if p.local != nil || p.prepared != nil || p.claimed {
		return false
	}
	switch p.ix.Kind {
	case proto.IxPlan:
		return p.ix.ToolName == "ExitPlanMode"
	case proto.IxPermission:
		return (p.ix.ToolUseID != "" || len(p.ix.ToolInput) > 0) && p.ix.Agent == "" && p.ix.Resumable
	}
	return false
}

func (s *Service) checkPlanInteraction(machine string, p *pending) {
	defer func() {
		s.fleet.mu.Lock()
		p.checking = false
		s.fleet.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var items []proto.Item
	before := 0
	// No transcript-wide scan: most plans are in the latest two turns. A few older pages cover a user continuing
	// after answering in the terminal; pages have the node's item and parse budgets too.
	for page := 0; page < 3; page++ {
		var res struct {
			Items   []proto.Item `json:"items"`
			HasMore bool         `json:"has_more"`
		}
		if err := s.nodeCall(ctx, machine, "session.items", map[string]any{"session_id": p.ix.SessionID, "turns": 2,
			"before_seq": before, "lazy_images": true}, &res); err != nil || len(res.Items) == 0 {
			return
		}
		items = append(items, res.Items...)
		if turnread.PlanCallFinished(p.ix, items) {
			s.finishExternalPlan(p)
			return
		}
		next := res.Items[0].Seq
		if !res.HasMore || next <= 0 || (before > 0 && next >= before) {
			return
		}
		before = next
	}
}

func (s *Service) finishExternalPlan(p *pending) {
	s.fleet.mu.Lock()
	if s.fleet.interactions[p.ix.ID] != p || p.prepared != nil || p.claimed {
		s.fleet.mu.Unlock()
		return // the phone answered, a newer card replaced this one, or a prepared coordinator owns it
	}
	delete(s.fleet.interactions, p.ix.ID)
	if p.orphaned != nil {
		p.orphaned.Stop()
	}
	p.stopReminderLocked()
	s.fleet.mu.Unlock()
	s.recordEnd(p.ix.ID, "dismissed", &proto.Resolution{Dismiss: true, AnsweredBy: proto.AnsweredByTerminal})
	select {
	case p.done <- proto.Resolution{Dismiss: true}:
	default:
	}
	s.finished(p)
}
