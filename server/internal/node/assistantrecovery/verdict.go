package assistantrecovery

import (
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modelretry"
	"github.com/nwverse/persona/server/internal/proto"
)

// Verdict is the pure classification of one failed turn's recovery options, computed from a snapshot of the process,
// the chain budget and the error text. The node shell owns locks, the tool-search memory and the goroutine that runs
// the chain; this value only decides which branch applies. Fields are private with accessors.
type Verdict struct {
	missing        bool // the failure is a model-route rejection
	unavailable    bool // a switched chain hit a model the gateway does not serve
	transient404   bool // a model that answered recently now reports missing: a passing gateway failure
	deferScheduler bool // an ordinary service failure belongs to the manager's durable scheduler
	ordinary       bool // the turn is replayable through the bounded recovery chain
	toolSearch     bool // the endpoint refused tool search: one same-model restart with every tool
	protectedStop  bool // a protected/execution-pinned conversation must not auto-switch
	stop           bool // no recovery applies: the failure is the user's to see
}

// Missing reports a model-route rejection.
func (v Verdict) Missing() bool { return v.missing }

// Unavailable reports the switched-chain unavailable case.
func (v Verdict) Unavailable() bool { return v.unavailable }

// Transient404 reports the recently-answered transient missing case.
func (v Verdict) Transient404() bool { return v.transient404 }

// DeferScheduler reports the ordinary service-failure branch.
func (v Verdict) DeferScheduler() bool { return v.deferScheduler }

// Ordinary reports a replayable recovery.
func (v Verdict) Ordinary() bool { return v.ordinary }

// ToolSearch reports the tool-search-refusal restart.
func (v Verdict) ToolSearch() bool { return v.toolSearch }

// ProtectedStop reports the protected/pinned-conversation stop.
func (v Verdict) ProtectedStop() bool { return v.protectedStop }

// Stop reports that no automatic recovery applies.
func (v Verdict) Stop() bool { return v.stop }

// ClassifyFailure reproduces the branch predicates at the top of the node's recoverAssistantResultFor.
// answeredRecently is how long a model that answered this conversation recently is trusted as a transient 404.
func ClassifyFailure(failed, strict, executionProtected, switched, toolSearchForceOff, protected bool,
	agent, result, replyModel string, repliedAt, now time.Time, answeredRecently time.Duration, kinds []string) Verdict {
	v := Verdict{}
	v.missing = failed && ModelRouteUnavailable(result)
	v.unavailable = v.missing && switched
	v.transient404 = v.missing && !v.unavailable && replyModel != "" && !repliedAt.IsZero() &&
		now.Sub(repliedAt) < answeredRecently
	v.deferScheduler = failed && (!strict || modelretry.Permanent(result) || modelretry.LocalNetworkFailure(result)) &&
		(modelretry.Temporary(result) || modelretry.Permanent(result) || slices.Contains(kinds, ModelServiceFailure) ||
			len(kinds) > 0 && kinds[0] == proto.TurnErrorTransient) &&
		!SafeguardsRefusal(result) && !ModelRouteUnavailable(result) && !assistantwire.ToolSearchRefused(result) &&
		Reason(result) != proto.ModelRecoveryReasonQuota
	v.ordinary = v.unavailable || v.transient404 || Recoverable(failed, result, kinds)
	v.toolSearch = failed && agent == "claude" && !toolSearchForceOff && assistantwire.ToolSearchRefused(result)
	v.protectedStop = !strict && !v.toolSearch && (executionProtected || protected)
	v.stop = !v.ordinary && !v.toolSearch
	return v
}
