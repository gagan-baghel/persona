package larkcli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunnerSendAndReplyStructuredMarkdownCardAndFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake lark-cli script requires /bin/sh")
	}
	logPath := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("LARKCLI_FAKE_LOG", logPath)
	r := New(fakeConfig(t, "inbox"))

	structured := "<at user_id=\"ou_synthetic_alice\">Alice</at>\n# Status\n\n**空数据边界：**当前全部通过" // i18n-ignore: CJK bold fixture

	if _, err := r.SendTextAs(context.Background(), "bot", "oc_example_group", structured, "idem-send-card"); err != nil {
		t.Fatalf("SendTextAs(bot) err = %v", err)
	}
	if _, err := r.ReplyTextAs(context.Background(), "bot", "om_example_parent", structured, "idem-reply-card", true); err != nil {
		t.Fatalf("ReplyTextAs(bot) err = %v", err)
	}
	if _, err := r.SendTextAs(context.Background(), "user", "oc_example_group", structured, "idem-send-user"); err != nil {
		t.Fatalf("SendTextAs(user) err = %v", err)
	}
	oversized := "# Huge\n\n" + strings.Repeat("z", 31000)
	if _, err := r.SendTextAs(context.Background(), "bot", "oc_example_group", oversized, "idem-send-over"); err != nil {
		t.Fatalf("SendTextAs(bot oversized) err = %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected exactly 4 CLI calls (no double send), got %d:\n%s", len(lines), string(raw))
	}
	if !strings.Contains(lines[0], "+messages-send --chat-id oc_example_group --msg-type interactive --content ") ||
		!strings.Contains(lines[0], "--idempotency-key idem-send-card --as bot") ||
		!strings.Contains(lines[0], `"text_size":"heading-2"`) ||
		!strings.Contains(lines[0], `**空数据边界**：当前全部通过`) || // i18n-ignore: CJK bold assertion
		!strings.Contains(lines[0], `<at id=ou_synthetic_alice></at>`) {
		t.Fatalf("bot send line unexpected:\n%s", lines[0])
	}
	if !strings.Contains(lines[1], "+messages-reply --message-id om_example_parent --msg-type interactive --content ") ||
		!strings.Contains(lines[1], "--idempotency-key idem-reply-card --reply-in-thread --as bot") {
		t.Fatalf("bot reply line unexpected:\n%s", lines[1])
	}
	if !strings.Contains(lines[2], "+messages-send --chat-id oc_example_group --msg-type text --content ") ||
		!strings.Contains(lines[2], "--idempotency-key idem-send-user --as user") {
		t.Fatalf("user send line unexpected:\n%s", lines[2])
	}
	if !strings.Contains(lines[3], "+messages-send --chat-id oc_example_group --msg-type text --content ") ||
		!strings.Contains(lines[3], "--idempotency-key idem-send-over --as bot") {
		t.Fatalf("oversized bot fallback line unexpected:\n%s", lines[3])
	}
}
