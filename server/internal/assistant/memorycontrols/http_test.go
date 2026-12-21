package memorycontrols

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestSettingsHTTPRoundTripAndImmediateRollback(t *testing.T) {
	store := platformtest.NewBase(t).MemStore()
	mux := http.NewServeMux()
	serveHTTP(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) }, func() Store { return store })
	t.Cleanup(func() { _ = Load(t.Context(), nil) })

	request := func(method, body string, readOnly bool) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/v1/assistant/memory/settings", strings.NewReader(body))
		if readOnly {
			req.Header.Set(assistantwire.RoleHeader, "answer_only")
		}
		mux.ServeHTTP(recorder, req)
		return recorder
	}

	recorder := request(http.MethodGet, "", false)
	var got assistantwire.MemoryQualitySettings
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil ||
		got != (assistantwire.MemoryQualitySettings{}) {
		t.Fatalf("default GET status=%d settings=%+v body=%s", recorder.Code, got, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "preference_evidence") {
		t.Fatalf("default settings contain unrelated evidence: %s", recorder.Body.String())
	}

	want := assistantwire.MemoryQualitySettings{
		QualityReport:            true,
		TaskOutcomeEvidence:      true,
		PreferenceSourceEvidence: true,
		WeightedLexicalRanking:   true,
		UniqueProjectAlias:       true,
		RepeatMemoryCooldown:     true,
		StyleRegressionGate:      true,
		BudgetFairness:           true,
	}
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	recorder = request(http.MethodPut, string(encoded), false)
	got = assistantwire.MemoryQualitySettings{}
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil || got != want {
		t.Fatalf("PUT status=%d settings=%+v body=%s", recorder.Code, got, recorder.Body.String())
	}
	if _, found := store.Raw(SettingsKey); !found || !WeightedLexicalRankingEnabled(false) {
		t.Fatal("PUT did not persist and publish the complete snapshot")
	}

	recorder = request(http.MethodGet, "", false)
	got = assistantwire.MemoryQualitySettings{}
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil || got != want {
		t.Fatalf("saved GET status=%d settings=%+v body=%s", recorder.Code, got, recorder.Body.String())
	}

	recorder = request(http.MethodPut, string(encoded), true)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("read-only PUT status=%d, want 403", recorder.Code)
	}
	recorder = request(http.MethodGet, "", true)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("read-only GET status=%d, want 403", recorder.Code)
	}

	off := assistantwire.MemoryQualitySettings{}
	encoded, _ = json.Marshal(off)
	recorder = request(http.MethodPut, string(encoded), false)
	if recorder.Code != http.StatusOK || WeightedLexicalRankingEnabled(true) || QualityReportEnabled(true) {
		t.Fatalf("all-off PUT was not immediately reversible: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	recorder = request(http.MethodPut, "{", false)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status=%d, want 400", recorder.Code)
	}
}

func TestSettingsPutWithoutStoreIsUnavailable(t *testing.T) {
	mux := http.NewServeMux()
	serveHTTP(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) }, func() Store { return nil })
	t.Cleanup(func() { _ = Load(t.Context(), nil) })
	recorder := httptest.NewRecorder()
	body, _ := json.Marshal(assistantwire.MemoryQualitySettings{})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/assistant/memory/settings", bytes.NewReader(body))
	mux.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503; body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestSettingsResponseUsesTheGeneratedContract(t *testing.T) {
	settings := assistantwire.MemoryQualitySettings{QualityReport: true, BudgetFairness: true}
	encoded, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	var decoded assistantwire.MemoryQualitySettings
	if err := json.Unmarshal(encoded, &decoded); err != nil || !reflect.DeepEqual(decoded, settings) {
		t.Fatalf("round trip=%+v, want %+v, err=%v", decoded, settings, err)
	}
}
