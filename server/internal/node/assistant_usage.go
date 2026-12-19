package node

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/node/assistantrecovery"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The impossible-usage repair's pure scanning and in-place rewriting core lives in
// internal/node/assistantrecovery/usage.go (Wave 5 W5-2, #33387). This file keeps the node shell: the retry cadence,
// the resend hook and the turn-end orchestration that lets the process go and sends a refused turn again once.

// usageRetryEvery: a conversation's message is sent again after a repair at most this often (a gateway that keeps
// reporting nonsense, or a conversation that really is too long, does not loop).
const usageRetryEvery = 10 * time.Minute

// usageResend replaces sendAssistantUsageRetry for sending the message again (tests); nil: sendAssistantUsageRetry.
var usageResend func(ctx context.Context, n *Node, id, cwd, launcher, text string, execution modelExecution) error

func sendAssistantUsageRetry(ctx context.Context, n *Node, id, cwd, launcher, text string, execution modelExecution) error {
	execution.OriginDecisionRequired = true
	_, err := n.assistantSend(ctx, id, cwd, launcher, text, nil, "", "", execution)
	return err
}

// promptTooLong keeps the root call site on the shared pure classifier; the rule lives in assistantrecovery.
var promptTooLong = assistantrecovery.PromptTooLong

// checkTurnUsage runs after a claude turn ended (readAssistant's result): it repairs an impossible usage in the
// transcript, lets the process go (it holds the number) unless background tasks run in it, and sends a message that
// was refused because of it again (tooLong), once per usageRetryEvery.
func (n *Node) checkTurnUsage(p *assistantProc, tooLong bool) {
	path := n.transcriptPath(p.id)
	if path == "" {
		return
	}
	p.mu.Lock()
	from := p.usageChecked
	p.mu.Unlock()
	r, err := assistantrecovery.RepairUsage(path, from)
	p.mu.Lock()
	p.usageChecked = r.End()
	p.mu.Unlock()
	if err != nil {
		n.logger.Printf("assistant %s: repair the transcript's usage: %v", p.id[:8], err)
		return
	}
	if r.Lines() == 0 {
		return
	}
	n.logger.Printf("assistant %s: %d replies reported an impossible usage (up to %d tokens), set to 0 (copy: %s)", p.id[:8], r.Lines(), r.Largest(), r.Backup())
	p.mu.Lock()
	busy := p.busy
	launcher, cwd, execution := p.launcher, p.cwd, p.model
	p.mu.Unlock()
	if !tooLong {
		unlock, ok := n.assistantExec().Life().TryTake(p.id)
		if !ok {
			return
		}
		if !n.stopIdleAssistant(p.id, p) {
			// A message sent meanwhile is being answered, or background tasks/subagents would go with it: it stays, and
			// the file is repaired for its next start.
			unlock()
			return
		}
		n.forgetCacheWarm(p.id)
		n.cancelAssistantRecovery(p.id)
		unlock()
		select {
		case <-p.exited:
		case <-time.After(10 * time.Second):
		}
		return
	}
	if busy {
		// A message sent meanwhile is being answered: it stays, and the file is repaired for its next start.
		return
	}
	n.mu.Lock()
	mine := n.processes.Session(p.id) == p
	retry := mine && time.Since(n.usageRetried[p.id]) > usageRetryEvery
	if retry {
		if n.usageRetried == nil {
			n.usageRetried = map[string]time.Time{}
		}
		n.usageRetried[p.id] = time.Now()
	}
	n.mu.Unlock()
	if !mine {
		return // a newer process took over: it read the file after this turn
	}
	n.stopAssistant(p.id)
	select {
	case <-p.exited:
	case <-time.After(10 * time.Second):
	}
	if !retry {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	send := usageResend
	if send == nil {
		send = sendAssistantUsageRetry
	}
	if err := send(ctx, n, p.id, cwd, launcher, prompts.RenderUsageRetry(), execution); err != nil {
		n.logger.Printf("assistant %s: send the refused message again: %v", p.id[:8], err)
		return
	}
	n.logger.Printf("assistant %s: refused as too long because of it, sent again", p.id[:8])
}
