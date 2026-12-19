package larkcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	cli "github.com/nwverse/persona/server/extensions/lark/larkcli"
	"github.com/nwverse/persona/server/internal/osproc"
)

func fakeConfig(t *testing.T, scenario string) Config {
	t.Helper()
	bin, err := filepath.Abs(filepath.Join("testdata", "fake-lark-cli.sh"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LARKCLI_FAKE_SCENARIO", scenario)
	return Config{Bin: bin, Profile: "example", Timeout: time.Second}
}

func TestRunnerSuccessJSONAndProfile(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("LARKCLI_FAKE_LOG", logPath)
	r := New(fakeConfig(t, "success"))
	ctx := context.Background()

	auth, err := r.AuthStatus(ctx)
	if err != nil || !auth.LoggedIn || auth.AppID != "cli_example" || auth.UserName != "Example User" || auth.OpenID != "ou_example_user" {
		t.Fatalf("auth = %+v, err = %v", auth, err)
	}
	if got := auth.GrantedScopes; len(got) < 2 || got[0] != "im:chat:read" || got[1] != "im:message:readonly" {
		t.Fatalf("scopes = %v", got)
	}
	chats, err := r.ListChats(ctx, 10)
	if err != nil || len(chats.Chats) != 2 || chats.Chats[0].ChatID != "oc_example_group" {
		t.Fatalf("chats = %+v, err = %v", chats, err)
	}
	atMe, err := r.ListChatsAtMe(ctx, 10)
	if err != nil || len(atMe.Chats) != 1 || atMe.Chats[0].ChatID != "oc_example_group" {
		t.Fatalf("at-me chats = %+v, err = %v", atMe, err)
	}
	messages, err := r.ListMessages(ctx, "oc_example_group", "", "", 10)
	if err != nil || len(messages.Messages) != 2 || messages.Messages[0].MessageID != "om_example_older" || messages.Messages[1].MessageAppLink != "https://applink.feishu.cn/client/thread/open?open_chat_id=oc_example_group&open_thread_id=omt_example_thread&thread_position=4" {
		t.Fatalf("messages = %+v, err = %v", messages, err)
	}
	search, err := r.SearchMessages(ctx, "example", SearchOptions{})
	if err != nil || len(search.Messages) != 1 || search.Messages[0].ChatName != "Example Group" {
		t.Fatalf("search = %+v, err = %v", search, err)
	}
	if err := r.CheckVersion(ctx); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(log)
	if !strings.Contains(text, "--profile example") || !strings.Contains(text, "--as user --format json") {
		t.Fatalf("profile or user JSON flags missing from %q", text)
	}
}

func TestSearchLimit(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "search-args.log")
	t.Setenv("LARKCLI_FAKE_LOG", logPath)
	r := New(fakeConfig(t, "success"))
	ctx := context.Background()
	tests := []struct {
		name        string
		kind        string
		limit       int
		command     string
		wantArgs    string
		withoutArgs string
	}{
		{name: "documents requested", kind: "docs", limit: 3, command: "drive +search", wantArgs: " --page-size 3 "},
		{name: "documents default", kind: "docs", command: "drive +search", withoutArgs: " --page-size "},
		{name: "documents maximum", kind: "docs", limit: 50, command: "drive +search", wantArgs: " --page-size 20 "},
		{name: "people requested", kind: "people", limit: 3, command: "contact +search-user", wantArgs: " --page-size 3 "},
		{name: "people default", kind: "people", command: "contact +search-user", withoutArgs: " --page-size "},
		{name: "people maximum", kind: "people", limit: 50, command: "contact +search-user", wantArgs: " --page-size 30 "},
		{name: "chats requested", kind: "chats", limit: 3, command: "im +chat-search", wantArgs: " --page-size 3 "},
		{name: "chats default", kind: "chats", command: "im +chat-search", withoutArgs: " --page-size "},
		{name: "chats maximum", kind: "chats", limit: 100, command: "im +chat-search", wantArgs: " --page-size 50 "},
		{name: "messages requested", kind: "messages", limit: 3, command: "im +messages-search", wantArgs: " --page-size 3 "},
		{name: "messages default", kind: "messages", command: "im +messages-search", wantArgs: " --page-size 20 "},
		{name: "messages maximum", kind: "messages", limit: 100, command: "im +messages-search", wantArgs: " --page-size 50 "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before, err := os.ReadFile(logPath)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if _, err := r.SearchLimit(ctx, tc.kind, "example", tc.limit); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			got := " " + strings.TrimSpace(strings.TrimPrefix(string(after), string(before))) + " "
			if !strings.Contains(got, " "+tc.command+" ") {
				t.Fatalf("search command = %q", got)
			}
			if tc.wantArgs != "" && !strings.Contains(got, tc.wantArgs) {
				t.Fatalf("search args = %q, want %q", got, tc.wantArgs)
			}
			if tc.withoutArgs != "" && strings.Contains(got, tc.withoutArgs) {
				t.Fatalf("default search overrode CLI page size: %q", got)
			}
		})
	}
	before, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Search(ctx, "docs", "example"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(string(after), string(before)); strings.Contains(got, "--page-size") {
		t.Fatalf("legacy Search changed CLI defaults: %q", got)
	}
}

func TestRunnerWritesUseBotIdentity(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("LARKCLI_FAKE_LOG", logPath)
	r := New(fakeConfig(t, "inbox"))
	if _, err := r.SendText(context.Background(), "oc_example_dm", "hello", "send-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReplyText(context.Background(), "om_example_direct", "reply", "send-2", true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, "--as bot --format json") ||
		!strings.Contains(got, `+messages-send --chat-id oc_example_dm --msg-type text --content {"text":"hello"} --idempotency-key send-1`) ||
		!strings.Contains(got, `+messages-reply --message-id om_example_direct --msg-type text --content {"text":"reply"} --idempotency-key send-2 --reply-in-thread`) ||
		strings.Contains(got, " --text ") {
		t.Fatalf("write args = %q", got)
	}
}

func TestSendAndReplyTextAsAvoidAtFileAndStdinInjection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake lark-cli script requires /bin/sh")
	}
	logPath := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("LARKCLI_FAKE_LOG", logPath)
	r := New(fakeConfig(t, "inbox"))
	for i, text := range []string{
		"@Alice Chen please check",
		"@.gitignore",
		"-",
		`<at user_id="ou_synthetic_1">Alice &amp; Bob</at> hi`,
	} {
		wantJSON, err := json.Marshal(map[string]string{"text": text})
		if err != nil {
			t.Fatal(err)
		}
		wantContent := string(wantJSON)
		if _, err := r.SendTextAs(context.Background(), "bot", "oc_example_dm", text, "send-safe-"+strconv.Itoa(i)); err != nil {
			t.Fatalf("SendTextAs(%q) err = %v", text, err)
		}
		if _, err := r.ReplyTextAs(context.Background(), "user", "om_example_direct", text, "reply-safe-"+strconv.Itoa(i), false); err != nil {
			t.Fatalf("ReplyTextAs(%q) err = %v", text, err)
		}
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		logText := string(raw)
		if strings.Contains(logText, " --text ") {
			t.Fatalf("unexpected --text flag in log: %q", logText)
		}
		if !strings.Contains(logText, "--msg-type text --content "+wantContent) {
			t.Fatalf("log missing expected JSON content %q:\n%s", wantContent, logText)
		}
	}
}

