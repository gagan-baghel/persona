package attentionmode

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/attentiondecay"
	"github.com/nwverse/persona/server/internal/assistant/attentiondecaypolicy"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// testDecayAudits is the policy's audit store over a MemStore, so the HTTP restore writes exactly what the delivery
// path reads.
type testDecayAudits struct{ store *platformtest.MemStore }

func (a testDecayAudits) Append(ctx context.Context, audit assistantwire.AttentionDecayAudit) error {
	return a.store.PutSetting(ctx, attentiondecaypolicy.AuditSettingPrefix+string(audit.ID), audit)
}

func (a testDecayAudits) Restored(ctx context.Context, source assistantwire.AttentionDecaySourceKey, kind assistantwire.NotificationKind) (bool, error) {
	var restore assistantwire.AttentionDecayRestore
	return a.store.Setting(ctx, attentiondecaypolicy.RestoreKey(source, kind), &restore)
}

func (a testDecayAudits) Restore(ctx context.Context, id assistantwire.AttentionDecayAuditID, at time.Time) (assistantwire.AttentionDecayRestore, error) {
	var audit assistantwire.AttentionDecayAudit
	found, err := a.store.Setting(ctx, attentiondecaypolicy.AuditSettingPrefix+string(id), &audit)
	if err != nil || !found {
		return assistantwire.AttentionDecayRestore{}, err
	}
	restore := assistantwire.AttentionDecayRestore{AuditID: id, SourceKey: audit.SourceKey, Kind: audit.Kind,
		OriginalLevel: audit.OriginalLevel, RestoredAt: at.UTC()}
	if err := a.store.PutSetting(ctx, attentiondecaypolicy.RestoreKey(audit.SourceKey, audit.Kind), restore); err != nil {
		return assistantwire.AttentionDecayRestore{}, err
	}
	return restore, nil
}

func decodeDecay(t *testing.T, out map[string]json.RawMessage) decayState {
	t.Helper()
	var decay decayState
	if err := json.Unmarshal(out["decay"], &decay); err != nil {
		t.Fatalf("decay %s: %v", out["decay"], err)
	}
	return decay
}

func decayP1Notice() assistantwire.AttentionDecayNotice {
	return assistantwire.AttentionDecayNotice{SourceKey: assistantwire.AttentionDecaySourceAssistant,
		Kind: assistantwire.NotificationKindNotifyUser, Level: assistantwire.LevelP1}
}

// ignoredStats is one fixed category with four terminal outcomes, all ignored: the policy's threshold is met.
func ignoredStats() []assistantwire.AttentionDecayStats {
	rate := 1.0
	return []assistantwire.AttentionDecayStats{{SourceKey: assistantwire.AttentionDecaySourceAssistant,
		Kind: assistantwire.NotificationKindNotifyUser, Presented: 4, Dismissed: 4, IgnoreRate: &rate}}
}

