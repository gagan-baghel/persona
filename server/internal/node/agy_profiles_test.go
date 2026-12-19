package node

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgyProfileIDs(t *testing.T) {
	for _, id := range []string{"0", "work", "work_2-prod", strings.Repeat("a", 32)} {
		if !validAgyProfileID(id) || !validNodeLauncherName("agy@"+id) {
			t.Errorf("rejected valid profile ID %q", id)
		}
	}
	for _, id := range []string{"", ".", "..", "../real", "work/other", `work\other`, "default", "native",
		"Work", "_work", "work@example.com", "work\n", strings.Repeat("a", 33)} {
		if validAgyProfileID(id) || validNodeLauncherName("agy@"+id) {
			t.Errorf("accepted invalid profile ID %q", id)
		}
	}
	if err := AddAgyProfile(t.TempDir(), "work", "user@example.com", 0); err == nil {
		t.Fatal("display name accepted a plaintext email")
	}
}

func writeAgyProfileFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func addAgyProfileFixture(t *testing.T, home, id string) {
	t.Helper()
	if err := AddAgyProfile(home, id, "Profile "+id, 10); err != nil {
		t.Fatal(err)
	}
}

func TestAgyProfileHomeMatrix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink and mode semantics")
	}
	home := t.TempDir()
	sharedData := []string{"mcp", "persona-supervision", "builtin", "bin", "plugin_data", "plugin_cli_shims", "settings.json", "brain"}
	sharedHome := []string{".ssh", ".gitconfig", ".config", ".local", ".agents", ".claude"}
	private := []string{"antigravity-oauth-token", "cache", "jetski_state.pbtxt", "installation_id",
		"conversations", "conversation_summaries.db", "conversation_summaries.db-wal", "conversation_summaries.db-shm",
		"annotations", "daemon", "presence", "log", "crashes", "updater"}
	for _, name := range append(append([]string{}, sharedData...), private...) {
		writeAgyProfileFixture(t, filepath.Join(agyProfileData(home), name), "host")
	}
	for _, name := range sharedHome {
		writeAgyProfileFixture(t, filepath.Join(home, name), "host")
	}
	writeAgyProfileFixture(t, filepath.Join(home, "Library", "Keychains", "login.keychain-db"), "host")

	for _, id := range []string{"alpha", "beta"} {
		addAgyProfileFixture(t, home, id)
		virtual := agyProfileHome(home, id)
		env, err := enabledAgyProfileEnv(home, id)
		if err != nil || env["HOME"] != virtual || env["ANTIGRAVITY_CLI_CONFIG_DIR"] != agyProfileData(virtual) ||
			env["PERSONA_AGY_PROFILE"] != id || env[agy.FileSignInEnv] != "1" {
			t.Fatalf("profile %s env = %v, %v", id, env, err)
		}
		if st, err := os.Lstat(virtual); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
			t.Fatalf("profile home mode = %v, err = %v", st, err)
		}
		for _, name := range []string{"Library", filepath.Join("Library", "Keychains")} {
			if _, err := os.Lstat(filepath.Join(virtual, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("unexpected virtual home entry %s: %v", name, err)
			}
		}
		for _, name := range sharedHome {
			assertAgyProfileSymlink(t, filepath.Join(virtual, name), filepath.Join(home, name))
		}
		for _, name := range sharedData {
			assertAgyProfileSymlink(t, filepath.Join(agyProfileData(virtual), name), filepath.Join(agyProfileData(home), name))
		}
		for _, name := range private {
			path := filepath.Join(agyProfileData(virtual), name)
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("profile %s inherited private entry %s: %v", id, name, err)
			}
			writeAgyProfileFixture(t, path, id)
		}
	}
	for _, id := range []string{"alpha", "beta"} {
		for _, name := range private {
			if content, err := os.ReadFile(filepath.Join(agyProfileData(agyProfileHome(home, id)), name)); err != nil || string(content) != id {
				t.Fatalf("profile %s private entry %s contents = %q, %v", id, name, content, err)
			}
		}
	}
	if st, err := os.Lstat(filepath.Join(home, ".persona", agyProfileDir, agyProfileRegistry)); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("registry mode = %v, err = %v", st, err)
	}
}

func assertAgyProfileSymlink(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.Readlink(path); err != nil || got != want {
		t.Errorf("link %s = %q, %v, want %q", path, got, err, want)
	}
}

func TestAgyProfilePurgeDoesNotFollowSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink semantics")
	}
	for _, relative := range []string{".", "home", "home/.gemini", "home/.gemini/antigravity-cli", "home/.gemini/antigravity-cli/cache/nested"} {
		t.Run(relative, func(t *testing.T) {
			home, outside := t.TempDir(), t.TempDir()
			protected := filepath.Join(outside, "must-survive")
			writeAgyProfileFixture(t, protected, "original")
			addAgyProfileFixture(t, home, "work")
			profile := filepath.Dir(agyProfileHome(home, "work"))
			path := filepath.Join(profile, relative)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, path); err != nil {
				t.Fatal(err)
			}
			if err := RemoveAgyProfile(home, "work", true); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(profile); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("purged profile exists: %v", err)
			}
			if got, err := os.ReadFile(protected); err != nil || string(got) != "original" {
				t.Fatalf("outside sentinel changed: %q, %v", got, err)
			}
		})
	}
	home, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(home, ".persona")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveAgyProfile(home, "work", true); err == nil {
		t.Fatal("purge accepted a symlink at the registry root")
	}
}

