// Package compactbeforeinput owns the managed-assistant pre-input compaction gate. When a send asks for
// compact_if_full and the conversation is demonstrably nearly full, it starts the runtime's own compaction and waits
// for that generation to settle before the caller writes the user's text. It also holds the unattended idle
// compaction decision and its bounded wait. Antigravity pre-input, idle and manager-triggered
// compactions share the same account cooldown and recovery probe.
//
// The package is deliberately free of node internals: the root node adapts *Node and *assistantProc to Gate, so the
// decision, waiting and retry classification can be tested with fakes and moved without touching the runtime.
//
//persona:layer application
package compactbeforeinput

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// PollInterval paces completion waits. It is short enough that a settled compaction releases the message promptly
	// and long enough not to spin on the process and state locks.
	PollInterval = 25 * time.Millisecond
	// DeliveryWait bounds the unattended idle-compaction wait; it must fit the manager's relay budget.
	DeliveryWait = 30 * time.Second
	// RetryDelay is how long after a transient failure a retryable generation stays eligible.
	RetryDelay = 5 * time.Minute
)

// transientFailureMarkers are provider/runtime errors worth one later retry. The match is case-insensitive against
// the recorded compaction error.
var transientFailureMarkers = []string{
	"summarization produced empty response", "502", "503", "504", "529", "upstream", "timeout", "deadline exceeded",
	"overloaded", "connection reset", "eof", "bad gateway",
}

type explicitKey struct{}

// WithExplicit carries sendOpts.CompactIfFull from the assistant.send/session.send entry point down to the
// pre-input hook without changing assistantSend's signature. The terminal session.send route handles the same flag
// in sendCompacting; only the managed-assistant route used to drop it (#32367).
func WithExplicit(ctx context.Context, on bool) context.Context {
	return context.WithValue(ctx, explicitKey{}, on)
}

func explicitEnabled(ctx context.Context) bool {
	on, _ := ctx.Value(explicitKey{}).(bool)
	return on
}

// View is the process facts the gate decides from. Every field is unexported: the root adapter builds a View under
// the process locks and only this package reads it.
type View struct {
	agent         string
	busy          bool
	compacting    bool
	manual        bool
	release       bool
	writeBlocked  bool
	turnID        string
	askCount      int
	contextTokens int
	window        int
}

// NewView starts a View for one managed runtime agent.
func NewView(agent string) View { return View{agent: agent} }

// WithProcess records the raw process flags read under p.mu.
func (v View) WithProcess(busy, compacting, manual, release, writeBlocked bool) View {
	v.busy = busy
	v.compacting = compacting
	v.manual = manual
	v.release = release
	v.writeBlocked = writeBlocked
	return v
}

// WithTurn records the foreground turn state read under p.cx.mu.
func (v View) WithTurn(turnID string, askCount int) View {
	v.turnID = turnID
	v.askCount = askCount
	return v
}

// WithContext records the process's own last-request token count and launcher-declared window.
func (v View) WithContext(tokens, window int) View {
	v.contextTokens = tokens
	v.window = window
	return v
}

// hasCompaction reports any compaction that is already running, including a manual or release compaction.
func (v View) hasCompaction() bool { return v.compacting || v.manual || v.release }

// turnBusy reports an active turn: a busy flag, buffered writes held under a lock, a running turn or pending
// questions.
func (v View) turnBusy() bool {
	return v.busy || v.writeBlocked || v.turnID != "" || v.askCount > 0
}

// Request is one explicit compact_if_full send.
type Request struct {
	id     string
	text   string
	images []proto.Image
}

// NewRequest builds an explicit send request.
func NewRequest(id, text string, images []proto.Image) Request {
	return Request{id: id, text: text, images: images}
}

// IdleInput is the parsed unattended-delivery policy carried on the context.
type IdleInput struct {
	policy *assistantwire.IdleCompaction
	source *proto.MessageSource
}

// NewIdleInput builds the idle policy input for one delivery.
func NewIdleInput(policy *assistantwire.IdleCompaction, source *proto.MessageSource) IdleInput {
	return IdleInput{policy: policy, source: source}
}

