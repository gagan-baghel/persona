package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// jsonContainsPostgresJSONBNUL reports whether raw JSON contains a raw NUL byte or an unescaped
// \u0000 escape sequence inside a JSON string/key, which Postgres rejects for jsonb with SQLSTATE 22P05.
func jsonContainsPostgresJSONBNUL(raw []byte) bool {
	if bytes.IndexByte(raw, 0) >= 0 {
		return true
	}
	inString := false
	for i := 0; i < len(raw); i++ {
		if !inString {
			if raw[i] == '"' {
				inString = true
			}
			continue
		}
		if raw[i] == '"' {
			inString = false
			continue
		}
		if raw[i] == '\\' {
			if i+5 < len(raw) && (raw[i+1] == 'u' || raw[i+1] == 'U') && string(raw[i+2:i+6]) == "0000" {
				return true
			}
			i++ // skip escaped character (including '\\')
		}
	}
	return false
}

// jsonbSafeHealthStore enforces Postgres jsonb's SQLSTATE 22P05 NUL rejection on PutSetting.
type jsonbSafeHealthStore struct {
	platform.Store
	mu      sync.Mutex
	lastRaw map[string][]byte
	saves   int
	errs    []error
}

func (s *jsonbSafeHealthStore) PutSetting(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if jsonContainsPostgresJSONBNUL(raw) {
		err = errors.New("ERROR: unsupported Unicode escape sequence (SQLSTATE 22P05)")
		s.errs = append(s.errs, err)
		return err
	}
	if s.lastRaw == nil {
		s.lastRaw = map[string][]byte{}
	}
	s.lastRaw[key] = raw
	s.saves++
	return s.Store.PutSetting(ctx, key, v)
}

func (s *jsonbSafeHealthStore) snapshot(key string) (raw []byte, saves int, errs []error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.lastRaw[key]), s.saves, append([]error(nil), s.errs...)
}

type jsonbHealthHost struct {
	*healthCleanupHost
	strict *jsonbSafeHealthStore
}

func newJSONBHealthHost(t *testing.T) *jsonbHealthHost {
	t.Helper()
	base := newHealthCleanupHost(t)
	base.standalone = true
	return &jsonbHealthHost{
		healthCleanupHost: base,
		strict:            &jsonbSafeHealthStore{Store: base.MemStore()},
	}
}

func (h *jsonbHealthHost) Store() platform.Store { return h.strict }

func TestChannelHealthKeyJSONBSafeAndCollisionFree(t *testing.T) {
	if got := ChannelHealthKey("box", proto.NativeChannel("claude")); got != "box|native:claude" {
		t.Fatalf("standard key = %q, want %q", got, "box|native:claude")
	}
	pairs := [][2]string{
		{"box", "native:claude"},
		{"a|b", "c"},
		{"a", "b|c"},
		{"a%7Cb", "c"},
		{"worker/a", "b"},
		{"worker", "a/b"},
		{"m", ""},
		{"", "m"},
		{"m\x001", "c\x002"},
	}
	seen := make(map[string][2]string, len(pairs))
	signedOut := make(map[string]time.Time, len(pairs))
	now := time.Now().UTC().Truncate(time.Second)
	for i, pair := range pairs {
		key := ChannelHealthKey(pair[0], pair[1])
		if strings.ContainsRune(key, '\x00') {
			t.Fatalf("key for %q contains NUL byte: %q", pair, key)
		}
		if prev, dup := seen[key]; dup {
			t.Fatalf("key collision between %q and %q: both encoded to %q", prev, pair, key)
		}
		seen[key] = pair
		signedOut[key] = now.Add(time.Duration(i) * time.Second)
	}
	raw, err := json.Marshal(signedOut)
	if err != nil {
		t.Fatal(err)
	}
	if jsonContainsPostgresJSONBNUL(raw) {
		t.Fatalf("serialized key map contains NUL / \\u0000: %s", raw)
	}
}