func TestBotNotInChatIsSafeAndExplicit(t *testing.T) {
	for _, raw := range []string{
		`{"code":230002,"msg":"Bot not in the chat; private details"}`,
		`{"error":{"type":"api","code":"230002","message":"private details"}}`,
		`{"error":{"type":"api","subtype":"bot_not_in_chat","message":"private details"}}`,
	} {
		err := classifyFailure(cli.Captured(nil, []byte(raw)))
		if err == nil || err.Kind != KindBotNotInChat || !strings.Contains(err.Error(), "bot is not in this chat") ||
			strings.Contains(err.Error(), "private details") {
			t.Fatalf("unsafe or opaque membership failure: %+v", err)
		}
	}
}

func TestClassifyFailurePageTokenAndLoginExpiry(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want ErrorKind
	}{
		{"nested API code", `{"ok":false,"error":{"type":"api","code":1020,"message":"search failed"}}`, KindStalePageToken},
		{"validation stale code", `{"error":{"type":"validation","code":1020,"message":"page_token rejected"}}`, KindStalePageToken},
		{"top-level API code", `{"code":"1020","msg":"search failed"}`, KindStalePageToken},
		{"API message only", `{"error":{"type":"api","message":"page_token is invalid or expired, please start a new search"}}`, KindStalePageToken},
		{"API expired subtype", `{"error":{"type":"api","subtype":"expired","message":"page token expired"}}`, KindStalePageToken},
		{"plain page-token message", "page_token is invalid or expired, please start a new search", KindStalePageToken},
		{"structured login error", `{"error":{"type":"authentication","subtype":"token_expired","message":"token expired"}}`, KindExpired},
		{"plain login error", "lark-cli login has expired", KindExpired},
		{"plain access token error", "access_token expired and cannot be renewed automatically", KindExpired},
		{"unrelated number", "request 1020 failed", KindOther},
		{"certificate expired", "x509: certificate has expired", KindOther},
		{"recall window expired", "recall time expired", KindOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyFailure(cli.Captured(nil, []byte(tc.raw)))
			if got := KindOf(err); got != tc.want {
				t.Fatalf("classifyFailure() kind = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestManagedProfileConfigAndSecretStdin(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "init.log")
	t.Setenv("LARKCLI_FAKE_INIT_LOG", logPath)
	r := New(fakeConfig(t, "config_missing"))
	got, err := r.ConfigShow(context.Background())
	if err != nil || got.AppID != "" {
		t.Fatalf("missing config = %+v, err = %v", got, err)
	}
	if err := r.InitProfile(context.Background(), "persona", "cli_bot", "secret-value", "feishu"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "--app-id cli_bot") || !strings.Contains(text, "stdin=secret-value") {
		t.Fatalf("init record = %q", text)
	}
	argv := strings.SplitN(text, "|", 2)[0]
	if strings.Contains(argv, "secret-value") {
		t.Fatalf("secret entered argv: %q", text)
	}
}

func TestBlockingLoginPrintsLinkAndPollsProcess(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	t.Setenv("LARKCLI_FAKE_LOGIN_RELEASE", release)
	argsLog := filepath.Join(t.TempDir(), "login.args")
	t.Setenv("LARKCLI_FAKE_LOG", argsLog)
	r := New(fakeConfig(t, "login_wait"))
	p, err := r.StartLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	info := p.Info()
	if info.UserCode != "ABCD-1234" || !strings.Contains(info.URL, "accounts.feishu.cn") {
		t.Fatalf("login info = %+v", info)
	}
	args, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "auth login --scope ") || strings.Contains(string(args), "--domain all") || strings.Contains(string(args), "--no-wait") {
		t.Fatalf("login args = %q", args)
	}
	for _, scope := range ReadAsMeScopes {
		if !strings.Contains(string(args), scope) {
			t.Fatalf("login args do not contain scope %q: %q", scope, args)
		}
	}
	if done, err := p.Poll(); done || err != nil {
		t.Fatalf("pending poll = %v, %v", done, err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
		done, err := p.Poll()
		if !done || err != nil {
			t.Fatalf("finished login poll = %v, %v", done, err)
		}
	case <-time.After(time.Second):
		p.Cancel()
		t.Fatal("login process did not finish")
	}
}

func TestProfilesAreNonSecretSummaries(t *testing.T) {
	profiles, err := New(fakeConfig(t, "success")).Profiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 3 || profiles[0].Name != "example" || profiles[0].AppID != "cli_example" || profiles[0].User != "Example User" || profiles[0].TokenStatus != "valid" {
		t.Fatalf("profiles = %+v", profiles)
	}
	if profiles[1].Name != "other" || profiles[1].User != "" {
		t.Fatalf("signed-out profile = %+v", profiles[1])
	}
	// lark-cli marks its default profile active: the one a command without --profile uses.
	if !profiles[0].Active || profiles[1].Active || profiles[2].Active {
		t.Fatalf("active = %v %v %v, want only the first", profiles[0].Active, profiles[1].Active, profiles[2].Active)
	}
}

func TestBlockingLoginCancellation(t *testing.T) {
	t.Setenv("LARKCLI_FAKE_SCENARIO", "login_wait")
	r := New(fakeConfig(t, "login_wait"))
	p, err := r.StartLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p.Cancel()
	select {
	case <-p.done:
		if done, err := p.Poll(); !done || err != nil {
			t.Fatalf("cancelled login poll = %v, %v", done, err)
		}
	case <-time.After(time.Second):
		t.Fatal("login process did not cancel")
	}
}

func TestAuthStatusStates(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scenario string
		loggedIn bool
		expired  bool
	}{
		{"not logged in", "not_logged_in", false, false},
		{"expired", "expired", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth, err := New(fakeConfig(t, tc.scenario)).AuthStatus(context.Background())
			if err != nil || auth.LoggedIn != tc.loggedIn || auth.Expired != tc.expired {
				t.Fatalf("auth = %+v, err = %v", auth, err)
			}
		})
	}
}

func TestAuthRefreshLifecycleFixtures(t *testing.T) {
	now := time.Date(2026, 11, 10, 6, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	for _, tc := range []struct {
		name       string
		expectedIn bool
		expectedEx bool
		status     string
	}{
		{name: "needs refresh", expectedIn: true, status: "needs_refresh"},
		{name: "ready", expectedIn: true, status: "valid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenario := "needs_refresh"
			if tc.name == "ready" {
				scenario = "ready"
			}
			cfg := fakeConfig(t, scenario)
			cfg.Now = func() time.Time { return now }
			auth, err := New(cfg).AuthStatus(context.Background())
			if err != nil || auth.LoggedIn != tc.expectedIn || auth.Expired != tc.expectedEx || auth.TokenStatus != tc.status {
				t.Fatalf("auth = %+v, err = %v", auth, err)
			}
			if !auth.ExpiresAt.Before(now) {
				t.Fatalf("fixture access token should already need refresh: %s", auth.ExpiresAt)
			}
			if days := auth.DaysUntilExpiry(now); days != 7 {
				t.Fatalf("refresh expiry reminder days = %d", days)
			}
		})
	}
}

func TestErrorCategories(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scenario string
		want     ErrorKind
		call     func(*Runner) error
	}{
		{"missing scope", "missing_scope", KindMissingPermission, func(r *Runner) error {
			_, err := r.SearchMessages(context.Background(), "example", SearchOptions{})
			return err
		}},
		{"rate limited", "rate_limited", KindRateLimited, func(r *Runner) error {
			_, err := r.SearchMessages(context.Background(), "example", SearchOptions{})
			return err
		}},
		{"non-zero", "nonzero", KindOther, func(r *Runner) error {
			_, err := r.SearchMessages(context.Background(), "example", SearchOptions{})
			return err
		}},
		{"timeout", "timeout", KindTimeout, func(r *Runner) error {
			r.cfg.Timeout = 20 * time.Millisecond
			_, err := r.SearchMessages(context.Background(), "example", SearchOptions{})
			return err
		}},
		{"old version", "old", KindUnsupportedVersion, func(r *Runner) error { return r.CheckVersion(context.Background()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call(New(fakeConfig(t, tc.scenario)))
			if KindOf(err) != tc.want {
				t.Fatalf("kind = %q, err = %v", KindOf(err), err)
			}
			if tc.want == KindMissingPermission {
				var e *Error
				if !errors.As(err, &e) || len(e.MissingScopes) != 1 || e.MissingScopes[0] != "im:chat:read" {
					t.Fatalf("missing scopes = %+v", err)
				}
			}
		})
	}
}

func TestStderrIsNotReturned(t *testing.T) {
	_, err := New(fakeConfig(t, "nonzero")).SearchMessages(context.Background(), "example", SearchOptions{})
	if strings.Contains(err.Error(), "message-body-example") {
		t.Fatalf("raw stderr leaked: %v", err)
	}
}

func TestNotInstalled(t *testing.T) {
	r := New(Config{Bin: filepath.Join(t.TempDir(), "missing-lark-cli")})
	if _, err := r.Version(context.Background()); KindOf(err) != KindNotInstalled {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
}

func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(fakeConfig(t, "timeout")).SearchMessages(ctx, "example", SearchOptions{})
	if KindOf(err) != KindTimeout || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, kind = %q", err, KindOf(err))
	}
}

