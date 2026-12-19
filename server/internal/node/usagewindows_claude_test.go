package node

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestParseClaudeGetUsage(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	acct, avail, ok := parseClaudeGetUsage(usageFixture(t, "claude-get-usage.json"), "", now)
	if !ok || !avail {
		t.Fatalf("got ok=%v avail=%v", ok, avail)
	}
	if acct.Provider != "claude" || acct.Name != "Claude Pro" || acct.Plan != "pro" {
		t.Errorf("account header = %+v", acct)
	}
	if len(acct.Windows) != 3 {
		t.Fatalf("expected 5h, 7d, 7d Sonnet; got %+v", acct.Windows)
	}
	if w := acct.Windows[0]; w.Label != "5h" || w.WindowMinutes != 300 || w.UsedPercent != 42 || w.Model != "" || w.ResetsAt == nil {
		t.Errorf("5h = %+v", w)
	}
	if w := acct.Windows[1]; w.Label != "7d" || w.WindowMinutes != 10080 || w.UsedPercent != 67.5 || w.Model != "" {
		t.Errorf("7d = %+v", w)
	}
	if w := acct.Windows[2]; w.Label != "7d" || w.Model != "Sonnet" || w.UsedPercent != 15 {
		t.Errorf("7d Sonnet = %+v", w)
	}

	// Enterprise seat: five_hour/seven_day are null, windows come from limits[].
	ent, avail, ok := parseClaudeGetUsage(usageFixture(t, "claude-get-usage-enterprise.json"), "", now)
	if !ok || !avail || ent.Name != "Claude Enterprise" || len(ent.Windows) != 2 {
		t.Fatalf("enterprise = %+v avail=%v ok=%v", ent, avail, ok)
	}
	if ent.Windows[0].Label != "5h" || ent.Windows[0].UsedPercent != 28 {
		t.Errorf("enterprise 5h = %+v", ent.Windows[0])
	}
	if ent.Windows[1].Label != "7d" || ent.Windows[1].Model != "Opus" || ent.Windows[1].UsedPercent != 11 {
		t.Errorf("enterprise 7d Opus = %+v", ent.Windows[1])
	}

	// Unavailable (API key / signed out): authoritative false, ok true so caller does not fall back.
	_, avail, ok = parseClaudeGetUsage([]byte(`{"rate_limits_available":false,"rate_limits":null}`), "Claude Pro", now)
	if !ok || avail {
		t.Errorf("unavailable: got ok=%v avail=%v, want ok=true avail=false", ok, avail)
	}

	// Fallback subscriptionType from initialize when get_usage omits it, plus percent clamping.
	acct, avail, ok = parseClaudeGetUsage([]byte(`{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":125,"resets_at":"2026-11-21T15:00:00Z"}}}`), "Claude Max", now)
	if !ok || !avail || acct.Name != "Claude Max" || acct.Plan != "max" || len(acct.Windows) != 1 || acct.Windows[0].UsedPercent != 100 {
		t.Errorf("fallback plan/clamp = %+v avail=%v ok=%v", acct, avail, ok)
	}

	// Available with null rate_limits (observed on fresh Linux processes): preserves subscription plan with no windows
	// so the caller can fall back to `-p /usage`.
	acct, avail, ok = parseClaudeGetUsage([]byte(`{"subscription_type":"max","rate_limits_available":true,"rate_limits":null}`), "", now)
	if !ok || !avail || acct.Name != "Claude Max" || acct.Plan != "max" || len(acct.Windows) != 0 {
		t.Errorf("available empty limits: got acct=%+v avail=%v ok=%v", acct, avail, ok)
	}

	// Malformed payload is rejected with ok=false.
	if _, _, ok := parseClaudeGetUsage([]byte(`{"unexpected":true}`), "", now); ok {
		t.Error("malformed payload unexpectedly parsed")
	}
}

func TestParseClaudePrintUsage(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

	// Verbose JSON prefers structured usage_report.rate_limits (session, weekly_all, weekly_scoped).
	acct, ok, modelTurn := parseClaudePrintUsage(usageFixture(t, "claude-print-usage-verbose.json"), now)
	if !ok || modelTurn || acct.Provider != "claude" || len(acct.Windows) != 3 {
		t.Fatalf("verbose json = %+v ok=%v modelTurn=%v", acct, ok, modelTurn)
	}
	if acct.Windows[0].Label != "5h" || acct.Windows[0].UsedPercent != 55 || acct.Windows[0].ResetsAt == nil || acct.Windows[0].ResetsAt.Hour() != 16 {
		t.Errorf("5h = %+v", acct.Windows[0])
	}
	if acct.Windows[1].Label != "7d" || acct.Windows[1].Model != "" || acct.Windows[1].UsedPercent != 72 {
		t.Errorf("7d = %+v", acct.Windows[1])
	}
	if acct.Windows[2].Label != "7d" || acct.Windows[2].Model != "Sonnet" || acct.Windows[2].UsedPercent != 18 {
		t.Errorf("7d Sonnet = %+v", acct.Windows[2])
	}

	// Login-shell rc banners, wrapper log lines, and trailing `exit` are stripped before JSON decoding.
	wrapped := "rc-banner-no-newline\n" + claudeUsageBeginMarker + "\n[wrapper] auth ready\n" +
		string(usageFixture(t, "claude-print-usage-verbose.json")) + "\n[wrapper] done\n" +
		claudeUsageEndMarker + "\nexit\n"
	acct, ok, modelTurn = parseClaudePrintUsage([]byte(wrapped), now)
	if !ok || modelTurn || len(acct.Windows) != 3 || acct.Windows[2].Model != "Sonnet" {
		t.Fatalf("wrapped verbose json = %+v ok=%v modelTurn=%v", acct, ok, modelTurn)
	}

	// Plain text fallback (including "Last 7d · 403 requests" which must not trigger 403 denial).
	acct, ok, modelTurn = parseClaudePrintUsage(usageFixture(t, "claude-print-usage.txt"), now)
	if !ok || modelTurn || len(acct.Windows) != 3 {
		t.Fatalf("plain text = %+v ok=%v modelTurn=%v", acct, ok, modelTurn)
	}
	if w := acct.Windows[0]; w.Label != "5h" || w.UsedPercent != 78 || w.ResetsAt == nil || !w.ResetsAt.Equal(time.Date(2026, 11, 21, 18, 30, 0, 0, time.UTC)) {
		t.Errorf("5h text = %+v", w)
	}
	if w := acct.Windows[1]; w.Label != "7d" || w.Model != "" || w.UsedPercent != 87 || w.ResetsAt == nil || !w.ResetsAt.Equal(time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("7d text = %+v", w)
	}
	if w := acct.Windows[2]; w.Label != "7d" || w.Model != "Sonnet" || w.UsedPercent != 14 {
		t.Errorf("7d Sonnet text = %+v", w)
	}

	// Single JSON result object with is_error=true or auth error text is rejected.
	if _, ok, _ := parseClaudePrintUsage([]byte(`{"type":"result","is_error":true,"result":"Current session: 10% used"}`), now); ok {
		t.Error("is_error result parsed")
	}
	if _, ok := parseClaudeUsageText("Error: HTTP 401 Unauthorized\nCurrent session: 10% used", now); ok {
		t.Error("auth error text parsed")
	}

	// Output containing an assistant model turn or nonzero API cost/duration is rejected and flagged as modelTurn,
	// even when preceded by wrapper banner lines.
	if _, ok, mt := parseClaudePrintUsage([]byte("[wrapper] ok\n"+`[{"type":"assistant","message":{"role":"assistant","content":"hi"}},{"type":"result","subtype":"success","result":"Current session: 10% used"}]`), now); ok || !mt {
		t.Errorf("assistant model turn: got ok=%v modelTurn=%v, want false, true", ok, mt)
	}
	if _, ok, mt := parseClaudePrintUsage([]byte(`{"type":"result","subtype":"success","total_cost_usd":0.01,"duration_api_ms":800,"result":"Current session: 10% used"}`), now); ok || !mt {
		t.Errorf("billed result: got ok=%v modelTurn=%v, want false, true", ok, mt)
	}
}

func TestParseClaudeResetTime(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

	got, ok := parseClaudeResetTime("Nov 21 at 6:30pm (UTC)", now, 5*time.Hour)
	want := time.Date(2026, 11, 21, 18, 30, 0, 0, time.UTC)
	if !ok || !got.Equal(want) {
		t.Errorf("UTC date: got %v (%v), want %v", got, ok, want)
	}

	// Named IANA timezone conversion (America/New_York is UTC-5 in November).
	got, ok = parseClaudeResetTime("Nov 21 at 1:30pm (America/New_York)", now, 5*time.Hour)
	if !ok || !got.UTC().Equal(want) {
		t.Errorf("New_York date: got %v (%v), want %v", got.UTC(), ok, want)
	}

	// Comma separator and time-only format.
	got, ok = parseClaudeResetTime("Nov 23, 9am (UTC)", now, 7*24*time.Hour)
	wantWeek := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	if !ok || !got.Equal(wantWeek) {
		t.Errorf("comma date: got %v (%v), want %v", got, ok, wantWeek)
	}

	got, ok = parseClaudeResetTime("3:30pm (UTC)", now, 5*time.Hour)
	wantToday := time.Date(2026, 11, 21, 15, 30, 0, 0, time.UTC)
	if !ok || !got.Equal(wantToday) {
		t.Errorf("time-only: got %v (%v), want %v", got, ok, wantToday)
	}

	// Year rollover: Dec 30 reading a Jan 2 weekly reset lands in the next year.
	dec := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	got, ok = parseClaudeResetTime("Jan 2 at 9am (UTC)", dec, 7*24*time.Hour)
	wantJan := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	if !ok || !got.Equal(wantJan) {
		t.Errorf("year rollover: got %v (%v), want %v", got, ok, wantJan)
	}
}

func TestDedupeClaudeUsagePrefersFreshStatusLine(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	r1 := now.Add(3 * time.Hour)
	r1Jitter := r1.Add(time.Second) // 1s apart from status line
	rOther := now.Add(4 * time.Hour)

	// Fresh status line beats CLI sample for the same account; distinct account stays.
	accounts := map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-2 * time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 31, ResetsAt: &r1}},
			},
		},
		claudeUsagePrefix + "same": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Pro", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 32, ResetsAt: &r1Jitter}},
			},
		},
		claudeUsagePrefix + "other": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 10, ResetsAt: &rOther}},
			},
		},
	}
	dedupeClaudeUsage(accounts, now)
	if _, ok := accounts["claude:claude.json"]; !ok {
		t.Error("fresh status-line sample was dropped")
	}
	if _, ok := accounts[claudeUsagePrefix+"same"]; ok {
		t.Error("duplicate CLI sample was not suppressed by fresh status-line sample")
	}
	if _, ok := accounts[claudeUsagePrefix+"other"]; !ok {
		t.Error("distinct Claude account was dropped")
	}

	// Stale status line yields to a fresher CLI sample.
	staleAccounts := map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-2 * time.Hour),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 31, ResetsAt: &r1}},
			},
		},
		claudeUsagePrefix + "same": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Pro", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 45, ResetsAt: &r1Jitter}},
			},
		},
	}
	dedupeClaudeUsage(staleAccounts, now)
	if _, ok := staleAccounts["claude:claude.json"]; ok {
		t.Error("stale status-line sample was not replaced by newer CLI sample")
	}
	if _, ok := staleAccounts[claudeUsagePrefix+"same"]; !ok {
		t.Error("newer CLI sample was dropped")
	}
}

