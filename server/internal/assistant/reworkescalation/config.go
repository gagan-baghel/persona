package reworkescalation

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// SettingKey is the single JSON settings document for the opt-in ladder. It is stored like other structured
// assistant settings and read by the root; the master switch inside defaults off, so an absent document changes
// nothing.
const SettingKey = "assistant.rework_escalation"

// Config is the validated ladder configuration. Its fields are unexported on purpose: the domain guard counts
// exported records, and the root only needs the typed accessors below.
type Config struct {
	enabled       bool
	idleFailure   bool
	topAction     string
	excludedKinds []string
	ladders       map[string][]string // tier handle -> normalized cells; absent tier means DefaultLadder
}

// DefaultConfig is the off-by-default configuration the feature ships with.
func DefaultConfig() Config {
	return Config{enabled: false, idleFailure: DefaultIdleFailure, topAction: DefaultTopAction,
		excludedKinds: slices.Clone(DefaultExcludedKinds), ladders: map[string][]string{}}
}

// Enabled reports the master switch.
func (c Config) Enabled() bool { return c.enabled }

// IdleFailure reports whether an idle/no-progress stall counts as one failure.
func (c Config) IdleFailure() bool { return c.idleFailure }

// TopAction is what happens once the ladder's cells are exhausted: retry_top (default) or owner.
func (c Config) TopAction() string {
	if c.topAction == TopOwner {
		return TopOwner
	}
	return DefaultTopAction
}

// ExcludedKinds returns the rework kinds that do not advance the ladder.
func (c Config) ExcludedKinds() []string { return slices.Clone(c.excludedKinds) }

// Ladder returns the normalized cells for tier (its aliases are resolved by the caller to a canonical handle first);
// a tier without an explicit ladder gets the default.
func (c Config) Ladder(tier string) []string {
	if l, ok := c.ladders[strings.TrimSpace(tier)]; ok {
		return slices.Clone(l)
	}
	return slices.Clone(DefaultLadder)
}

// Counts reports whether kind advances the ladder under this config.
func (c Config) Counts(kind string) bool {
	return CountsTowardLadder(kind, c.excludedKinds)
}

// rawConfig is the wire/JSON shape.
type rawConfig struct {
	Enabled     *bool               `json:"enabled"`
	IdleFailure *bool               `json:"idle_failure"`
	TopAction   string              `json:"top_action"`
	Excluded    []string            `json:"excluded_kinds"`
	Ladders     map[string][]string `json:"ladders"`
}

// Parse validates a stored JSON document. Empty/null bytes yield the default (off) config. Unknown action cells or
// kinds are rejected so a bad save never silently changes escalation.
func Parse(raw json.RawMessage) (Config, error) {
	cfg := DefaultConfig()
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return cfg, nil
	}
	var rawCfg rawConfig
	if err := json.Unmarshal(raw, &rawCfg); err != nil {
		return Config{}, fmt.Errorf("rework escalation config: %w", err)
	}
	if rawCfg.Enabled != nil {
		cfg.enabled = *rawCfg.Enabled
	}
	if rawCfg.IdleFailure != nil {
		cfg.idleFailure = *rawCfg.IdleFailure
	}
	switch strings.TrimSpace(rawCfg.TopAction) {
	case "", TopRetryTop:
		cfg.topAction = TopRetryTop
	case TopOwner:
		cfg.topAction = TopOwner
	default:
		return Config{}, fmt.Errorf("rework escalation: top_action must be %q or %q", TopRetryTop, TopOwner)
	}
	if rawCfg.Excluded != nil {
		for _, k := range rawCfg.Excluded {
			k = strings.TrimSpace(k)
			if !validKind(k) {
				return Config{}, fmt.Errorf("rework escalation: excluded_kinds has unknown kind %q", k)
			}
		}
		cfg.excludedKinds = rawCfg.Excluded
	}
	if len(rawCfg.Ladders) > 0 {
		cfg.ladders = make(map[string][]string, len(rawCfg.Ladders))
		for tier, cells := range rawCfg.Ladders {
			tier = strings.TrimSpace(tier)
			if tier == "" {
				return Config{}, fmt.Errorf("rework escalation: a ladder needs a tier name")
			}
			norm, ok := NormalizeLadder(cells)
			if !ok {
				return Config{}, fmt.Errorf("rework escalation: ladder for tier %q has an invalid action or is too long", tier)
			}
			cfg.ladders[tier] = norm
		}
	}
	return cfg, nil
}

// validKind mirrors taskapp's closed rework_kind set without importing the root-facing package cycle.
func validKind(k string) bool {
	switch k {
	case "", "external_input", "substantive_new", "repeated_error", "low_roi_edge":
		return true
	default:
		return false
	}
}

// SettingStore is the narrow read the config needs; platform.Store satisfies it.
type SettingStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
}

// Document reads the raw stored settings document, normalizing a missing/null/empty value to an empty object. The
// settings tool and the Web route share this read shape so both report the same default-off document.
func Document(ctx context.Context, st SettingStore) (json.RawMessage, error) {
	if st == nil {
		return json.RawMessage(`{}`), nil
	}
	var raw json.RawMessage
	found, err := st.Setting(ctx, SettingKey, &raw)
	if err != nil {
		return nil, err
	}
	if !found || len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return json.RawMessage(`{}`), nil
	}
	return raw, nil
}

// Equal reports whether two validated configurations resolve to the same ladder. It lets a settings write skip
// a redundant approval when the submitted document differs only in formatting or omitted default fields.
func Equal(a, b Config) bool {
	return a.enabled == b.enabled &&
		a.idleFailure == b.idleFailure &&
		a.topAction == b.topAction &&
		slices.Equal(a.excludedKinds, b.excludedKinds) &&
		maps.EqualFunc(a.ladders, b.ladders, func(x, y []string) bool { return slices.Equal(x, y) })
}

// Load reads and validates the stored document. A missing document or a nil store yields the off default; a
// corrupt document is returned as an error so the caller fails closed (no escalation) rather than guessing.
func Load(ctx context.Context, st SettingStore) (Config, error) {
	cfg := DefaultConfig()
	if st == nil {
		return cfg, nil
	}
	var raw json.RawMessage
	found, err := st.Setting(ctx, SettingKey, &raw)
	if err != nil || !found {
		return cfg, err
	}
	return Parse(raw)
}
