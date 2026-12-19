package readiness

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The readiness's test hooks: what only the root's integration tests take of the component, because those tests still
// run it through the whole Service (the fake hub, the store, the models). Each goes when the last root test that uses
// it moves into this package (docs/server/architecture.md "The assistant root package"). The component's own code
// keeps its unexported names; a hook production code could name by accident can never be deleted.

// The setting the record is kept in, and the node's self-check the fake hub answers.
const (
	RecordKey  = readinessKey
	NodeDoctor = deviceNodeDoctor
)

// ClaudeRetryWait is how soon a self-check or a sign-in status that said nothing is asked again, which the root's
// tests shorten.
func ClaudeRetryWait() *time.Duration { return &readinessClaudeRetry }

// ProbeReuseWindow is how long a probe's result answers a probe asked for again, which the root's tests shorten.
func ProbeReuseWindow() *time.Duration { return &readinessProbeReuse }

// ProbeNow runs the one-word check of the main conversation's next turn on machine (readinessProbe).
func (c *Component) ProbeNow(ctx context.Context, machine, conversation string) *proto.LauncherCheck {
	return c.readinessProbe(ctx, machine, conversation)
}

// TurnTarget is the launcher, model and effort the probe of conversation's next turn on machine checks
// (readinessProbeTarget).
func (c *Component) TurnTarget(ctx context.Context, machine, conversation string) (launcher, model, effort string, err error) {
	t, err := c.readinessProbeTarget(ctx, machine, conversation)
	return t.launcher, t.model, t.effort, err
}

// ReplySucceeded says sess's reply counts as the model step's evidence for binding, with no success kept
// before it (readinessReplySucceeded).
func (c *Component) ReplySucceeded(ctx context.Context, machine, launcher string, sess proto.Session,
	binding assistantwire.ModelBinding, fingerprint string) bool {
	return c.readinessReplySucceeded(ctx, machine, launcher, sess, binding, fingerprint, nil)
}

// StepFor is the step id in state with code's words in lang and its action (readinessStep).
func (c *Component) StepFor(lang i18n.Lang, id, state, code, machine, launcher, action string) ReadinessStep {
	return c.readinessStep(lang, id, state, code, machine, launcher, action)
}