func TestLauncherHealthSaveJSONBSafeSignedOutAndTransientMisses(t *testing.T) {
	h := newJSONBHealthHost(t)
	c := New(h)
	ctx := t.Context()

	// 1. Signed-out native channel writes HealthStore.SignedOut.
	signedOutRec := c.RecordHealth(ctx, "box", "claude", HealthResult{
		Agent:       "claude",
		NotLoggedIn: true,
		Err:         "not logged in",
		Source:      HealthSourceCheck,
	})
	if !signedOutRec.SignedOut(time.Now()) {
		t.Fatalf("expected signed-out record, got %+v", signedOutRec)
	}

	// 2. Unanswered transient retry writes HealthStore.TransientMisses.
	failingRec := c.RecordHealth(ctx, "box", "work", HealthResult{
		Agent:  "claude",
		Err:    "TLS EOF",
		Source: HealthSourceCheck,
		At:     time.Now().Add(-time.Hour),
	})
	c.recordTransientHealthMiss(ctx, "box", "work", failingRec)

	// 3. Subsequent save on another record must still succeed and refresh checked_at.
	okRec := c.RecordHealth(ctx, "box|1", "codex", HealthResult{
		Ok:     true,
		Agent:  "codex",
		Model:  "gpt-5",
		Source: HealthSourceCheck,
	})

	raw, saves, errs := h.strict.snapshot(LaunchersHealthKey)
	if len(errs) > 0 {
		t.Fatalf("strict JSONB store rejected saves: %v", errs)
	}
	if saves < 4 || len(raw) == 0 {
		t.Fatalf("expected >=4 persisted saves, got saves=%d len=%d", saves, len(raw))
	}
	if jsonContainsPostgresJSONBNUL(raw) {
		t.Fatalf("persisted launchers.health JSON contains NUL / \\u0000: %s", raw)
	}

	// 4. Restart on the same strict store and confirm SignedOut, TransientMisses, and checked_at round-trip.
	restarted := New(h)
	gotSignedOut, ok := restarted.LauncherHealth(ctx, "box", "claude")
	if !ok || !gotSignedOut.SignedOut(time.Now()) || !gotSignedOut.SignedOutAt.Equal(signedOutRec.SignedOutAt) {
		t.Fatalf("restarted signed-out record = %+v (ok=%v), want SignedOutAt=%v", gotSignedOut, ok, signedOutRec.SignedOutAt)
	}
	gotWork, ok := restarted.LauncherHealth(ctx, "box", "work")
	if !ok || gotWork.TransientMisses["work"].Count != 1 {
		t.Fatalf("restarted transient misses = %+v (ok=%v), want count=1", gotWork.TransientMisses, ok)
	}
	gotCodex, ok := restarted.LauncherHealth(ctx, "box|1", "codex")
	if !ok || gotCodex.State != HealthOK || !gotCodex.CheckedAt.Equal(okRec.CheckedAt) {
		t.Fatalf("restarted codex record = %+v (ok=%v), want ok at %v", gotCodex, ok, okRec.CheckedAt)
	}
}

