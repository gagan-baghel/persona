package models

import (
	"context"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/models/fallback"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// claudeAPIWarning describes a possible account risk, not proof of upstream credentials.
// Gateway keys can mask subscription OAuth. Model aliases can make this heuristic miss a route.
func claudeAPIWarning(l i18n.Lang, base, model string) string {
	if !strings.Contains(strings.ToLower(model), "claude") && !proto.AnthropicAPI(base) {
		return ""
	}
	return i18n.T(l, "assistant-models.claude_api_warning")
}

func (s *Component) BindingAPIWarning(ctx context.Context, kind string, b assistantwire.ModelBinding) string {
	if kind != "api" {
		return ""
	}
	if strings.HasPrefix(b.Provider, "legacy.") {
		c := s.legacyModelConfig(ctx, b.Provider)
		model := b.Model
		if model == "" {
			model = c.Model
		}
		return claudeAPIWarning(s.RequestCtxLang(ctx), c.BaseURL, model)
	}
	if name, ok := strings.CutPrefix(b.Provider, "launcher."); ok {
		stored := s.StoredLaunchers(ctx)
		for _, p := range stored {
			if p.Name != name {
				continue
			}
			if p.Kind == proto.KindFallback {
				for _, t := range fallback.Expand(managedLaunchersOf(stored), name, b.Model, b.Effort) {
					if w := s.BindingAPIWarning(ctx, kind, assistantwire.ModelBinding{Provider: t.Provider, Model: t.Model, Effort: t.Effort}); w != "" {
						return w
					}
				}
				return ""
			}
			if p.BaseURL == "" || (p.Kind != "api" && !MessagesAPI(p.API)) {
				continue
			}
			model := b.Model
			if model == "" {
				model = p.Model
			}
			if resolved, err := resolveAPITierAlias(p, model); err == nil {
				model = resolved
			}
			return claudeAPIWarning(s.RequestCtxLang(ctx), p.LaunchBaseURL(), model)
		}
	}
	return ""
}

// apiRiskRoute previews notices before saving or probing. No key is accepted or opened,
// no network request is sent to the provider, and nothing is persisted.
func (c *Component) apiRiskRoute() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Purpose string                     `json:"purpose"`
			Binding assistantwire.ModelBinding `json:"binding"`
			Name    string                     `json:"name"`
			BaseURL string                     `json:"base_url"`
			Model   string                     `json:"model"`
			Preset  string                     `json:"preset"`
		}
		if err := decodeBody(w, r, &in, 1<<20); err != nil {
			writeBodyErr(w, err, i18n.Err("assistant-models_probe.err_bad_request"))
			return
		}
		ctx := r.Context()
		warning := ""
		if in.Purpose != "" {
			p, err := c.ModelPurposeDef(ctx, in.Purpose)
			if err == nil {
				warning = c.BindingAPIWarning(ctx, p.Kind, in.Binding)
			}
		} else {
			base, model := in.BaseURL, in.Model
			if in.Preset != "" {
				if p, ok := c.PresetByID(ctx, in.Preset); ok {
					if base == "" {
						base = p.BaseURL
					}
					if model == "" {
						model = PresetModel(p)
					}
				}
			}
			if in.Name != "" {
				for _, p := range c.StoredLaunchers(ctx) {
					if p.Name == in.Name {
						if base == "" {
							base = p.LaunchBaseURL()
						}
						if model == "" {
							model = p.Model
						}
						break
					}
				}
			}
			warning = claudeAPIWarning(c.RequestCtxLang(ctx), base, model)
		}
		apierr.WriteJSON(w, map[string]any{"api_warning": warning})
	}
}
