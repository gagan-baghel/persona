package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/availability"
)

// The weekly block's line for a lower tier of the background supervisor's model (#5805, docs/assistant/assistant.md
// "Recommended setup"), the root's side of it. The availability component reads the tier and counts the reviews
// (availability/setup_suggest_tier.go, which says what the line is); the root tells it whether the background
// supervisor is on, and setup_suggest.go judges the numbers and words the line.

const (
	// setupTierMin and setupTierReopenedIn are the line's thresholds (suggests), the component's under the names the
	// block reads them by.
	setupTierMin        = availability.SetupTierMin
	setupTierReopenedIn = availability.SetupTierReopenedIn
)

// setupTier is the tier line's number for a run at now, from ev's reviews, its two models under the names the
// provider has for them; ok false when the manager cannot tell a lower tier that is not the smallest (the component's
// SupervisorTier, told whether an already configured background supervisor other than main remains enabled, answers
// nothing when none is). Whether the number is enough is suggests'.
func (s *Service) setupTier(ctx context.Context, ev setupEvidence, now time.Time) (setupNumber, bool) {
	cfg := s.settings(ctx)
	model, name, lowerName, ok := s.availability().SupervisorTier(ctx,
		s.backgroundOn(cfg) && cfg.BackgroundSupervisor != "" && cfg.BackgroundSupervisor != cfg.Main)
	if !ok {
		return setupNumber{}, false
	}
	n, reopened := availability.SetupTierCount(ev.reviews, model, now.Add(-setupLookback), now)
	// The line names the two models as the owner's provider does.
	return setupNumber{n: n, reopened: reopened, model: name, lower: lowerName}, true
}