func TestAgyProfileLauncherAndUsage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a Unix shell script")
	}
	now := time.Now().UTC()
	original := []proto.Launcher{{Name: "agy", Source: "zshrc", Agent: "agy"}}
	cacheAgyUsageLaunchers(t, original, nil, now)
	home := t.TempDir()
	n := &Node{home: home, dir: t.TempDir()}
	if got := n.withAgyProfileLaunchers(original); !reflect.DeepEqual(got, original) {
		t.Fatalf("zero-profile launcher discovery changed: %+v", got)
	}
	if got, err := n.agyChannelForRuntime(t.Context(), nil, "agy"); err != nil || got != nil {
		t.Fatalf("default agy channel changed: %+v, %v", got, err)
	}
	if got := n.agyUsageLaunchers(t.Context()); len(got) != 0 {
		t.Fatalf("zero-profile quota discovery changed: %+v", got)
	}
	for _, id := range []string{"alpha", "beta"} {
		addAgyProfileFixture(t, home, id)
		token := filepath.Join(agyProfileData(agyProfileHome(home, id)), agyProfileToken)
		writeAgyProfileFixture(t, token, fmt.Sprintf(`{"token":{"refresh_token":"fixture-%s","expiry":"2999-01-01T00:00:00Z"}}`, id))
	}
	list := n.withAgyProfileLaunchers(original)
	if len(list) != 3 || list[1].Name != "agy@alpha" || list[1].Source != "agy-profile" ||
		list[1].QuotaScope != "agy-profile:alpha" || list[1].IsolationMode != "file" ||
		list[1].ProfileID != "alpha" || !list[1].Assistant || !list[1].SupervisionPolicy || !list[1].ModelRun {
		t.Fatalf("unexpected native launchers: %+v", list)
	}
	ch, err := n.agyChannelForRuntime(t.Context(), nil, "agy@alpha")
	if err != nil || ch == nil || ch.ID != "agy@alpha" || ch.AuthMode != "oauth" || ch.Env["HOME"] != agyProfileHome(home, "alpha") {
		t.Fatalf("profile channel = %+v, %v", ch, err)
	}
	if _, err := n.agyChannelForRuntime(t.Context(), &runtimeConn{}, "agy@alpha"); err == nil {
		t.Fatal("profile channel accepted an unverified runtime")
	}
	if _, err := n.agyChannelForRuntime(t.Context(), nil, "agy@missing"); err == nil {
		t.Fatal("missing profile fell back to the default channel")
	}
	bin := filepath.Join(t.TempDir(), "agy")
	script := `#!/bin/sh
test "$1" = --gemini_dir && test -L "$2/antigravity-cli/antigravity-oauth-token" && shift 2 || exit 17 # usage-only dir
test "$1 $2" = 'usage --json' || exit 11
test "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = 1 || exit 12
test "$ANTIGRAVITY_CLI_CONFIG_DIR" = "$HOME/.gemini/antigravity-cli" || exit 13
test -z "$GEMINI_API_KEY" || exit 14
case "$HOME:$PERSONA_AGY_PROFILE" in
  */alpha/home:alpha) remaining=0.25 ;;
  */beta/home:beta) remaining=0.75 ;;
  *) exit 15 ;;
esac
grep -q "fixture-$PERSONA_AGY_PROFILE" "$HOME/.gemini/antigravity-cli/antigravity-oauth-token" || exit 16
printf '{"status":"SUCCESS","command":{"name":"usage","data":{"buckets":[{"window":"5h","remaining_fraction":%s}]}}}\n' "$remaining"
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEMINI_API_KEY", "fixture-api-key")
	oldFind := findAgyExecutable
	findAgyExecutable = func() string { return bin }
	t.Cleanup(func() { findAgyExecutable = oldFind })
	found := map[string]proto.UsageNodeAccount{}
	updates := n.collectAgyWrapperUsage(t.Context(), nil, nil, found, usageRefreshManual)
	if len(updates) != 2 || len(found) != 2 {
		t.Fatalf("usage probes = %+v, found = %+v", updates, found)
	}
	for id, used := range map[string]float64{"alpha": 75, "beta": 25} {
		key := "agy-profile:" + id
		sample := found[key]
		if sample.SourceKey != key || sample.AccountKey == "" || len(sample.Windows) != 1 ||
			sample.Windows[0].UsedPercent != used || !reflect.DeepEqual(sample.Launchers, []string{"agy@" + id}) {
			t.Errorf("profile %s sample = %+v", id, sample)
		}
	}
}

func TestAgyProfileChannelTracksAccountAcrossRefresh(t *testing.T) {
	home := t.TempDir()
	addAgyProfileFixture(t, home, "work")
	node := &Node{home: home}
	token := filepath.Join(agyProfileData(agyProfileHome(home, "work")), agyProfileToken)
	revision := func(account, refresh string) string {
		t.Helper()
		writeAgyProfileFixture(t, token, fmt.Sprintf(`{"id_token_email":"%s@example.com","token":{"refresh_token":"%s"}}`, account, refresh))
		channel, err := node.agyChannelFor(t.Context(), "agy@work")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(channel.Rev, account) || strings.Contains(channel.Rev, refresh) {
			t.Fatal("channel revision disclosed sign-in data")
		}
		return channel.Rev
	}
	initial := revision("first-user", "first-refresh")
	if initial != revision("first-user", "second-refresh") || initial == revision("next-user", "second-refresh") {
		t.Fatal("channel revision must follow the account across token rotation")
	}
}

func TestAgyProfileLoginAndStatusRedactSecrets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a Unix shell script")
	}
	home := t.TempDir()
	addAgyProfileFixture(t, home, "work")
	const access = "fixture-access-secret"
	const refresh = "fixture-refresh-secret"
	const email = "fixture@example.com"
	bin := filepath.Join(t.TempDir(), "agy")
	const script = `#!/bin/sh
