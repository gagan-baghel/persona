package hubedge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	// DefaultChildHandoverHold is the shared 15s traffic-hold ceiling (edge before activation + new hub after).
	DefaultChildHandoverHold = 15 * time.Second
	// DefaultChildHandoverConfirmWait bounds Stage-A adopt -> Verify -> Confirm for a child-mode manager.
	// Strictly larger than DefaultChildHandoverHold (15s) and strictly smaller than hub updateConfirmIn (2m).
	DefaultChildHandoverConfirmWait = 20 * time.Second
	// DefaultHubUpdateConfirmIn mirrors hub selfupdate.go updateConfirmIn (2m) for timeout-order validation.
	DefaultHubUpdateConfirmIn = 2 * time.Minute
	// DefaultEdgeConfirmWait mirrors hubedge defaultConfirmWait (3m) for timeout-order validation.
	DefaultEdgeConfirmWait = 3 * time.Minute
)

var (
	// ErrInvalidHandoverTimeouts reports a violation of the nested timeout ordering invariant:
	// 0 < hold < childConfirm < hubConfirm < edgeConfirm.
	ErrInvalidHandoverTimeouts = errors.New("hubedge: invalid nested child-mode handover timeouts")
)

// ChildHandoverTimeouts holds validated nested child-mode handover timeouts.
type ChildHandoverTimeouts struct {
	hold         time.Duration
	childConfirm time.Duration
	hubConfirm   time.Duration
	edgeConfirm  time.Duration
}

// DefaultChildHandoverTimeouts returns the canonical 15s < 20s < 2m < 3m timeout hierarchy.
func DefaultChildHandoverTimeouts() ChildHandoverTimeouts {
	return ChildHandoverTimeouts{
		hold:         DefaultChildHandoverHold,
		childConfirm: DefaultChildHandoverConfirmWait,
		hubConfirm:   DefaultHubUpdateConfirmIn,
		edgeConfirm:  DefaultEdgeConfirmWait,
	}
}

// NewChildHandoverTimeouts validates and constructs a nested timeout hierarchy.
func NewChildHandoverTimeouts(hold, childConfirm, hubConfirm, edgeConfirm time.Duration) (ChildHandoverTimeouts, error) {
	if err := ValidateChildHandoverTimeouts(hold, childConfirm, hubConfirm, edgeConfirm); err != nil {
		return ChildHandoverTimeouts{}, err
	}
	return ChildHandoverTimeouts{
		hold:         hold,
		childConfirm: childConfirm,
		hubConfirm:   hubConfirm,
		edgeConfirm:  edgeConfirm,
	}, nil
}

func (t ChildHandoverTimeouts) Hold() time.Duration         { return t.hold }
func (t ChildHandoverTimeouts) ChildConfirm() time.Duration { return t.childConfirm }
func (t ChildHandoverTimeouts) HubConfirm() time.Duration   { return t.hubConfirm }
func (t ChildHandoverTimeouts) EdgeConfirm() time.Duration  { return t.edgeConfirm }

// ValidateChildHandoverTimeouts enforces the strict inside-out ordering invariant:
// 0 < hold (15s) < childConfirm (20s) < hubConfirm (2m) < edgeConfirm (3m).
func ValidateChildHandoverTimeouts(hold, childConfirm, hubConfirm, edgeConfirm time.Duration) error {
	if hold <= 0 || childConfirm <= 0 || hubConfirm <= 0 || edgeConfirm <= 0 {
		return fmt.Errorf("%w: all budgets must be positive (hold=%s child=%s hub=%s edge=%s)",
			ErrInvalidHandoverTimeouts, hold, childConfirm, hubConfirm, edgeConfirm)
	}
	if !(hold < childConfirm && childConfirm < hubConfirm && hubConfirm < edgeConfirm) {
		return fmt.Errorf("%w: must satisfy hold(%s) < childConfirm(%s) < hubConfirm(%s) < edgeConfirm(%s)",
			ErrInvalidHandoverTimeouts, hold, childConfirm, hubConfirm, edgeConfirm)
	}
	return nil
}