func TestDedupeClaudeUsageReconcilesStreamAndCLI(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	r5 := now.Add(3 * time.Hour)
	r5Jitter := r5.Add(time.Second) // 1s apart between rate_limit_event and CLI probe
	r7 := now.Add(5 * 24 * time.Hour)
	rExpired := now.Add(-time.Minute)
	rOther := now.Add(4 * time.Hour)

	// Newer stream sample wins on overlapping plan windows while preserving CLI plan metadata and live per-model
	// windows, without duplicating the account or leaking expired extra windows.
	streamKey := claudeStreamUsageKey("claude", "")
	accounts := map[string]proto.UsageNodeAccount{
		streamKey: {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 40, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 25, ResetsAt: &r7},
				},
			},
		},
		claudeUsagePrefix + "same": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max", Plan: "max", SampledAt: now.Add(-5 * time.Minute),
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 32, ResetsAt: &r5Jitter},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 20, ResetsAt: &r7},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 12, Model: "Sonnet", ResetsAt: &r7},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 9, Model: "Opus", ResetsAt: &rExpired},
				},
			},
		},
		claudeUsagePrefix + "other": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Pro", Plan: "pro", SampledAt: now.Add(-2 * time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 10, ResetsAt: &rOther}},
			},
		},
	}
	dedupeClaudeUsage(accounts, now)
	if len(accounts) != 2 {
		t.Fatalf("expected 2 accounts after reconciling stream+CLI, got %d: %+v", len(accounts), accounts)
	}
	if _, ok := accounts[claudeUsagePrefix+"same"]; ok {
		t.Error("duplicate CLI entry was not folded into newer stream entry")
	}
	merged, ok := accounts[streamKey]
	if !ok {
		t.Fatal("newer stream entry was dropped")
	}
	if merged.Name != "Claude Max" || merged.Plan != "max" || !merged.SampledAt.Equal(now) {
		t.Errorf("merged header = %+v, want Claude Max / max at %v", merged.UsageAccount, now)
	}
	if len(merged.Windows) != 3 {
		t.Fatalf("expected 5h, 7d, 7d Sonnet (expired Opus dropped); got %+v", merged.Windows)
	}
	if merged.Windows[0].UsedPercent != 40 || merged.Windows[1].UsedPercent != 25 || merged.Windows[2].Model != "Sonnet" || merged.Windows[2].UsedPercent != 12 {
		t.Errorf("merged windows = %+v", merged.Windows)
	}
	if _, ok := accounts[claudeUsagePrefix+"other"]; !ok {
		t.Error("distinct Claude CLI account was dropped")
	}

	// Newer CLI sample replaces older stream sample for the same account while keeping one entry.
	cliNewer := map[string]proto.UsageNodeAccount{
		streamKey: {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-20 * time.Minute),
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 15, ResetsAt: &r5},
				},
			},
		},
		claudeUsagePrefix + "same": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max", Plan: "max", SampledAt: now,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 48, ResetsAt: &r5Jitter},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 30, ResetsAt: &r7},
				},
			},
		},
	}
	dedupeClaudeUsage(cliNewer, now)
	if len(cliNewer) != 1 {
		t.Fatalf("expected 1 account when CLI is newer than stream, got %d: %+v", len(cliNewer), cliNewer)
	}
	got, ok := cliNewer[claudeUsagePrefix+"same"]
	if !ok || got.Windows[0].UsedPercent != 48 || got.Plan != "max" {
		t.Errorf("newer CLI entry = %+v (ok=%v)", got, ok)
	}
}

