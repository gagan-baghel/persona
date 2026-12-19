package models

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

type reviewPlanHost struct {
	*reviewCodeHost
	profileChanges int
}

func (h *reviewPlanHost) ProfileChanged(context.Context) {
	h.profileChanges++
}

func newReviewPlanComponent(t *testing.T) (*Component, *reviewPlanHost) {
	t.Helper()
	_, baseHost := newReviewCodeComponent(t)
	h := &reviewPlanHost{reviewCodeHost: baseHost}
	h.mux = http.NewServeMux()
	c := New(h)
	c.SetModelsSecret(secretkey.New(filepath.Join(t.TempDir(), "key")))
	c.models.Zshrc = map[string][]proto.Launcher{"server": {}}
	c.discoveredAllowAll = true
	c.ModelConfigRoutes()
	return c, h
}

func TestReviewPlanPurposeRegistrationAndLocales(t *testing.T) {
	if slices.Contains(ModelCategoryIDs, PurposeReviewPlan) {
		t.Fatalf("%s must not be in ModelCategoryIDs", PurposeReviewPlan)
	}
	if !slices.Contains(ModelConfigIDs, PurposeReviewPlan) {
		t.Fatalf("%s missing from ModelConfigIDs: %v", PurposeReviewPlan, ModelConfigIDs)
	}
	if OwnModelRecord(PurposeReviewPlan) {
		t.Fatalf("%s must not be in OwnModelRecord", PurposeReviewPlan)
	}
	var found *ModelPurpose
	for i := range ModelPurposes {
		if ModelPurposes[i].ID == PurposeReviewPlan {
			found = &ModelPurposes[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("%s not registered in ModelPurposes", PurposeReviewPlan)
	}
	if found.Parent != "" || found.Group != "group_agents" || found.Kind != "api" || len(found.Uses) == 0 {
		t.Fatalf("unexpected purpose definition: %+v", *found)
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		loc := found.Localized(lang)
		if loc.Name == "" || strings.Contains(loc.Name, "name_review_plan") {
			t.Errorf("%s: missing name_review_plan: %q", lang, loc.Name)
		}
		if loc.Description == "" || strings.Contains(loc.Description, "desc_review_plan") {
			t.Errorf("%s: missing desc_review_plan: %q", lang, loc.Description)
		}
		lower := strings.ToLower(loc.Description)
		for _, forbid := range []string{"claude", "opus", "sonnet", "haiku", "fable", "gpt"} {
			if strings.Contains(lower, forbid) {
				t.Errorf("%s: desc_review_plan must not name model %q: %q", lang, forbid, loc.Description)
			}
		}
		if len(loc.Uses) == 0 || loc.Uses[0].Name == "" || strings.Contains(loc.Uses[0].Name, "use_review_plan") {
			t.Errorf("%s: missing use_review_plan: %+v", lang, loc.Uses)
		}
	}
}

func TestReviewPlanOptInNeverFallsBackToLegacyOrFallbackAPI(t *testing.T) {
	c, h := newReviewPlanComponent(t)
	ctx := t.Context()

	// Configure BOTH legacy.ai AND a keyed direct API provider (which FallbackAPIProvider would otherwise pick).
	h.base.SetHello(assistantwire.Hello{
		Locale: string(i18n.En),
		Models: assistantwire.HubModels{
			AI: ai.Config{API: "messages", BaseURL: "https://legacy.example.invalid", APIKey: "legacy-key", Model: "legacy-model"},
		},
	})
	key, err := c.SealKey("direct-secret")
	if err != nil {
		t.Fatal(err)
	}
	stored := []StoredLauncher{
		{
			ManagedLauncher: proto.ManagedLauncher{
				Kind:    "api",
				API:     "responses",
				Name:    "direct-api",
				BaseURL: "https://api.example.invalid",
				Model:   "reviewer-v1",
				Models:  []proto.ProviderModel{{ID: "reviewer-v1", MaxOutputTokens: 6144}},
			},
			KeySealed: key,
		},
	}
	if err := h.Store().PutSetting(ctx, LaunchersManagedKey, stored); err != nil {
		t.Fatal(err)
	}

	if fb := c.FallbackAPIProvider(ctx); fb != "direct-api" {
		t.Fatalf("expected FallbackAPIProvider=direct-api, got %q", fb)
	}

	// Default review.plan must stay strictly empty (disabled) with status ModelUnverified.
	binding, err := c.ResolveModel(ctx, PurposeReviewPlan)
	if err != nil {
		t.Fatal(err)
	}
	if binding != (assistantwire.ModelBinding{}) {
		t.Fatalf("unconfigured review.plan fell back to %+v, want empty", binding)
	}
	p, err := c.ModelPurpose(ctx, PurposeReviewPlan, c.ModelProviders(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if p.Effective != (assistantwire.ModelBinding{}) || p.Status != ModelUnverified || p.InheritedFrom != "" || p.EffectiveResolved != nil {
		t.Fatalf("empty review.plan purpose = %+v", p)
	}

	// ApiConfig populates ModelMaxOutputTokens from the provider catalog.
	cfg, err := c.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.direct-api", Model: "reviewer-v1"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ModelMaxOutputTokens != 6144 {
		t.Fatalf("ApiConfig ModelMaxOutputTokens = %d, want 6144", cfg.ModelMaxOutputTokens)
	}
}

func TestReviewPlanProviderCompatibilityAndProfileNotification(t *testing.T) {
	c, h := newReviewPlanComponent(t)
	ctx := t.Context()

	h.base.SetHello(assistantwire.Hello{
		Locale: string(i18n.En),
		Models: assistantwire.HubModels{
			AI:       ai.Config{API: "messages", BaseURL: "https://legacy-keyed.example.invalid", APIKey: "k", Model: "m1"},
			TriageAI: &ai.Config{API: "messages", BaseURL: "https://legacy-nokey.example.invalid", Model: "m2"},
		},
	})
	c.models.Zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "codex", Agent: "codex", Source: "zshrc"},
			{Name: "agy", Agent: "agy", Source: proto.HostAgy, BuiltinCompanion: true, Assistant: true},
		},
	}
	key, err := c.SealKey("secret-key")
	if err != nil {
		t.Fatal(err)
	}
	stored := []StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Kind: "api", API: "messages", Name: "api-msg", BaseURL: "https://m.example.invalid", Model: "m-msg"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "api", API: "responses", Name: "api-resp", BaseURL: "https://r.example.invalid", Model: "m-resp"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "api", API: "chat", Name: "api-chat", BaseURL: "https://c.example.invalid", Model: "m-chat"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "launcher", API: "messages", Name: "managed-msg-keyed", BaseURL: "https://lm.example.invalid", Model: "m-lm"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "launcher", API: "messages", Name: "managed-msg-nokey", BaseURL: "https://lm2.example.invalid", Model: "m-lm2"}},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "launcher", API: "responses", Name: "managed-resp-launcher", BaseURL: "https://lr.example.invalid", Model: "m-lr"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "launcher", Name: "managed-cli-only", Agent: "codex"}},
	}
	if err := h.Store().PutSetting(ctx, LaunchersManagedKey, stored); err != nil {
		t.Fatal(err)
	}

	providers := c.ModelProviders(ctx)
	// Add an explicit unkeyed legacy provider to confirm HasKey filtering.
	providers = append(providers,
		ModelProvider{ID: "legacy.nokey", Name: "Legacy no key", Kind: "api", API: "messages", HasKey: false},
		ModelProvider{ID: "launcher.claude-desktop", Name: "Claude desktop", Kind: "launcher", Source: proto.SourceClaudeDesktop, Agent: "claude"},
	)

	p, err := c.ModelPurpose(ctx, PurposeReviewPlan, providers)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"legacy.ai", "launcher.api-msg", "launcher.api-resp", "launcher.api-chat", "launcher.managed-msg-keyed"} {
		if !slices.Contains(p.ProviderIDs, want) {
			t.Errorf("expected direct HTTP API provider %s in ProviderIDs, got %v", want, p.ProviderIDs)
		}
	}
	for _, forbid := range []string{
		"legacy.nokey", "launcher.claude", "launcher.codex", "launcher.agy",
		"launcher.managed-msg-nokey", "launcher.managed-resp-launcher",
		"launcher.managed-cli-only", "launcher.claude-desktop",
	} {
		if slices.Contains(p.ProviderIDs, forbid) {
			t.Errorf("provider %s must be refused for review.plan: %v", forbid, p.ProviderIDs)
		}
	}

	// PATCH with pure CLI launcher fails with 400 and does NOT notify ProfileChanged.
	w := h.do(http.MethodPatch, "/api/v1/model-config/purposes/review.plan", `{"revision":0,"provider":"launcher.codex"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("CLI launcher patch = %d %s, want 400", w.Code, w.Body.String())
	}
	if h.profileChanges != 0 {
		t.Fatalf("failed patch triggered ProfileChanged %d times", h.profileChanges)
	}

	// PATCH with direct API provider succeeds and notifies ProfileChanged (triggers MCP tools list update).
	w = h.do(http.MethodPatch, "/api/v1/model-config/purposes/review.plan", `{"revision":0,"provider":"launcher.api-resp","model":"m-resp"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("valid API patch = %d %s", w.Code, w.Body.String())
	}
	if h.profileChanges != 1 {
		t.Fatalf("save patch ProfileChanged = %d, want 1", h.profileChanges)
	}
	var saved struct {
		Purpose ModelPurpose `json:"purpose"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Purpose.Effective.Provider != "launcher.api-resp" || saved.Purpose.Effective.Model != "m-resp" {
		t.Fatalf("saved review.plan = %+v", saved.Purpose)
	}

	// Clearing back to null succeeds, returns empty opt-in state, and notifies ProfileChanged again.
	w = h.do(http.MethodPatch, "/api/v1/model-config/purposes/review.plan", `{"revision":1,"provider":null}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear patch = %d %s", w.Code, w.Body.String())
	}
	if h.profileChanges != 2 {
		t.Fatalf("clear patch ProfileChanged = %d, want 2", h.profileChanges)
	}
	var cleared struct {
		Purpose ModelPurpose `json:"purpose"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Purpose.Effective != (assistantwire.ModelBinding{}) || cleared.Purpose.Status != ModelUnverified {
		t.Fatalf("cleared review.plan = %+v", cleared.Purpose)
	}
}
