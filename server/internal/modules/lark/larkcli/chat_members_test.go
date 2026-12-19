package larkcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeFakeChatMembersCLI(t *testing.T, logPath string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-lark-members.sh")
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "` + logPath + `"
chat=""
ident=""
prev=""
for arg in "$@"; do
  case "$arg" in
    --chat-id=*) chat="${arg#--chat-id=}" ;;
  esac
  if [ "$prev" = "--chat-id" ]; then chat="$arg"; fi
  if [ "$prev" = "--as" ]; then ident="$arg"; fi
  prev="$arg"
done
case "$ident:$chat" in
  bot:oc_synthetic_group)
    printf '%s\n' '{"ok":true,"data":{"chat_id":"oc_synthetic_group","users":[{"member_id":"ou_synthetic_alice","name":"Alice Chen","tenant_key":"t_syn"},{"open_id":"ou_synthetic_bob","name":"Bob Lin","tenant_key":"t_syn"},{"member_id":"7000000000000000099","name":"Legacy Numeric"}],"bots":[{"member_id":"ou_synthetic_bot_1","app_id":"cli_syn_bot","name":"Helper Bot"},{"member_id":"cli_syn_no_ou","app_id":"cli_syn_no_ou","name":"NoOpenID Bot"}],"user_total":3,"bot_total":2,"truncations":[],"has_more":false}}'
    ;;
  user:oc_synthetic_group)
    printf '%s\n' '{"ok":true,"data":{"chat_id":"oc_synthetic_group","users":[{"member_id":"ou_synthetic_user_view","name":"User View Alice","tenant_key":"t_syn"}],"bots":[],"user_total":1,"bot_total":0,"has_more":false}}'
    ;;
  *:oc_synthetic_truncated)
    printf '%s\n' '⚠️  member list truncated by server security config: user bucket capped at 100 — the list is INCOMPLETE.' >&2
    printf '%s\n' '{"ok":true,"data":{"chat_id":"oc_synthetic_truncated","users":[{"member_id":"ou_synthetic_alice","name":"Alice Chen"}],"bots":[],"user_total":100,"bot_total":0,"truncations":[{"limit":100,"member_type":"user"}],"has_more":false}}'
    ;;
  *:oc_synthetic_has_more)
    printf '%s\n' '{"ok":true,"data":{"chat_id":"oc_synthetic_has_more","users":[{"member_id":"ou_synthetic_alice","name":"Alice Chen"}],"bots":[],"user_total":1,"bot_total":0,"has_more":true}}'
    ;;
  *:oc_synthetic_total_mismatch)
    printf '%s\n' '{"ok":true,"data":{"chat_id":"oc_synthetic_total_mismatch","users":[{"member_id":"ou_synthetic_alice","name":"Alice Chen"}],"bots":[],"user_total":5,"bot_total":0,"has_more":false}}'
    ;;
  *:oc_synthetic_missing_scope)
    printf '%s\n' '{"ok":false,"error":{"type":"permission","subtype":"missing_scope","message":"missing required scope(s): im:chat.members:read","missing_scopes":["im:chat.members:read"]}}' >&2
    exit 3
    ;;
  *:oc_synthetic_exit0_error)
    printf '%s\n' '{"ok":false,"code":230002,"msg":"Bot not in the chat"}'
    exit 0
    ;;
  *:oc_synthetic_empty_data)
    printf '%s\n' '{"ok":true,"data":{}}'
    ;;
  *:oc_synthetic_wrong_chat)
    printf '%s\n' '{"ok":true,"data":{"chat_id":"oc_synthetic_other","users":[],"bots":[]}}'
    ;;
  *:oc_synthetic_rate_limited)
    printf '%s\n' '{"error":{"type":"rate_limit","subtype":"rate_limited","message":"too many requests"}}' >&2
    exit 4
    ;;
  *:oc_synthetic_hold)
    if [ -n "${LARKCLI_HOLD_STARTED:-}" ]; then
      : > "${LARKCLI_HOLD_STARTED}"
    fi
    if [ -n "${LARKCLI_HOLD_RELEASE:-}" ]; then
      while [ ! -e "${LARKCLI_HOLD_RELEASE}" ]; do
        sleep 0.02
      done
    fi
    printf '%s\n' '{"ok":true,"data":{"chat_id":"oc_synthetic_hold","users":[{"member_id":"ou_synthetic_held","name":"Held Member"}],"bots":[],"user_total":1,"bot_total":0,"has_more":false}}'
    ;;
  *)
    printf '{"ok":true,"data":{"chat_id":"%s","users":[],"bots":[],"user_total":0,"bot_total":0,"has_more":false}}\n' "$chat"
    ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestListChatMembersAsParsingValidationCacheIsolationAndErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake lark-cli script requires /bin/sh")
	}
	logPath := filepath.Join(t.TempDir(), "members.log")
	bin := writeFakeChatMembersCLI(t, logPath)

	var mu sync.Mutex
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := New(Config{
		Bin:     bin,
		Profile: "example",
		Timeout: 5 * time.Second,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	})

	lineCount := func() int {
		b, err := os.ReadFile(logPath)
		if err != nil {
			return 0
		}
		trimmed := strings.TrimSpace(string(b))
		if trimmed == "" {
			return 0
		}
		return len(strings.Split(trimmed, "\n"))
	}

	// 1. Rejects invalid identities, non-oc_ chat IDs, and nil runner without spawning CLI.
	var nilRunner *Runner
	if _, err := nilRunner.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_group"); KindOf(err) != KindNotInstalled {
		t.Fatalf("nil runner err = %v, want KindNotInstalled", err)
	}
	for _, badIdent := range []string{"", "admin", "bot ", "USER"} {
		if _, err := r.ListChatMembersAs(context.Background(), badIdent, "oc_synthetic_group"); !errors.Is(err, ErrInvalidIdentity) {
			t.Fatalf("identity %q err = %v, want ErrInvalidIdentity", badIdent, err)
		}
	}
	for _, badChat := range []string{"", "oc_", "7000000000000000001", "ou_synthetic_1", "--help", "oc_bad id", "oc_bad/path"} {
		if _, err := r.ListChatMembersAs(context.Background(), "bot", badChat); !errors.Is(err, ErrInvalidChatID) {
			t.Fatalf("chat %q err = %v, want ErrInvalidChatID", badChat, err)
		}
	}
	if lineCount() != 0 {
		t.Fatalf("invalid inputs spawned CLI %d times", lineCount())
	}

	// 2. Parses users[], bots[], member_id + open_id fallback, and retains non-ou_ entries with empty OpenID for collision detection.
	gotBot, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_group")
	if err != nil {
		t.Fatalf("ListChatMembersAs(bot) err = %v", err)
	}
	if gotBot.Incomplete || gotBot.HasMore || len(gotBot.Truncations) != 0 {
		t.Fatalf("complete group marked incomplete: %+v", gotBot)
	}
	if len(gotBot.Users) != 3 || gotBot.Users[0].OpenID != "ou_synthetic_alice" || gotBot.Users[0].Name != "Alice Chen" ||
		gotBot.Users[1].OpenID != "ou_synthetic_bob" || gotBot.Users[1].Name != "Bob Lin" ||
		gotBot.Users[2].OpenID != "" || gotBot.Users[2].Name != "Legacy Numeric" {
		t.Fatalf("parsed users = %+v", gotBot.Users)
	}
	if len(gotBot.Bots) != 2 || gotBot.Bots[0].OpenID != "ou_synthetic_bot_1" || !gotBot.Bots[0].IsBot || gotBot.Bots[0].Name != "Helper Bot" ||
		gotBot.Bots[1].OpenID != "" || !gotBot.Bots[1].IsBot || gotBot.Bots[1].Name != "NoOpenID Bot" {
		t.Fatalf("parsed bots = %+v", gotBot.Bots)
	}

	// Verify exact CLI flags passed.
	rawLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	firstLine := strings.TrimSpace(string(rawLog))
	for _, wantArg := range []string{
		"im +chat-members-list",
		"--chat-id oc_synthetic_group",
		"--member-id-type open_id",
		"--page-all",
		"--page-limit 10",
		"--page-delay 0",
		"--as bot",
		"--format json",
	} {
		if !strings.Contains(firstLine, wantArg) {
			t.Fatalf("cli args %q missing %q", firstLine, wantArg)
		}
	}

	// 3. Cache hit for same (bot, chatID) returns defensive copy (mutation cannot poison cache).
	gotBot.Users[0].Name = "MUTATED"
	gotBot2, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_group")
	if err != nil || gotBot2.Users[0].Name != "Alice Chen" {
		t.Fatalf("cached ListChatMembersAs(bot) = %+v, err=%v", gotBot2, err)
	}
	if lineCount() != 1 {
		t.Fatalf("cache hit spawned CLI: count = %d, want 1", lineCount())
	}

	// 4. Strict (identity, chatID) cache isolation: user identity MUST NOT reuse bot cache!
	gotUser, err := r.ListChatMembersAs(context.Background(), "user", "oc_synthetic_group")
	if err != nil || len(gotUser.Users) != 1 || gotUser.Users[0].OpenID != "ou_synthetic_user_view" {
		t.Fatalf("ListChatMembersAs(user) = %+v, err=%v", gotUser, err)
	}
	if lineCount() != 2 {
		t.Fatalf("user identity did not fetch independently: count = %d, want 2", lineCount())
	}

	// 5. TTL expiry (10s) and invalidateAuth() drop cached entries.
	mu.Lock()
	now = now.Add(11 * time.Second)
	mu.Unlock()
	if _, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_group"); err != nil {
		t.Fatal(err)
	}
	if lineCount() != 3 {
		t.Fatalf("expired entry did not re-fetch: count = %d, want 3", lineCount())
	}
	r.invalidateAuth()
	if _, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_group"); err != nil {
		t.Fatal(err)
	}
	if lineCount() != 4 {
		t.Fatalf("invalidateAuth did not clear chatMembers cache: count = %d, want 4", lineCount())
	}

	// 6. Truncations[] + stderr warning, has_more=true, and total mismatch all mark Incomplete=true cleanly.
	trunc, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_truncated")
	if err != nil || !trunc.Incomplete || len(trunc.Truncations) != 1 || trunc.Truncations[0].Limit != 100 || trunc.Truncations[0].MemberType != "user" {
		t.Fatalf("truncated roster = %+v, err=%v", trunc, err)
	}
	more, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_has_more")
	if err != nil || !more.Incomplete || !more.HasMore {
		t.Fatalf("has_more roster = %+v, err=%v", more, err)
	}
	mismatch, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_total_mismatch")
	if err != nil || !mismatch.Incomplete {
		t.Fatalf("total mismatch roster = %+v, err=%v", mismatch, err)
	}

	// 7. Errors (missing_scope, exit-0 error envelope, empty data, chat_id mismatch, rate limit) are NEVER cached.
	for _, tc := range []struct {
		chat string
		kind ErrorKind
	}{
		{"oc_synthetic_missing_scope", KindMissingPermission},
		{"oc_synthetic_exit0_error", KindBotNotInChat},
		{"oc_synthetic_empty_data", KindOther},
		{"oc_synthetic_wrong_chat", KindOther},
		{"oc_synthetic_rate_limited", KindRateLimited},
	} {
		before := lineCount()
		for attempt := 0; attempt < 2; attempt++ {
			_, err := r.ListChatMembersAs(context.Background(), "bot", tc.chat)
			if err == nil || KindOf(err) != tc.kind {
				t.Fatalf("%s attempt %d: err = %v (kind=%v), want kind=%v", tc.chat, attempt, err, KindOf(err), tc.kind)
			}
		}
		if got := lineCount() - before; got != 2 {
			t.Fatalf("%s error was cached: spawns = %d, want 2", tc.chat, got)
		}
	}

	// 8. Concurrent callers under -race share work safely without data races across identities.
	r.invalidateAuth()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		ident := "bot"
		if i%2 == 1 {
			ident = "user"
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			m, callErr := r.ListChatMembersAs(context.Background(), id, "oc_synthetic_group")
			if callErr != nil {
				t.Errorf("concurrent ListChatMembersAs(%s) err = %v", id, callErr)
				return
			}
			if id == "bot" && len(m.Users) != 3 {
				t.Errorf("concurrent bot users = %+v", m.Users)
			}
			if id == "user" && (len(m.Users) != 1 || m.Users[0].OpenID != "ou_synthetic_user_view") {
				t.Errorf("concurrent user users = %+v", m.Users)
			}
		}(ident)
	}
	wg.Wait()

	// 9. Singleflight caller-A cancellation does NOT abort caller-B's shared lookup.
	beforeHold := lineCount()
	holdDir := t.TempDir()
	startedFile := filepath.Join(holdDir, "started")
	releaseFile := filepath.Join(holdDir, "release")
	t.Setenv("LARKCLI_HOLD_STARTED", startedFile)
	t.Setenv("LARKCLI_HOLD_RELEASE", releaseFile)

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	errACh := make(chan error, 1)
	go func() {
		_, err := r.ListChatMembersAs(ctxA, "bot", "oc_synthetic_hold")
		errACh <- err
	}()
	// Wait deterministically until the singleflight subprocess has started.
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, err := os.Stat(startedFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for singleflight subprocess to start")
		}
		runtime.Gosched()
	}
	type bResult struct {
		members ChatMembers
		err     error
	}
	resBCh := make(chan bResult, 1)
	go func() {
		m, err := r.ListChatMembersAs(context.Background(), "bot", "oc_synthetic_hold")
		resBCh <- bResult{m, err}
	}()
	cancelA()
	if errA := <-errACh; errA == nil {
		t.Fatal("expected caller A to fail with cancellation")
	}
	if err := os.WriteFile(releaseFile, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	resB := <-resBCh
	if resB.err != nil || resB.members.Incomplete || len(resB.members.Users) != 1 || resB.members.Users[0].OpenID != "ou_synthetic_held" {
		t.Fatalf("caller B failed after caller A cancelled: %+v, err=%v", resB.members, resB.err)
	}
	if spawns := lineCount() - beforeHold; spawns != 1 {
		t.Fatalf("singleflight spawned %d subprocesses, want 1", spawns)
	}
}