func TestRecordedFixtures(t *testing.T) {
	for _, name := range []string{"auth_status.json", "auth_needs_refresh.json", "auth_ready.json", "auth_not_logged_in.json", "auth_expired.json", "auth_missing_scope.json", "chats.json", "messages.json", "search.json", "error_missing_scope.json", "error_rate_limited.json"} {
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(name, "auth_") && name != "error_missing_scope.json" {
			if _, err := decodeAuth(raw, time.Now()); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if name == "chats.json" {
			var v ChatList
			if err := cli.DecodeData(raw, &v); err != nil || len(v.Chats) == 0 {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if name == "error_missing_scope.json" || name == "error_rate_limited.json" {
			want := KindMissingPermission
			if name == "error_rate_limited.json" {
				want = KindRateLimited
			}
			if got := classifyFailure(cli.Captured(raw, nil)); got == nil || got.Kind != want {
				t.Errorf("%s: got %#v", name, got)
			}
			continue
		}
		var v MessagePage
		if err := cli.DecodeData(raw, &v); err != nil || len(v.Messages) == 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func writeHardeningScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-cli.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// A subprocess that spawns a grandchild holding stdout open must not hang Run() past timeout,
// and the grandchild process group must be terminated cleanly.
func TestExecuteKillsProcessGroupAndDoesNotHangOnOrphanChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process-group test")
	}
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	bin := writeHardeningScript(t, `
sleep 30 &
echo $! > "`+pidFile+`"
wait
`)
	r := New(Config{Bin: bin, Timeout: 150 * time.Millisecond})
	start := time.Now()
	_, err := r.Run(context.Background(), "im", "+chat-list")
	elapsed := time.Since(start)
	if KindOf(err) != KindTimeout {
		t.Fatalf("err = %v (kind %q), want timeout", err, KindOf(err))
	}
	if elapsed > 3*time.Second {
		t.Fatalf("Run hung for %s waiting for grandchild holding stdout", elapsed)
	}
	if raw, err := os.ReadFile(pidFile); err == nil {
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && pid > 0 {
			if osproc.AliveMine(pid) {
				_ = osproc.Kill(pid)
				t.Fatalf("grandchild pid %d survived Run timeout", pid)
			}
		}
	}
}

// If the leader exits cleanly while a background grandchild still holds stdout open,
// Run must not hang past WaitDelay and must clean up the orphaned grandchild.
func TestExecuteWaitDelayCleansOrphanGrandchild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process-group test")
	}
	pidFile := filepath.Join(t.TempDir(), "orphan.pid")
	bin := writeHardeningScript(t, `
sleep 30 &
echo $! > "`+pidFile+`"
printf '{"ok":true}\n'
exit 0
`)
	r := New(Config{Bin: bin, Timeout: 5 * time.Second})
	out, err := r.Run(context.Background(), "im", "+chat-list")
	if err != nil {
		t.Fatalf("Run returned error on clean exit with orphan grandchild: %v", err)
	}
	if strings.TrimSpace(string(out)) != `{"ok":true}` {
		t.Fatalf("out = %q, want {\"ok\":true}", string(out))
	}
	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("read orphan pid: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("invalid orphan pid %q: %v", string(raw), convErr)
	}
	deadline := time.Now().Add(2 * time.Second)
	for osproc.AliveMine(pid) && time.Now().Before(deadline) {
		<-time.After(10 * time.Millisecond)
	}
	if osproc.AliveMine(pid) {
		_ = osproc.Kill(pid)
		t.Fatalf("orphan grandchild pid %d survived ErrWaitDelay cleanup", pid)
	}
}

// Runaway stdout must be capped in memory without deadlocking the child and must fail closed.
func TestExecuteCapsStdoutMemoryAndFailsClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	bin := writeHardeningScript(t, `
dd if=/dev/zero bs=1048576 count=17 2>/dev/null
dd if=/dev/zero bs=2048 count=2 2>/dev/null | tr '\0' 'e' >&2
`)
	r := New(Config{Bin: bin, Timeout: 5 * time.Second})
	out, err := r.Run(context.Background(), "im", "+chat-list")
	if err == nil || len(out) != 0 {
		t.Fatalf("expected error on oversized stdout, got out=%d bytes err=%v", len(out), err)
	}
	if KindOf(err) != KindOther {
		t.Fatalf("kind = %q, want %q (err=%v)", KindOf(err), KindOther, err)
	}
}

