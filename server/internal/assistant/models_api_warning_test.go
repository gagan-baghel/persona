//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestClaudeAPIWarningExcludesClientAndPreviewsWithoutCredentials(t *testing.T) {
	s, _, _ := modelService(t)
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "proxy", Kind: "launcher", BaseURL: "http://localhost:12345", Model: "claude-example"}, KeySealed: "invalid-must-not-be-opened"})
	ctx := context.Background()
	if got := s.models().BindingAPIWarning(ctx, "launcher", ModelBinding{Provider: "launcher.proxy"}); got != "" {
		t.Fatal(got)
	}
	if got := s.models().BindingAPIWarning(ctx, "api", ModelBinding{Provider: "launcher.claude", Model: "claude-example"}); got != "" {
		t.Fatal(got)
	}
	if got := s.models().BindingAPIWarning(ctx, "api", ModelBinding{Provider: "launcher.proxy"}); got == "" {
		t.Fatal("background Messages launcher lost warning")
	}
	for _, body := range []string{`{"name":"proxy"}`, `{"base_url":"https://api.anthropic.com","model":"alias"}`, `{"purpose":"kb","binding":{"provider":"launcher.proxy"}}`} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/launchers/api-risk", strings.NewReader(body)))
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || out["api_warning"] == "" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "invalid-must") {
			t.Fatal("credential leaked")
		}
	}
}

func TestClaudeAPIWarningSettingsApprovalAndReceipt(t *testing.T) {
	s, _, _ := modelService(t)
	putModelGroupProviders(t, s, "https://api.anthropic.com")
	setModel(t, s, "kb", ModelBinding{Provider: "launcher.old-provider"})
	p, err := s.setModelGroupProvider(t.Context(), "kb", json.RawMessage(`"launcher.new-provider"`))
	if err != nil {
		t.Fatal(err)
	}
	card := p.card(i18n.En)
	if !strings.Contains(card, "account") || !strings.Contains(card, "OAuth") {
		t.Fatal(card)
	}
	readback, err := p.apply(t.Context())
	if err != nil || !strings.Contains(readback, `"api_warning"`) || !strings.Contains(readback, "OAuth") {
		t.Fatalf("%s %v", readback, err)
	}
}

func TestCacheKeepaliveExplicitChoices(t *testing.T) {
	if cacheKeepaliveOf(Settings{}).Enabled {
		t.Fatal("untouched settings must be off")
	}
	for _, value := range []bool{false, true} {
		if got := cacheKeepaliveOf(Settings{CacheKeepalive: &value}); got.Enabled != value {
			t.Fatalf("explicit %v lost", value)
		}
	}
}
