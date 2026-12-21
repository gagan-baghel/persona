package memorydream

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

// preferenceEvidenceHost is the opt-in generation contract. Implementations make the same single JSON model call as
// the legacy preferences pass, but return evidence for every proposed preference line.
type preferenceEvidenceHost interface {
	GenerateEvidence(context.Context, string) (preferenceEvidenceResult, error)
}

type preferenceEvidenceResult struct {
	Claims []preferenceEvidenceClaim `json:"claims"`
}

type preferenceEvidenceClaim struct {
	Preference       string                    `json:"preference"`
	Replaces         string                    `json:"replaces,omitempty"`
	SourceMessageIDs []string                  `json:"source_message_ids"`
	Evidence         []preferenceEvidenceQuote `json:"evidence"`
}

type preferenceEvidenceQuote struct {
	MessageID string `json:"message_id"`
	Quote     string `json:"quote"`
}

type preferenceSourceMessage struct {
	ID   string `json:"message_id"`
	Text string `json:"text"`

	original string
}

type preferenceMessageBatch struct {
	messages []string
	ids      []string
	sources  []preferenceSourceMessage
	seq      int
}

func preferenceEvidenceEnabled() bool {
	legacy := memorycontrols.ParseLegacyEnv(os.Getenv).PreferenceSourceEvidence()
	return memorycontrols.PreferenceSourceEvidenceEnabled(legacy)
}

func preferencesWithEvidenceGate(store Store, host PreferencesHost) Preferences {
	p := PreferencesOn(store, host)
	p.evidence = preferenceEvidenceEnabled()
	return p
}

// generateEvidence returns an empty body without calling the model when the batch cannot be tied back to message IDs.
func (p Preferences) generateEvidence(ctx context.Context, batch preferenceMessageBatch, snapshot Snapshot) (string, []string, error) {
	host, ok := p.host.(preferenceEvidenceHost)
	if !ok {
		return "", nil, nil
	}
	for _, source := range batch.sources {
		if source.ID == "" {
			return "", nil, nil
		}
	}
	input, _ := json.Marshal(struct {
		Current  *string                   `json:"current_note"`
		Index    string                    `json:"memory_index"`
		Messages []preferenceSourceMessage `json:"user_messages"`
	}{snapshot.Note, snapshot.Index, batch.sources})
	result, err := host.GenerateEvidence(ctx, string(input))
	if err != nil {
		return "", nil, err
	}
	body, ids := applyPreferenceEvidence(snapshot.Body, result.Claims, batch.sources)
	return body, ids, nil
}

// applyPreferenceEvidence applies only claims whose every ID and every quote resolves to this exact input batch.
func applyPreferenceEvidence(before string, claims []preferenceEvidenceClaim, sources []preferenceSourceMessage) (string, []string) {
	originals := make(map[string]string, len(sources))
	ambiguous := map[string]bool{}
	for _, source := range sources {
		if original, ok := originals[source.ID]; ok && original != source.original {
			ambiguous[source.ID] = true
			continue
		}
		originals[source.ID] = source.original
	}

	after := before
	var ids []string
	seen := map[string]bool{}
	for _, claim := range claims {
		if !validPreferenceClaim(claim, originals, ambiguous, before) {
			continue
		}
		next, changed := applyPreferenceClaim(after, claim)
		if !changed {
			continue
		}
		after = next
		for _, id := range claim.SourceMessageIDs {
			if !seen[id] && len(ids) < 8 {
				ids = append(ids, id)
				seen[id] = true
			}
		}
	}
	if after == before {
		return "", nil
	}
	return after, ids
}

func validPreferenceClaim(claim preferenceEvidenceClaim, originals map[string]string, ambiguous map[string]bool, before string) bool {
	if strings.TrimSpace(claim.Preference) == "" || strings.ContainsAny(claim.Preference, "\r\n\x00") ||
		strings.ContainsAny(claim.Replaces, "\r\n\x00") || len(claim.SourceMessageIDs) == 0 || len(claim.Evidence) == 0 {
		return false
	}
	if claim.Replaces != "" && !hasPreferenceLine(before, claim.Replaces) {
		return false
	}
	listed := make(map[string]bool, len(claim.SourceMessageIDs))
	for _, id := range claim.SourceMessageIDs {
		if id == "" || listed[id] || ambiguous[id] {
			return false
		}
		if _, ok := originals[id]; !ok {
			return false
		}
		listed[id] = true
	}
	covered := map[string]bool{}
	for _, evidence := range claim.Evidence {
		original, ok := originals[evidence.MessageID]
		if !ok || !listed[evidence.MessageID] || strings.TrimSpace(evidence.Quote) == "" ||
			!strings.Contains(original, evidence.Quote) {
			return false
		}
		covered[evidence.MessageID] = true
	}
	for id := range listed {
		if !covered[id] {
			return false
		}
	}
	return true
}

func applyPreferenceClaim(before string, claim preferenceEvidenceClaim) (string, bool) {
	if claim.Replaces != "" {
		lines := strings.Split(before, "\n")
		for i, line := range lines {
			if line == claim.Replaces {
				if claim.Preference == line {
					return before, false
				}
				lines[i] = claim.Preference
				return strings.Join(lines, "\n"), true
			}
		}
		return before, false
	}
	if hasPreferenceLine(before, claim.Preference) {
		return before, false
	}
	if before == "" {
		return claim.Preference, true
	}
	if !strings.HasSuffix(before, "\n") {
		before += "\n"
	}
	return before + claim.Preference, true
}

func hasPreferenceLine(body, want string) bool {
	for line := range strings.SplitSeq(body, "\n") {
		if line == want {
			return true
		}
	}
	return false
}
