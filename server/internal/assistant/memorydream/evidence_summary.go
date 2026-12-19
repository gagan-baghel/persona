package memorydream

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// preferenceEvidenceSummary reads the explicit result recorded by the evidence-enabled preference pass. Message links
// alone are not proof because legacy preference runs also recorded source links.
func preferenceEvidenceSummary(
	ctx context.Context,
	store Store,
) (assistantwire.MemoryDreamPreferenceEvidenceSummary, error) {
	summary := assistantwire.MemoryDreamPreferenceEvidenceSummary{
		Status: assistantwire.MemoryDreamPreferenceEvidenceStatusUnavailable,
	}
	journal, err := At(store).load(ctx)
	if err != nil {
		return summary, err
	}
	for _, entry := range journal.History {
		if entry.Kind != assistantwire.MemoryDreamKindPreferences {
			continue
		}
		summary.RunID = entry.ID
		if entry.Change != nil && entry.Change.PreferenceEvidence != nil {
			summary = *entry.Change.PreferenceEvidence
			summary.RunID = entry.ID
		}
		break
	}
	return summary, nil
}
