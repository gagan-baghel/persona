package memorycontrols

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

var legacyEnvKeys = []string{
	EnvMemoryLab,
	EnvQualityReport,
	EnvTaskOutcomeEvidence,
	envPreferenceSourceEvidence,
	EnvWeightedLexicalRanking,
	EnvUniqueProjectAlias,
	EnvRepeatMemoryCooldown,
	envStyleRegressionGate,
	envBudgetFairness,
}

func setLegacyEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for _, key := range legacyEnvKeys {
		t.Setenv(key, "")
	}
	for key, value := range values {
		t.Setenv(key, value)
	}
}

func TestLegacyEnvSettings(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want assistantwire.MemoryQualitySettings
	}{
		{"nil getenv", nil, assistantwire.MemoryQualitySettings{}},
		{"no environment", map[string]string{}, assistantwire.MemoryQualitySettings{}},
		{"master alone", map[string]string{EnvMemoryLab: "1"}, assistantwire.MemoryQualitySettings{}},
		{"quality report", map[string]string{EnvMemoryLab: "1", EnvQualityReport: "1"},
			assistantwire.MemoryQualitySettings{QualityReport: true}},
		{"task outcome evidence", map[string]string{EnvMemoryLab: "1", EnvTaskOutcomeEvidence: "1"},
			assistantwire.MemoryQualitySettings{TaskOutcomeEvidence: true}},
		{"preference source evidence", map[string]string{EnvMemoryLab: "1", envPreferenceSourceEvidence: "1"},
			assistantwire.MemoryQualitySettings{PreferenceSourceEvidence: true}},
		{"weighted lexical ranking", map[string]string{EnvMemoryLab: "1", EnvWeightedLexicalRanking: "1"},
			assistantwire.MemoryQualitySettings{WeightedLexicalRanking: true}},
		{"weighted lexical ranking accepts loose spellings", map[string]string{EnvMemoryLab: " True ", EnvWeightedLexicalRanking: "ON"},
			assistantwire.MemoryQualitySettings{WeightedLexicalRanking: true}},
		{"unique project alias", map[string]string{EnvMemoryLab: "1", EnvUniqueProjectAlias: "1"},
			assistantwire.MemoryQualitySettings{UniqueProjectAlias: true}},
		{"repeat memory cooldown trims", map[string]string{EnvMemoryLab: " 1 ", EnvRepeatMemoryCooldown: "1 "},
			assistantwire.MemoryQualitySettings{RepeatMemoryCooldown: true}},
		{"style regression gate", map[string]string{EnvMemoryLab: "1", envStyleRegressionGate: "1"},
			assistantwire.MemoryQualitySettings{StyleRegressionGate: true}},
		{"budget fairness", map[string]string{EnvMemoryLab: "1", envBudgetFairness: "1"},
			assistantwire.MemoryQualitySettings{BudgetFairness: true}},
		{"every gate on", map[string]string{
			EnvMemoryLab: "1", EnvQualityReport: "1", EnvTaskOutcomeEvidence: "1", envPreferenceSourceEvidence: "1",
			EnvWeightedLexicalRanking: "1", EnvUniqueProjectAlias: "1", EnvRepeatMemoryCooldown: "1",
			envStyleRegressionGate: "1", envBudgetFairness: "1",
		}, assistantwire.MemoryQualitySettings{
			QualityReport: true, TaskOutcomeEvidence: true, PreferenceSourceEvidence: true,
			WeightedLexicalRanking: true, UniqueProjectAlias: true, RepeatMemoryCooldown: true,
			StyleRegressionGate: true, BudgetFairness: true,
		}},
		{"a loose master value only satisfies the recall gate", map[string]string{
			EnvMemoryLab: "true", EnvQualityReport: "1", EnvTaskOutcomeEvidence: "1", envPreferenceSourceEvidence: "1",
			EnvWeightedLexicalRanking: "1", EnvUniqueProjectAlias: "1", EnvRepeatMemoryCooldown: "1",
			envStyleRegressionGate: "1", envBudgetFairness: "1",
		}, assistantwire.MemoryQualitySettings{WeightedLexicalRanking: true}},
		{"only cooldown and ranking accept padded digits", map[string]string{
			EnvMemoryLab: "1", EnvQualityReport: " 1 ", EnvTaskOutcomeEvidence: " 1 ", envPreferenceSourceEvidence: " 1 ",
			EnvWeightedLexicalRanking: " 1 ", EnvUniqueProjectAlias: " 1 ", EnvRepeatMemoryCooldown: " 1 ",
			envStyleRegressionGate: " 1 ", envBudgetFairness: " 1 ",
		}, assistantwire.MemoryQualitySettings{WeightedLexicalRanking: true, RepeatMemoryCooldown: true}},
		{"only ranking accepts words", map[string]string{
			EnvMemoryLab: "1", EnvWeightedLexicalRanking: " YeS ", EnvRepeatMemoryCooldown: "true",
		}, assistantwire.MemoryQualitySettings{WeightedLexicalRanking: true}},
		{"inner switch alone stays off", map[string]string{EnvQualityReport: "1", envBudgetFairness: "1"},
			assistantwire.MemoryQualitySettings{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var getenv func(string) string
			if test.env != nil {
				getenv = func(key string) string { return test.env[key] }
			}
			if got := ParseLegacyEnv(getenv).Settings(); got != test.want {
				t.Fatalf("settings=%+v, want %+v", got, test.want)
			}
		})
	}
}

