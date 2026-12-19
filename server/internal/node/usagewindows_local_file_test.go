//go:build darwin || linux

package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestLocalUsageFileRefreshKeepsTheNewestSample(t *testing.T) {
	n := &Node{home: t.TempDir(), dir: t.TempDir(), cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return nil }
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", filepath.Join(n.home, ".codex"))
	cacheAgyUsageLaunchers(t, []proto.Launcher{}, nil, time.Now())
	stubAgyUsagePolling(t)

	dir := makeLocalUsageSourceDir(t, n.dir)
	source := filepath.Join(dir, "custom-plan.json")
	now := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	reset := now.Add(48 * time.Hour)
	write := func(at time.Time, used float64) {
		t.Helper()
		writeLocalUsageFixture(t, source, localUsageFixture(at, fmt.Sprintf(
			`"windows":[{"window_minutes":21600,"used_percent":%g,"resets_at":%q}], "balance":{"amount":"12.340","currency":"USD"}`,
			used, reset.Format(time.RFC3339))), 0o600)
	}
	refresh := func() proto.UsageSnapshot {
		t.Helper()
		got, err := n.usageWindowsRefresh(t.Context(), struct{}{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	expectAccount := func(snap proto.UsageSnapshot, at time.Time, used float64) proto.UsageNodeAccount {
		t.Helper()
		if !snap.Enabled || len(snap.Accounts) != 1 {
			t.Fatalf("want one active source: %+v", snap)
		}
		a := snap.Accounts[0]
		if a.Provider != "my-provider" || a.Name != "Custom plan" || a.Plan != "Standard" || a.ReadingSource != proto.UsageReadingLocalFile ||
			a.SourceKey == "" || strings.Contains(a.SourceKey, "custom-plan") || !a.SampledAt.Equal(at) {
			t.Fatalf("wrong account metadata: %+v", a)
		}
		if len(a.Windows) != 1 || a.Windows[0].Label != "15d" || a.Windows[0].WindowMinutes != 21600 ||
			a.Windows[0].UsedPercent != used || a.Windows[0].ResetsAt == nil || !a.Windows[0].ResetsAt.Equal(reset) {
			t.Fatalf("wrong window: %+v", a.Windows)
		}
		if a.Balance == nil || a.Balance.Amount != "12.340" || a.Balance.Currency != "USD" {
			t.Fatalf("wrong balance: %+v", a.Balance)
		}
		return a
	}

	write(now, 10)
	if got := n.usageSnapshot(); !got.Enabled || len(got.Accounts) != 0 {
		t.Fatalf("the regular usage RPC polled the registered file: %+v", got)
	}
	first := expectAccount(refresh(), now, 10)

	newer := now.Add(time.Minute)
	write(newer, 30)
	expectAccount(n.usageSnapshot(), now, 10)
	n.refreshUsageWindows(t.Context())
	if next := expectAccount(n.usageSnapshot(), newer, 30); first.SourceKey != next.SourceKey {
		t.Errorf("source changed identity between reads: %q, %q", first.SourceKey, next.SourceKey)
	}
	// A previous scan can still be inside the filesystem after a caller gave up waiting.
	func() {
		write(newer.Add(time.Minute), 95)
		n.usageWin.localFileScan.Lock()
		defer n.usageWin.localFileScan.Unlock()
		ctx, cancel := context.WithTimeout(t.Context(), localUsageFileScanBudget)
		defer cancel()
		done := make(chan proto.UsageSnapshot, 1)
		go func() {
			n.refreshUsageWindows(ctx)
			done <- n.usageSnapshot()
		}()
		select {
		case snap := <-done:
			expectAccount(snap, newer, 30)
		case <-ctx.Done():
			t.Fatal("refresh waited on the busy local file scanner")
		}
	}()
	write(now, 99)
	expectAccount(refresh(), newer, 30)
	write(newer, 99)
	expectAccount(refresh(), newer, 30)
	writeLocalUsageFixture(t, source, `{"provider":`, 0o600)
	expectAccount(refresh(), newer, 30)
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	expectAccount(refresh(), newer, 30)

	cleared := newer.Add(time.Minute)
	writeLocalUsageFixture(t, source, localUsageFixture(cleared, `"windows":[]`), 0o600)
	if got := refresh(); !got.Enabled || len(got.Accounts) != 0 {
		t.Fatalf("an intentional clear left an account visible: %+v", got)
	}
	n = &Node{home: n.home, dir: n.dir, cdirs: n.cdirs}
	write(newer, 99)
	if got := refresh(); len(got.Accounts) != 0 {
		t.Fatalf("an older file revived a cleared sample after restart: %+v", got)
	}
	write(cleared.Add(time.Minute), 40)
	expectAccount(refresh(), cleared.Add(time.Minute), 40)

	n.setUsageWindows(false)
	write(cleared.Add(2*time.Minute), 50)
	if got := refresh(); got.Enabled || len(got.Accounts) != 0 {
		t.Fatalf("the off switch exposed a registered account: %+v", got)
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("the off switch touched the user's registration: %v", err)
	}
	n.setUsageWindows(true)
	if got := n.usageSnapshot(); !got.Enabled || len(got.Accounts) != 0 {
		t.Fatalf("re-enabling restored a sample without a refresh: %+v", got)
	}
	expectAccount(refresh(), cleared.Add(2*time.Minute), 50)
}

func TestLocalUsageFilePreservesNameForBuiltInProviderID(t *testing.T) {
	now := time.Now().UTC()
	body := strings.Replace(localUsageFixture(now, `"balance":{"amount":"0","currency":"USD"}`), "my-provider", agyAgent, 1)
	account, ok := parseLocalUsageFile([]byte(body), now)
	if !ok {
		t.Fatal("the registered source rejected a built-in provider ID")
	}
	key := localUsageFileKey("custom-plan.json")
	n := &Node{home: t.TempDir(), dir: t.TempDir()}
	n.usageWin.setAccounts(map[string]proto.UsageNodeAccount{key: {UsageAccount: account, SourceKey: key}}, now)
	n.persistUsageWindows()

	restarted := &Node{home: n.home, dir: n.dir}
	if snap := restarted.usageSnapshot(); len(snap.Accounts) != 1 || snap.Accounts[0].Provider != agyAgent ||
		snap.Accounts[0].Name != "Custom plan" {
		t.Fatalf("the registered account name changed after restart: %+v", snap.Accounts)
	}
}

func TestParseLocalUsageFileNormalizesWindows(t *testing.T) {
	now := time.Date(2026, 2, 14, 10, 20, 0, 0, time.UTC)
	sample := now.Add(-time.Hour).In(time.FixedZone("fixture", 5*60*60+30*60))
	reset := now.Add(time.Hour).In(sample.Location())
	a, ok := parseLocalUsageFile([]byte(localUsageFixture(sample, fmt.Sprintf(
		`"windows":[{"window_minutes":21600,"used_percent":12.5,"resets_at":%q},
		{"window_minutes":300,"used_percent":100,"model":"Example model"},
		{"window_minutes":60,"used_percent":5,"resets_at":%q}]`,
		reset.Format(time.RFC3339), now.Format(time.RFC3339)))), now)
	if !ok || a.Balance != nil || !a.SampledAt.Equal(sample) || a.SampledAt.Location() != time.UTC || len(a.Windows) != 2 {
		t.Fatalf("sample was rejected or failed normalization: %+v", a)
	}
	first, second := a.Windows[0], a.Windows[1]
	if first.Label != "5h" || first.Model != "Example model" || first.UsedPercent != 100 || first.ResetsAt != nil ||
		second.Label != "15d" || second.UsedPercent != 12.5 || second.ResetsAt == nil ||
		second.ResetsAt.Location() != time.UTC || !second.ResetsAt.Equal(reset) {
		t.Fatalf("windows were not sorted and normalized: %+v", a.Windows)
	}
}

func TestParseLocalUsageFileAcceptsBalancesAndClears(t *testing.T) {
	now := time.Now().UTC()
	for _, amount := range []string{"0", "-1.2300", "90909090.0001"} {
		t.Run(amount, func(t *testing.T) {
			a, ok := parseLocalUsageFile([]byte(localUsageFixture(now, fmt.Sprintf(
				`"balance":{"amount":%q,"currency":"EUR"}`, amount))), now)
			if !ok || a.Balance == nil || a.Balance.Amount != amount || a.Balance.Currency != "EUR" || len(a.Windows) != 0 {
				t.Fatalf("balance was not preserved: %+v", a)
			}
		})
	}
	if a, ok := parseLocalUsageFile([]byte(localUsageFixture(now, `"windows":[]`)), now); !ok || a.Balance != nil || len(a.Windows) != 0 {
		t.Fatalf("clear was not accepted: %+v, %v", a, ok)
	}
}

func TestParseLocalUsageFileRejectsMalformedSnapshots(t *testing.T) {
	now := time.Now().UTC()
	valid := localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":10}]`)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"invalid syntax", `{"provider":`},
		{"extra object", valid + ` {}`},
		{"unknown field", localUsageFixture(now, `"windows":[],"origin":"ignored"`)},
		{"invalid provider", strings.Replace(valid, "my-provider", "../provider", 1)},
		{"missing name", strings.Replace(valid, `"name":"Custom plan",`, "", 1)},
		{"blank name", strings.Replace(valid, "Custom plan", " ", 1)},
		{"missing timestamp", strings.Replace(valid, fmt.Sprintf(`"sampled_at":%q,`, now.Format(time.RFC3339Nano)), "", 1)},
		{"future timestamp", localUsageFixture(now.Add(6*time.Minute), `"windows":[]`)},
		{"expired timestamp", localUsageFixture(now.Add(-usageWindowsMaxAge-time.Minute), `"windows":[]`)},
		{"missing data", strings.Replace(valid, `,"windows":[{"window_minutes":300,"used_percent":10}]`, "", 1)},
		{"null windows", localUsageFixture(now, `"windows":null`)},
		{"nonpositive minutes", localUsageFixture(now, `"windows":[{"window_minutes":0,"used_percent":10}]`)},
		{"oversized window", localUsageFixture(now, `"windows":[{"window_minutes":5256001,"used_percent":10}]`)},
		{"missing percent", localUsageFixture(now, `"windows":[{"window_minutes":300}]`)},
		{"null percent", localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":null}]`)},
		{"negative percent", localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":-0.01}]`)},
		{"percent out of range", localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":100.01}]`)},
		{"percent overflow", localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":1e308}]`)},
		{"bad reset", localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":10,"resets_at":"next week"}]`)},
		{"too many windows", localUsageFixture(now, `"windows":[`+
			strings.Repeat(`{"window_minutes":300,"used_percent":1},`, 32)+`{"window_minutes":300,"used_percent":1}]`)},
		{"amount as number", localUsageFixture(now, `"balance":{"amount":12.30,"currency":"USD"}`)},
		{"amount in exponent form", localUsageFixture(now, `"balance":{"amount":"1e2","currency":"USD"}`)},
		{"invalid currency", localUsageFixture(now, `"balance":{"amount":"12.30","currency":"usd"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := parseLocalUsageFile([]byte(tc.body), now); ok {
				t.Errorf("accepted malformed snapshot: %+v", got)
			}
		})
	}
}

func TestReadLocalUsageFilesChecksPathsAndFileBounds(t *testing.T) {
	stateDir := t.TempDir()
	dir := makeLocalUsageSourceDir(t, stateDir)
	now := time.Now().UTC()
	body := localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":15}]`)
	otherDir := t.TempDir()
	other := filepath.Join(otherDir, "outside.json")
	writeLocalUsageFixture(t, other, body, 0o600)
	if err := os.Symlink(other, filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(other, filepath.Join(dir, "hard-link.json")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "a-fifo.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeLocalUsageFixture(t, filepath.Join(dir, "oversize.json"),
		body+strings.Repeat(" ", localUsageFileMaxBytes), 0o600)
	writeLocalUsageFixture(t, filepath.Join(dir, "readable.json"), body, 0o644)
	writeLocalUsageFixture(t, filepath.Join(dir, "UPPERCASE.json"), body, 0o600)
	writeLocalUsageFixture(t, filepath.Join(dir, ".hidden.json"), body, 0o600)
	writeLocalUsageFixture(t, filepath.Join(dir, "partial.tmp"), body, 0o600)
	writeLocalUsageFixture(t, filepath.Join(dir, "custom-plan.json"), body, 0o600)

	got := readLocalUsageFiles(t.Context(), stateDir, now)
	if len(got) != 1 {
		t.Fatalf("want only the private regular source: %+v", got)
	}
	for key, account := range got {
		if key != account.SourceKey || !strings.HasPrefix(key, "local-file:") || account.ReadingSource != proto.UsageReadingLocalFile ||
			account.Provider != "my-provider" || len(account.Windows) != 1 || account.Windows[0].UsedPercent != 15 {
			t.Fatalf("wrong source metadata: %q, %+v", key, account)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := readLocalUsageFiles(ctx, stateDir, now); len(got) != 0 {
		t.Fatalf("a canceled scan returned sources: %+v", got)
	}
}

func TestReadLocalUsageFilesRequiresPrivateDirectories(t *testing.T) {
	stateDir := t.TempDir()
	dir := makeLocalUsageSourceDir(t, stateDir)
	usageDir := filepath.Dir(dir)
	now := time.Now().UTC()
	writeLocalUsageFixture(t, filepath.Join(dir, "custom-plan.json"),
		localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":5}]`), 0o600)

	for _, parent := range []string{usageDir, dir} {
		if err := os.Chmod(parent, 0o750); err != nil {
			t.Fatal(err)
		}
		if got := readLocalUsageFiles(t.Context(), stateDir, now); len(got) != 0 {
			t.Errorf("read source through directory with non-private mode: %+v", got)
		}
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	moved := filepath.Join(stateDir, "moved-sources")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, dir); err != nil {
		t.Fatal(err)
	}
	if got := readLocalUsageFiles(t.Context(), stateDir, now); len(got) != 0 {
		t.Fatalf("read through a linked sources directory: %+v", got)
	}
}

func TestReadLocalUsageFilesLimitsSourceCount(t *testing.T) {
	stateDir := t.TempDir()
	dir := makeLocalUsageSourceDir(t, stateDir)
	now := time.Now().UTC()
	body := localUsageFixture(now, `"windows":[{"window_minutes":300,"used_percent":5}]`)
	for i := range localUsageFileMaxSources + 1 {
		writeLocalUsageFixture(t, filepath.Join(dir, fmt.Sprintf("plan-%02d.json", i)), body, 0o600)
	}
	if got := readLocalUsageFiles(t.Context(), stateDir, now); len(got) != localUsageFileMaxSources {
		t.Fatalf("read %d files, want at most %d valid sources", len(got), localUsageFileMaxSources)
	}
}

func makeLocalUsageSourceDir(t *testing.T, stateDir string) string {
	t.Helper()
	dir := filepath.Join(stateDir, "usage", "sources")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeLocalUsageFixture(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func localUsageFixture(at time.Time, data string) string {
	return fmt.Sprintf(`{"provider":"my-provider","name":"Custom plan","plan":"Standard","sampled_at":%q,%s}`, at.Format(time.RFC3339Nano), data)
}