// Gate is the node capability port the gate runs against. The root node implements it with *Node and
// *assistantProc; tests implement it with fakes.
type Gate interface {
	// View snapshots the process facts under the process locks.
	View() View
	// Compacting reports only the raw process compaction flag for the completion poll.
	Compacting() bool
	// Exited closes when the assistant process exits.
	Exited() <-chan struct{}
	Logf(format string, args ...any)
	ShortID(id string) string
	// ContextUse resolves transcript-authoritative tokens and window (zero when unknown).
	ContextUse(id string) (tokens, window int)
	// StartCompaction runs the runtime compaction primitive; origin is "auto" for the idle path and "" otherwise.
	StartCompaction(ctx context.Context, startedAt time.Time, origin string) error
	// CompactionOf returns the persisted compaction generation for a session.
	CompactionOf(id string) *proto.Compaction
	// Refusal builds a delivered:"none" coded refusal the scheduler may retry.
	Refusal(code, message string, data map[string]any) error
	// CompactionTimeout is the outer bound for an explicit wait.
	CompactionTimeout() time.Duration
	// IdleWait is the test-shortened idle delivery wait (zero uses DeliveryWait).
	IdleWait() time.Duration
	RecordIdleContext(id string, tokens int)
	// ClaimIdleAttempt atomically applies the idle attempt latch and reports whether this call owns the start.
	ClaimIdleAttempt(id string, policy *assistantwire.IdleCompaction, now time.Time) bool
}

// RetryEligible reports whether a failed compaction generation is a transient failure worth one later retry. It is a
// pure classification so the persistence state and the gate share one rule.
func RetryEligible(retried bool, attemptStartedAt time.Time, run *proto.Compaction, now time.Time) bool {
	if retried || attemptStartedAt.IsZero() || run == nil || run.State != proto.CompactionFailed ||
		!run.StartedAt.Equal(attemptStartedAt) || run.FinishedAt == nil || now.Sub(*run.FinishedAt) < RetryDelay {
		return false
	}
	failure := strings.ToLower(run.Error)
	for _, marker := range transientFailureMarkers {
		if strings.Contains(failure, marker) {
			return true
		}
	}
	return false
}

// RunExplicit honors compact_if_full on the managed-assistant send route. When the conversation is demonstrably
// nearly full and idle it starts the runtime's own compaction and waits for that generation to settle before the
// caller writes its text. It returns compacted=true only when this call started and completed a compaction, so the
// caller skips the ordinary idle pass for the same request and never issues two /compact commands.
//
// A mid-turn (busy) conversation is not compacted inline (that would interleave with the active turn): return
// false,nil and let the ordinary send/queue path deliver it, as before this flag was honoured here. Hard-rejecting
// dropped the text for callers that cannot retry a busy refusal (agent_send, PR-event routing, wait wake). Only an
// already-running compaction withholds the message with a delivered:"none" refusal the scheduler retries idempotently
// (scheduledrun busyDeferCodes); an unknown window means "not known full" and goes through the ordinary path.
func RunExplicit(ctx context.Context, g Gate, req Request) (compacted bool, err error) {
	if !explicitEnabled(ctx) {
		return false, nil
	}
	if strings.TrimSpace(req.text) == "" && len(req.images) == 0 {
		return false, nil
	}

	tokens, window := g.ContextUse(req.id)
	v := g.View()
	if tokens <= 0 {
		tokens = v.contextTokens
	}
	if window <= 0 {
		window = v.window
	}
	if !proto.ContextNearlyFull(tokens, window) {
		return false, nil
	}

	// Only the in-process Claude Code and Codex app-server paths can run the assistant compaction primitive here.
	// Other managed runtimes (agy, cursor, dsh, ...) keep sending verbatim, as the first-message contract requires.
	if v.agent != "claude" && v.agent != "codex" {
		return false, nil
	}
	lang := i18n.From(ctx)
	if v.hasCompaction() {
		return false, g.Refusal(assistantwire.CodeConversationCompacting, i18n.T(lang, "assistant-start.compacting"), nil)
	}
	if v.turnBusy() {
		// Inline /compact would interleave with the active turn; deliver via the ordinary send/queue path (pre-#32652
		// behaviour). Rejecting here drops non-retryable agent_send/PR-event/wake messages (#32652 review).
		g.Logf("assistant %s: compact_if_full skipped while a turn is active; delivering through the ordinary path", g.ShortID(req.id))
		return false, nil
	}

	startedAt := time.Now().UTC()
	g.Logf("assistant %s: context %d of %d tokens: compacting before the compact_if_full message goes in", g.ShortID(req.id), tokens, window)
	if err := g.StartCompaction(ctx, startedAt, ""); err != nil {
		g.Logf("assistant %s: compact_if_full compaction failed to start: %v", g.ShortID(req.id), err)
		return false, g.Refusal(proto.CodeCompactFailed, i18n.T(lang, "assistant-start.compact_if_full_failed", i18n.Args{
			"detail": err.Error(),
		}), map[string]any{"detail": err.Error()})
	}
	if err := waitExplicit(ctx, g, req.id, startedAt); err != nil {
		return false, err
	}
	g.Logf("assistant %s: compact_if_full compaction settled; the message goes in now", g.ShortID(req.id))
	return true, nil
}

