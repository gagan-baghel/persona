package assistantrecovery

import "time"

// ReturnDecision is the pure result of applying a protected conversation's temporary recovery to its next ordinary
// send. The node shell performs the probe and the map/persistence side effects; this value only classifies the move.
// Fields are private so callers build through DecideReturn and read through the same-named methods.
type ReturnDecision struct {
	restore    bool // confirmed the configured model is back: run From and release all bookkeeping
	expire     bool // the hold aged out naturally for this exact request: run From and clear the marker
	coldSwitch bool // no confirmation and no expiry: a cold restart still applies marker.To for the exact From request
	rewind     bool // the request named neither From nor To: end the old marker without rewriting the request
}

// Restore reports that the configured model is confirmed available again.
func (d ReturnDecision) Restore() bool { return d.restore }

// Expire reports a natural expiry of the hold or the aged sticky record.
func (d ReturnDecision) Expire() bool { return d.expire }

// ColdSwitch reports that the persisted fallback must still answer the exact configured-model request.
func (d ReturnDecision) ColdSwitch() bool { return d.coldSwitch }

// Rewind reports a request that matches neither end of the marker: the shell clears the marker and leaves the request.
func (d ReturnDecision) Rewind() bool { return d.rewind }

// NaturalExpiry reports whether an existing hold expired for this exact request, or an aged persisted record whose
// original full identity still matches. Boundary comparisons use the injected now.
func NaturalExpiry(askedModel, currentModel, from string, holdExpired bool, at, now time.Time, sticky time.Duration) bool {
	sameRequest := askedModel == from && currentModel == from
	return sameRequest && (holdExpired || !at.IsZero() && now.Sub(at) >= sticky)
}

// ConfirmedReturn reports whether the marker itself already proves the configured model is back: it is marked
// Returning, or its named reset time has passed.
func ConfirmedReturn(returning bool, resetsAt *time.Time, now time.Time) bool {
	return returning || resetsAt != nil && now.After(*resetsAt)
}

// DecideReturn classifies the recovery return for one request. askedModel is the request before heldFallback,
// currentModel is the execution still on the wire, holdExpired is the hold's own natural-expiry signal, and
// probeAvailable is the result of the gateway availability probe (consulted only when the marker does not already
// confirm the return). It reproduces the node's applyModelRecoveryReturn branch order.
func DecideReturn(askedModel, currentModel, from, to string, holdExpired, probeAvailable bool, at, now time.Time, sticky time.Duration, returning bool, resetsAt *time.Time) ReturnDecision {
	if askedModel != from && askedModel != to {
		return ReturnDecision{rewind: true}
	}
	natural := NaturalExpiry(askedModel, currentModel, from, holdExpired, at, now, sticky)
	confirmed := ConfirmedReturn(returning, resetsAt, now) || probeAvailable
	switch {
	case confirmed:
		return ReturnDecision{restore: true}
	case natural:
		return ReturnDecision{expire: true}
	default:
		d := ReturnDecision{}
		if askedModel == from && currentModel == from {
			d.coldSwitch = true
		}
		return d
	}
}