// The route is off by default, changes no delivery and reads no statistics; enabling it folds ordinary P1 reminders,
// never P0 or system notices, and turning it off restores the baseline at once. A category restore is one call.
func TestAttentionDecayRoutesDefaultOffAndReversible(t *testing.T) {
	store := &platformtest.MemStore{}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	c, host := newMode(t, store, func() time.Time { return now })
	config := filepath.Join(t.TempDir(), "manager.json")
	c.clock.mu.Lock()
	c.clock.decayConfig = config
	c.clock.mu.Unlock()
	ctx := context.Background()

	code, out := call(t, host, http.MethodGet, "", "")
	if code != http.StatusOK {
		t.Fatalf("GET before any: %d %v", code, out)
	}
	decay := decodeDecay(t, out)
	if !decay.Available || decay.Enabled || decay.Recording || len(decay.Categories) != 0 {
		t.Fatalf("default decay state %+v, want available, off, no categories", decay)
	}

	// Off: the policy returns before reading statistics or the audit store.
	reads := 0
	stats := attentiondecaypolicy.StatsFunc(func(context.Context) ([]assistantwire.AttentionDecayStats, error) {
		reads++
		return ignoredStats(), nil
	})
	audits := testDecayAudits{store}
	applier, err := attentiondecaypolicy.Open(config, stats, audits, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if result, err := applier.Evaluate(ctx, decayP1Notice()); err != nil || result.Action != assistantwire.AttentionDecayPolicyNone {
		t.Fatalf("off policy = %+v, %v", result, err)
	}
	if reads != 0 {
		t.Fatalf("off policy read statistics %d times", reads)
	}

	// Enable through the real route: recording turns on with it, so one switch is enough.
	code, out = call(t, host, http.MethodPut, "full", `{"decay":{"enabled":true,"mode":"apply","delivery":"held"}}`)
	if code != http.StatusOK {
		t.Fatalf("PUT enable: %d %v", code, out)
	}
	decay = decodeDecay(t, out)
	if !decay.Enabled || !decay.Recording || decay.Mode != assistantwire.AttentionDecayPolicyModeApply ||
		decay.Delivery != assistantwire.AttentionDecayPolicyHeld {
		t.Fatalf("enabled decay state %+v", decay)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"attention_decay": true`, `"attention_decay_apply": true`, `"attention_decay_mode": "apply"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("manager.json %s does not contain %s", raw, want)
		}
	}
	// Four ignored outcomes in the window, as the recorder would have written them.
	events := make([]assistantwire.AttentionDecayEvent, 4)
	for i := range events {
		events[i] = assistantwire.AttentionDecayEvent{SourceKey: assistantwire.AttentionDecaySourceAssistant,
			Kind: assistantwire.NotificationKindNotifyUser, Outcome: assistantwire.AttentionDecayDismissed, At: now.Add(-time.Minute)}
	}
	if err := store.PutSetting(ctx, attentiondecay.EventsSetting, events); err != nil {
		t.Fatal(err)
	}

	// Apply mode now holds an ordinary P1 reminder, with its restore handle.
	applier, err = attentiondecaypolicy.Open(config, stats, audits, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	result, err := applier.Evaluate(ctx, decayP1Notice())
	if err != nil || result.Action != assistantwire.AttentionDecayPolicyHeld || result.Audit == nil {
		t.Fatalf("enabled policy = %+v, %v", result, err)
	}

	// P0 and system notices never read statistics, so they cannot be folded.
	for _, notice := range []assistantwire.AttentionDecayNotice{
		{SourceKey: assistantwire.AttentionDecaySourceAssistant, Kind: assistantwire.NotificationKindNotifyUser, Level: assistantwire.LevelP0},
		{SourceKey: assistantwire.AttentionDecaySourceAssistant, Kind: assistantwire.NotificationKindNotifyUser, Level: assistantwire.LevelP1, Urgent: true},
		{SourceKey: assistantwire.AttentionDecaySourceAssistant, Kind: assistantwire.NotificationKindNotifyUser, Level: assistantwire.LevelP1, System: true},
	} {
		reads = 0
		if result, err := applier.Evaluate(ctx, notice); err != nil || result.Action != assistantwire.AttentionDecayPolicyNone {
			t.Fatalf("exempt notice %+v = %+v, %v", notice, result, err)
		}
		if reads != 0 {
			t.Fatalf("exempt notice %+v read statistics %d times", notice, reads)
		}
	}

	// The status view reports the same category and action the delivery path uses.
	code, out = call(t, host, http.MethodGet, "", "")
	if code != http.StatusOK {
		t.Fatalf("GET enabled: %d %v", code, out)
	}
	decay = decodeDecay(t, out)
	if len(decay.Categories) != 1 {
		t.Fatalf("categories %+v", decay.Categories)
	}
	category := decay.Categories[0]
	if category.SourceKey != assistantwire.AttentionDecaySourceAssistant || category.Kind != assistantwire.NotificationKindNotifyUser ||
		category.Resolved != 4 || category.IgnoreRate == nil || *category.IgnoreRate != 1 || category.Action != assistantwire.AttentionDecayPolicyHeld {
		t.Fatalf("category %+v", category)
	}

	// Turning it off is immediate: the next P1 reminder is baseline and statistics are not read.
	code, out = call(t, host, http.MethodPut, "full", `{"decay":{"enabled":false}}`)
	if code != http.StatusOK {
		t.Fatalf("PUT disable: %d %v", code, out)
	}
	applier, err = attentiondecaypolicy.Open(config, stats, audits, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	reads = 0
	if result, err := applier.Evaluate(ctx, decayP1Notice()); err != nil || result.Action != assistantwire.AttentionDecayPolicyNone {
		t.Fatalf("disabled again = %+v, %v", result, err)
	}
	if reads != 0 {
		t.Fatalf("disabled policy read statistics %d times", reads)
	}

	// Restore is available after the switch is off: one call marks the fixed category at baseline for good.
	code, out = call(t, host, http.MethodPut, "full", `{"decay":{"restore":{"source_key":"assistant","kind":"notify_user"}}}`)
	if code != http.StatusOK {
		t.Fatalf("PUT restore: %d %v", code, out)
	}
	var restore assistantwire.AttentionDecayRestore
	found, err := store.Setting(ctx, attentiondecaypolicy.RestoreKey(assistantwire.AttentionDecaySourceAssistant,
		assistantwire.NotificationKindNotifyUser), &restore)
	if err != nil || !found || restore.RestoredAt.IsZero() {
		t.Fatalf("stored restore = %+v, %v, found %v", restore, err, found)
	}
	// Enable again; the restored category stays at baseline instead of being folded.
	if code, out = call(t, host, http.MethodPut, "full", `{"decay":{"enabled":true,"mode":"apply"}}`); code != http.StatusOK {
		t.Fatalf("PUT re-enable: %d %v", code, out)
	}
	applier, err = attentiondecaypolicy.Open(config, stats, audits, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if result, err := applier.Evaluate(ctx, decayP1Notice()); err != nil || result.Action != assistantwire.AttentionDecayPolicyNone {
		t.Fatalf("restored category = %+v, %v", result, err)
	}
	code, out = call(t, host, http.MethodGet, "", "")
	if code != http.StatusOK {
		t.Fatalf("GET restored: %d %v", code, out)
	}
	decay = decodeDecay(t, out)
	if len(decay.Categories) != 1 || !decay.Categories[0].Restored || decay.Categories[0].Action != assistantwire.AttentionDecayPolicyNone {
		t.Fatalf("restored category state %+v", decay.Categories)
	}
}

func TestAttentionDecayRoutesValidate(t *testing.T) {
	store := &platformtest.MemStore{}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	c, host := newMode(t, store, func() time.Time { return now })
	config := filepath.Join(t.TempDir(), "manager.json")
	c.clock.mu.Lock()
	c.clock.decayConfig = config
	c.clock.mu.Unlock()

	for _, tc := range []struct {
		name string
		role string
		body string
		want int
	}{
		{"empty body", "full", `{}`, http.StatusBadRequest},
		{"unknown mode", "full", `{"decay":{"mode":"loud"}}`, http.StatusBadRequest},
		{"unknown delivery", "full", `{"decay":{"delivery":"ring"}}`, http.StatusBadRequest},
		{"unknown restore category", "full", `{"decay":{"restore":{"source_key":"nobody","kind":"notify_user"}}}`, http.StatusBadRequest},
		{"answer-only client", "answer", `{"decay":{"enabled":true}}`, http.StatusForbidden},
	} {
		code, out := call(t, host, http.MethodPut, tc.role, tc.body)
		if code != tc.want {
			t.Errorf("%s: %d %v, want %d", tc.name, code, out, tc.want)
		}
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatalf("invalid requests wrote manager.json: %v", err)
	}
}

// DecayOn reads manager.json's assistant.attention_decay as the policy does, and only reads it: off with no file or no
// key, on only when the file turns it on (#35758).
func TestDecayOnReadsTheFileOnly(t *testing.T) {
	c, _ := newMode(t, &platformtest.MemStore{}, time.Now)
	config := filepath.Join(t.TempDir(), "manager.json")
	c.clock.mu.Lock()
	c.clock.decayConfig = config
	c.clock.mu.Unlock()
	if c.DecayOn() {
		t.Fatal("on with no file")
	}
	for doc, want := range map[string]bool{`{"assistant":{}}`: false, `{"assistant":{"attention_decay":false}}`: false,
		`{"assistant":{"attention_decay":true}}`: true} {
		if err := os.WriteFile(config, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := c.DecayOn(); got != want {
			t.Errorf("%s: %v, want %v", doc, got, want)
		}
		if after, _ := os.ReadFile(config); string(after) != doc {
			t.Errorf("DecayOn wrote %s", after)
		}
	}
}