// ChildHandoverEnv returns the PERSONA_MANAGER_HANDOVER value ("<G+1>" or "<G+1>:takeback")
// for generation gen, or "" when gen <= 0 or hot handover is disabled.
func ChildHandoverEnv(gen int64, takeback bool) string {
	if gen <= 0 || !assistantwire.HotHandoverEnabled() {
		return ""
	}
	return assistantwire.FormatHandoverSpec(gen, takeback)
}

// WithChildHandoverEnv appends or replaces PERSONA_MANAGER_HANDOVER in env when spec is non-empty,
// and strips any inherited value when spec is empty.
func WithChildHandoverEnv(env []string, spec string) []string {
	return assistantwire.WithHandoverEnv(env, spec)
}

// InheritedChildHandoverSpec reads PERSONA_MANAGER_HANDOVER from the current process environment
// when PERSONA_MANAGER_HOT_HANDOVER is enabled.
func InheritedChildHandoverSpec() (gen int64, takeback bool, ok bool) {
	if !assistantwire.HotHandoverEnabled() {
		return 0, false, false
	}
	return assistantwire.ParseHandoverSpec(os.Getenv(assistantwire.EnvManagerHandover))
}

func isHandoverAudioDeferErr(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "active audio") || strings.Contains(msg, "d3")
}

// RunChildHandoverSwitch coordinates Child Mode hot handover around Slot.SwitchWithHandover:
// calls manager.handover.prepare with caller's full ctx (never truncating valid 2h D3 audio deferral),
// aborts non-forced updates with ErrBusy when prepare defers/times out on active audio instead of cold-killing
// audio, and invokes bypass-hold manager.handover.abort + local hold cleanup on any prepare/switch failure.
func RunChildHandoverSwitch(
	ctx context.Context,
	slot *Slot,
	target string,
	build int64,
	idle bool,
	prepareBuiltin bool,
	isHolding func() bool,
	callAsIs func(ctx context.Context, method string, params, out any) error,
	abortLocalHold func(),
	logf func(string, ...any),
) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	runAbort := func(gen int64, reason string) {
		abortCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if callAsIs != nil {
			var rep assistantwire.ManagerHandoverAbortReply
			if aerr := callAsIs(abortCtx, assistantwire.MethodManagerHandoverAbort, assistantwire.ManagerHandoverAbortRequest{Generation: gen, Reason: reason}, &rep); aerr != nil {
				logf("update: hot handover abort RPC failed (gen=%d): %v", gen, aerr)
				if abortLocalHold != nil {
					abortLocalHold()
				}
			}
		} else if abortLocalHold != nil {
			abortLocalHold()
		}
	}
	var handoverGen int64
	if assistantwire.HotHandoverEnabled() && prepareBuiltin && callAsIs != nil {
		var prep assistantwire.ManagerHandoverPrepareReply
		perr := callAsIs(ctx, assistantwire.MethodManagerHandoverPrepare, assistantwire.ManagerHandoverPrepareRequest{Reason: "hub_update"}, &prep)
		if perr != nil {
			if isHolding != nil && isHolding() {
				runAbort(0, perr.Error())
			}
			if idle && isHandoverAudioDeferErr(ctx, perr) {
				logf("update: hot handover prepare deferred on active audio (%v); waiting for idle", perr)
				return fmt.Errorf("%w: %v", ErrBusy, perr)
			}
			logf("update: hot handover prepare failed (%v); falling back to cold switch", perr)
		} else if prep.OK && prep.Generation > 0 {
			handoverGen = prep.Generation
		}
	}
	err := slot.SwitchWithHandover(ctx, target, "", KindUpdate, build, handoverGen, idle)
	if err != nil && (handoverGen > 0 || (isHolding != nil && isHolding())) {
		runAbort(handoverGen, err.Error())
	}
	return err
}