test "$1 $2" = 'login --no-browser' || exit 10
test "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE:$PERSONA_AGY_PROFILE" = 1:work || exit 11
test "$ANTIGRAVITY_CLI_CONFIG_DIR" = "$HOME/.gemini/antigravity-cli" || exit 12
umask 077
printf '%s\n' 'https://accounts.google.com/o/oauth2/v2/auth?client_id=fixture.apps.googleusercontent.com&response_type=code&state=test'
printf '%s\n' 'https://accounts.google.com/o/oauth2/v2/auth?client_id=fixture.apps.googleusercontent.com&response_type=code&access_token=fixture-access-secret' >&2
IFS= read -r answer
test "$answer" = 'fake-verification-code' || exit 13
printf '%s\n' '{"access_token":"` + access + `","refresh_token":"` + refresh + `","id_token_email":"` + email + `"}' > "$ANTIGRAVITY_CLI_CONFIG_DIR/antigravity-oauth-token"
printf '%s\n' '` + access + `' '` + email + `'
printf '%s\n' '` + refresh + `' >&2
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	oldFind := findAgyExecutable
	findAgyExecutable = func() string { return bin }
	t.Cleanup(func() { findAgyExecutable = oldFind })
	var login, status bytes.Buffer
	if err := LoginAgyProfile(t.Context(), home, "work", true, strings.NewReader("fake-verification-code\n"), &login); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(login.String(), "accounts.google.com") {
		t.Fatal("manual login did not relay the authorization link")
	}
	if err := WriteAgyProfileStatus(home, "work", true, &status); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.String(), `"signed_in":true`) || !strings.Contains(status.String(), `"identity":"account:`) {
		t.Fatalf("expected signed-in digest, got %s", status.String())
	}
	registry, err := os.ReadFile(filepath.Join(home, ".persona", agyProfileDir, agyProfileRegistry))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{access, refresh, email, "fake-verification-code"} {
		if strings.Contains(login.String()+status.String()+string(registry), secret) {
			t.Fatal("profile login, status, or registry exposed a credential")
		}
	}
}

func TestAgyProfileWarmWorkersUseIndependentHomes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a Unix shell script")
	}
	fx := setupFakeAgyWarm(t, nil)
	for _, id := range []string{"alpha", "beta"} {
		addAgyProfileFixture(t, fx.home, id)
		writeAgyProfileFixture(t, filepath.Join(agyProfileData(agyProfileHome(fx.home, id)), agyProfileToken),
			fmt.Sprintf(`{"refresh_token":"fixture-%s"}`, id))
	}
	for range 2 {
		for _, id := range []string{"alpha", "beta"} {
			mustAgyWarmRun(t, fx.node, proto.ModelRunParams{Launcher: "agy@" + id, Prompt: "hello"})
		}
	}
	pool := fx.node.agyPool()
	pool.mu.Lock()
	defer pool.mu.Unlock()
	seen := map[string]string{}
	for key, slot := range pool.slots {
		if slot.worker == nil {
			t.Fatalf("%s has no warm worker", key.launcherKey)
		}
		worker := slot.worker
		target, err := os.Readlink(filepath.Join(worker.isoData, agyProfileToken))
		if err != nil || target != filepath.Join(worker.key.realDataRoot, agyProfileToken) {
			t.Fatalf("worker %s token link = %q, %v", key.launcherKey, target, err)
		}
		seen[key.launcherKey] = worker.isoData
	}
	if len(seen) != 2 || seen["agy-profile:alpha"] == "" || seen["agy-profile:beta"] == "" ||
		seen["agy-profile:alpha"] == seen["agy-profile:beta"] {
		t.Fatalf("warm worker homes = %v", seen)
	}
}