func TestLauncherHealthLoadMigratesLegacyNULKeysAndStrings(t *testing.T) {
	h := newJSONBHealthHost(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	older := now.Add(-10 * time.Minute)
	newer := now.Add(-2 * time.Minute)
	reset := now.Add(2 * time.Hour)

	// Seed legacy store bypassing strict JSONB validation (as an in-memory or pre-fix fixture could hold).
	seed := HealthStore{
		Records: []LauncherHealth{
			{
				Machine:       "box",
				Launcher:      "claude",
				Channel:       proto.NativeChannel("claude"),
				ChannelKind:   proto.ChannelNative,
				Agent:         "claude",
				State:         HealthNotLoggedIn,
				Kind:          ErrKindNotLoggedIn,
				Error:         "not\x00 logged in (literal \\u0000 kept)",
				CheckedAt:     newer,
				Source:        HealthSourceCheck,
				BlockedReason: "reason\x00text",
			},
			{
				Machine:     "box",
				Launcher:    "work",
				Channel:     proto.ShellChannel("work"),
				ChannelKind: proto.ChannelExternalShell,
				Agent:       "claude",
				State:       HealthFailing,
				Kind:        ErrKindOther,
				Error:       "probe\x00stderr",
				Model:       "claude-\x00sonnet",
				CheckedAt:   older,
				Source:      HealthSourceCheck,
				Fails:       1,
				Repair: &launcherFixed{
					Action: LauncherRepairUpgrade,
					At:     older,
					OK:     false,
					Output: "cli\x00output literal \\u0000",
				},
				Endpoints: []assistantwire.EndpointHealth{{
					Protocol:  proto.ProtocolAnthropicMessages,
					Runtime:   "claude",
					Launcher:  "work",
					State:     assistantwire.LauncherHealthFailing,
					Kind:      assistantwire.LauncherErrorOther,
					Error:     assistantwire.LauncherErrorText("ep\x00err"),
					Model:     "m\x001",
					CheckedAt: older,
				}},
			},
		},
		SignedOut: map[string]time.Time{
			"box\x00native:claude":             newer,
			ChannelHealthKey("box", "orphan"):  older,
			"ghost\x00native:orphan_nul_entry": older,
		},
		TransientMisses: map[string]map[string]transientHealthMiss{
			"box\x00shell:work": {
				"work\x00": {Count: 2, At: newer},
			},
		},
		QuotaLimits: []AccountQuotaLimit{{
			AccountQuotaKey: AccountQuotaKey{Machine: "box", Scope: "acct\x001"},
			Launcher:        "work",
			At:              older,
			Reset:           reset,
			Error:           "quota\x00reached literal \\u0000",
		}},
		Repairs: []machineRepair{{
			Machine:      "box",
			Launchers:    []string{"work\x00"},
			AgentMachine: "box",
			SessionID:    "sess\x001",
			StartedAt:    older,
		}},
		Counted: []countedStart{{
			Machine: "box",
			Session: "start\x001",
			At:      newer,
		}},
	}
	if err := h.MemStore().PutSetting(ctx, LaunchersHealthKey, seed); err != nil {
		t.Fatal(err)
	}

	c := New(h)
	claudeRec, ok := c.LauncherHealth(ctx, "box", "claude")
	if !ok {
		t.Fatal("expected claude record after migration load")
	}
	if !claudeRec.SignedOut(now) || !claudeRec.SignedOutAt.Equal(newer) {
		t.Fatalf("legacy NUL SignedOut did not migrate: %+v", claudeRec)
	}
	if !strings.Contains(claudeRec.Error, `\u0000`) || strings.ContainsRune(claudeRec.Error, '\x00') {
		t.Fatalf("claude error should strip raw NUL and keep literal \\u0000: %q", claudeRec.Error)
	}

	workRec, ok := c.LauncherHealth(ctx, "box", "work")
	if !ok {
		t.Fatal("expected work record after migration load")
	}
	if workRec.TransientMisses["work"].Count != 2 {
		t.Fatalf("legacy NUL TransientMisses did not migrate: %+v", workRec.TransientMisses)
	}
	if workRec.Model != "claude-sonnet" {
		t.Fatalf("model = %q, want claude-sonnet", workRec.Model)
	}
	if workRec.Repair == nil || workRec.Repair.Output != `clioutput literal \u0000` {
		t.Fatalf("repair output = %+v, want sanitized output preserving literal \\u0000", workRec.Repair)
	}

	// Migration triggered healthSaveLocked through the strict JSONB store.
	raw, saves, errs := h.strict.snapshot(LaunchersHealthKey)
	if len(errs) > 0 {
		t.Fatalf("migration save failed strict JSONB check: %v", errs)
	}
	if saves == 0 || len(raw) == 0 {
		t.Fatalf("expected migration save, got saves=%d", saves)
	}
	if jsonContainsPostgresJSONBNUL(raw) {
		t.Fatalf("migrated launchers.health JSON still contains NUL / \\u0000: %s", raw)
	}

	var persisted HealthStore
	if ok, err := h.MemStore().Setting(ctx, LaunchersHealthKey, &persisted); !ok || err != nil {
		t.Fatalf("read migrated store: ok=%v err=%v", ok, err)
	}
	for k := range persisted.SignedOut {
		if strings.ContainsRune(k, '\x00') {
			t.Fatalf("migrated SignedOut still has NUL key %q", k)
		}
	}
	for k := range persisted.TransientMisses {
		if strings.ContainsRune(k, '\x00') {
			t.Fatalf("migrated TransientMisses still has NUL key %q", k)
		}
	}
	if len(persisted.QuotaLimits) != 1 || persisted.QuotaLimits[0].Scope != "acct1" || !strings.Contains(persisted.QuotaLimits[0].Error, `\u0000`) {
		t.Fatalf("migrated QuotaLimits = %+v", persisted.QuotaLimits)
	}
	if len(persisted.Repairs) != 1 || persisted.Repairs[0].SessionID != "sess1" {
		t.Fatalf("migrated Repairs = %+v", persisted.Repairs)
	}
	if len(persisted.Counted) != 1 || persisted.Counted[0].Session != "start1" {
		t.Fatalf("migrated Counted = %+v", persisted.Counted)
	}
}

func TestLauncherHealthSaveSanitizesNULInExternalAndRepairOutputs(t *testing.T) {
	h := newJSONBHealthHost(t)
	c := New(h)
	ctx := t.Context()

	okRec := c.RecordHealth(ctx, "box", "ok-work", HealthResult{
		Ok:     true,
		Agent:  "claude",
		Model:  "claude-\x00opus",
		Scope:  "acct-\x00ok",
		Source: HealthSourceCheck,
	})
	if okRec.State != HealthOK {
		t.Fatalf("expected ok record, got %+v", okRec)
	}

	rec := c.RecordHealth(ctx, "box", "work", HealthResult{
		Agent:  "claude",
		Scope:  "acct-\x00a",
		Err:    "fatal:\x00 bad gateway literal \\u0000",
		Source: HealthSourceCheck,
	})
	if strings.ContainsRune(rec.Error, '\x00') || !strings.Contains(rec.Error, `\u0000`) {
		t.Fatalf("unexpected cleaned error: %q", rec.Error)
	}

	c.SetHealthState(ctx, "box", "work", HealthBlocked, "blocked\x00reason literal \\u0000", &launcherFixed{
		Action: LauncherRepairUpgrade,
		At:     time.Now().UTC(),
		OK:     false,
		Output: "stderr:\x00 upgrade failed literal \\u0000",
	})

	raw, _, errs := h.strict.snapshot(LaunchersHealthKey)
	if len(errs) > 0 {
		t.Fatalf("strict JSONB store rejected save: %v", errs)
	}
	if jsonContainsPostgresJSONBNUL(raw) {
		t.Fatalf("persisted JSON contains NUL / \\u0000: %s", raw)
	}
	if !bytes.Contains(raw, []byte(`\\u0000`)) {
		t.Fatalf("expected literal \\u0000 text to be preserved in JSON: %s", raw)
	}

	restarted := New(h)
	gotOK, ok := restarted.LauncherHealth(ctx, "box", "ok-work")
	if !ok || gotOK.Model != "claude-opus" || gotOK.QuotaScope != "acct-ok" {
		t.Fatalf("sanitized ok fields mismatch: %+v (ok=%v)", gotOK, ok)
	}
	got, ok := restarted.LauncherHealth(ctx, "box", "work")
	if !ok {
		t.Fatal("expected work record after restart")
	}
	if got.QuotaScope != "acct-a" || strings.ContainsRune(got.BlockedReason, '\x00') || !strings.Contains(got.BlockedReason, `\u0000`) {
		t.Fatalf("sanitized fields mismatch: scope=%q blocked=%q", got.QuotaScope, got.BlockedReason)
	}
	if got.Repair == nil || strings.ContainsRune(got.Repair.Output, '\x00') || !strings.Contains(got.Repair.Output, `\u0000`) {
		t.Fatalf("sanitized repair output mismatch: %+v", got.Repair)
	}
}
