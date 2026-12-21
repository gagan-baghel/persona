package assistantrecovery

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// BuildSwitch assembles the marker recorded for one model switch. It copies tried and preserves the first configured
// execution identity and the first upstream reset time across one recovery chain when the switch continues the same
// configured request. prev may be nil (the first switch). now is injected so tests are deterministic.
func BuildSwitch(prev *proto.ModelRecovery, from, probeFrom, to, reason string, resets *time.Time, tried []string, choice *proto.ModelRecoveryChoice, launcher string, now time.Time) *proto.ModelRecovery {
	r := &proto.ModelRecovery{
		From:      from,
		ProbeFrom: probeFrom,
		To:        to,
		Reason:    reason,
		At:        now,
		Tried:     append([]string{}, tried...),
		Choice:    choice,
	}
	if prev != nil && prev.From == from {
		if prev.Choice != nil && choice != nil && !prev.ChainExhausted {
			previous := NewChoice(prev.From, prev.Choice.Effort, prev.Choice.UseEffort, prev.Choice.Fingerprint)
			current := NewChoice(from, choice.Effort, choice.UseEffort, choice.Fingerprint)
			if prev.Choice.Launcher == launcher && SameChoice(previous, current) {
				r.Choice = prev.Choice // the first configured execution identity wins throughout one recovery chain
			}
		}
		if prev.ProbeFrom != "" {
			r.ProbeFrom = prev.ProbeFrom // the first configured identity wins throughout one recovery chain
		}
		if resets == nil {
			r.ResetsAt = prev.ResetsAt // keep the first reset the upstream named for this configured model
		}
	}
	if resets != nil {
		r.ResetsAt = resets
	}
	return r
}

// BuildExhausted assembles the marker for a chain that tried every model and failed. It carries the chain's original
// identity and choice forward and keeps the first known reset time unless a newer one is supplied.
func BuildExhausted(prev *proto.ModelRecovery, reason string, resets *time.Time, tried []string, now time.Time) *proto.ModelRecovery {
	r := &proto.ModelRecovery{
		Reason:         reason,
		At:             now,
		Tried:          append([]string{}, tried...),
		ChainExhausted: true,
	}
	if prev != nil {
		r.From, r.ProbeFrom, r.To = prev.From, prev.ProbeFrom, prev.To
		r.Choice = prev.Choice
	}
	switch {
	case resets != nil:
		r.ResetsAt = resets
	case prev != nil:
		r.ResetsAt = prev.ResetsAt
	}
	return r
}

// DecorateMarker projects a node-owned recovery marker onto the Session.model_fallback shape every shipped client
// renders. It returns nil when there is nothing true to show (no marker, or a non-exhausted record without a fallback
// model). The runtime's own ModelFallback always wins; the node shell applies that precedence.
func DecorateMarker(r *proto.ModelRecovery) *proto.ModelRefusal {
	if r == nil {
		return nil
	}
	original := r.From
	if original == "" {
		original = "default" // every client suppresses a returning line with an empty original; keep the default visible
	}
	f := &proto.ModelRefusal{
		Subtype:           "model_refusal_fallback",
		OriginalModel:     original,
		Category:          r.Reason,
		Scope:             "session",
		Explanation:       Explanation(r.Reason),
		RecoveryReset:     r.ResetsAt,
		RecoveryExhausted: r.ChainExhausted,
		RecoveryReturning: r.Returning,
		RecoveryTried:     strings.Join(r.Tried, " → "),
	}
	if !r.ChainExhausted && r.To != "" && r.From != r.To {
		f.FallbackModel = r.To
	}
	if f.FallbackModel == "" && !r.ChainExhausted {
		return nil // nothing true to say yet
	}
	return f
}

// ProbeTargetCurrent reports whether a live marker still describes the exact probe target collected before the
// probe: same identities, timestamp and launcher. A mismatch means the chain moved while the probe was in flight.
func ProbeTargetCurrent(r *proto.ModelRecovery, from, probeFrom, to string, at time.Time, wantLauncher, currentLauncher string) bool {
	return Switched(r) && !r.Returning &&
		r.From == from && ProbeFrom(r) == probeFrom && r.To == to && r.At.Equal(at) && currentLauncher == wantLauncher
}
