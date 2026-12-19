package inboxrun

import (
	"context"
	"encoding/json"
	"fmt"
)

// ConfigJSON returns the persisted registration as compact JSON for get.
func ConfigJSON(ctx context.Context, kv KV) (string, error) {
	c, err := LoadConfig(ctx, kv)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// PrepareConfig validates raw JSON and returns the normalized config to save.
func PrepareConfig(raw json.RawMessage) (Config, error) {
	c, err := DecodeConfig(raw)
	if err != nil {
		return Config{}, err
	}
	if err := ValidateConfig(c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// SavePrepared persists an already validated config.
func SavePrepared(ctx context.Context, kv KV, c Config) error { return SaveConfig(ctx, kv, c) }

// AuditJSON returns the newest audit entries as JSON for the read-only setting.
func AuditJSON(ctx context.Context, kv KV, limit int) (string, error) {
	e, err := RecentAudit(ctx, kv, limit)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// CardSummary is the phone-confirmation card text suffix.
func CardSummary(c Config) string {
	return fmt.Sprintf("%d source(s), %d script(s), %d rule(s)", len(c.Sources), len(c.Scripts), len(c.Rules))
}
