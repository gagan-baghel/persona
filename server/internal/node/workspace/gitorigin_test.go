package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitIdentityCanonicalOrigin(t *testing.T) {
	for _, remote := range []string{"git@example.com:team/app.git", "ssh://git@example.com/team/app.git", "https://example.com/team/app.git", "https://credential:password@example.com/team/app.git", "ssh://git@example.com:22/team/app.git", "https://example.com:443/team/app"} {
		if got := CanonicalGitOrigin(remote, t.TempDir()); got != "example.com/team/app" || strings.Contains(got, "credential") || strings.Contains(got, "password") {
			t.Errorf("canonical origin did not remove transport credentials: %q", got)
		}
	}
	for _, remote := range []string{"https://example.com/team/other.git", "git@example.net:team/app.git", "ssh://git@example.com:2222/team/app.git"} {
		if got := CanonicalGitOrigin(remote, t.TempDir()); got == "example.com/team/app" || got == "" {
			t.Errorf("distinct origin collapsed: %q", got)
		}
	}
	if a, b := CanonicalGitOrigin("alice@example.com:app.git", "/tmp"), CanonicalGitOrigin("bob@example.com:app.git", "/tmp"); a == b || strings.Contains(a, "alice") {
		t.Fatal("custom SSH home identities collapsed or exposed the account")
	}
	for _, remote := range []string{"https://example.com/team/app?token=secret", "https://example.com/team/app#secret", "https://example.com/team/../app", "ext::command"} {
		if got := CanonicalGitOrigin(remote, t.TempDir()); got != "" {
			t.Errorf("unsupported origin accepted: %q", got)
		}
	}
	root := t.TempDir()
	remote := filepath.Join(root, "origin.git")
	if err := os.MkdirAll(remote, 0o700); err != nil {
		t.Fatal(err)
	}
	if a, b := CanonicalGitOrigin("origin.git", root), CanonicalGitOrigin("file://"+remote, root); a != b {
		t.Fatalf("local origins differ: %q %q", a, b)
	}
}