// StartLogin must honor caller context cancellation promptly and terminate the spawned login process.
func TestStartLoginHonorsCallerContextCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	pidFile := filepath.Join(t.TempDir(), "login.pid")
	started := filepath.Join(t.TempDir(), "started")
	bin := writeHardeningScript(t, `
echo $$ > "`+pidFile+`"
touch "`+started+`"
sleep 30
`)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			<-time.After(10 * time.Millisecond)
		}
		cancel()
	}()
	start := time.Now()
	p, err := New(Config{Bin: bin, Timeout: 5 * time.Second}).StartLogin(ctx)
	elapsed := time.Since(start)
	if p != nil || KindOf(err) != KindTimeout || !errors.Is(err, context.Canceled) {
		t.Fatalf("StartLogin = (%v, %v), want canceled timeout error", p, err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("StartLogin ignored caller cancel and waited %s", elapsed)
	}
	if raw, err := os.ReadFile(pidFile); err == nil {
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && pid > 0 {
			if osproc.AliveMine(pid) {
				_ = osproc.Kill(pid)
				t.Fatalf("login process %d survived caller context cancellation", pid)
			}
		}
	}
}

// StartLogin must prioritize p.ready over p.done on fast-exiting CLI runs, time out cleanly
// when no URL arrives before loginReadyTimeout, and tolerate repeated Cancel calls.
func TestStartLoginFastExitReadyTimeoutAndIdempotentCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	fastBin := writeHardeningScript(t, `printf 'https://accounts.feishu.cn/device?user_code=FAST-1\n'; exit 0`)
	rFast := New(Config{Bin: fastBin, Timeout: 5 * time.Second})
	for i := range 5 {
		p, err := rFast.StartLogin(context.Background())
		if err != nil {
			t.Fatalf("iter %d: fast-exit StartLogin failed: %v", i, err)
		}
		if got := p.Info(); got.UserCode != "FAST-1" {
			t.Fatalf("iter %d: info = %+v, want FAST-1", i, got)
		}
		p.Cancel()
		p.Cancel()
		<-p.done
	}

	oldReady := loginReadyTimeout
	loginReadyTimeout = 120 * time.Millisecond
	defer func() { loginReadyTimeout = oldReady }()

	pidFile := filepath.Join(t.TempDir(), "hang.pid")
	hangBin := writeHardeningScript(t, `
echo $$ > "`+pidFile+`"
sleep 30
`)
	p, err := New(Config{Bin: hangBin, Timeout: 5 * time.Second}).StartLogin(context.Background())
	if p != nil || KindOf(err) != KindTimeout {
		t.Fatalf("StartLogin timeout = (%v, %v), want (nil, KindTimeout)", p, err)
	}
	if raw, readErr := os.ReadFile(pidFile); readErr == nil {
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && pid > 0 {
			if osproc.AliveMine(pid) {
				_ = osproc.Kill(pid)
				t.Fatalf("hanging login process %d survived loginReadyTimeout", pid)
			}
		}
	}
}

