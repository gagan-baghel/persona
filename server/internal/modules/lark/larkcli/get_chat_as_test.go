package larkcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeFakeGetChatCLI(t *testing.T, logPath string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-lark-cli.sh")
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
  bot:oc_example_not_in_chat)
    printf '%s\n' '{"code":230002,"msg":"Bot not in the chat"}' >&2
    exit 1
    ;;
  bot:oc_example_exit0_not_in_chat)
    printf '%s\n' '{"ok":false,"code":230002,"msg":"Bot not in the chat"}'
    exit 0
    ;;
  user:oc_example_exit0_user_230002)
    printf '%s\n' '{"ok":false,"code":230002,"msg":"Bot not in the chat"}'
    exit 0
    ;;
  bot:oc_example_exit0_error_other)
    printf '%s\n' '{"ok":false,"error":{"type":"rate_limit","subtype":"rate_limited","message":"slow down"}}'
    exit 0
    ;;
  bot:oc_example_transient)
    printf '%s\n' '{"error":{"type":"rate_limit","subtype":"rate_limited","message":"slow down"}}' >&2
    exit 4
    ;;
  *)
    printf '{"ok":true,"data":{"chat_id":"%s","name":"Example %s","chat_mode":"group","chat_type":"group"}}\n' "$chat" "$ident"
    ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestGetChatAsValidationClassificationAndBoundedCache(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "cli.log")
	bin := writeFakeGetChatCLI(t, logPath)

	var mu sync.Mutex
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r := New(Config{
		Bin:     bin,
		Profile: "example",
		Timeout: 2 * time.Second,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	})

	// Rejects invalid identities and adversarial chat IDs without spawning CLI.
	for _, bad := range []string{"", "admin", "owner", "bot "} {
		if _, err := r.GetChatAs(context.Background(), bad, "oc_example_group"); !errors.Is(err, ErrInvalidIdentity) {
			t.Fatalf("GetChatAs(%q) err = %v, want ErrInvalidIdentity", bad, err)
		}
	}
	for _, badChat := range []string{
		"",
		" ",
		"--help",
		"-v",
		"_leading_underscore",
		"oc_example\x00group",
		"oc_example group",
		"oc_example\ngroup",
		"../etc/passwd",
		"oc_example/sub",
		strings.Repeat("a", maxChatIDLen+1),
	} {
		if _, err := r.GetChatAs(context.Background(), "bot", badChat); !errors.Is(err, ErrInvalidChatID) {
			t.Fatalf("GetChatAs(bot, %q) err = %v, want ErrInvalidChatID", badChat, err)
		}
	}
	if _, err := os.Stat(logPath); err == nil {
		t.Fatal("invalid identity/chat_id must not spawn CLI")
	}

	// Success is cached within TTL and keyed by identity.
	chat, err := r.GetChatAs(context.Background(), "bot", "oc_example_group")
	if err != nil || chat.Name != "Example bot" || chat.ChatID != "oc_example_group" {
		t.Fatalf("GetChatAs(bot) = %+v, err=%v", chat, err)
	}
	chat2, err := r.GetChatAs(context.Background(), "bot", "oc_example_group")
	if err != nil || chat2.Name != "Example bot" {
		t.Fatalf("cached GetChatAs(bot) = %+v, err=%v", chat2, err)
	}
	userChat, err := r.GetChatAs(context.Background(), "user", "oc_example_group")
	if err != nil || userChat.Name != "Example user" {
		t.Fatalf("GetChatAs(user) = %+v, err=%v", userChat, err)
	}

	lines := func() int {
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
	if got := lines(); got != 2 {
		t.Fatalf("cli invocations = %d, want 2 (1 bot + 1 user, cached hit)", got)
	}

	// KindBotNotInChat is classified and cached within TTL.
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_not_in_chat")
	if KindOf(err) != KindBotNotInChat {
		t.Fatalf("GetChatAs(not in chat) kind = %v, err=%v, want KindBotNotInChat", KindOf(err), err)
	}
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_not_in_chat")
	if KindOf(err) != KindBotNotInChat {
		t.Fatalf("cached GetChatAs(not in chat) kind = %v, err=%v", KindOf(err), err)
	}
	if got := lines(); got != 3 {
		t.Fatalf("cli invocations after cached bot_not_in_chat = %d, want 3", got)
	}

	// Transient errors (rate_limited) are NOT cached.
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_transient")
	if KindOf(err) != KindRateLimited {
		t.Fatalf("GetChatAs(transient) kind = %v, err=%v", KindOf(err), err)
	}
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_transient")
	if KindOf(err) != KindRateLimited {
		t.Fatalf("second GetChatAs(transient) kind = %v, err=%v", KindOf(err), err)
	}
	if got := lines(); got != 5 {
		t.Fatalf("transient error must not be cached: invocations = %d, want 5", got)
	}

	// Advancing past TTL expires the cached entry.
	mu.Lock()
	now = now.Add(46 * time.Second)
	mu.Unlock()
	if _, err := r.GetChatAs(context.Background(), "bot", "oc_example_group"); err != nil {
		t.Fatal(err)
	}
	if got := lines(); got != 6 {
		t.Fatalf("expired entry should re-fetch: invocations = %d, want 6", got)
	}

	// invalidateAuth clears cached entries immediately.
	r.invalidateAuth()
	if _, err := r.GetChatAs(context.Background(), "bot", "oc_example_group"); err != nil {
		t.Fatal(err)
	}
	if got := lines(); got != 7 {
		t.Fatalf("invalidated entry should re-fetch: invocations = %d, want 7", got)
	}

	// Exit-0 JSON error envelopes must never poison the cache as a valid chat.
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_exit0_not_in_chat")
	if KindOf(err) != KindBotNotInChat {
		t.Fatalf("exit-0 230002 kind = %v, err=%v, want KindBotNotInChat", KindOf(err), err)
	}
	// Cached as KindBotNotInChat for bot, never as a valid Chat.
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_exit0_not_in_chat")
	if KindOf(err) != KindBotNotInChat {
		t.Fatalf("cached exit-0 230002 kind = %v, err=%v, want KindBotNotInChat", KindOf(err), err)
	}
	if got := lines(); got != 8 {
		t.Fatalf("exit-0 bot_not_in_chat cached hit invocations = %d, want 8", got)
	}
	// Exit-0 230002 under user identity must NOT cache KindBotNotInChat.
	_, err = r.GetChatAs(context.Background(), "user", "oc_example_exit0_user_230002")
	if KindOf(err) != KindBotNotInChat {
		t.Fatalf("user exit-0 230002 kind = %v, err=%v", KindOf(err), err)
	}
	_, err = r.GetChatAs(context.Background(), "user", "oc_example_exit0_user_230002")
	if KindOf(err) != KindBotNotInChat {
		t.Fatalf("second user exit-0 230002 kind = %v, err=%v", KindOf(err), err)
	}
	if got := lines(); got != 10 {
		t.Fatalf("user identity must not cache KindBotNotInChat: invocations = %d, want 10", got)
	}
	// Exit-0 rate-limit error JSON is classified and never cached.
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_exit0_error_other")
	if KindOf(err) != KindRateLimited {
		t.Fatalf("exit-0 rate_limited kind = %v, err=%v", KindOf(err), err)
	}
	_, err = r.GetChatAs(context.Background(), "bot", "oc_example_exit0_error_other")
	if KindOf(err) != KindRateLimited {
		t.Fatalf("second exit-0 rate_limited kind = %v, err=%v", KindOf(err), err)
	}
	if got := lines(); got != 12 {
		t.Fatalf("exit-0 rate_limited must not cache: invocations = %d, want 12", got)
	}

	// Verify CLI was invoked with --chat-id=<id> flag form.
	if rawLog, readErr := os.ReadFile(logPath); readErr != nil || !strings.Contains(string(rawLog), "--chat-id=oc_example_group") {
		t.Fatalf("expected --chat-id=oc_example_group in cli log, got %q (err=%v)", string(rawLog), readErr)
	}
}
