package assistant

import (
	"context"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistant/idleness"
)

// Idle says whether the manager can stop now without cutting its own work off, and what holds it when not:
// manager.RunBuiltin asks before the built-in manager's service starts again on a new binary. Its outbox holds
// nothing back: what it keeps for the hub waits in its database and goes once it runs again.
type Idle func(ctx context.Context) idleness.Report

// extServing is what idle needs of the extensions (extmgr.Manager): what they serve now.
type extServing = idleness.ExtensionActivity

// managerIdle is a running manager's Idle: no request being answered (the hub's: an app's call, an extension's; the
// computers': an agent's tool call, a write the gate forwarded), no hub event waiting to be handled, no request, stream
// or session of the extensions' going (a voice call; host.busy), and its service idle. A computer's card or question
// waits on a person and is taken up again after a restart: it holds nothing back. Every blocker is reported.
func managerIdle(ctx context.Context, b *BusHub, s *Service, ext extServing) idleness.Report {
	// Each counter is read once: the count and the sentence built from it must agree.
	var r idleness.Report
	answering := b.answering.Load()
	r.Add(idleness.HubRequest, int(answering),
		fmt.Sprintf("answering %d request(s) of the hub's (an app's call, an extension's)", answering))
	nodeAnswering := s.nodeAnswering.Load()
	r.Add(idleness.NodeRequest, int(nodeAnswering),
		fmt.Sprintf("answering %d request(s) of the computers' (an agent's tool call)", nodeAnswering))
	pending := b.pending.Load()
	r.Add(idleness.HubEventBacklog, int(pending),
		fmt.Sprintf("%d event(s) of the hub's not handled yet", pending))
	if ext != nil {
		r.Merge(idleness.Extensions(ext))
	}
	return r.Merge(s.idle(ctx))
}

// waitsOnPerson: a computer's request that waits on a person (a hook's card, an elicitation), however long: it is
// taken up again after a restart, so idle does not wait for it.
func waitsOnPerson(method string) bool {
	return method == "interaction.create" || method == "computer.elicit"
}

// idle: none of its own conversations on a turn (when their machine does not answer it cannot tell, so not idle),
// no turn of an agent's being looked at (agents_work.go), no scheduled task's message and no channel's answer going
// out, and no task agent being started (including its failure bookkeeping).
func (s *Service) idle(ctx context.Context) idleness.Report {
	var r idleness.Report
	starting := s.taskStarting.Load()
	r.Add(idleness.TaskStarting, int(starting), "a task's agent is starting")
	sending := s.schedule().SendingCount()
	r.Add(idleness.ScheduleSending, sending, "a scheduled task's message is going out")
	s.chans.mu.Lock()
	answering := len(s.chans.answering)
	s.chans.mu.Unlock()
	r.Add(idleness.ChannelAnswer, answering, "a channel's answer is going out")
	s.work.mu.Lock()
	triaging := len(s.work.triaging)
	s.work.mu.Unlock()
	r.Add(idleness.WorkTriage, triaging, "an agent's finished turn is being looked at")
	machine := s.settings(ctx).MachineID
	if machine == "" {
		return r // no machine: none of its conversations can run
	}
	all, err := s.sessions(ctx, machine)
	if err != nil {
		r.Add(idleness.MachineUnreachable, 1, "its conversations' machine does not answer: "+err.Error())
		return r
	}
	return r.Merge(idleness.Conversations(all))
}