// StartLogin must not deadlock when lark-cli emits a >64 KiB line or >1 MiB of output before exiting.
func TestStartLoginDrainsOversizedLinesAndOutputWithoutDeadlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	bin := writeHardeningScript(t, `
dd if=/dev/zero bs=70000 count=1 2>/dev/null | tr '\0' 'x'
printf '\nhttps://accounts.feishu.cn/device?user_code=LONG-9999\n'
dd if=/dev/zero bs=65536 count=20 2>/dev/null | tr '\0' 'y'
`)
	p, err := New(Config{Bin: bin, Timeout: 5 * time.Second}).StartLogin(context.Background())
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	if got := p.Info(); got.UserCode != "LONG-9999" {
		p.Cancel()
		t.Fatalf("info = %+v, want LONG-9999", got)
	}
	select {
	case <-p.done:
		if done, err := p.Poll(); !done || err != nil {
			t.Fatalf("Poll = (%v, %v), want (true, nil)", done, err)
		}
	case <-time.After(5 * time.Second):
		p.Cancel()
		t.Fatal("StartLogin deadlocked on >1 MiB output")
	}
}

func TestParseLoginInfoRejectsPhishingAndMalformedHosts(t *testing.T) {
	for _, bad := range []string{
		"Open https://accounts.feishu.cn@evil.invalid/device?user_code=PHISH-1",
		"Open https://:443/device?user_code=EMPTY-HOST",
		`Open https://accounts.feishu.cn\evil.invalid/device?user_code=BACKSLASH`,
		"Open https://accounts.feishu.cn/device?user_code=CTRL\x01-1",
	} {
		if info, ok := parseLoginInfo(bad); ok {
			t.Errorf("parseLoginInfo(%q) accepted: %+v", bad, info)
		}
	}
	if info, ok := parseLoginInfo("Open https://accounts.feishu.cn/device?user_code=GOOD-2"); !ok || info.UserCode != "GOOD-2" {
		t.Fatalf("parseLoginInfo rejected valid URL: (%+v, %v)", info, ok)
	}
}

