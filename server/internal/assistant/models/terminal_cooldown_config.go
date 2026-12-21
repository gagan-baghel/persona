package models

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/i18n"
)

// terminalCooldownSetting is the stored shape of ModelTerminalCooldownKey. Every field is optional so the original
// {"cooldown":"15m"} value keeps decoding to the defaults. Bool fields are pointers to tell "absent" (keep the
// default / merged value) from an explicit false on PUT.
type terminalCooldownSetting struct {
	// Cooldown is a Go duration string ("15m", "90s"); empty keeps the default.
	Cooldown string `json:"cooldown,omitempty"`
	// Enabled gates new trips and the routing gate. Default true.
	Enabled *bool `json:"enabled,omitempty"`
	// Match is terminalCooldownMatchStrict (default) or terminalCooldownMatchBroad.
	Match string `json:"match,omitempty"`
	// Notify sends the owner one reminder per cooldown period. Default true.
	Notify *bool `json:"notify,omitempty"`
}

// terminalCooldownConfig is the resolved, cached setting the trigger path reads.
type terminalCooldownConfig struct {
	Duration time.Duration
	Enabled  bool
	Match    string
	Notify   bool
}

func defaultTerminalCooldownConfig() terminalCooldownConfig {
	return terminalCooldownConfig{
		Duration: ModelTerminalCooldownDefault,
		Enabled:  true,
		Match:    terminalCooldownMatchStrict,
		Notify:   true,
	}
}

// loaded reports whether a resolved snapshot exists. Duration is always positive in a real snapshot, so it
// doubles as the zero-value marker without another Component field.
func (c terminalCooldownConfig) loaded() bool { return c.Duration > 0 }

// mergeTerminalCooldownSetting overlays a stored/requested setting on top of the defaults (or an existing snapshot
// for a partial PUT). Absent fields keep the base value; an explicitly empty cooldown likewise keeps it.
func mergeTerminalCooldownSetting(base terminalCooldownConfig, s terminalCooldownSetting) terminalCooldownConfig {
	out := base
	if d := parseTerminalCooldown(s.Cooldown); strings.TrimSpace(s.Cooldown) != "" {
		out.Duration = d
	}
	if s.Enabled != nil {
		out.Enabled = *s.Enabled
	}
	if m := strings.TrimSpace(s.Match); m != "" {
		out.Match = normalizeTerminalCooldownMatch(m)
	}
	if s.Notify != nil {
		out.Notify = *s.Notify
	}
	return out
}

// terminalCooldownSnapshot resolves the active configuration: the operator env override wins for the term, then the
// stored hub setting (cached briefly), then built-in defaults. A read/decode failure keeps the last good resolved
// value or the default, so a database blip never disables protection. The resolved gate is applied to the book so a
// config refresh releases or restores routing immediately.
func (c *Component) terminalCooldownSnapshot(ctx context.Context) terminalCooldownConfig {
	now := time.Now()
	c.terminalCfgMu.Lock()
	fresh := !c.terminalCfgAt.IsZero() && now.Sub(c.terminalCfgAt) < modelTerminalConfigTTL
	cfg := c.terminalCfg
	c.terminalCfgMu.Unlock()
	if !fresh {
		c.terminalCfgMu.Lock()
		lastGood := c.terminalCfg
		c.terminalCfgMu.Unlock()
		cfg = defaultTerminalCooldownConfig()
		if st := c.host.Store(); st != nil {
			var saved terminalCooldownSetting
			found, err := MemoSetting(ctx, st, ModelTerminalCooldownKey, &saved)
			switch {
			case err != nil:
				// A database blip must not flip the owner's switches (e.g. re-enable a disabled cooldown): keep
				// the last good resolved snapshot when one exists.
				if lastGood.loaded() {
					cfg = lastGood
				}
			case found:
				cfg = mergeTerminalCooldownSetting(cfg, saved)
			}
		} else if lastGood.loaded() {
			cfg = lastGood
		}
		c.terminalCfgMu.Lock()
		c.terminalCfgAt = now
		c.terminalCfg = cfg
		c.terminalCfgMu.Unlock()
	}
	// The operator env override is read on every call and wins for the term, exactly as before; it does not affect
	// the cached switch/match/notify fields.
	if d := terminalCooldownFromEnv(); d > 0 {
		cfg.Duration = d
	}
	c.applyTerminalCooldownConfig(cfg)
	return cfg
}

func (c *Component) applyTerminalCooldownConfig(cfg terminalCooldownConfig) {
	c.terminalCooldown.Configure(cfg.Duration, cfg.Enabled)
}

// terminalCooldownDuration resolves just the active term for the existing call sites and route responses.
func (c *Component) terminalCooldownDuration(ctx context.Context) time.Duration {
	return c.terminalCooldownSnapshot(ctx).Duration
}

// registerTerminalCooldownRoutes exposes the configurable terminal model-unavailable cooldown alongside the other
// /api/v1/model-config routes. The term is also set through the hub setting key directly and the
// PERSONA_MODEL_TERMINAL_COOLDOWN operator override.
func (c *Component) registerTerminalCooldownRoutes() {
	c.host.Handle("GET /api/v1/model-config/terminal-cooldown", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		cfg := c.terminalCooldownSnapshot(r.Context())
		apierr.WriteJSON(w, terminalCooldownResponse(cfg))
	})
	c.host.Handle("PUT /api/v1/model-config/terminal-cooldown", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		if c.host.Store() == nil {
			apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-models.err_no_database"))
			return
		}
		// The persona_settings binding shares this exact preparation so the HTTP route and the tool cannot
		// drift in validation, merge or persistence.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<10))
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		change, err := c.PrepareTerminalCooldown(r.Context(), body)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if !change.Unchanged() {
			if _, err := change.Apply(r.Context()); err != nil {
				apierr.Write(w, http.StatusInternalServerError, err)
				return
			}
		}
		// Respond with the persisted resolved config, not a fresh snapshot: the operator env override wins only for
		// the trigger term and must not rewrite the PUT body, matching the route's original response.
		apierr.WriteJSON(w, terminalCooldownResponse(change.Config()))
	})
}

// terminalCooldownResponse is the GET/PUT body. Cooldown is the Go duration string the setting stores;
// cooldown_seconds is the numeric form clients use for controls.
func terminalCooldownResponse(cfg terminalCooldownConfig) map[string]any {
	return map[string]any{
		"cooldown":         cfg.Duration.String(),
		"cooldown_seconds": int64(cfg.Duration / time.Second),
		"enabled":          cfg.Enabled,
		"match":            cfg.Match,
		"notify":           cfg.Notify,
	}
}
