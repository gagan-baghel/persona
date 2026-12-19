package inboxrun

import (
	"context"
	"encoding/json"
	"sort"
	"time"
)

// KV is the narrow settings store the component needs (platform.Store satisfies
// it). It keeps the component away from the root Service and its large surface.
type KV interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// LoadConfig reads the automation registration; a missing key is the zero
// (off) config. A corrupt document is returned as an error so callers fail
// closed rather than running with an unknown registration.
func LoadConfig(ctx context.Context, kv KV) (Config, error) {
	var raw json.RawMessage
	if kv == nil {
		return Config{}, nil
	}
	ok, err := kv.Setting(ctx, ConfigKey, &raw)
	if err != nil {
		return Config{}, err
	}
	if !ok || len(raw) == 0 {
		return Config{}, nil
	}
	return DecodeConfig(raw)
}

// SaveConfig validates and persists the registration.
func SaveConfig(ctx context.Context, kv KV, cfg Config) error {
	NormalizeConfig(&cfg)
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	return kv.PutSetting(ctx, ConfigKey, cfg)
}

// LoadAudit reads the ring; a missing key is an empty log.
func LoadAudit(ctx context.Context, kv KV) (AuditLog, error) {
	var log AuditLog
	if kv == nil {
		return log, nil
	}
	ok, err := kv.Setting(ctx, AuditKey, &log)
	if err != nil {
		return AuditLog{}, err
	}
	if !ok {
		return AuditLog{}, nil
	}
	return log, nil
}

// AppendAudit adds one entry newest-first, trims to MaxAuditEntries and
// persists. A write error is returned; callers log it but must not fail the
// automation action because the audit is best-effort after the fact.
func AppendAudit(ctx context.Context, kv KV, e AuditEntry) error {
	if e.At == "" {
		e.At = time.Now().UTC().Format(time.RFC3339)
	}
	log, err := LoadAudit(ctx, kv)
	if err != nil {
		return err
	}
	log.Entries = append([]AuditEntry{e}, log.Entries...)
	if len(log.Entries) > MaxAuditEntries {
		log.Entries = log.Entries[:MaxAuditEntries]
	}
	if kv == nil {
		return nil
	}
	return kv.PutSetting(ctx, AuditKey, log)
}

// LastRunTimes returns the latest source_run timestamp per source id.
func LastRunTimes(ctx context.Context, kv KV) map[string]time.Time {
	log, err := LoadAudit(ctx, kv)
	if err != nil {
		return map[string]time.Time{}
	}
	out := map[string]time.Time{}
	for _, e := range log.Entries {
		if e.Kind != "source_run" {
			continue
		}
		t, err := time.Parse(time.RFC3339, e.At)
		if err != nil {
			continue
		}
		if cur, ok := out[e.RefID]; !ok || t.After(cur) {
			out[e.RefID] = t
		}
	}
	return out
}

// RecentAudit returns entries newest-first (the ring is stored that way).
func RecentAudit(ctx context.Context, kv KV, limit int) ([]AuditEntry, error) {
	log, err := LoadAudit(ctx, kv)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > len(log.Entries) {
		limit = len(log.Entries)
	}
	out := append([]AuditEntry(nil), log.Entries[:limit]...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out, nil
}

// MustJSON is a small helper for tests and detail fields.
func MustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
