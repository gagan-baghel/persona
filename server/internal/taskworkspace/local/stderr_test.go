package local

import (
	"strings"
	"testing"
)

func TestSanitizeGitStderrScrubsCredentialsAndKeepsTail(t *testing.T) {
	raw := "hint: using default branch\nfatal: unable to access 'https://user:top-secret@git.example.com/org/repo.git/': " +
		"Received HTTP code 407 from proxy http://proxy-user:proxy-pass@proxy.example.com:8118 (contact ops@example.com)\n"
	got := sanitizeGitStderr(raw)
	if strings.Contains(got, "top-secret") || strings.Contains(got, "proxy-pass") {
		t.Fatalf("credentials leaked into sanitized stderr: %q", got)
	}
	if !strings.Contains(got, "https://<redacted>@git.example.com/org/repo.git/") ||
		!strings.Contains(got, "http://<redacted>@proxy.example.com:8118") ||
		!strings.Contains(got, "ops@example.com") {
		t.Fatalf("unexpected sanitized stderr: %q", got)
	}

	var buf workspaceStderr
	buf.limit = 64
	_, _ = buf.Write([]byte(strings.Repeat("x", 100)))
	_, _ = buf.Write([]byte("fatal: tail error"))
	if !strings.HasSuffix(buf.String(), "fatal: tail error") || len(buf.String()) != 64 {
		t.Fatalf("tail buffer lost error suffix: len=%d val=%q", len(buf.String()), buf.String())
	}

	long := strings.Repeat("hint: verbose line ", 60) + "fatal: final reason"
	truncated := sanitizeGitStderr(long)
	if !strings.HasPrefix(truncated, "...") || !strings.HasSuffix(truncated, "fatal: final reason") || len([]rune(truncated)) > workspaceStderrLogLimit {
		t.Fatalf("truncated stderr lost final reason: len=%d val=%q", len([]rune(truncated)), truncated)
	}
}
