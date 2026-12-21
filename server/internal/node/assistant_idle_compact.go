package node

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node/compactbeforeinput"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

const idleCompactionDeliveryWait = compactbeforeinput.DeliveryWait

type idleCompactionInputKey struct{}

type idleCompactionInput struct {
	At     time.Time
	Policy *assistantwire.IdleCompaction
	Source *proto.MessageSource
}

type idleCompactionState struct {
	Policy           assistantwire.IdleCompaction `json:"policy"`
	Since            time.Time                    `json:"since"`
	Tokens           int                          `json:"tokens"`
	Attempted        bool                         `json:"attempted"`
	AttemptStartedAt time.Time                    `json:"attempt_started_at,omitzero"`
	Retried          bool                         `json:"retried,omitempty"`
}

func (a *idleCompactionState) resetAttempt() {
	a.Attempted, a.AttemptStartedAt, a.Retried = false, time.Time{}, false
}

func (a *idleCompactionState) recordAttempt(at time.Time) {
	a.Retried = a.Attempted
	a.Attempted, a.AttemptStartedAt = true, at
}

// idleCompactionManaged reports whether the manager attests the session as one held to the idle /
// unattended-delivery compaction policy: the main conversation or a direction lead (is_leader).
// The role is manager-authoritative and persisted; a request that merely carries an
// idle_compaction policy never opens the gate for an Inbox or ordinary side conversation.
func (st *sessionState) idleCompactionManaged() bool {
	return st.IsMain || st.IsLeader
}

// Record user activity on receipt, before typing/lifecycle locks that may be held
// by a background send waiting for compaction. A later replay cannot move it back.
func (n *Node) noteIdleCompactionInput(id string, input idleCompactionInput) {
	n.state.update(id, func(st *sessionState) bool {
		// The role is manager-authoritative and persisted (IsMain/IsLeader); a policy carried on
		// a request never opens the gate for an Inbox or ordinary side conversation. Main is
		// admitted even without a policy (legacy managers keep its record).
		if !st.IsMain && !st.IsLeader {
			return false
		}
		a := idleCompactionState{Since: input.At}
		if st.IdleCompaction != nil {
			a = *st.IdleCompaction
		}
		if input.Policy != nil && a.Policy != *input.Policy && !input.At.Before(a.Since) {
			a.Policy, a.Since = *input.Policy, input.At
			a.resetAttempt()
		}
		if input.Source == nil && input.At.After(a.Since) {
			a.Since = input.At
			a.resetAttempt()
		}
		if st.IdleCompaction != nil && a == *st.IdleCompaction {
			return false
		}
		st.IdleCompaction = &a
		return true
	})
}

// Tokens are the last real main-model request (input + both cache components),
// never result.usage/modelUsage's cumulative totals. A reduction restarts the
// idle interval; dropping below the threshold also rearms the attempt latch.
func (n *Node) recordIdleCompactionContext(id string, tokens int) {
	if tokens < 0 || !transcript.PlausibleContext(tokens, 0) {
		return
	}
	n.state.update(id, func(st *sessionState) bool {
		if !st.idleCompactionManaged() || st.IdleCompaction == nil || st.IdleCompaction.Tokens == tokens {
			return false
		}
		a := *st.IdleCompaction
		if tokens < a.Tokens {
			a.Since = time.Now()
			if tokens < a.Policy.ContextTokens {
				a.resetAttempt()
			}
		}
		a.Tokens = tokens
		st.IdleCompaction = &a
		return true
	})
}

// Called with typing and assistantLife held, after resuming a stopped process
// but before computing the snapshot delta or writing the unattended message.
func (n *Node) idleCompactBeforeInput(ctx context.Context, p *assistantProc) error {
	if _, a2a := ctx.Value(a2aIdleKey{}).(bool); a2a {
		p.mu.Lock()
		busy := p.busy || p.compacting
		p.mu.Unlock()
		if busy {
			return a2aBusy()
		}
		// An A2A delivery has a short deadline and cannot start compaction.
		return nil
	}
	input, ok := ctx.Value(idleCompactionInputKey{}).(idleCompactionInput)
	if !ok {
		return nil
	}
	n.noteIdleCompactionInput(p.id, input) // a newly started main chat now has a record
	return compactbeforeinput.RunIdle(ctx, &compactGate{n: n, p: p}, p.id,
		compactbeforeinput.NewIdleInput(input.Policy, input.Source))
}

// claimIdleCompactionAttempt atomically applies the idle attempt latch and reports whether this delivery owns the compaction start.
func (n *Node) claimIdleCompactionAttempt(id string, c *assistantwire.IdleCompaction, now time.Time) bool {
	start := false
	n.state.update(id, func(st *sessionState) bool {
		if !st.idleCompactionManaged() || st.IdleCompaction == nil {
			return false
		}
		a := *st.IdleCompaction
		if a.Since.IsZero() || now.Sub(a.Since) < time.Duration(c.IdleMinutes)*time.Minute || a.Tokens < c.ContextTokens {
			return false
		}
		if a.Attempted && !compactbeforeinput.RetryEligible(a.Retried, a.AttemptStartedAt, st.Compaction, now) {
			return false
		}
		a.recordAttempt(now)
		start = true
		st.IdleCompaction = &a
		return true
	})
	return start
}
