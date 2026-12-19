package schedule

import (
	"context"
	"encoding/json"
	"strings"
)

// internal_autonomy.go is the confirmation the owner does not have to give twice: with manager.json's
// assistant.internal_fleet_autonomy on, a pure internal periodic task — a check or a patrol the owner asked for in
// this very conversation, with nothing that leaves it — runs without a second card. Everything a task could do
// besides check is still asked: an outbound push, the inbox, a channel thread, a wake-on, a dashboard, a to-do, a
// run_if command, a second computer, another space, or a paid API launcher all keep the card. So does a call made
// while the conversation is unattended (a scheduled round, a hand-over, the inbox twin, a page routine, a guest, an
// external watch's wake), and a model-inferred task the owner never asked for.
//
// The file lives in the schedule package and reads the hello's assistant placement, so nothing about it widens the
// component's Host (internal/archguard/assistant_host_width_test.go) or is exported (the domain rules' record count).

// internalAutonomyOn reports whether manager.json's assistant.internal_fleet_autonomy is on for this manager. It
// reads the hello the manager keeps, where ownconfig.go put the file's value over the hub's: the hub can never turn
// it on, and a manager.json without the key keeps it off.
func (c *Component) internalAutonomyOn(ctx context.Context) bool {
	return c.host.Hello(ctx).Assistant.InternalFleetAutonomy
}

// purelyInternalSchedule says whether t does nothing but check inside the assistant's own conversations: no push the
// owner did not ask for, no inbox row, no channel thread, no wake-on, no dashboard, no to-do, no workout, no second
// computer or space, no run_if command, no facts or report of its own, and nothing that spends on a paid API. A task
// answering a person outside the assistant, or reaching a machine other than the one its conversation runs on, is not
// internal however quiet it is.
func (c *Component) purelyInternalSchedule(ctx context.Context, t Task) bool {
	if t.Space != "" || t.PageID != "" || t.TodoID != "" || t.WorkoutID != "" {
		return false
	}
	if t.Delivery != nil || t.WakeOn != nil || t.RunIf != nil {
		return false
	}
	if t.Inbox != InboxOff || t.Facts || t.Report {
		return false
	}
	if !t.PushesOnlyAsked() { // "" pushes every run; only asked pushes reach the owner on request
		return false
	}
	if t.PromptSelections {
		return false
	}
	if t.ExecutionMachineID != "" && t.MachineID != "" && t.ExecutionMachineID != t.MachineID {
		return false // a second computer is not this conversation's own ground
	}
	if !c.launcherFreeOrLocal(ctx, t.Launcher) {
		return false // a paid API turn is a cost the owner approves, not a check
	}
	return true
}

// launcherFreeOrLocal says whether a task on launcher name spends nothing: no launcher at all (the conversation's
// own), or one the models keep that is not an API provider. A list the models cannot read, or models not connected,
// answers false, so an unknown launcher keeps its card rather than skipping it on a guess.
func (c *Component) launcherFreeOrLocal(ctx context.Context, name string) bool {
	if strings.TrimSpace(name) == "" {
		return true
	}
	m := c.host.Models()
	if m == nil {
		return false
	}
	list, known := m.StoredLaunchersKnown(ctx)
	if !known {
		return false
	}
	for _, l := range list {
		if l.Name == name {
			return l.Kind != "api"
		}
	}
	return true // a launcher the models do not keep is this machine's own (a CLI), not a paid API provider
}

// internalScheduleMaySkipCard is the whole decision for a cardless pure internal recurring change: the switch is on,
// the conversation is the owner's own (not unattended), the caller is not a model guess (user_requested), and the
// candidate — and, for an edit, the previous task — is purely internal.
func (c *Component) internalScheduleMaySkipCard(ctx context.Context, req recurringConsentRequest) bool {
	if !req.UserRequested || !c.internalAutonomyOn(ctx) {
		return false
	}
	if !c.purelyInternalSchedule(ctx, req.Candidate) {
		return false
	}
	if req.Previous != nil && !c.purelyInternalSchedule(ctx, *req.Previous) {
		return false // an edit may not quietly turn a carded task into a cardless one
	}
	if req.NewRunIf != nil && strings.TrimSpace(req.NewRunIf.Command) != "" {
		return false // a pre-run command is an effect of its own, whatever the task does
	}
	if c.IsUnattended(ctx, req.MachineID, req.SessionID) {
		return false
	}
	return true
}

// internalScheduleAudit is the record a cardless pure internal change leaves in the manager's log: what changed, from
// what to what, and the switch that let it go. The full before/after of the task definition is what the owner's
// history shows for every other change, so it is kept here as it is (it names no secret).
func (c *Component) internalScheduleAudit(req recurringConsentRequest) {
	before := json.RawMessage("null")
	if req.Previous != nil {
		before = canonicalTaskDefinition(*req.Previous)
	}
	after := canonicalTaskDefinition(req.Candidate)
	c.logf("schedule: %s %s %s on %s/%s let through by manager.json assistant.internal_fleet_autonomy (before %s, after %s)",
		req.ToolName, req.Action, req.Candidate.ID, req.MachineID, req.SessionID, clipJSON(before, 512), clipJSON(after, 512))
}

// clipJSON is raw as a string of at most n bytes (the audit line need not carry a whole task definition).
func clipJSON(raw json.RawMessage, n int) string {
	s := string(raw)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
