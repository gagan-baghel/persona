package settings

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestTierApprovalDiffShowsReplacementAndExactIdentifiers(t *testing.T) {
	oldID := "provider/" + strings.Repeat("old-model-", 20)
	old := assistantwire.TierCandidate{Launcher: "agent-a", Model: oldID, Effort: "none", PermissionMode: "bypassPermissions"}
	next := assistantwire.TierCandidate{Launcher: "agent-b", Model: "vendor/new-model", Effort: "high"}
	kept := assistantwire.TierCandidate{Launcher: "agent-a", Model: "vendor/fallback"}
	proposal := TierProposal{changes: []tierChange{{
		Name: "Economy", Tier: "core",
		Before: &assistantwire.ModelTier{Candidates: []assistantwire.TierCandidate{old, kept}, Description: "Research"},
		After:  &assistantwire.ModelTier{Candidates: []assistantwire.TierCandidate{next, kept}, Description: "Research"},
	}}}
	original := json.RawMessage(`{"tier":"core"}`)
	preview := WithCardDiff(nil, proposal.CardDiff(i18n.En), "Review this proposal.")
	input := CardToolInput(ToolName, "model_profiles.tiers", "Agent presets", "set", original, preview, false)
	var shown struct {
		Diff  *CardDiff       `json:"settings_diff"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(input, &shown); err != nil || shown.Diff == nil || len(shown.Diff.Groups) != 1 {
		t.Fatalf("unreadable approval card: %s (%v)", input, err)
	}
	group := shown.Diff.Groups[0]
	rows := group.Candidates
	if string(shown.Value) != string(original) || shown.Diff.Context != "Review this proposal." || group.Title != "Economy · core" ||
		len(rows) != 3 || rows[0].Change != "removed" || rows[0].Order != "1" || string(rows[0].ModelID) != oldID ||
		rows[0].Permission != "Skip confirmations" || rows[1].Change != "added" || rows[1].Model != "new-model" ||
		rows[1].Effort != "High" || rows[2].Change != "unchanged" || rows[2].Order != "2" {
		t.Fatalf("wrong approval card: %s", input)
	}
	if len(group.Fields) != 1 || group.Fields[0].Before != "Research" || group.Fields[0].After != nil {
		t.Fatalf("description should be shown once: %+v", group.Fields)
	}
}

func TestTierApprovalDiffExplainsMovesAndAmbiguousModelNames(t *testing.T) {
	a := assistantwire.TierCandidate{Launcher: "agent", Model: "a/shared"}
	b := assistantwire.TierCandidate{Launcher: "agent", Model: "b/shared"}
	rows := candidateDiffs(i18n.En, []assistantwire.TierCandidate{a, b, a}, []assistantwire.TierCandidate{b, a, a})
	if len(rows) != 3 || rows[0].Change != "moved" || rows[0].Order != "2 → 1" || rows[0].Model != b.Model ||
		rows[1].Change != "moved" || rows[1].Order != "1 → 2" || rows[1].Model != a.Model ||
		rows[2].Change != "unchanged" || rows[2].Order != "3" {
		t.Fatalf("wrong move presentation: %+v", rows)
	}
}

func TestBatchApprovalDiffKeepsLegacyEntriesAndRedactsSensitiveBatches(t *testing.T) {
	diff := CompactCardDiff(i18n.En, "Mode", "", "On", "")
	preview := WithCardDiff(NewPreview("", "On", ""), diff, "")
	mode := NewBatchCardEntry("Mode", "mode", "set", "Changing mode", nil, preview, false, "test")
	other := NewBatchCardEntry("Other", "other", "set", "Changing other", nil, nil, false, "test")
	input := string(batchCardToolInput([]BatchCardEntry{mode, other}, "Both changes"))
	for _, want := range []string{`"settings_diff"`, `"before":""`, `"before":"Empty"`, "Changing other", "Both changes"} {
		if !strings.Contains(input, want) {
			t.Fatalf("missing %q in %s", want, input)
		}
	}
	secret := NewBatchCardEntry("Credential", "api_key", "set", "Hidden", json.RawMessage(`"example-secret"`), preview, true, "test")
	for _, input := range []string{string(BatchCardToolInput([]BatchCardEntry{secret})), string(BatchCardToolInput([]BatchCardEntry{mode, secret}))} {
		if strings.Contains(input, "settings_diff") || strings.Contains(input, "example-secret") || !strings.Contains(input, `"redacted":true`) {
			t.Fatalf("unsafe approval payload: %s", input)
		}
	}
}

func TestSensitiveCardOmitsStructuredAndExactDetails(t *testing.T) {
	diff := CompactCardDiff(i18n.En, "Credential", "private-before", "private-after", "")
	preview := WithCardDiff(NewDetailsPreview(json.RawMessage(`{"value":"private-detail"}`)), diff, "")
	input := string(CardToolInput(ToolName, "provider.api_key", "Credential", "set", nil, preview, true))
	if !strings.Contains(input, `"redacted":true`) || strings.Contains(input, "private-") ||
		strings.Contains(input, "settings_diff") || strings.Contains(input, "details") {
		t.Fatalf("unexpected sensitive card payload: %s", input)
	}
}

func TestDirectionsApprovalDoesNotTreatInsertionAsReordering(t *testing.T) {
	names := map[string]string{"a": "A", "b": "B", "c": "C"}
	diff := DirectionApprovalGroup(i18n.En, []string{"a", "b"}, []string{"a", "c", "b"}, names)
	if len(diff.Fields) != 1 || diff.Fields[0].Label != "Added" || diff.Note != "" {
		t.Fatalf("unexpected direction changes: %+v", diff)
	}
}

func TestDirectionsApprovalHandlesRepeatedLegacyEntries(t *testing.T) {
	names := map[string]string{"a": "A", "b": "B"}
	diff := DirectionApprovalGroup(i18n.En, []string{"a", "a", "", "b"}, []string{"a", "b"}, names)
	if len(diff.Fields) != 0 || !strings.Contains(diff.Note, "stay the same") {
		t.Fatalf("legacy cleanup must keep the visible directions and order: %+v", diff)
	}
}
