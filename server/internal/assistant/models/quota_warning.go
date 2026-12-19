package models

import (
	"math"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// BuildProfileQuotaWarning is the quota warning model_profiles_list and model_profile_get show for a tier candidate
// whose known, fresh headroom h under policy is at or below zero; ok is false when there is nothing to warn about.
// The observed use comes from the account that recovers first (the same one as recovers_at), and only from a usage
// window: the gateway inventory and capacity fallbacks report capacity without inventing a use.
func BuildProfileQuotaWarning(launcher, model, policy string, h candidateHeadroom, now time.Time) (assistantwire.ProfileQuotaWarning, bool) {
	if !h.Known || h.Stale || h.H > 0 {
		return assistantwire.ProfileQuotaWarning{}, false
	}
	w := assistantwire.ProfileQuotaWarning{Launcher: launcher, Model: model, Percent: h.Percent, Basis: assistantwire.QuotaWarningBasisCapacity}
	if h.RecoversAt != nil && h.RecoversAt.After(now) {
		w.RecoversAt = h.RecoversAt.UTC().Format(time.RFC3339Nano)
	}
	if !h.limit.ok {
		return w, true
	}
	used, remaining := roundTenth(h.limit.used), roundTenth(max(0, 100-h.limit.used))
	w.UsedPercent, w.RemainingPercent = &used, &remaining
	if policy == CandidatePolicyOrdered {
		w.Basis = assistantwire.QuotaWarningBasisReserve
		return w, true
	}
	deficit := roundTenth(h.limit.deficit())
	w.Basis, w.PaceDeficitPP = assistantwire.QuotaWarningBasisPace, &deficit
	return w, true
}

// roundTenth rounds a percentage to one decimal place.
func roundTenth(v float64) float64 { return math.Round(v*10) / 10 }
