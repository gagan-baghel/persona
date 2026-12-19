package settings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/compaction"
)

type compactStore struct{ values map[string]any }

func (s *compactStore) Setting(_ context.Context, key string, out any) (bool, error) {
	v, ok := s.values[key]
	if !ok {
		return false, nil
	}
	switch p := out.(type) {
	case *string:
		if sv, ok := v.(string); ok {
			*p = sv
			return true, nil
		}
	case *int:
		if iv, ok := v.(int); ok {
			*p = iv
			return true, nil
		}
	}
	// Mirror db.DB.Setting's JSON decode for blob-shaped targets.
	raw, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false, err
	}
	return true, nil
}

func (s *compactStore) PutSetting(_ context.Context, key string, value any) error {
	s.values[key] = value
	return nil
}

func TestCompactReadDefaults(t *testing.T) {
	v := ReadCompact(context.Background(), &compactStore{values: map[string]any{}})
	if v.Mode != CompactInstructionsModeDefault || v.MaxBytes != DefaultCompactSummaryMaxBytes || v.Custom != "" {
		t.Fatalf("bad defaults: %+v", v)
	}
	if got := ReadCompact(context.Background(), nil); got.Mode != "default" || got.MaxBytes != 4096 {
		t.Fatalf("nil store must yield defaults: %+v", got)
	}
}

func TestCompactNormalizeMaxBytes(t *testing.T) {
	for _, tc := range []struct {
		n int
		p bool
		w int
	}{{0, false, 4096}, {0, true, 0}, {16384, true, 16384}, {100, true, 4096}, {99999, true, 4096}} {
		if got := NormalizeCompactSummaryMaxBytes(tc.n, tc.p); got != tc.w {
			t.Errorf("Normalize(%d,%v)=%d want %d", tc.n, tc.p, got, tc.w)
		}
	}
}

func TestCompactPrepareAndPersist(t *testing.T) {
	ctx := context.Background()
	st := &compactStore{values: map[string]any{}}

	mode, err := PrepareCompactSet(ctx, st, CompactInstructionsModeKey, json.RawMessage(`"none"`))
	if err != nil || !mode.changed || mode.after != "none" {
		t.Fatalf("prepare mode: %+v err=%v", mode, err)
	}
	if err := PersistCompactSet(ctx, st, mode); err != nil {
		t.Fatal(err)
	}
	if got := ReadCompact(ctx, st).Mode; got != "none" {
		t.Fatalf("persisted mode=%q", got)
	}

	zero, err := PrepareCompactSet(ctx, st, CompactSummaryMaxBytesKey, json.RawMessage(`0`))
	if err != nil || !zero.isInt || zero.intValue != 0 {
		t.Fatalf("prepare zero cap: %+v err=%v", zero, err)
	}
	if err := PersistCompactSet(ctx, st, zero); err != nil {
		t.Fatal(err)
	}
	if got := ReadCompact(ctx, st).MaxBytes; got != 0 {
		t.Fatalf("persisted cap=%d", got)
	}

	if _, err := PrepareCompactSet(ctx, st, CompactSummaryMaxBytesKey, json.RawMessage(`10`)); err == nil {
		t.Fatal("out-of-range cap must be rejected")
	}
	if _, err := PrepareCompactSet(ctx, st, CompactInstructionsModeKey, json.RawMessage(`"bogus"`)); err == nil {
		t.Fatal("bogus mode must be rejected")
	}
	custom, err := PrepareCompactSet(ctx, st, CompactInstructionsCustomKey, json.RawMessage(`"  RULE  "`))
	if err != nil || custom.After() != "RULE" {
		t.Fatalf("custom trim: %+v err=%v", custom, err)
	}
}

func TestCompactReadLegacyBlobFallback(t *testing.T) {
	// Only the old monolithic assistant blob carries the choice: it must still read back as none.
	st := &compactStore{values: map[string]any{
		"assistant": map[string]any{"compact_instructions_mode": "none"},
	}}
	if got := ReadCompact(context.Background(), st); got.Mode != CompactInstructionsModeNone {
		t.Fatalf("legacy-only mode = %q, want none (full %+v)", got.Mode, got)
	}
}

func TestCompactReadNewKeyWinsOverLegacyBlob(t *testing.T) {
	st := &compactStore{values: map[string]any{
		CompactInstructionsModeKey: "custom",
		"assistant":                map[string]any{"compact_instructions_mode": "none"},
	}}
	if got := ReadCompact(context.Background(), st); got.Mode != CompactInstructionsModeCustom {
		t.Fatalf("new key mode = %q, want custom", got.Mode)
	}
}

func TestCompactReadLegacyBlobAllFields(t *testing.T) {
	st := &compactStore{values: map[string]any{
		"assistant": map[string]any{
			"compact_instructions_mode":   "custom",
			"compact_instructions_custom": "use my rules",
			"compact_summary_max_bytes":   8192,
		},
	}}
	got := ReadCompact(context.Background(), st)
	if got.Mode != "custom" || got.Custom != "use my rules" || got.MaxBytes != 8192 {
		t.Fatalf("legacy fields not read: %+v", got)
	}

	// An explicit 0 ceiling in the legacy blob stays "no cap" rather than the 4096 default.
	st0 := &compactStore{values: map[string]any{
		"assistant": map[string]any{"compact_summary_max_bytes": 0},
	}}
	if got := ReadCompact(context.Background(), st0); got.MaxBytes != 0 {
		t.Fatalf("legacy zero cap = %d, want 0", got.MaxBytes)
	}
}

func TestCompactRenderDefaultClause(t *testing.T) {
	st := &compactStore{values: map[string]any{}}
	zh := RenderCompact(context.Background(), st, "zh-Hans")
	if want := "压缩摘要必须使用简体中文（≤4096B，勿改用英文）"; !strings.Contains(zh, want) {
		t.Fatalf("default zh render missing %q:\n%s", want, zh)
	}
}

func TestCompactProfiles(t *testing.T) {
	for cap, want := range map[int]string{0: "no cap", 2048: "2 KB", 4096: "4096 B", 65536: "64 KB"} {
		st := &compactStore{values: map[string]any{CompactSummaryMaxBytesKey: cap}}
		delivery := *ForProfile(t.Context(), st, "en", compaction.Delivery())
		discussion := *ForProfile(t.Context(), st, "en", compaction.Discussion())
		if !strings.Contains(delivery, want) || !strings.Contains(delivery, "UTF-8") || !strings.Contains(discussion, "10240") || strings.Contains(discussion, "4096 B") {
			t.Fatal(delivery, discussion)
		}
	}
}

func TestCompactProfileOverrides(t *testing.T) {
	for mode, want := range map[string]string{"none": "", "custom": "owner text"} {
		st := &compactStore{values: map[string]any{CompactInstructionsModeKey: mode, CompactInstructionsCustomKey: "owner text"}}
		for _, p := range []compaction.CompactionProfile{compaction.Delivery(), compaction.Discussion()} {
			if got := *ForProfile(t.Context(), st, "en", p); got != want {
				t.Fatalf("%s: %q", mode, got)
			}
		}
	}
}