func TestClaudeCLIUsageRefreshProtocolFallbackThrottleAndCancel(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	// Keep Codex CLI out of this test so only Claude is probed.
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	customDir := filepath.Join(home, ".claude-work")
	for _, d := range []string{defaultDir, customDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.cdirs.known = []string{customDir}

	now := time.Now().UTC().Truncate(time.Second)
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return now }
	t.Cleanup(func() { claudeUsageNow = prevNow })

	// Default dir answers via structured get_usage; custom dir rejects get_usage and falls back to -p /usage.
	writeClaudeUsageFixture(t, defaultDir, "control", fmt.Sprintf(`{
		"subscription_type":"pro",
		"rate_limits_available":true,
		"rate_limits":{
			"five_hour":{"utilization":44,"resets_at":%q},
			"seven_day":{"utilization":71,"resets_at":%q}
		}
	}`, now.Add(2*time.Hour).Format(time.RFC3339), now.Add(48*time.Hour).Format(time.RFC3339)))

	writeClaudeUsageFixture(t, customDir, "control", "unsupported")
	writeClaudeUsageFixture(t, customDir, "print", fmt.Sprintf(
		"You are currently using your subscription to power your Claude Code usage\n\nCurrent session: 19%% used · resets %s\n",
		now.Add(3*time.Hour).Format(time.RFC3339),
	))

	n.refreshUsageWindows(t.Context())
	snap := n.usageSnapshot()
	if len(snap.Accounts) != 2 {
		t.Fatalf("expected 2 Claude accounts, got %+v", snap.Accounts)
	}
	// Verify default dir ran with CLAUDE_CONFIG_DIR unset (macOS Keychain compatibility), custom dir with it set.
	if envSeen, err := os.ReadFile(filepath.Join(defaultDir, "fixture-config-dir-env")); err != nil || string(envSeen) != "<unset>" {
		t.Errorf("default dir CLAUDE_CONFIG_DIR = %q (err %v), want <unset>", string(envSeen), err)
	}
	if envSeen, err := os.ReadFile(filepath.Join(customDir, "fixture-config-dir-env")); err != nil || string(envSeen) != customDir {
		t.Errorf("custom dir CLAUDE_CONFIG_DIR = %q (err %v), want %q", string(envSeen), err, customDir)
	}

	var gotDefault, gotCustom bool
	for _, a := range snap.Accounts {
		if a.Name == "Claude Pro" && len(a.Windows) == 2 && a.Windows[0].UsedPercent == 44 {
			gotDefault = true
		}
		if a.Name == "Claude Pro" && len(a.Windows) == 1 && a.Windows[0].UsedPercent == 19 {
			gotCustom = true
		}
	}
	if !gotDefault || !gotCustom {
		t.Fatalf("unexpected accounts: %+v", snap.Accounts)
	}

	// Throttling: immediate second refresh (within min interval) and idle refresh (after min interval with no activity)
	// must not re-invoke the CLI.
	defaultCountBefore := readProbeCount(t, defaultDir)
	now = now.Add(2 * time.Minute)
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != defaultCountBefore {
		t.Fatalf("re-probed within min interval: %d -> %d", defaultCountBefore, got)
	}

	now = now.Add(10 * time.Minute)
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != defaultCountBefore {
		t.Fatalf("re-probed idle directory with no activity or reset: %d -> %d", defaultCountBefore, got)
	}

	// Activity (history.jsonl touched after last probe) triggers a re-probe after min interval.
	hist := filepath.Join(defaultDir, "history.jsonl")
	if err := os.WriteFile(hist, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(hist, now.Add(time.Second), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != defaultCountBefore+1 {
		t.Fatalf("expected re-probe after activity: %d -> %d", defaultCountBefore, got)
	}

	// Blocking probe must not block usageSnapshot, and setUsageWindows(false) cancels it.
	writeClaudeUsageFixture(t, defaultDir, "control", "block")
	if err := os.Chtimes(hist, now.Add(10*time.Minute), now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.refreshUsageWindows(ctx)
	}()
	defer func() { cancel(); <-done }()
	waitFor(t, "claude usage probe start", func() bool {
		_, err := os.Stat(filepath.Join(defaultDir, "fixture-started"))
		return err == nil
	})
	respCh := make(chan proto.UsageSnapshot, 1)
	go func() { respCh <- n.usageSnapshot() }()
	select {
	case snap := <-respCh:
		if len(snap.Accounts) == 0 {
			t.Fatalf("expected cached accounts during probe, got %+v", snap)
		}
	case <-time.After(time.Second):
		t.Fatal("usageSnapshot blocked on in-flight Claude probe")
	}
	n.setUsageWindows(false)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("setUsageWindows(false) did not cancel in-flight Claude probe")
	}
	n.usageWin.mu.Lock()
	accountsAfter, probesAfter := n.usageWin.accounts, n.usageWin.claudeProbes
	n.usageWin.mu.Unlock()
	if accountsAfter != nil || probesAfter != nil {
		t.Fatalf("canceled refresh repopulated cache: accounts=%+v probes=%+v", accountsAfter, probesAfter)
	}
}

func TestClaudeCLIUsageKeepsDefaultEnvUnsetWithInheritedNonDefaultDir(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	inheritedDir := filepath.Join(home, ".claude-inherited")
	for _, d := range []string{defaultDir, inheritedDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", inheritedDir)
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	now := time.Now().UTC().Truncate(time.Second)
	writeClaudeUsageFixture(t, defaultDir, "control", fmt.Sprintf(`{
		"subscription_type":"pro",
		"rate_limits_available":true,
		"rate_limits":{"five_hour":{"utilization":20,"resets_at":%q}}
	}`, now.Add(2*time.Hour).Format(time.RFC3339)))
	writeClaudeUsageFixture(t, inheritedDir, "control", fmt.Sprintf(`{
		"subscription_type":"max",
		"rate_limits_available":true,
		"rate_limits":{"five_hour":{"utilization":60,"resets_at":%q}}
	}`, now.Add(3*time.Hour).Format(time.RFC3339)))

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.refreshUsageWindows(t.Context())

	if envSeen, err := os.ReadFile(filepath.Join(defaultDir, "fixture-config-dir-env")); err != nil || string(envSeen) != "<unset>" {
		t.Errorf("default dir CLAUDE_CONFIG_DIR = %q (err %v), want <unset> even when inherited dir points elsewhere", string(envSeen), err)
	}
	if envSeen, err := os.ReadFile(filepath.Join(inheritedDir, "fixture-config-dir-env")); err != nil || string(envSeen) != inheritedDir {
		t.Errorf("inherited dir CLAUDE_CONFIG_DIR = %q (err %v), want %q", string(envSeen), err, inheritedDir)
	}
	if snap := n.usageSnapshot(); len(snap.Accounts) != 2 {
		t.Fatalf("expected 2 Claude accounts, got %+v", snap.Accounts)
	}
}

func TestClaudeCLIUsageSkipsSpawnWhenSingleDirStatusLineIsFresh(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	nodeDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(nodeDir, "usage"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	drop := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":%d}}}`, now.Add(2*time.Hour).Unix())
	if err := os.WriteFile(filepath.Join(nodeDir, "usage", "claude.json"), []byte(drop), 0o600); err != nil {
		t.Fatal(err)
	}

	n := &Node{home: home, dir: nodeDir, cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != 0 {
		t.Fatalf("expected no CLI spawn when single-dir status line is fresh, got %d", got)
	}
	if snap := n.usageSnapshot(); len(snap.Accounts) != 1 || snap.Accounts[0].Windows[0].UsedPercent != 25 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestClaudeCLIUsageInitializeFailureDoesNotFallbackAndModelTurnDisablesPrint(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	fallbackDir := filepath.Join(home, ".claude-old")
	for _, d := range []string{defaultDir, fallbackDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	now := time.Now().UTC().Truncate(time.Second)
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return now }
	t.Cleanup(func() { claudeUsageNow = prevNow })

	// defaultDir crashes during initialize: must NOT fall back to `-p /usage`.
	writeClaudeUsageFixture(t, defaultDir, "control", "init-crash")
	writeClaudeUsageFixture(t, defaultDir, "print", fmt.Sprintf("Current session: 15%% used · resets %s\n", now.Add(2*time.Hour).Format(time.RFC3339)))

	// fallbackDir rejects get_usage as unsupported, then `-p /usage` returns a billed model turn: must be rejected and
	// disable further `-p /usage` fallbacks for that directory.
	writeClaudeUsageFixture(t, fallbackDir, "control", "unsupported")
	writeClaudeUsageFixture(t, fallbackDir, "print", `[{"type":"assistant","message":{"role":"assistant","content":"hi"}},{"type":"result","subtype":"success","total_cost_usd":0.01,"duration_api_ms":700,"result":"Current session: 50% used"}]`)

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.cdirs.known = []string{fallbackDir}

	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != 1 {
		t.Fatalf("initialize crash triggered fallback spawn: count=%d, want 1", got)
	}
	if got := readProbeCount(t, fallbackDir); got != 2 {
		t.Fatalf("expected 1 control + 1 print probe on first unsupported run, got %d", got)
	}
	if snap := n.usageSnapshot(); len(snap.Accounts) != 0 {
		t.Fatalf("expected no accounts from crashed/billed probes, got %+v", snap.Accounts)
	}

	// Next active probe on fallbackDir must skip `-p /usage` now that modelTurn disabled it.
	hist := filepath.Join(fallbackDir, "history.jsonl")
	if err := os.WriteFile(hist, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(hist, now.Add(time.Second), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// Past the idle backoff as well: a directory with no windows waits for it however active it is (#25907), and the
	// control step running again is what shows the print fallback stays off.
	now = now.Add(claudeUsageIdleBackoff + time.Minute)
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, fallbackDir); got != 3 {
		t.Fatalf("expected no second print fallback after modelTurn, got %d total spawns", got)
	}
}

func TestClaudeCLIUsageRetainsNewerCLISampleAfterStatusLineAges(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	nodeDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(nodeDir, "usage"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return now }
	t.Cleanup(func() { claudeUsageNow = prevNow })

	resetAt := now.Add(2 * time.Hour)
	writeClaudeUsageFixture(t, defaultDir, "control", fmt.Sprintf(`{
		"subscription_type":"pro",
		"rate_limits_available":true,
		"rate_limits":{"five_hour":{"utilization":45,"resets_at":%q}}
	}`, resetAt.Format(time.RFC3339)))

	n := &Node{home: home, dir: nodeDir, cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }

	// First refresh collects the newer CLI sample (45% at now).
	n.refreshUsageWindows(t.Context())

	// A fresh status-line drop (31% at now-2m) arrives for the same account.
	statusPath := filepath.Join(nodeDir, "usage", "claude.json")
	drop := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":31,"resets_at":%d}}}`, resetAt.Unix())
	if err := os.WriteFile(statusPath, []byte(drop), 0o600); err != nil {
		t.Fatal(err)
	}
	statusTime := now.Add(-2 * time.Minute)
	if err := os.Chtimes(statusPath, statusTime, statusTime); err != nil {
		t.Fatal(err)
	}
	n.refreshUsageWindows(t.Context())

	// While status-line is fresh (2m old <= 15m), status-line wins.
	snap := n.usageSnapshot()
	if len(snap.Accounts) != 1 || snap.Accounts[0].Windows[0].UsedPercent != 31 {
		t.Fatalf("expected fresh status-line sample (31%%), got %+v", snap.Accounts)
	}

	// Once status-line ages past 15m without any new CLI probe, the preserved newer CLI sample (45%) takes over.
	now = now.Add(20 * time.Minute)
	snap = n.usageSnapshot()
	if len(snap.Accounts) != 1 || snap.Accounts[0].Name != "Claude Pro" || snap.Accounts[0].Windows[0].UsedPercent != 45 {
		t.Fatalf("expected preserved newer CLI sample (45%%) after status-line aged, got %+v", snap.Accounts)
	}
}

func TestClaudeCLIUsageFallsBackWhenGetUsageReturnsNoWindows(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	maxDir := filepath.Join(home, ".claude")
	apiDir := filepath.Join(home, ".claude-api")
	for _, d := range []string{maxDir, apiDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", maxDir)

	now := time.Now().UTC().Truncate(time.Second)
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return now }
	t.Cleanup(func() { claudeUsageNow = prevNow })

	// Fresh process reports rate_limits_available: true with rate_limits: null; `-p /usage` returns limits[].
	writeClaudeUsageFixture(t, maxDir, "control", `{"subscription_type":"max","rate_limits_available":true,"rate_limits":null}`)
	writeClaudeUsageFixture(t, maxDir, "print", fmt.Sprintf(`[
		{"type":"system","subtype":"init"},
		{"type":"assistant","usage_report":{
			"session":{"total_cost_usd":0,"total_api_duration_ms":0},
			"rate_limits":{"limits":[
				{"kind":"session","percent":34,"resets_at":%q},
				{"kind":"weekly_all","percent":52,"resets_at":%q},
				{"kind":"weekly_scoped","percent":12,"resets_at":%q,"scope":{"model":{"display_name":"Sonnet"}}}
			]}
		}},
		{"type":"result","subtype":"success","is_error":false,"result":""}
	]`,
		now.Add(2*time.Hour).Format(time.RFC3339),
		now.Add(72*time.Hour).Format(time.RFC3339),
		now.Add(72*time.Hour).Format(time.RFC3339),
	))

	// Authoritative rate_limits_available: false must still NOT fall back to `-p /usage`.
	writeClaudeUsageFixture(t, apiDir, "control", `{"rate_limits_available":false,"rate_limits":null}`)
	writeClaudeUsageFixture(t, apiDir, "print", fmt.Sprintf("Current session: 99%% used · resets %s\n", now.Add(2*time.Hour).Format(time.RFC3339)))

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.cdirs.known = []string{apiDir}

	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, maxDir); got != 2 {
		t.Fatalf("expected 1 control + 1 print probe for empty get_usage, got %d", got)
	}
	if got := readProbeCount(t, apiDir); got != 1 {
		t.Fatalf("rate_limits_available:false triggered print fallback: count=%d, want 1", got)
	}
	snap := n.usageSnapshot()
	if len(snap.Accounts) != 1 {
		t.Fatalf("expected 1 Claude account, got %+v", snap.Accounts)
	}
	acct := snap.Accounts[0]
	if acct.Name != "Claude Max" || acct.Plan != "max" || len(acct.Windows) != 3 {
		t.Fatalf("unexpected account: %+v", acct)
	}
	if acct.Windows[0].Label != "5h" || acct.Windows[0].UsedPercent != 34 ||
		acct.Windows[1].Label != "7d" || acct.Windows[1].Model != "" || acct.Windows[1].UsedPercent != 52 ||
		acct.Windows[2].Label != "7d" || acct.Windows[2].Model != "Sonnet" || acct.Windows[2].UsedPercent != 12 {
		t.Fatalf("unexpected windows: %+v", acct.Windows)
	}
}

func TestClaudeCLIUsageRunsThroughLoginShellWrapper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX interactive shell rc files")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prevCmd := claudeUsageCommand
	claudeUsageCommand = defaultClaudeUsageCommand
	t.Cleanup(func() { claudeUsageCommand = prevCmd })
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	customDir := filepath.Join(home, ".claude-work")
	for _, d := range []string{defaultDir, customDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Write both .zshrc and .bashrc so loginShellProgram() finds the shell function wrapper on zsh and bash hosts.
	rc := "echo 'rc-welcome-banner'\n" +
		"export CLAUDE_CONFIG_DIR=/should/be/overridden\n" +
		"claude() {\n" +
		"  PERSONA_TEST_CLAUDE_WRAPPER=1 " + shellQuote(binary) + " -- \"$@\"\n" +
		"}\n"
	for _, name := range []string{".zshrc", ".bashrc"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(rc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_USAGE_CLI", "1")
	t.Setenv("PERSONA_TEST_REQUIRE_WRAPPER", "1")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	now := time.Now().UTC().Truncate(time.Second)
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return now }
	t.Cleanup(func() { claudeUsageNow = prevNow })

	// Default dir: wrapper-gated get_usage returns rate_limits: null, falling back to -p /usage through the wrapper.
	writeClaudeUsageFixture(t, defaultDir, "control", `{"subscription_type":"max","rate_limits_available":true,"rate_limits":null}`)
	writeClaudeUsageFixture(t, defaultDir, "print", fmt.Sprintf("[wrapper] ok\n[{\"type\":\"assistant\",\"usage_report\":{\"session\":{\"total_cost_usd\":0,\"total_api_duration_ms\":0},\"rate_limits\":{\"limits\":[{\"kind\":\"session\",\"percent\":41,\"resets_at\":%q}]}}},{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"\"}]\n",
		now.Add(2*time.Hour).Format(time.RFC3339),
	))
	// Custom dir: direct get_usage through the same wrapper.
	writeClaudeUsageFixture(t, customDir, "control", fmt.Sprintf(`{"subscription_type":"pro","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":23,"resets_at":%q}}}`,
		now.Add(3*time.Hour).Format(time.RFC3339),
	))

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.cdirs.known = []string{customDir}

	n.refreshUsageWindows(t.Context())
	if envSeen, err := os.ReadFile(filepath.Join(defaultDir, "fixture-config-dir-env")); err != nil || string(envSeen) != "<unset>" {
		t.Errorf("default dir CLAUDE_CONFIG_DIR = %q (err %v), want <unset>", string(envSeen), err)
	}
	if envSeen, err := os.ReadFile(filepath.Join(customDir, "fixture-config-dir-env")); err != nil || string(envSeen) != customDir {
		t.Errorf("custom dir CLAUDE_CONFIG_DIR = %q (err %v), want %q", string(envSeen), err, customDir)
	}
	snap := n.usageSnapshot()
	if len(snap.Accounts) != 2 {
		t.Fatalf("expected 2 Claude accounts via login shell wrapper, got %+v", snap.Accounts)
	}
	var gotMax, gotPro bool
	for _, a := range snap.Accounts {
		if a.Name == "Claude Max" && a.Plan == "max" && len(a.Windows) == 1 && a.Windows[0].UsedPercent == 41 {
			gotMax = true
		}
		if a.Name == "Claude Pro" && a.Plan == "pro" && len(a.Windows) == 1 && a.Windows[0].UsedPercent == 23 {
			gotPro = true
		}
	}
	if !gotMax || !gotPro {
		t.Fatalf("unexpected accounts from login shell wrapper: %+v", snap.Accounts)
	}
}

// The probe's claude ends on the end of its input, as Claude Code does, so it removes its own sessions/<pid>.json:
// killed at once it left a file per probe in every config directory. And what it writes there is not activity: timed
// from its start, its own file made each directory look active at the next round, probed every five minutes for good
// (#19447). A claude of the user's still is.
func TestClaudeUsageProbeLeavesNoRegistrationAndIsNotItsOwnActivity(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)
	t.Setenv("PERSONA_TEST_CLAUDE_USAGE_REGISTER", "1")

	var ahead time.Duration // the clock runs, so the probe's writes fall between its start and its end
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return time.Now().Add(ahead) }
	t.Cleanup(func() { claudeUsageNow = prevNow })
	writeClaudeUsageFixture(t, defaultDir, "control", fmt.Sprintf(`{"subscription_type":"max","rate_limits_available":true,
		"rate_limits":{"five_hour":{"utilization":12,"resets_at":%q}}}`, time.Now().Add(4*time.Hour).Format(time.RFC3339)))

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != 1 {
		t.Fatalf("first round ran %d probes, want 1", got)
	}
	if snap := n.usageSnapshot(); len(snap.Accounts) != 1 {
		t.Fatalf("first round read %+v", snap.Accounts)
	}
	if left, _ := filepath.Glob(filepath.Join(defaultDir, "sessions", "*.json")); len(left) != 0 {
		t.Fatalf("the probe's claude left %v", left)
	}

	ahead += 10 * time.Minute
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != 1 {
		t.Fatalf("the probe's own files counted as activity: %d probes, want 1", got)
	}

	hist := filepath.Join(defaultDir, "history.jsonl") // the user's claude, after the last probe
	if err := os.WriteFile(hist, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// File times come from a coarse clock that may lag time.Now by a tick: a second later is surely after the probe.
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(hist, later, later); err != nil {
		t.Fatal(err)
	}
	ahead += 10 * time.Minute
	n.refreshUsageWindows(t.Context())
	if got := readProbeCount(t, defaultDir); got != 2 {
		t.Fatalf("activity after the probe ran %d probes in all, want 2", got)
	}
}

// probeSettingsRecord is one claude invocation's --settings, as the fake CLI saw it.
type probeSettingsRecord struct {
	Path     string
	Mode     string
	Settings map[string]any
}

func readProbeSettings(t *testing.T, dir string) []probeSettingsRecord {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "fixture-settings"))
	if err != nil {
		t.Fatalf("no probe settings recorded in %s: %v", dir, err)
	}
	var out []probeSettingsRecord
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var rec struct {
			Path     string         `json:"path"`
			Mode     string         `json:"mode"`
			Settings map[string]any `json:"settings"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("probe settings record %q: %v", line, err)
		}
		out = append(out, probeSettingsRecord{Path: rec.Path, Mode: rec.Mode, Settings: rec.Settings})
	}
	return out
}

// A config directory that keeps its routing in its own settings.json must be probed with it (#25907): without it the
// probe signed in on the default credential path, answered no windows, and that fallback disturbed a live session of
// the launcher using the same directory. Each directory gets its own file's sign-in keys, and none of the rest of it.
func TestClaudeUsageProbeCarriesEachConfigDirsSignInSettings(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	// Keep Codex CLI out of this test so only Claude is probed.
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	customDir := filepath.Join(home, ".claude-work")
	for _, d := range []string{defaultDir, customDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.cdirs.known = []string{customDir}

	reset := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	for _, d := range []string{defaultDir, customDir} {
		writeClaudeUsageFixture(t, d, "control", fmt.Sprintf(`{
			"subscription_type":"pro",
			"rate_limits_available":true,
			"rate_limits":{"five_hour":{"utilization":44,"resets_at":%q}}
		}`, reset))
	}
	if err := os.WriteFile(filepath.Join(defaultDir, "settings.json"), []byte(`{
		"env":{"ANTHROPIC_BASE_URL":"http://default.example","HTTPS_PROXY":"http://proxy.example:8080"},
		"model":"claude-opus-5-5",
		"apiKeyHelper":"/usr/local/bin/key-helper",
		"hooks":{"PreToolUse":[{"hooks":[]}]},
		"statusLine":{"type":"command","command":"npx statusline"},
		"permissions":{"allow":["Bash(ls:*)"]},
		"outputStyle":"Explanatory",
		"enableAllProjectMcpServers":true
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customDir, "settings.json"), []byte(`{
		"env":{"ANTHROPIC_BASE_URL":"http://work.example","ANTHROPIC_AUTH_TOKEN":"placeholder"},
		"model":"claude-opus-5-5",
		"enabledPlugins":{"someone@marketplace":true}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	n.refreshUsageWindows(t.Context())

	for _, tc := range []struct {
		dir   string
		env   map[string]any
		extra map[string]any
	}{
		{
			dir:   defaultDir,
			env:   map[string]any{"ANTHROPIC_BASE_URL": "http://default.example", "HTTPS_PROXY": "http://proxy.example:8080"},
			extra: map[string]any{"apiKeyHelper": "/usr/local/bin/key-helper"},
		},
		{
			dir: customDir,
			env: map[string]any{"ANTHROPIC_BASE_URL": "http://work.example", "ANTHROPIC_AUTH_TOKEN": "placeholder"},
		},
	} {
		got := readProbeSettings(t, tc.dir)
		if len(got) != 1 {
			t.Fatalf("%s: %d probes recorded, want 1: %+v", tc.dir, len(got), got)
		}
		if got[0].Mode != "-rw-------" {
			t.Errorf("%s: settings file mode %q, want -rw------- (it can hold a launcher's token)", tc.dir, got[0].Mode)
		}
		if _, err := os.Stat(got[0].Path); !os.IsNotExist(err) {
			t.Errorf("%s: the settings file outlived the probe (%v), want it removed with the probe's temp dir", tc.dir, err)
		}
		s := got[0].Settings
		if s["disableAllHooks"] != true {
			t.Errorf("%s: disableAllHooks = %v, want true", tc.dir, s["disableAllHooks"])
		}
		if s["model"] != "claude-opus-5-5" {
			t.Errorf("%s: model = %v, want the directory's own", tc.dir, s["model"])
		}
		env, _ := s["env"].(map[string]any)
		for name, want := range tc.env {
			if env[name] != want {
				t.Errorf("%s: env %s = %v, want %q", tc.dir, name, env[name], want)
			}
		}
		for name, want := range tc.extra {
			if s[name] != want {
				t.Errorf("%s: %s = %v, want %v", tc.dir, name, s[name], want)
			}
		}
		for _, name := range []string{"hooks", "statusLine", "permissions", "outputStyle", "enableAllProjectMcpServers", "enabledPlugins"} {
			if _, ok := s[name]; ok {
				t.Errorf("%s: %s reached the probe's settings, want the file's non-sign-in keys out of a background poll", tc.dir, name)
			}
		}
	}
}

// A directory with no settings.json, or one Claude Code could not read, is probed exactly as before: hooks off alone.
func TestClaudeUsageProbeSettingsWithoutUsableDirFile(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	prevCodex := codexUsageCLI
	codexUsageCLI = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { codexUsageCLI = prevCodex })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	customDir := filepath.Join(home, ".claude-work")
	for _, d := range []string{defaultDir, customDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	n := &Node{home: home, dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.cdirs.known = []string{customDir}

	reset := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	for _, d := range []string{defaultDir, customDir} {
		writeClaudeUsageFixture(t, d, "control", fmt.Sprintf(`{
			"subscription_type":"pro",
			"rate_limits_available":true,
			"rate_limits":{"five_hour":{"utilization":44,"resets_at":%q}}
		}`, reset))
	}
	// defaultDir: no settings.json at all. customDir: one Claude Code could not read.
	if err := os.WriteFile(filepath.Join(customDir, "settings.json"), []byte(`{"env":`), 0o600); err != nil {
		t.Fatal(err)
	}

	n.refreshUsageWindows(t.Context())

	for _, dir := range []string{defaultDir, customDir} {
		got := readProbeSettings(t, dir)
		if len(got) != 1 {
			t.Fatalf("%s: %d probes recorded, want 1: %+v", dir, len(got), got)
		}
		if len(got[0].Settings) != 1 || got[0].Settings["disableAllHooks"] != true {
			t.Errorf("%s: settings = %v, want hooks off alone", dir, got[0].Settings)
		}
	}
}

// A directory that answered no windows waits for the idle backoff however active it is: activity there cannot make a
// probe that cannot sign in succeed, and a round costs one process per directory (#25907).
func TestShouldProbeClaudeDirActiveWithoutWindowsWaitsForBackoff(t *testing.T) {
	now := time.Now().UTC()
	// active, no windows, well inside the idle backoff: not probed.
	if shouldProbeClaudeDir(now, claudeUsageProbe{at: now.Add(-10 * time.Minute)}, true, true, false) {
		t.Error("an active directory with no windows was probed at the minimum interval")
	}
	// active, no windows, past the idle backoff: probed.
	if !shouldProbeClaudeDir(now, claudeUsageProbe{at: now.Add(-claudeUsageIdleBackoff - time.Minute)}, true, true, false) {
		t.Error("an active directory with no windows was never probed again")
	}
	// active with windows, past the minimum interval: probed, as before.
	if !shouldProbeClaudeDir(now, claudeUsageProbe{at: now.Add(-10 * time.Minute), hasWindows: true}, true, true, false) {
		t.Error("an active directory with windows was not re-read at the minimum interval")
	}
	// idle with windows: not probed (it was already: no activity, no reset).
	if shouldProbeClaudeDir(now, claudeUsageProbe{at: now.Add(-10 * time.Minute), hasWindows: true}, true, false, false) {
		t.Error("an idle directory with windows was probed with no activity and no reset")
	}
	// inside the minimum interval: never probed, active or not.
	if shouldProbeClaudeDir(now, claudeUsageProbe{at: now.Add(-time.Minute), hasWindows: true}, true, true, false) {
		t.Error("a directory was probed inside the minimum interval")
	}
	// a fresh status-line reading of the only directory: not probed.
	if shouldProbeClaudeDir(now, claudeUsageProbe{}, false, false, true) {
		t.Error("a directory covered by a fresh status line was probed")
	}
}

func TestParseClaudeLocalPlan(t *testing.T) {
	cases := []struct {
		name            string
		body            string
		wantPlan        string
		wantDisplayName bool
		wantAccountName string
	}{
		{
			name:            "planDisplayName wins over org tier and type",
			body:            `{"oauthAccount":{"emailAddress":"user@example.com","planDisplayName":"Ultra","organizationType":"claude_max","organizationRateLimitTier":"default_claude_max_20x","seatTier":null,"userRateLimitTier":null}}`,
			wantPlan:        "ultra",
			wantDisplayName: true,
			wantAccountName: "Claude Ultra",
		},
		{
			name:            "generic family planDisplayName preserves same-family multiplier tier",
			body:            `{"oauthAccount":{"planDisplayName":"Claude Max","userRateLimitTier":"default_claude_max_20x"}}`,
			wantPlan:        "max 20x",
			wantDisplayName: true,
			wantAccountName: "Claude Max 20x",
		},
		{
			name:            "planDisplayName strips leading Claude prefix",
			body:            `{"oauthAccount":{"planDisplayName":"Claude Max 20x"}}`,
			wantPlan:        "max 20x",
			wantDisplayName: true,
			wantAccountName: "Claude Max 20x",
		},
		{
			name:            "userRateLimitTier precedes organizationRateLimitTier",
			body:            `{"oauthAccount":{"userRateLimitTier":"default_claude_ultra","organizationRateLimitTier":"default_claude_max_20x","organizationType":"claude_max"}}`,
			wantPlan:        "ultra",
			wantAccountName: "Claude Ultra",
		},
		{
			name:            "organizationRateLimitTier fallback extracts max 20x",
			body:            `{"oauthAccount":{"organizationRateLimitTier":"default_claude_max_20x","organizationType":"claude_max"}}`,
			wantPlan:        "max 20x",
			wantAccountName: "Claude Max 20x",
		},
		{
			name:            "generic default_claude_ai skips to organizationType",
			body:            `{"oauthAccount":{"organizationRateLimitTier":"default_claude_ai","organizationType":"claude_pro"}}`,
			wantPlan:        "pro",
			wantAccountName: "Claude Pro",
		},
		{
			name:            "seatTier fallback when org fields are generic",
			body:            `{"oauthAccount":{"organizationRateLimitTier":"default_claude_ai","organizationType":"claude_ai","seatTier":"seat_tier_claude_enterprise"}}`,
			wantPlan:        "enterprise",
			wantAccountName: "Claude Enterprise",
		},
		{
			name:            "generic claude_ai only degrades to empty",
			body:            `{"oauthAccount":{"organizationRateLimitTier":"default_claude_ai","organizationType":"claude_ai"}}`,
			wantPlan:        "",
			wantAccountName: "Claude",
		},
		{
			name:            "control characters and overlong strings are rejected",
			body:            `{"oauthAccount":{"planDisplayName":"Ultra\nInjected","organizationType":"` + strings.Repeat("a", 80) + `"}}`,
			wantPlan:        "",
			wantAccountName: "Claude",
		},
		{
			name:            "null oauthAccount or malformed JSON degrades cleanly",
			body:            `{"oauthAccount":null}`,
			wantPlan:        "",
			wantAccountName: "Claude",
		},
		{
			name:            "invalid JSON degrades cleanly",
			body:            `{"oauthAccount":`,
			wantPlan:        "",
			wantAccountName: "Claude",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseClaudeLocalPlan([]byte(tc.body))
			if got.plan != tc.wantPlan || got.fromDisplayName != tc.wantDisplayName {
				t.Fatalf("parseClaudeLocalPlan = %+v, want plan=%q fromDisplayName=%v", got, tc.wantPlan, tc.wantDisplayName)
			}
			if gotName := claudeAccountName(got.plan); gotName != tc.wantAccountName {
				t.Errorf("claudeAccountName(%q) = %q, want %q", got.plan, gotName, tc.wantAccountName)
			}
		})
	}
}

func TestParseClaudeLocalAccountKey(t *testing.T) {
	acctA := parseClaudeLocalPlan([]byte(`{"oauthAccount":{"accountUuid":"acct-uuid-1","organizationUuid":"org-uuid-1","emailAddress":"alice@example.com","planDisplayName":"Max"}}`))
	acctAUpper := parseClaudeLocalPlan([]byte(`{"oauthAccount":{"accountUuid":" ACCT-UUID-1 ","organizationUuid":"ORG-UUID-1"}}`))
	acctB := parseClaudeLocalPlan([]byte(`{"oauthAccount":{"accountUuid":"acct-uuid-2","organizationUuid":"org-uuid-1","planDisplayName":"Max"}}`))
	acctAOtherOrg := parseClaudeLocalPlan([]byte(`{"oauthAccount":{"accountUuid":"acct-uuid-1","organizationUuid":"org-uuid-2"}}`))
	noUUID := parseClaudeLocalPlan([]byte(`{"oauthAccount":{"emailAddress":"alice@example.com","planDisplayName":"Max"}}`))
	badUUID := parseClaudeLocalPlan([]byte(`{"oauthAccount":{"accountUuid":"bad uuid\nwith space"}}`))

	if acctA.accountKey == "" || len(acctA.accountKey) != 64 {
		t.Fatalf("expected 64-hex SHA-256 accountKey, got %q", acctA.accountKey)
	}
	if strings.Contains(acctA.accountKey, "acct-uuid-1") || strings.Contains(acctA.accountKey, "alice") {
		t.Fatalf("accountKey leaked raw identifier: %q", acctA.accountKey)
	}
	if acctA.accountKey != acctAUpper.accountKey {
		t.Fatalf("expected case/whitespace-normalized accountKey match: %q vs %q", acctA.accountKey, acctAUpper.accountKey)
	}
	if acctA.accountKey == acctB.accountKey || acctA.accountKey == acctAOtherOrg.accountKey {
		t.Fatalf("distinct accounts collided: A=%q B=%q otherOrg=%q", acctA.accountKey, acctB.accountKey, acctAOtherOrg.accountKey)
	}
	if noUUID.accountKey != "" || badUUID.accountKey != "" {
		t.Fatalf("expected empty accountKey for missing/invalid UUID, got noUUID=%q badUUID=%q", noUUID.accountKey, badUUID.accountKey)
	}
}

func TestDedupeClaudeUsageRespectsAccountKeys(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	r5 := now.Add(2 * time.Hour)
	r5AfterReset := r5.Add(5 * time.Hour)

	// Two distinct AccountKeys with identical reset seconds must NOT merge.
	distinct := map[string]proto.UsageNodeAccount{
		claudeStreamUsageKey("claude", "a"): {
			AccountKey: "key-a", SourceKey: claudeStreamUsageKey("claude", "a"),
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 30, ResetsAt: &r5}},
			},
		},
		claudeUsagePrefix + "b": {
			AccountKey: "key-b", SourceKey: claudeUsagePrefix + "b",
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Pro", SampledAt: now.Add(-time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 10, ResetsAt: &r5}},
			},
		},
	}
	dedupeClaudeUsage(distinct, now)
	if len(distinct) != 2 {
		t.Fatalf("distinct AccountKeys wrongly merged: %+v", distinct)
	}

	// Matching AccountKeys merge even when the newer reading rolled over to a new reset window.
	sameKey := map[string]proto.UsageNodeAccount{
		claudeStreamUsageKey("claude", "a"): {
			AccountKey: "key-a", SourceKey: claudeStreamUsageKey("claude", "a"),
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 4, ResetsAt: &r5AfterReset}},
			},
		},
		claudeUsagePrefix + "a": {
			AccountKey: "key-a", SourceKey: claudeUsagePrefix + "a",
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max", Plan: "max", SampledAt: now.Add(-10 * time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 92, ResetsAt: &r5}},
			},
		},
	}
	dedupeClaudeUsage(sameKey, now)
	if len(sameKey) != 1 {
		t.Fatalf("matching AccountKeys did not merge across rollover: %+v", sameKey)
	}
	for _, got := range sameKey {
		if got.AccountKey != "key-a" || got.Plan != "max" || got.Windows[0].UsedPercent != 4 {
			t.Fatalf("unexpected merged account: %+v", got)
		}
	}
}

func TestReadClaudeLocalPlanAndApply(t *testing.T) {
	home := t.TempDir()
	custom := filepath.Join(home, "custom-claude")
	if err := os.MkdirAll(custom, 0o700); err != nil {
		t.Fatal(err)
	}
	// Missing file returns empty without error.
	if got := readClaudeLocalPlan(claudeGlobalConfigPath(home, "")); got.plan != "" {
		t.Fatalf("missing file returned %+v", got)
	}
	// Directory in place of .claude.json returns empty without error.
	dirAsFile := filepath.Join(t.TempDir(), ".claude.json")
	if err := os.MkdirAll(dirAsFile, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeLocalPlan(dirAsFile); got.plan != "" {
		t.Fatalf("directory path returned %+v", got)
	}

	defaultCfg := claudeGlobalConfigPath(home, "")
	if err := os.WriteFile(defaultCfg, []byte(`{"oauthAccount":{"planDisplayName":"Ultra","organizationType":"claude_max"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeLocalPlan(defaultCfg); got.plan != "ultra" || !got.fromDisplayName {
		t.Fatalf("default config plan = %+v, want ultra (display)", got)
	}
	// Updating the file invalidates the stat cache.
	if err := os.WriteFile(defaultCfg, []byte(`{"oauthAccount":{"organizationRateLimitTier":"default_claude_max_20x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(defaultCfg, future, future)
	if got := readClaudeLocalPlan(defaultCfg); got.plan != "max 20x" || got.fromDisplayName {
		t.Fatalf("updated config plan = %+v, want max 20x", got)
	}

	// Custom CLAUDE_CONFIG_DIR reads <configDir>/.claude.json independently of ~/.claude.json.
	customCfg := claudeGlobalConfigPath(home, custom)
	if err := os.WriteFile(customCfg, []byte(`{"oauthAccount":{"organizationType":"claude_team"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeLocalPlan(customCfg); got.plan != "team" {
		t.Fatalf("custom config plan = %+v, want team", got)
	}

	// applyClaudeLocalPlan fills empty plans, refines matching families, prefers explicit planDisplayName,
	// and preserves an unrelated CLI plan when local only has an inferred tier.
	empty := proto.UsageAccount{Provider: "claude", Name: "Claude"}
	applyClaudeLocalPlan(&empty, claudeLocalPlan{plan: "max 20x"})
	if empty.Plan != "max 20x" || empty.Name != "Claude Max 20x" {
		t.Errorf("empty account = %+v", empty)
	}
	maxAcct := proto.UsageAccount{Provider: "claude", Name: "Claude Max", Plan: "max"}
	applyClaudeLocalPlan(&maxAcct, claudeLocalPlan{plan: "ultra", fromDisplayName: true})
	if maxAcct.Plan != "ultra" || maxAcct.Name != "Claude Ultra" {
		t.Errorf("displayName override = %+v", maxAcct)
	}
	maxFamily := proto.UsageAccount{Provider: "claude", Name: "Claude Max", Plan: "max"}
	applyClaudeLocalPlan(&maxFamily, claudeLocalPlan{plan: "max 20x"})
	if maxFamily.Plan != "max 20x" || maxFamily.Name != "Claude Max 20x" {
		t.Errorf("family refinement = %+v", maxFamily)
	}
	proAcct := proto.UsageAccount{Provider: "claude", Name: "Claude Pro", Plan: "pro"}
	applyClaudeLocalPlan(&proAcct, claudeLocalPlan{plan: "max"})
	if proAcct.Plan != "pro" || proAcct.Name != "Claude Pro" {
		t.Errorf("unrelated non-display local tier overwrote CLI plan: %+v", proAcct)
	}
	// A generic same-family planDisplayName ("max") must never downgrade a more specific tier ("max 20x").
	max20x := proto.UsageAccount{Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x"}
	applyClaudeLocalPlan(&max20x, claudeLocalPlan{plan: "max", fromDisplayName: true})
	if max20x.Plan != "max 20x" || max20x.Name != "Claude Max 20x" {
		t.Errorf("generic same-family planDisplayName downgraded tier: %+v", max20x)
	}

	// Oversized file beyond claudeLocalPlanMaxBytes degrades cleanly to empty.
	prevMax := claudeLocalPlanMaxBytes
	claudeLocalPlanMaxBytes = 32
	t.Cleanup(func() { claudeLocalPlanMaxBytes = prevMax })
	oversized := filepath.Join(t.TempDir(), ".claude.json")
	if err := os.WriteFile(oversized, []byte(`{"oauthAccount":{"planDisplayName":"Ultra","padding":"1234567890"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeLocalPlan(oversized); got.plan != "" {
		t.Fatalf("oversized file returned %+v, want empty", got)
	}
	claudeLocalPlanMaxBytes = prevMax

	// Atomic rename replacement with identical size and timestamp still invalidates cache via os.SameFile.
	sameSizeDir := t.TempDir()
	sameSizePath := filepath.Join(sameSizeDir, ".claude.json")
	fixedTime := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	bodyA := `{"oauthAccount":{"planDisplayName":"Pro"}}`
	bodyB := `{"oauthAccount":{"planDisplayName":"Max"}}`
	if len(bodyA) != len(bodyB) {
		t.Fatalf("fixture bodies differ in size: %d vs %d", len(bodyA), len(bodyB))
	}
	if err := os.WriteFile(sameSizePath, []byte(bodyA), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(sameSizePath, fixedTime, fixedTime)
	if got := readClaudeLocalPlan(sameSizePath); got.plan != "pro" {
		t.Fatalf("initial same-size read = %+v, want pro", got)
	}
	tmpReplacement := filepath.Join(sameSizeDir, ".claude.json.tmp")
	if err := os.WriteFile(tmpReplacement, []byte(bodyB), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(tmpReplacement, fixedTime, fixedTime)
	if err := os.Rename(tmpReplacement, sameSizePath); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeLocalPlan(sameSizePath); got.plan != "max" {
		t.Fatalf("post-rename same-size/same-mtime read = %+v, want max", got)
	}
}

func TestDedupeClaudeUsagePreservesPlanOnWinningStatusLine(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	r5 := now.Add(3 * time.Hour)
	r5Jitter := r5.Add(time.Second)

	// Fresh status-line drop beating enriched CLI reading inherits its plan and formatted name.
	fresh := map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-2 * time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 31, ResetsAt: &r5}},
			},
		},
		claudeUsagePrefix + "same": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 32, ResetsAt: &r5Jitter}},
			},
		},
	}
	dedupeClaudeUsage(fresh, now)
	if got, ok := fresh["claude:claude.json"]; !ok || len(fresh) != 1 || got.Plan != "max 20x" || got.Name != "Claude Max 20x" {
		t.Fatalf("fresh status drop lost CLI plan: %+v", fresh)
	}

	// Non-fresh status drop that is still newer than CLI also inherits its plan.
	newer := map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-20 * time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 40, ResetsAt: &r5}},
			},
		},
		claudeUsagePrefix + "same": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Ultra", Plan: "ultra", SampledAt: now.Add(-25 * time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 35, ResetsAt: &r5Jitter}},
			},
		},
	}
	dedupeClaudeUsage(newer, now)
	if got, ok := newer["claude:claude.json"]; !ok || len(newer) != 1 || got.Plan != "ultra" || got.Name != "Claude Ultra" {
		t.Fatalf("newer status drop lost CLI plan: %+v", newer)
	}

	// Ambiguous case: two status drops match the same CLI reset -> do not guess which drop receives the plan.
	ambiguous := map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 10, ResetsAt: &r5}},
			},
		},
		"claude:claude-b.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 20, ResetsAt: &r5}},
			},
		},
		claudeUsagePrefix + "same": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Ultra", Plan: "ultra", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 15, ResetsAt: &r5Jitter}},
			},
		},
	}
	dedupeClaudeUsage(ambiguous, now)
	if ambiguous["claude:claude-a.json"].Plan != "" || ambiguous["claude:claude-b.json"].Plan != "" {
		t.Fatalf("ambiguous status drops unexpectedly received CLI plan: %+v", ambiguous)
	}
	// Ambiguous case 2: two CLI readings match the same unnamed status drop -> must NOT guess which plan applies.
	ambiguousCLI := map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now.Add(-time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 10, ResetsAt: &r5}},
			},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 15, ResetsAt: &r5Jitter}},
			},
		},
		claudeUsagePrefix + "b": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Pro", Plan: "pro", SampledAt: now,
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 20, ResetsAt: &r5Jitter}},
			},
		},
	}
	dedupeClaudeUsage(ambiguousCLI, now)
	if ambiguousCLI["claude:claude.json"].Plan != "" {
		t.Fatalf("unnamed status drop matching two CLIs guessed a plan: %+v", ambiguousCLI)
	}
}

func TestMergeUsagePersistsCarriedClaudePlanAcrossRefreshesAndCLIExpiry(t *testing.T) {
	t0 := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	r5 := t0.Add(3 * time.Hour)
	r5Jitter := r5.Add(time.Second)
	r7 := t0.Add(5 * 24 * time.Hour)

	// Round 1: unnamed status drop + 1-to-1 matching enriched CLI reading -> tier persisted into stored state.
	kept := mergeUsage(nil, map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: t0,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 25, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 10, ResetsAt: &r7},
				},
			},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: t0,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 25, ResetsAt: &r5Jitter},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 10, ResetsAt: &r7},
				},
			},
		},
	}, t0)
	if got := kept["claude:claude.json"]; got.Plan != "max 20x" || got.Name != "Claude Max 20x" {
		t.Fatalf("round 1 stored status drop lost CLI plan: %+v", got)
	}

	// Keep the status drop refreshed at +2d and +4d (same live 7d window across 5h rollovers) while the CLI reading
	// expires past usageWindowsMaxAge (>3d). Stored state and snapshot keep "max 20x".
	t2 := t0.Add(2 * 24 * time.Hour)
	r5At2 := t2.Add(4 * time.Hour)
	kept = mergeUsage(kept, map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: t2,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 30, ResetsAt: &r5At2},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 15, ResetsAt: &r7},
				},
			},
		},
	}, t2)
	t4 := t0.Add(4 * 24 * time.Hour)
	r5At4 := t4.Add(4 * time.Hour)
	kept = mergeUsage(kept, map[string]proto.UsageNodeAccount{
		"claude:claude.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: t4,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 45, ResetsAt: &r5At4},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 20, ResetsAt: &r7},
				},
			},
		},
	}, t4)
	if _, hasCLI := kept[claudeUsagePrefix+"a"]; hasCLI {
		t.Fatalf("expired CLI reading was not dropped at +4d: %+v", kept)
	}
	if got := kept["claude:claude.json"]; got.Plan != "max 20x" || got.Name != "Claude Max 20x" {
		t.Fatalf("post-expiry status drop lost carried plan: %+v", got)
	}
	snap := formatUsageSnapshot(maps.Clone(kept), t4)
	if len(snap.Accounts) != 1 || snap.Accounts[0].Plan != "max 20x" || snap.Accounts[0].Name != "Claude Max 20x" {
		t.Fatalf("post-expiry snapshot = %+v, want Claude Max 20x", snap.Accounts)
	}

	// Adversarial regression: named persona_account drops NEVER inherit heuristic plans from unnamed CLI readings
	// on shared reset seconds—even across email switches, fresh re-probes in found, and 3-day sleep/expiry.
	t1 := t0.Add(time.Hour)
	t1b := t1.Add(5 * time.Minute) // within claudeUsageStatusFresh so the fresh named drop wins over the CLI reading
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return t1b }
	t.Cleanup(func() { claudeUsageNow = prevNow })
	namedState := mergeUsage(nil, map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: t0,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 25, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 10, ResetsAt: &r7},
				},
			},
			Details: &proto.UsageAccountDetails{Email: "a@example.com"},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: t0,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 25, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 10, ResetsAt: &r7},
				},
			},
		},
	}, t0)
	if got := namedState["claude:claude-a.json"]; got.Plan != "" || got.Name != "Claude" {
		t.Fatalf("named drop inherited unnamed CLI plan: %+v", got)
	}
	// Switch to other@example.com AND freshly re-probe the old CLI in found with identical reset seconds.
	switchedWithFreshCLI := mergeUsage(namedState, map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: t1,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 12, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 5, ResetsAt: &r7},
				},
			},
			Details: &proto.UsageAccountDetails{Email: "other@example.com"},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: t1b,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 26, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 11, ResetsAt: &r7},
				},
			},
		},
	}, t1b)
	if got := switchedWithFreshCLI["claude:claude-a.json"]; got.Plan != "" || got.Name != "Claude" {
		t.Fatalf("switched email with freshly re-probed CLI leaked plan: %+v", got)
	}
	if snap := formatUsageSnapshot(maps.Clone(switchedWithFreshCLI), t1b); len(snap.Accounts) != 1 || snap.Accounts[0].Plan != "" || snap.Accounts[0].Name != "Claude" {
		t.Fatalf("snapshot after switch with fresh CLI leaked plan: %+v", snap.Accounts)
	}

	// Plan upgrade: a strictly newer 1-to-1 CLI reading updates a previously carried tier on an unnamed status drop.
	tUp := t0.Add(2 * time.Hour)
	upgraded := mergeUsage(
		mergeUsage(nil, map[string]proto.UsageNodeAccount{
			"claude:claude.json": {
				UsageAccount: proto.UsageAccount{
					Provider: "claude", Name: "Claude", SampledAt: t0,
					Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 25, ResetsAt: &r5}},
				},
			},
			claudeUsagePrefix + "a": {
				UsageAccount: proto.UsageAccount{
					Provider: "claude", Name: "Claude Max", Plan: "max", SampledAt: t0,
					Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 25, ResetsAt: &r5}},
				},
			},
		}, t0),
		map[string]proto.UsageNodeAccount{
			"claude:claude.json": {
				UsageAccount: proto.UsageAccount{
					Provider: "claude", Name: "Claude", SampledAt: tUp,
					Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 30, ResetsAt: &r5}},
				},
			},
			claudeUsagePrefix + "a": {
				UsageAccount: proto.UsageAccount{
					Provider: "claude", Name: "Claude Ultra", Plan: "ultra", SampledAt: tUp.Add(time.Second),
					Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 30, ResetsAt: &r5}},
				},
			},
		},
		tUp.Add(time.Second),
	)
	if got := upgraded["claude:claude.json"]; got.Plan != "ultra" || got.Name != "Claude Ultra" {
		t.Fatalf("plan upgrade was not reflected on unnamed status drop: %+v", got)
	}
}

func TestDedupeClaudeUsageOutlivedNamedDropClearsUnnamedHeuristicPlan(t *testing.T) {
	now := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
	r5 := now.Add(3 * time.Hour)
	r7 := now.Add(5 * 24 * time.Hour)
	staleAt := now.Add(-claudeUsageStatusFresh - 5*time.Minute)
	cliAt := now.Add(-2 * time.Minute)

	// 1. Stale named drop (> claudeUsageStatusFresh) replaced by a newer unnamed CLI reading via outlived:
	//    Details.Email stays, but the CLI's heuristic local-config Plan/Name must NOT leak onto the named seat.
	outlived := map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: staleAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 12, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 5, ResetsAt: &r7},
				},
			},
			Details: &proto.UsageAccountDetails{Email: "other@example.com"},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: cliAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 26, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 11, ResetsAt: &r7},
				},
			},
		},
	}
	dedupeClaudeUsage(outlived, now)
	got, ok := outlived[claudeUsagePrefix+"a"]
	if len(outlived) != 1 || !ok || got.Details == nil || got.Details.Email != "other@example.com" {
		t.Fatalf("outlived named drop did not transfer Details: %+v", outlived)
	}
	if got.Plan != "" || got.Name != "Claude" {
		t.Fatalf("outlived named drop inherited unnamed CLI plan: %+v", got)
	}

	// 2. Same stale named drop + newer CLI + even newer unnamed stream reading with heuristic Plan:
	//    mergeClaudeUsageAccount must keep Details.Email while clearing heuristic Plan/Name.
	withNewerStream := map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: staleAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 12, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 5, ResetsAt: &r7},
				},
			},
			Details: &proto.UsageAccountDetails{Email: "other@example.com"},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: cliAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 26, ResetsAt: &r5},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 11, ResetsAt: &r7},
				},
			},
		},
		"claude-stream:default": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: now.Add(-time.Minute),
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 30, ResetsAt: &r5},
				},
			},
		},
	}
	dedupeClaudeUsage(withNewerStream, now)
	sGot, sOK := withNewerStream["claude-stream:default"]
	if len(withNewerStream) != 1 || !sOK || sGot.Details == nil || sGot.Details.Email != "other@example.com" {
		t.Fatalf("outlived + newer stream lost Details: %+v", withNewerStream)
	}
	if sGot.Plan != "" || sGot.Name != "Claude" {
		t.Fatalf("outlived + newer stream leaked heuristic plan: %+v", sGot)
	}

	// 3. Same stale named drop + newer CLI + older unnamed stream reading with heuristic Plan:
	withOlderStream := map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: staleAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 12, ResetsAt: &r5},
				},
			},
			Details: &proto.UsageAccountDetails{Email: "other@example.com", Plan: "pro"},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: now.Add(-time.Minute),
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 26, ResetsAt: &r5},
				},
			},
		},
		"claude-stream:default": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: cliAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 24, ResetsAt: &r5},
				},
			},
		},
	}
	dedupeClaudeUsage(withOlderStream, now)
	cGot, cOK := withOlderStream[claudeUsagePrefix+"a"]
	if len(withOlderStream) != 1 || !cOK || cGot.Details == nil || cGot.Details.Email != "other@example.com" || cGot.Details.Plan != "pro" {
		t.Fatalf("outlived + older stream lost Details: %+v", withOlderStream)
	}
	if cGot.Plan != "" || cGot.Name != "Claude" {
		t.Fatalf("outlived + older stream leaked heuristic plan: %+v", cGot)
	}

	// 4. Plan-only persona_account drop (no email) older than claudeUsageStatusFresh + newer matching CLI:
	//    the plan-only drop must NOT be deleted and keeps its own row with Details.Plan == "pro".
	planOnly := map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: staleAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 12, ResetsAt: &r5},
				},
			},
			Details: &proto.UsageAccountDetails{Plan: "pro"},
		},
		claudeUsagePrefix + "a": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: cliAt,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 26, ResetsAt: &r5},
				},
			},
		},
	}
	dedupeClaudeUsage(planOnly, now)
	pGot, pOK := planOnly["claude:claude-a.json"]
	if !pOK || pGot.Details == nil || pGot.Details.Email != "" || pGot.Details.Plan != "pro" {
		t.Fatalf("stale plan-only persona_account drop lost its row/plan: %+v", planOnly)
	}
	if pGot.Plan != "" || pGot.Name != "Claude" {
		t.Fatalf("stale plan-only drop inherited CLI plan: %+v", pGot)
	}
}

func TestRestoreUsageWindowsSanitizesContaminatedClaudeDetails(t *testing.T) {
	now := time.Now().Truncate(time.Second).UTC()
	r5 := now.Add(2 * time.Hour)
	nodeDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(nodeDir, "usage"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Legacy/contaminated persisted state: named seat carries stale heuristic top-level Plan/Name.
	legacy := map[string]proto.UsageNodeAccount{
		"claude:claude-a.json": {
			UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", SampledAt: now.Add(-time.Minute),
				Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 22, ResetsAt: &r5}},
			},
			Details: &proto.UsageAccountDetails{Email: "other@example.com"},
		},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeDir, "usage", "windows.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	n := &Node{dir: nodeDir}
	n.restoreUsageWindows(now)
	n.usageWin.mu.Lock()
	restored := n.usageWin.accounts["claude:claude-a.json"]
	dirty := n.usageWin.dirty
	n.usageWin.mu.Unlock()
	if !dirty {
		t.Fatalf("expected restoreUsageWindows to mark sanitized state dirty")
	}
	if restored.Plan != "" || restored.Name != "Claude" || restored.Details == nil || restored.Details.Email != "other@example.com" {
		t.Fatalf("restored named seat was not sanitized: %+v", restored)
	}

	// formatUsageSnapshot also sanitizes directly even if dedupeClaudeUsage returns early.
	snap := formatUsageSnapshot(maps.Clone(legacy), now)
	if len(snap.Accounts) != 1 || snap.Accounts[0].Plan != "" || snap.Accounts[0].Name != "Claude" ||
		snap.Accounts[0].Details == nil || snap.Accounts[0].Details.Email != "other@example.com" {
		t.Fatalf("formatUsageSnapshot did not sanitize contaminated named seat: %+v", snap.Accounts)
	}
}

func TestCollectUsageWindowsEnrichesUnambiguousClaudeStatusDrop(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	resets := now.Add(2 * time.Hour).Unix()
	dropBody := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":%d}}}`, resets)

	// Single unnamed status drop + single Claude config dir -> unambiguously enriched from ~/.claude.json.
	home := t.TempDir()
	nodeDir := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(nodeDir, "usage"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"planDisplayName":"Ultra"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeDir, "usage", "claude.json"), []byte(dropBody), 0o600); err != nil {
		t.Fatal(err)
	}
	n := &Node{home: home, dir: nodeDir}
	found := n.collectUsageWindowsWithClaudeDirs(now, nil, []string{defaultDir})
	got, ok := found["claude:claude.json"]
	if !ok || got.Plan != "ultra" || got.Name != "Claude Ultra" {
		t.Fatalf("single drop + single dir = %+v (ok=%v), want plan=ultra name=Claude Ultra", got, ok)
	}

	// Multiple Claude config dirs -> ambiguous, must NOT guess.
	workDir := filepath.Join(home, ".claude-work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	multiDirFound := n.collectUsageWindowsWithClaudeDirs(now, nil, []string{defaultDir, workDir})
	if a := multiDirFound["claude:claude.json"]; a.Plan != "" || a.Name != "Claude" {
		t.Fatalf("single drop + multiple dirs guessed plan: %+v", a)
	}

	// Multiple status-line drops -> ambiguous, must NOT guess.
	if err := os.WriteFile(filepath.Join(nodeDir, "usage", "claude-work.json"), []byte(dropBody), 0o600); err != nil {
		t.Fatal(err)
	}
	multiDropFound := n.collectUsageWindowsWithClaudeDirs(now, nil, []string{defaultDir})
	if multiDropFound["claude:claude.json"].Plan != "" || multiDropFound["claude:claude-work.json"].Plan != "" {
		t.Fatalf("multiple drops guessed plan: %+v", multiDropFound)
	}
}

func TestClaudeConfigPathForDirDistinguishesExplicitDefaultProfile(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	now := time.Now().Truncate(time.Second)
	resets := now.Add(2 * time.Hour).Unix()
	dropBody := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":%d}}}`, resets)

	setup := func(t *testing.T, writeRoot, writeExplicit bool) (*Node, string) {
		t.Helper()
		home := t.TempDir()
		nodeDir := t.TempDir()
		defaultDir := filepath.Join(home, ".claude")
		if err := os.MkdirAll(defaultDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(nodeDir, "usage"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(nodeDir, "usage", "claude.json"), []byte(dropBody), 0o600); err != nil {
			t.Fatal(err)
		}
		if writeRoot {
			if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"planDisplayName":"Ultra"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if writeExplicit {
			if err := os.WriteFile(filepath.Join(defaultDir, ".claude.json"), []byte(`{"oauthAccount":{"planDisplayName":"Pro"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return &Node{home: home, dir: nodeDir}, defaultDir
	}

	// 1. Node env CLAUDE_CONFIG_DIR unset, but claude_start_dir explicitly selects ~/.claude:
	//    must read ~/.claude/.claude.json (Pro), NEVER ~/.claude.json (Ultra).
	nStart, defaultDir := setup(t, true, true)
	start := defaultDir
	nStart.claudeStartDir.Store(&start)
	foundStart := nStart.collectUsageWindowsWithClaudeDirs(now, nil, []string{defaultDir})
	if got := foundStart["claude:claude.json"]; got.Plan != "pro" || got.Name != "Claude Pro" {
		t.Fatalf("claude_start_dir=~/.claude got %+v, want plan=pro name=Claude Pro", got)
	}

	// 2. Both ~/.claude.json (Ultra) and ~/.claude/.claude.json (Pro) exist with no explicit plain-claude
	//    pinning (e.g. a launcher or shell ran CLAUDE_CONFIG_DIR=~/.claude): ambiguous, must NOT label Ultra.
	nDual, defaultDir2 := setup(t, true, true)
	foundDual := nDual.collectUsageWindowsWithClaudeDirs(now, nil, []string{defaultDir2})
	if got := foundDual["claude:claude.json"]; got.Plan != "" || got.Name != "Claude" {
		t.Fatalf("dual ~/.claude.json + ~/.claude/.claude.json guessed %+v, want empty plan", got)
	}

	// 3. Managed launcher explicitly sets CLAUDE_CONFIG_DIR=~/.claude while ~/.claude.json exists:
	//    ambiguous, must NOT label from ~/.claude.json.
	nLauncher, defaultDir3 := setup(t, true, false)
	nLauncher.managed.byID = map[string]proto.ManagedLauncher{
		"explicit-default": {Name: "explicit-default", Env: "CLAUDE_CONFIG_DIR=" + defaultDir3},
	}
	foundLauncher := nLauncher.collectUsageWindowsWithClaudeDirs(now, nil, []string{defaultDir3})
	if got := foundLauncher["claude:claude.json"]; got.Plan != "" || got.Name != "Claude" {
		t.Fatalf("managed launcher CLAUDE_CONFIG_DIR=~/.claude guessed %+v, want empty plan", got)
	}

	// 4. Only ~/.claude/.claude.json exists (without ~/.claude.json): unambiguously reads Pro.
	nOnlyExplicit, defaultDir4 := setup(t, false, true)
	foundOnlyExplicit := nOnlyExplicit.collectUsageWindowsWithClaudeDirs(now, nil, []string{defaultDir4})
	if got := foundOnlyExplicit["claude:claude.json"]; got.Plan != "pro" || got.Name != "Claude Pro" {
		t.Fatalf("only ~/.claude/.claude.json got %+v, want plan=pro name=Claude Pro", got)
	}
}

func TestCollectClaudeCLIUsageReadsLocalPlan(t *testing.T) {
	useFakeClaudeUsageCLI(t)
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	prevNow := claudeUsageNow
	claudeUsageNow = func() time.Time { return now }
	t.Cleanup(func() { claudeUsageNow = prevNow })

	home := t.TempDir()
	defaultDir := filepath.Join(home, ".claude")
	workDir := filepath.Join(home, ".claude-work")
	for _, d := range []string{defaultDir, workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Default ~/.claude uses ~/.claude.json (planDisplayName: "Ultra"); custom workDir uses workDir/.claude.json.
	if err := os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"oauthAccount":{"planDisplayName":"Ultra","organizationType":"claude_max","organizationRateLimitTier":"default_claude_max_20x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, ".claude.json"),
		[]byte(`{"oauthAccount":{"organizationRateLimitTier":"default_claude_max_20x","organizationType":"claude_max"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Both fixtures omit subscription_type (or return generic max) so local .claude.json supplies/refines the tier.
	writeClaudeUsageFixture(t, defaultDir, "control", `{"rate_limits_available":true,"subscription_type":"max","rate_limits":{"five_hour":{"utilization":22,"resets_at":"2026-11-21T16:00:00Z"}}}`)
	writeClaudeUsageFixture(t, workDir, "control", `{"rate_limits_available":true,"subscription_type":"max","rate_limits":{"five_hour":{"utilization":44,"resets_at":"2026-11-21T17:00:00Z"}}}`)
	t.Setenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR", defaultDir)

	n := &Node{home: home, dir: t.TempDir()}
	found := map[string]proto.UsageNodeAccount{}
	n.collectClaudeCLIUsage(context.Background(), []string{defaultDir, workDir}, nil, found)

	defaultAcct, ok := found[claudeUsagePrefix+codexUsageKey(realPath(defaultDir))]
	if !ok || defaultAcct.Plan != "ultra" || defaultAcct.Name != "Claude Ultra" {
		t.Fatalf("default dir account = %+v (ok=%v), want plan=ultra name=Claude Ultra", defaultAcct, ok)
	}
	workAcct, ok := found[claudeUsagePrefix+codexUsageKey(realPath(workDir))]
	if !ok || workAcct.Plan != "max 20x" || workAcct.Name != "Claude Max 20x" {
		t.Fatalf("work dir account = %+v (ok=%v), want plan=max 20x name=Claude Max 20x", workAcct, ok)
	}
}

func useFakeClaudeUsageCLI(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude CLI launcher uses a POSIX shell")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\nexec " + shellQuote(binary) + " -- \"$@\"\n"
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	previous := claudeUsageCommand
	claudeUsageCommand = func(ctx context.Context, _ string, env []string, args []string, _ bool) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, cli, args...)
		cmd.Env = env
		return cmd, nil
	}
	t.Cleanup(func() { claudeUsageCommand = previous })
	t.Setenv("PERSONA_TEST_CLAUDE_USAGE_CLI", "1")
}

func writeClaudeUsageFixture(t *testing.T, dir, kind, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "fixture-"+kind), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readProbeCount(t *testing.T, dir string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "fixture-count"))
	if err != nil {
		return 0
	}
	return len(strings.Split(strings.TrimSpace(string(b)), "\n"))
}

// runFakeClaudeUsageCLI implements both Claude Code's stream-json control protocol and `-p /usage` for tests.
// Invoked from TestMain before the test harness unsets CLAUDE_CONFIG_DIR.
func runFakeClaudeUsageCLI() {
	if os.Getenv("PERSONA_TEST_REQUIRE_WRAPPER") == "1" && os.Getenv("PERSONA_TEST_CLAUDE_WRAPPER") != "1" {
		os.Exit(1)
	}
	cfgEnv, set := os.LookupEnv("CLAUDE_CONFIG_DIR")
	dir := cfgEnv
	if !set {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	if _, err := os.Stat(filepath.Join(dir, "fixture-control")); err != nil {
		if h := os.Getenv("PERSONA_TEST_CLAUDE_DEFAULT_DIR"); h != "" {
			dir = h
		}
	}
	val := "<unset>"
	if set {
		val = cfgEnv
	}
	_ = os.WriteFile(filepath.Join(dir, "fixture-config-dir-env"), []byte(val), 0o600)
	f, err := os.OpenFile(filepath.Join(dir, "fixture-count"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = f.WriteString("1\n")
		_ = f.Close()
	}

	args := os.Args
	// The --settings this invocation got, so a test can read what a directory's claude is started with. The file itself
	// lives in the probe's own temporary directory and is gone by the time the test looks.
	if i := slices.Index(args, "--settings"); i >= 0 && i+1 < len(args) {
		rec := map[string]any{"path": args[i+1]}
		if st, err := os.Stat(args[i+1]); err == nil {
			rec["mode"] = st.Mode().Perm().String()
		}
		if b, err := os.ReadFile(args[i+1]); err == nil {
			var s map[string]any
			if json.Unmarshal(b, &s) == nil {
				rec["settings"] = s
			}
		}
		if b, err := json.Marshal(rec); err == nil {
			if f, err := os.OpenFile(filepath.Join(dir, "fixture-settings"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(b, '\n'))
				_ = f.Close()
			}
		}
	}
	if slices.Contains(args, "/usage") {
		body, _ := os.ReadFile(filepath.Join(dir, "fixture-print"))
		_, _ = os.Stdout.Write(body)
		return
	}

	// As Claude Code does: sessions/<pid>.json while it runs, removed when it ends on its own (end of input), left
	// behind when it is killed.
	register := os.Getenv("PERSONA_TEST_CLAUDE_USAGE_REGISTER") == "1"
	if register {
		reg := filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json")
		_ = os.MkdirAll(filepath.Dir(reg), 0o700)
		_ = os.WriteFile(reg, []byte(`{"pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
		defer os.Remove(reg)
	}

	scanner := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var msg struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil || msg.Type != "control_request" {
			continue
		}
		switch msg.Request.Subtype {
		case "initialize":
			body, _ := os.ReadFile(filepath.Join(dir, "fixture-control"))
			if strings.TrimSpace(string(body)) == "init-crash" {
				os.Exit(1)
			}
			_ = out.Encode(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "success",
					"request_id": msg.RequestID,
					"response":   map[string]any{"account": map[string]any{"subscriptionType": "Claude Pro"}},
				},
			})
		case "get_usage":
			body, err := os.ReadFile(filepath.Join(dir, "fixture-control"))
			if err != nil {
				os.Exit(1)
			}
			switch strings.TrimSpace(string(body)) {
			case "block":
				_ = os.WriteFile(filepath.Join(dir, "fixture-started"), nil, 0o600)
				continue // stay blocked in scanner.Scan() until killed by cancel
			case "unsupported":
				_ = out.Encode(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "error",
						"request_id": msg.RequestID,
						"error":      "Unsupported control request subtype: get_usage",
					},
				})
				return
			default:
				_ = out.Encode(map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": msg.RequestID,
						"response":   json.RawMessage(body),
					},
				})
				if register {
					continue // wait for more input, as Claude Code does
				}
				return
			}
		}
	}
}
