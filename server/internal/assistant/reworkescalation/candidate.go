package reworkescalation

import (
	"context"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

// CandidateAt resolves a strict ordered candidate position to its launch fields. It is the one place the ladder
// turns nextIndex into a concrete start target, so the root adapter stays a thin call. idx<0 or out of range returns
// ok=false and the caller keeps the current candidate.
func CandidateAt(list []models.TierCandidate, idx int) (launcher, model, effort string, ok bool) {
	if idx < 0 || idx >= len(list) {
		return "", "", "", false
	}
	c := list[idx]
	return c.Launcher, c.Model, c.Effort, true
}

// EffortLevelsOf returns the advertised effort vocabulary of the candidate matching launcher/model. An empty result
// means the model takes no effort ladder (for example a seed model); the planner then skips effort+ cells.
func EffortLevelsOf(list []models.TierCandidate, launcher, model string) []string {
	for _, c := range list {
		if c.Launcher == launcher && c.Model == model {
			if c.Effort == "" {
				return nil
			}
			return []string{c.Effort}
		}
	}
	return nil
}

// TierList is the root's one-line read of the active catalog for a tier; the root passes the already-loaded profile
// so this package owns all candidate indexing and keeps the root adapter a thin closure.
func TierList(prof *models.ModelProfile, tier string) []models.TierCandidate {
	if prof == nil {
		return nil
	}
	t, ok := prof.Tiers[tier]
	if !ok {
		return nil
	}
	return t.List()
}

// ResolveCandidate maps a strict ordered index in tier to launch fields in one call, so the root continuation
// adapter stays a few lines.
func ResolveCandidate(prof *models.ModelProfile, tier string, idx int) (launcher, model, effort string, ok bool) {
	return CandidateAt(TierList(prof, tier), idx)
}

// LegacyPick checks that the explicit launch still names the selected active-profile candidate.
func LegacyPick(ctx context.Context, c *models.Component, tier string, idx int, launcher, model, effort string) (*models.TierPick, error) {
	profile, id, err := c.ActiveModelProfile(ctx)
	if err != nil {
		return nil, err
	}
	list := TierList(profile, tier)
	l, m, e, ok := CandidateAt(list, idx)
	if !ok || l == "" || m == "" || l != launcher || m != model || e != effort {
		return nil, fmt.Errorf("tier %q no longer has the explicit rework candidate at position %d", tier, idx)
	}
	pick := &models.TierPick{Name: tier, Profile: id, Active: true, Candidate: idx, Of: len(list),
		Policy: profile.Tiers[tier].CandidatePolicy, Reason: ReworkEscalatedEvent}
	pick.Tier.SetFirst(list[idx])
	return pick, nil
}

// RecordLegacyPick retains the candidate index for subsequent ladder rounds on the replacement session.
func RecordLegacyPick(ctx context.Context, c *models.Component, pick models.TierPick, todoID, machine, sessionID string) {
	if sessionID == "" {
		return
	}
	row := models.ModelRoutingOf(pick, machine)
	row.TodoID, row.SessionID = todoID, sessionID
	c.RecordModelRouting(ctx, row)
}