func TestShellQuoteSpecialChars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell quoting test")
	}
	words := []string{"", "plain", "it's", `back\slash`, `\\`, `\'`, "a!b", "$HOME $(id) `id` ; & |"}
	for _, sh := range []string{"sh", "bash", "zsh"} {
		shellPath, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		for _, w := range words {
			out, err := exec.Command(shellPath, "-c", "printf '%s|' "+shellQuote(w)).CombinedOutput()
			if err != nil || string(out) != w+"|" {
				t.Errorf("%s: %q read back as %q (%v)", sh, w, out, err)
			}
		}
	}
}

func TestBinaryValidationAndCliEnvHardening(t *testing.T) {
	for _, bad := range []string{"lark-cli\nid", "lark-cli\x00x", "lark-cli\x1b[31m", "lark-cli\x7f"} {
		r := New(Config{Bin: bad})
		if _, err := r.binary(context.Background()); KindOf(err) != KindNotInstalled {
			t.Fatalf("binary(%q) = %v, want KindNotInstalled", bad, err)
		}
	}
	// Directory path must not be accepted as executable.
	if _, err := New(Config{Bin: t.TempDir()}).binary(context.Background()); KindOf(err) != KindNotInstalled {
		t.Fatalf("directory binary = %v, want KindNotInstalled", err)
	}

	if runtime.GOOS != "windows" {
		// Login-shell output that fails, returns a non-existent path, returns a directory,
		// or overflows the output cap must not poison r.path.
		dir := t.TempDir()
		realBin := filepath.Join(dir, "real-lark-cli")
		if err := os.WriteFile(realBin, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", "/usr/bin:/bin")

		for _, tc := range []struct {
			name   string
			script string
			want   string
		}{
			{name: "nonzero exit", script: "echo " + realBin + "; exit 1", want: ""},
			{name: "nonexistent path", script: "echo " + filepath.Join(dir, "missing") + "; exit 0", want: ""},
			{name: "directory path", script: "echo " + dir + "; exit 0", want: ""},
			{name: "truncated output", script: "dd if=/dev/zero bs=70000 count=1 2>/dev/null | tr '\\0' 'x'; printf '\\n" + realBin + "\\n'; exit 0", want: ""},
			{name: "valid path", script: "echo " + realBin + "; exit 0", want: realBin},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fakeShell := writeHardeningScript(t, tc.script+"\n")
				t.Setenv("SHELL", fakeShell)
				r := New(Config{Bin: "missing-lark-cli-for-test", Timeout: 2 * time.Second})
				got, err := r.binary(context.Background())
				if tc.want == "" {
					if err == nil || got != "" {
						t.Fatalf("binary() = (%q, %v), want failure", got, err)
					}
					if r.path != "" {
						t.Fatalf("r.path poisoned with %q", r.path)
					}
				} else {
					if err != nil || got != tc.want {
						t.Fatalf("binary() = (%q, %v), want %q", got, err, tc.want)
					}
				}
			})
		}
	}

	// Empty PATH must not produce a trailing separator (POSIX current-directory lookup).
	t.Setenv("PATH", "")
	envEmpty := cliEnv("/usr/local/bin/lark-cli")
	pathEntries := []string{}
	for _, kv := range envEmpty {
		if len(kv) >= 5 && strings.EqualFold(kv[:5], "PATH=") {
			pathEntries = append(pathEntries, kv)
		}
	}
	if len(pathEntries) != 1 || pathEntries[0] != "PATH="+filepath.Dir("/usr/local/bin/lark-cli") {
		t.Fatalf("cliEnv with empty PATH = %q, want single PATH without trailing separator", pathEntries)
	}

	t.Setenv("PATH", "/usr/bin")
	envNonEmpty := cliEnv("/usr/local/bin/lark-cli")
	pathCount := 0
	for _, kv := range envNonEmpty {
		if len(kv) >= 5 && strings.EqualFold(kv[:5], "PATH=") {
			pathCount++
		}
	}
	if pathCount != 1 {
		t.Fatalf("cliEnv produced %d PATH entries, want 1", pathCount)
	}
}

func TestAuthStatusDoesNotReusePreviousIdentity(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, user        string
		loggedIn, expired bool
	}{
		{"signed out", `{"open_id":"ou_new","status":"ready","token_status":"signed_out"}`, false, false},
		{"unknown", `{"open_id":"ou_new","status":"ready","token_status":"future_status"}`, false, false},
		{"switched", `{"open_id":"ou_new","token_status":"valid"}`, true, false},
		{"revoked", `{"open_id":"ou_new","token_status":"revoked"}`, false, true},
		{"refresh expired", `{"open_id":"ou_new","token_status":"valid","refresh_expires_at":"2026-01-01T00:00:00Z"}`, false, true},
		{"unavailable", `{"open_id":"ou_new","available":false,"token_status":"valid"}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"user":{"openId":"ou_old","status":"ready"},"identities":{"user":` + tc.user + `}}`
			got, err := decodeAuth([]byte(raw), now)
			if err != nil {
				t.Fatal(err)
			}
			if got.OpenID != "ou_new" || got.LoggedIn != tc.loggedIn || got.Expired != tc.expired {
				t.Fatalf("wrong identity or login state: %+v", got)
			}
		})
	}
}