// waitExplicit waits for the compaction generation started at startedAt to settle. Completion requires both the
// process flag cleared and a terminal session record for the same generation, covering the two ordering windows
// where compact_boundary finalizes the record before the result clears the flag, or the result clears the flag
// before compactionEnded finalizes the record (#21590). A cancelled request or a bounded wait returns a structured
// compacting refusal (the message stays undelivered) rather than a raw context error.
func waitExplicit(ctx context.Context, g Gate, id string, startedAt time.Time) error {
	lang := i18n.From(ctx)
	ticker := time.NewTicker(PollInterval)
	defer ticker.Stop()
	timeout := time.NewTimer(g.CompactionTimeout())
	defer timeout.Stop()

	failed := func(detail string) error {
		if detail == "" {
			detail = "compaction did not finish"
		}
		return g.Refusal(proto.CodeCompactFailed, i18n.T(lang, "assistant-start.compact_if_full_failed", i18n.Args{
			"detail": detail,
		}), map[string]any{"detail": detail})
	}
	deferring := func() error {
		return g.Refusal(assistantwire.CodeConversationCompacting, i18n.T(lang, "assistant-start.compacting"), nil)
	}

	for {
		stillCompacting := g.Compacting()
		st := g.CompactionOf(id)
		if !stillCompacting && st != nil && !st.StartedAt.IsZero() && st.StartedAt.Equal(startedAt) {
			switch st.State {
			case proto.CompactionDone:
				return nil
			case proto.CompactionFailed:
				return failed(st.Error)
			}
		}
		select {
		case <-ctx.Done():
			// The caller gave up waiting, but the runtime compaction may still finish on its own. Stop waiting and
			// withhold the text; a retry observes the settled generation instead of starting a second compaction.
			return deferring()
		case <-g.Exited():
			return failed("the assistant process exited during compaction")
		case <-timeout.C:
			return deferring()
		case <-ticker.C:
		}
	}
}

// RunIdle runs the unattended idle-compaction decision for one delivery. The A2A short-deadline branch stays in the
// root wrapper because it owns the A2A context marker and busy error.
func RunIdle(ctx context.Context, g Gate, id string, in IdleInput) error {
	c := in.policy
	v := g.View()
	if c == nil || !c.Enabled || c.IdleMinutes < 1 || c.IdleMinutes > 1440 ||
		c.ContextTokens < 10000 || c.ContextTokens > 10000000 || in.source == nil || v.agent != "claude" {
		return nil
	}
	busy, compacting, tokens := v.busy, v.compacting, v.contextTokens
	if busy && !compacting {
		return nil
	}
	if tokens > 0 {
		g.RecordIdleContext(id, tokens)
	}
	if !compacting {
		now := time.Now().UTC()
		if !g.ClaimIdleAttempt(id, c, now) {
			return nil
		}
		if err := g.StartCompaction(ctx, now, "auto"); err != nil {
			return err
		}
		g.Logf("assistant %s: compacting before unattended delivery", g.ShortID(id))
	} else {
		return g.Refusal(assistantwire.CodeConversationCompacting, i18n.T(i18n.From(ctx), "assistant-start.compacting"), nil)
	}

	tick := time.NewTicker(PollInterval)
	defer tick.Stop()
	wait := g.IdleWait()
	if wait <= 0 {
		wait = DeliveryWait
	}
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		compacting = g.Compacting()
		if !compacting {
			// Release the original message even after a failure. An eligible retry
			// requires a later unattended delivery.
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-g.Exited():
			return errors.New("assistant exited during idle compaction")
		case <-timeout.C:
			return g.Refusal(assistantwire.CodeConversationCompacting, i18n.T(i18n.From(ctx), "assistant-start.compacting"), nil)
		case <-tick.C:
		}
	}
}
