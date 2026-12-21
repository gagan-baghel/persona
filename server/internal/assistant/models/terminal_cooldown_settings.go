package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

// TerminalCooldownDocument returns the resolved terminal-cooldown configuration as JSON for the persona_settings
// get action. Unlike the raw stored document, every field is present with its effective default, so a caller reads
// the value actually in force (the operator duration override is applied on top, as the trigger path does).
func (c *Component) TerminalCooldownDocument(ctx context.Context) (string, error) {
	cfg := c.terminalCooldownSnapshot(ctx)
	raw, err := json.Marshal(terminalCooldownResponse(cfg))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// TerminalCooldownChange is a validated settings-tool edit. The root package adapts it into an ownChange; all
// validation and persistence stay in the models component. Its fields are unexported with accessors because the
// domain ratchet counts exported structs with exported fields as app-exported-record and the models group only
// shrinks that count.
type TerminalCooldownChange struct {
	before    string
	after     string
	cfg       terminalCooldownConfig
	unchanged bool
	cardText  func(l i18n.Lang) string
	apply     func(ctx context.Context) (string, error)
}

func (c *TerminalCooldownChange) Before() string                 { return c.before }
func (c *TerminalCooldownChange) After() string                  { return c.after }
func (c *TerminalCooldownChange) Config() terminalCooldownConfig { return c.cfg }
func (c *TerminalCooldownChange) Unchanged() bool                { return c.unchanged }
func (c *TerminalCooldownChange) CardText(l i18n.Lang) string    { return c.cardText(l) }
func (c *TerminalCooldownChange) Apply(ctx context.Context) (string, error) {
	return c.apply(ctx)
}

// PrepareTerminalCooldown validates a sparse settings document exactly as the HTTP PUT route does, merges it over
// the stored value (or defaults), and prepares the persistence plus cache refresh. A semantically identical edit is
// reported unchanged so it raises no approval card.
func (c *Component) PrepareTerminalCooldown(ctx context.Context, raw json.RawMessage) (*TerminalCooldownChange, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("assistant.model_terminal_cooldown must be a JSON object")
	}
	var req terminalCooldownSetting
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	if raw := strings.TrimSpace(req.Cooldown); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, err
		}
		if d < modelTerminalCooldownMin || d > modelTerminalCooldownMax {
			return nil, i18n.Err("assistant-models.err_invalid_terminal_cooldown")
		}
	}
	if m := strings.TrimSpace(req.Match); m != "" && m != terminalCooldownMatchStrict && m != terminalCooldownMatchBroad {
		return nil, i18n.Err("assistant-models.err_invalid_terminal_cooldown_match")
	}
	st := c.host.Store()
	if st == nil {
		return nil, i18n.Err("assistant-models.err_no_database")
	}
	base := defaultTerminalCooldownConfig()
	var saved terminalCooldownSetting
	if found, err := st.Setting(ctx, ModelTerminalCooldownKey, &saved); err == nil && found {
		base = mergeTerminalCooldownSetting(base, saved)
	}
	before := base
	cfg := mergeTerminalCooldownSetting(base, req)
	persisted := terminalCooldownSetting{
		Cooldown: cfg.Duration.String(),
		Enabled:  &cfg.Enabled,
		Match:    cfg.Match,
		Notify:   &cfg.Notify,
	}
	afterRaw, err := json.Marshal(terminalCooldownResponse(cfg))
	if err != nil {
		return nil, err
	}
	beforeRaw, err := json.Marshal(terminalCooldownResponse(before))
	if err != nil {
		return nil, err
	}
	if terminalCooldownConfigEqual(before, cfg) {
		return &TerminalCooldownChange{before: string(beforeRaw), after: string(afterRaw), cfg: cfg, unchanged: true}, nil
	}
	return &TerminalCooldownChange{
		before: string(beforeRaw),
		after:  string(afterRaw),
		cfg:    cfg,
		cardText: func(l i18n.Lang) string {
			return i18n.T(l, "assistant-settings_tool.change_terminal_cooldown", i18n.Args{
				"changes": terminalCooldownChangeSummary(l, before, cfg),
			})
		},
		apply: func(ctx context.Context) (string, error) {
			if err := st.PutSetting(ctx, ModelTerminalCooldownKey, persisted); err != nil {
				return "", err
			}
			c.terminalCfgMu.Lock()
			c.terminalCfgAt = time.Time{}
			c.terminalCfg = terminalCooldownConfig{}
			c.terminalCfgMu.Unlock()
			c.applyTerminalCooldownConfig(cfg)
			return "assistant.model_terminal_cooldown saved; it applies to subsequent model-unavailable cooldowns", nil
		},
	}, nil
}

// terminalCooldownConfigEqual compares the resolved fields the switch owns. Duration is included so a cooldown-only
// edit is detected.
func terminalCooldownConfigEqual(a, b terminalCooldownConfig) bool {
	return a.Duration == b.Duration && a.Enabled == b.Enabled && a.Match == b.Match && a.Notify == b.Notify
}

// terminalCooldownChangeSummary lists only the fields that changed, as compact "field: before → after" segments.
// The approval card's structured preview carries the full JSON diff; this keeps the card line readable on a phone.
func terminalCooldownChangeSummary(l i18n.Lang, before, after terminalCooldownConfig) string {
	var parts []string
	onOff := func(on bool) string {
		if on {
			return i18n.T(l, "assistant-settings_tool.on")
		}
		return i18n.T(l, "assistant-settings_tool.off")
	}
	if before.Enabled != after.Enabled {
		parts = append(parts, fmt.Sprintf("enabled: %s → %s", onOff(before.Enabled), onOff(after.Enabled)))
	}
	if before.Match != after.Match {
		parts = append(parts, fmt.Sprintf("match: %s → %s", before.Match, after.Match))
	}
	if before.Notify != after.Notify {
		parts = append(parts, fmt.Sprintf("notify: %s → %s", onOff(before.Notify), onOff(after.Notify)))
	}
	if before.Duration != after.Duration {
		parts = append(parts, fmt.Sprintf("cooldown: %s → %s", before.Duration, after.Duration))
	}
	return strings.Join(parts, "; ")
}
