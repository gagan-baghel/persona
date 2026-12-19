package memorydream

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func useUnifiedDreamControls(t *testing.T, settings assistantwire.MemoryQualitySettings) {
	t.Helper()
	store := platformtest.NewBase(t).MemStore()
	if err := store.PutSetting(t.Context(), memorycontrols.SettingsKey, settings); err != nil {
		t.Fatal(err)
	}
	if err := memorycontrols.Load(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memorycontrols.Load(t.Context(), nil) })
}

func TestUnifiedPreferenceEvidenceControlsRunAndSummary(t *testing.T) {
	t.Setenv("PERSONA_MEMORYLAB", "")
	t.Setenv("PERSONA_MEMORYLAB_PREFERENCE_EVIDENCE", "")
	useUnifiedDreamControls(t, assistantwire.MemoryQualitySettings{PreferenceSourceEvidence: true})
	host := newPreferenceEvidenceHost(preferenceOwnerMessage(1, "m1", "I prefer tea."))
	host.recorded = preferenceEvidenceResult{Claims: []preferenceEvidenceClaim{{
		Preference: "- I prefer tea.", SourceMessageIDs: []string{"m1"},
		Evidence: []preferenceEvidenceQuote{{MessageID: "m1", Quote: "I prefer tea."}},
	}}}
	store := make(preferencesTestStore)
	preferencesWithEvidenceGate(store, host).Run(t.Context(), "server", "main", "workspace", "default")
	if len(host.evidenceInputs) != 1 || len(host.legacyInputs) != 0 || len(host.changes) != 1 {
		t.Fatalf("evidence calls=%d legacy calls=%d writes=%d", len(host.evidenceInputs), len(host.legacyInputs), len(host.changes))
	}
	evidence := host.changes[0].PreferenceEvidence
	if evidence == nil || evidence.Status != assistantwire.MemoryDreamPreferenceEvidenceStatusVerified || evidence.SourceMessageCount != 1 {
		t.Fatalf("recorded evidence=%+v", evidence)
	}
	summary, err := preferenceEvidenceSummary(t.Context(), store)
	if err != nil || summary.Status != assistantwire.MemoryDreamPreferenceEvidenceStatusVerified ||
		summary.SourceMessageCount != 1 || summary.RunID == "" {
		t.Fatalf("preference summary=%+v err=%v", summary, err)
	}

	t.Setenv("PERSONA_MEMORYLAB", "1")
	t.Setenv("PERSONA_MEMORYLAB_PREFERENCE_EVIDENCE", "1")
	useUnifiedDreamControls(t, assistantwire.MemoryQualitySettings{})
	legacyHost := newPreferenceEvidenceHost(preferenceOwnerMessage(1, "m1", "I prefer tea."))
	legacyHost.legacyBody = "- Existing\n- Legacy response"
	legacyHost.recorded = host.recorded
	legacyStore := make(preferencesTestStore)
	preferencesWithEvidenceGate(legacyStore, legacyHost).Run(t.Context(), "server", "main", "workspace", "default")
	if len(legacyHost.legacyInputs) != 1 || len(legacyHost.evidenceInputs) != 0 || len(legacyHost.changes) != 1 ||
		legacyHost.changes[0].PreferenceEvidence != nil {
		t.Fatalf("explicit off did not restore legacy preference flow: legacy=%d evidence=%d changes=%+v",
			len(legacyHost.legacyInputs), len(legacyHost.evidenceInputs), legacyHost.changes)
	}
}