func TestLegacyEnvironmentOnlyValues(t *testing.T) {
	values := map[string]string{
		EnvMemoryLab: "1", envCacheGuard: "1",
		envRegressionPromptVersion: " prompt-v1 ", envRegressionModelVersion: "\tmodel-v2\n",
	}
	getenv := func(key string) string { return values[key] }
	env := ParseLegacyEnv(getenv)
	if !env.CacheGuard() || env.Settings() != (assistantwire.MemoryQualitySettings{}) {
		t.Fatal("cache guard should be independent of the settings document")
	}
	values[envCacheGuard] = " 1 "
	if ParseLegacyEnv(getenv).CacheGuard() {
		t.Fatal("cache guard accepted a padded digit")
	}
	delete(values, EnvMemoryLab)
	prompt, model := ParseLegacyEnv(getenv).RegressionVersions()
	if prompt != "prompt-v1" || model != "model-v2" {
		t.Fatalf("regression versions without the master switch = %q, %q", prompt, model)
	}
}

func TestSettingsHTTPWithoutDocumentReportsLegacyAndPutPreservesOtherSwitches(t *testing.T) {
	store := platformtest.NewBase(t).MemStore()
	mux := http.NewServeMux()
	serveHTTP(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) }, func() Store { return store })
	t.Cleanup(func() {
		setLegacyEnv(t, map[string]string{})
		_ = Load(t.Context(), nil)
	})

	request := func(method string, body string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(method, "/api/v1/assistant/memory/settings", strings.NewReader(body)))
		return recorder
	}
	get := func() assistantwire.MemoryQualitySettings {
		t.Helper()
		recorder := request(http.MethodGet, "")
		var got assistantwire.MemoryQualitySettings
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil {
			t.Fatalf("GET status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		return got
	}
	put := func(settings assistantwire.MemoryQualitySettings) assistantwire.MemoryQualitySettings {
		t.Helper()
		encoded, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		recorder := request(http.MethodPut, string(encoded))
		var got assistantwire.MemoryQualitySettings
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil {
			t.Fatalf("PUT status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		return got
	}

	setLegacyEnv(t, map[string]string{
		EnvMemoryLab: " 1 ", EnvQualityReport: "1", EnvUniqueProjectAlias: "1",
		EnvWeightedLexicalRanking: " On ", EnvRepeatMemoryCooldown: " 1 ",
	})
	want := assistantwire.MemoryQualitySettings{WeightedLexicalRanking: true, RepeatMemoryCooldown: true}
	if got := get(); got != want {
		t.Fatalf("GET with a padded master switch=%+v, want %+v", got, want)
	}
	t.Setenv(EnvMemoryLab, "1")
	want.QualityReport, want.UniqueProjectAlias = true, true
	if got := get(); got != want {
		t.Fatalf("GET after changing the environment=%+v, want the effective legacy snapshot %+v", got, want)
	}
	if _, found := store.Raw(SettingsKey); found {
		t.Fatal("GET without a document persisted a settings document")
	}
	if QualityReportEnabled(false) {
		t.Fatal("GET without a document published the legacy snapshot as a saved override")
	}

	// The client keeps the echoed switches and flips only one, then saves the whole snapshot.
	flipped := want
	flipped.BudgetFairness = true
	if got := put(flipped); got != flipped {
		t.Fatalf("PUT echoed snapshot=%+v, want %+v", got, flipped)
	}
	raw, found := store.Raw(SettingsKey)
	var stored assistantwire.MemoryQualitySettings
	if !found || json.Unmarshal(raw, &stored) != nil || stored != flipped {
		t.Fatalf("stored document=%+v found=%v, want %+v", stored, found, flipped)
	}
	if got := get(); got != flipped {
		t.Fatalf("GET after saving=%+v, want %+v", got, flipped)
	}
	if !QualityReportEnabled(false) || !UniqueProjectAliasEnabled(false) || !BudgetFairnessEnabled(false) {
		t.Fatal("the saved snapshot did not take effect")
	}

	// An explicit save wins over the still-enabled legacy gates and stays reversible.
	off := assistantwire.MemoryQualitySettings{}
	if got := put(off); got != off {
		t.Fatalf("all-off PUT=%+v, want %+v", got, off)
	}
	if got := get(); got != off {
		t.Fatalf("GET after all-off PUT=%+v, want %+v", got, off)
	}
	if QualityReportEnabled(true) || UniqueProjectAliasEnabled(true) || BudgetFairnessEnabled(true) {
		t.Fatal("an explicit false did not override the enabled legacy gates")
	}
}

func TestSettingsHTTPWithoutDocumentAndNoLegacyEnvironmentIsAllOff(t *testing.T) {
	setLegacyEnv(t, map[string]string{})
	t.Cleanup(func() { _ = Load(t.Context(), nil) })
	for _, store := range []Store{platformtest.NewBase(t).MemStore(), nil} {
		mux := http.NewServeMux()
		serveHTTP(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) }, func() Store { return store })
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/memory/settings", nil))
		var got assistantwire.MemoryQualitySettings
		if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil ||
			got != (assistantwire.MemoryQualitySettings{}) {
			t.Fatalf("GET without document or environment status=%d settings=%+v body=%s", recorder.Code, got, recorder.Body.String())
		}
	}
}

func TestConcurrentSettingsHTTPAndControlReads(t *testing.T) {
	store := platformtest.NewBase(t).MemStore()
	mux := http.NewServeMux()
	serveHTTP(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) }, func() Store { return store })
	setLegacyEnv(t, map[string]string{EnvMemoryLab: "1", EnvQualityReport: "1", envBudgetFairness: "1"})
	t.Cleanup(func() {
		setLegacyEnv(t, map[string]string{})
		_ = Load(t.Context(), nil)
	})

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				recorder := httptest.NewRecorder()
				mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/memory/settings", nil))
				if recorder.Code != http.StatusOK {
					t.Errorf("GET status=%d", recorder.Code)
					return
				}
				_ = QualityReportEnabled(false)
				_ = BudgetFairnessEnabled(false)
				_ = WeightedLexicalRankingEnabled(false)
			}
		}()
	}
	for i := range 50 {
		encoded, err := json.Marshal(assistantwire.MemoryQualitySettings{QualityReport: i%2 == 0, BudgetFairness: i%2 == 0})
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/api/v1/assistant/memory/settings", strings.NewReader(string(encoded))))
		if recorder.Code != http.StatusOK {
			t.Fatalf("PUT status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	}
	wg.Wait()
}
