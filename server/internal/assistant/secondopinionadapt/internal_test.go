package secondopinionadapt

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestRepoAllowedHardening(t *testing.T) {
	t.Run("local file origins never match network allowlist entries", func(t *testing.T) {
		for _, allow := range [][]string{
			{"nwverse/persona"},
			{"github.com/nwverse/persona"},
			{"tmp/nwverse/persona"},
		} {
			if repoAllowed(allow, "file:/tmp/nwverse/persona", "/tmp/nwverse/persona") {
				t.Fatalf("local file origin unexpectedly matched network allowlist %v", allow)
			}
			if repoAllowed(allow, "file://localhost/tmp/nwverse/persona", "/tmp/nwverse/persona") {
				t.Fatalf("file://localhost origin unexpectedly matched network allowlist %v", allow)
			}
		}
		if !repoAllowed([]string{"file:/tmp/nwverse/persona"}, "file://localhost/tmp/nwverse/persona", "") {
			t.Fatal("file://localhost/tmp/nwverse/persona must normalize to file:/tmp/nwverse/persona")
		}
		if repoAllowed([]string{"file:/tmp/nwverse/persona"}, "file://evil.example/tmp/nwverse/persona", "") {
			t.Fatal("non-localhost file:// host must be rejected")
		}
	})

	t.Run("cross-host and nested subgroup origins cannot bypass allowlist", func(t *testing.T) {
		if repoAllowed([]string{"github.com/nwverse/persona"}, "https://evil.example/github.com/nwverse/persona", "") {
			t.Fatal("evil host embedding github.com/nwverse/persona must be rejected")
		}
		if repoAllowed([]string{"nwverse/persona"}, "https://gitlab.internal/secret-team/nwverse/persona", "") {
			t.Fatal("nested subgroup origin must not match 2-segment owner/repo shorthand")
		}
		if repoAllowed([]string{"github.com/nwverse"}, "https://github.com/nwverse/persona", "") {
			t.Fatal("host/owner entry must not prefix-match repo")
		}
		if !repoAllowed([]string{"nwverse/persona"}, "https://github.com/nwverse/persona.git", "") {
			t.Fatal("exact 3-segment network origin must match 2-segment owner/repo shorthand")
		}
		if !repoAllowed([]string{"gitlab.internal/secret-team/nwverse/persona"}, "https://gitlab.internal/secret-team/nwverse/persona.git", "") {
			t.Fatal("exact full subgroup allowlist entry must match")
		}
	})

	t.Run("default ports, account prefix, and path @ handling", func(t *testing.T) {
		for _, raw := range []string{
			"https://git.example.com:443/nwverse/persona.git",
			"ssh://git@git.example.com:22/nwverse/persona.git",
			"http://git.example.com:80/nwverse/persona",
			"git://git.example.com:9418/nwverse/persona.git",
			"account-0123456789abcdef@git.example.com/nwverse/persona",
		} {
			if got := normalizeRepoToken(raw); got != "git.example.com/nwverse/persona" {
				t.Fatalf("normalizeRepoToken(%q) = %q, want git.example.com/nwverse/persona", raw, got)
			}
		}
		if got := normalizeRepoToken("https://git.example:8443/org/repo.git"); got != "git.example:8443/org/repo" {
			t.Fatalf("non-default port lost: %q", got)
		}
		if got := normalizeRepoToken("github.com/org/pkg@v2"); got != "github.com/org/pkg@v2" {
			t.Fatalf("@ inside path segment was truncated: %q", got)
		}
		if got := normalizeRepoToken("https://github.com/example/evil/../persona"); got != "" {
			t.Fatalf("path traversal in remote URL must be rejected, got %q", got)
		}
	})
}

func TestComputeCacheKeyIncludesTruncated(t *testing.T) {
	hash := strings.Repeat("a", 64)
	kFull := computeCacheKey(
		assistantwire.SecondOpinionKindPlan,
		"assembled plan",
		[]assistantwire.SecondOpinionFileReceipt{{Path: "main.go", SHA256: hash, BytesRead: 100, Truncated: false}},
		"fp1", "focus", i18n.En,
	)
	kTrunc := computeCacheKey(
		assistantwire.SecondOpinionKindPlan,
		"assembled plan",
		[]assistantwire.SecondOpinionFileReceipt{{Path: "main.go", SHA256: hash, BytesRead: 100, Truncated: true}},
		"fp1", "focus", i18n.En,
	)
	if kFull == kTrunc {
		t.Fatalf("cache keys must differ when Truncated differs: %s", kFull)
	}
}