func TestUnifiedRegressionGateSummaryAndRollback(t *testing.T) {
	useUnifiedDreamControls(t, assistantwire.MemoryQualitySettings{StyleRegressionGate: true})
	store, rec, cases, binding := gateTestStore(t, RegressionMinimumExecutableCases)
	if _, err := RegressionPoolAt(store).Replay(t.Context(), rec, gateTestPrompt, gateTestModel, gateTestResponses(binding, cases)); err != nil {
		t.Fatal(err)
	}
	ctx := WithRegressionGateVersions(t.Context(), gateTestPrompt, gateTestModel)
	summary, err := regressionGateSummary(ctx, store, rec)
	if err != nil || summary.Status != assistantwire.MemoryDreamRegressionGateStatusReady ||
		summary.Pass != RegressionMinimumExecutableCases || summary.Executable != RegressionMinimumExecutableCases ||
		summary.RequiredExecutable != RegressionMinimumExecutableCases {
		t.Fatalf("ready summary=%+v err=%v", summary, err)
	}
	if err := regressionApprovalAllowed(ctx, store, rec); err != nil {
		t.Fatalf("ready report denied approval: %v", err)
	}
	withResponseEvidence := rec
	withResponseEvidence.Regression = &summary
	fingerprint, err := RegressionProposalFingerprint(withResponseEvidence)
	if err != nil || fingerprint != binding.ProposalFingerprint {
		t.Fatalf("response-only summary changed proposal fingerprint=%q, want %q, err=%v", fingerprint, binding.ProposalFingerprint, err)
	}
	staleCtx := WithRegressionGateVersions(t.Context(), "prompt-v2", gateTestModel)
	summary, err = regressionGateSummary(staleCtx, store, rec)
	if err != nil || summary.Status != assistantwire.MemoryDreamRegressionGateStatusStale ||
		!errors.Is(regressionApprovalAllowed(staleCtx, store, rec), ErrRegressionGateConflict) {
		t.Fatalf("stale summary=%+v err=%v", summary, err)
	}

	gateTestSetSwitches(t, "1", "1")
	useUnifiedDreamControls(t, assistantwire.MemoryQualitySettings{})
	if regressionGateEnabled() {
		t.Fatal("explicit off left the regression gate enabled")
	}
	if err := regressionApprovalAllowed(context.Background(), store, rec); err != nil {
		t.Fatalf("disabled gate changed legacy approval: %v", err)
	}
}

func TestProposalEvidenceHTTPFieldsAndDefaultCompatibility(t *testing.T) {
	response := assistantwire.MemoryDreamProposalsResponse{}
	mux := http.NewServeMux()
	ServeProposals(
		func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) },
		requestrole.Full,
		func(context.Context) (assistantwire.MemoryDreamProposalsResponse, error) { return response, nil },
		func(context.Context, assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
			return assistantwire.MemoryDreamProposalDecisionResponse{}, nil
		},
		func(context.Context, assistantwire.MemoryDreamProposalID) (assistantwire.MemoryDreamProposalDecisionResponse, error) {
			return assistantwire.MemoryDreamProposalDecisionResponse{}, nil
		},
	)
	get := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/memory/dreams/proposals", nil))
		return recorder
	}
	recorder := get()
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"proposals":[],"regression_count":0}` {
		t.Fatalf("default proposal response changed: status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	response.PreferenceEvidence = &assistantwire.MemoryDreamPreferenceEvidenceSummary{
		Status: assistantwire.MemoryDreamPreferenceEvidenceStatusVerified, RunID: "run-1", SourceMessageCount: 2,
	}
	response.Proposals = []assistantwire.MemoryDreamProposal{{
		ID: "proposal-1", Pairs: []assistantwire.MemoryDreamFewShotPair{},
		Regression: &assistantwire.MemoryDreamRegressionSummary{
			Status: assistantwire.MemoryDreamRegressionGateStatusReady, Pass: 20, Executable: 20, RequiredExecutable: 20,
		},
	}}
	recorder = get()
	var decoded assistantwire.MemoryDreamProposalsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || decoded.PreferenceEvidence == nil || decoded.PreferenceEvidence.SourceMessageCount != 2 ||
		len(decoded.Proposals) != 1 || decoded.Proposals[0].Regression == nil ||
		decoded.Proposals[0].Regression.Status != assistantwire.MemoryDreamRegressionGateStatusReady {
		t.Fatalf("enhanced proposal response status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
