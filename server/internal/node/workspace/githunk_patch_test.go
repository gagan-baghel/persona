package workspace_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	workspace "github.com/nwverse/persona/server/internal/node/workspace"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

func gitFactory(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	return cmd
}

func TestParseSingleFilePatchValidAndRejected(t *testing.T) {
	valid := strings.Join([]string{
		"diff --git a/pkg/app.go b/pkg/app.go",
		"index 1111111..2222222 100644",
		"--- a/pkg/app.go",
		"+++ b/pkg/app.go",
		"@@ -1,3 +1,4 @@ package pkg",
		" line1",
		"+added",
		" line2",
		" line3",
	}, "\n") + "\n"

	got, err := workspace.ParseSingleFilePatch(valid)
	if err != nil {
		t.Fatalf("ParseSingleFilePatch(valid) err = %v", err)
	}
	if got.Path() != "pkg/app.go" || got.Hunks() != 1 {
		t.Fatalf("got path=%q hunks=%d", got.Path(), got.Hunks())
	}
	if strings.Contains(got.Body(), "diff --git") || !strings.HasPrefix(got.Body(), "--- a/pkg/app.go\n+++ b/pkg/app.go\n@@ -1,3 +1,4 @@") {
		t.Fatalf("unexpected normalized body:\n%s", got.Body())
	}

	rejected := []struct {
		name  string
		patch string
	}{
		{"empty", "   \n"},
		{"nul", "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-a\x00\n+b\n"},
		{"oversized", "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n+" + strings.Repeat("x", workspace.MaxPatchBytes) + "\n"},
		{"multi-file", "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-a\n+b\ndiff --git a/b.txt b/b.txt\n--- a/b.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-c\n+d\n"},
		{"new-file", "diff --git a/a.txt b/a.txt\nnew file mode 100644\n--- /dev/null\n+++ b/a.txt\n@@ -0,0 +1 @@\n+hi\n"},
		{"delete-file", "diff --git a/a.txt b/a.txt\ndeleted file mode 100644\n--- a/a.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-hi\n"},
		{"mode-change", "diff --git a/a.txt b/a.txt\nold mode 100644\nnew mode 100755\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-a\n+b\n"},
		{"binary", "diff --git a/a.bin b/a.bin\nGIT binary patch\nliteral 0\n"},
		{"rename", "diff --git a/a.txt b/b.txt\nrename from a.txt\nrename to b.txt\n"},
		{"traversal", "--- a/../secret.txt\n+++ b/../secret.txt\n@@ -1 +1 @@\n-a\n+b\n"},
		{"git-dir", "--- a/.git/config\n+++ b/.git/config\n@@ -1 +1 @@\n-a\n+b\n"},
		{"git-dir-upper", "--- a/.GIT/hooks/pre-commit\n+++ b/.GIT/hooks/pre-commit\n@@ -1 +1 @@\n-a\n+b\n"},
		{"abs-path", "--- a//etc/passwd\n+++ b//etc/passwd\n@@ -1 +1 @@\n-a\n+b\n"},
		{"mismatched-headers", "--- a/a.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-a\n+b\n"},
		{"mismatched-hunk-count", "--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,2 @@\n-a\n+b\n"},
		{"no-hunks", "--- a/a.txt\n+++ b/a.txt\n"},
		{"trailing-junk", "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-a\n+b\njunk\n"},
	}
	for _, tc := range rejected {
		if _, err := workspace.ParseSingleFilePatch(tc.patch); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}

func TestApplyStageUnstageAndDiscardHunksInRealRepo(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	initial := strings.Join([]string{
		"line1", "line2", "line3", "line4", "line5",
		"line6", "line7", "line8", "line9", "line10",
		"line11", "line12",
	}, "\n") + "\n"
	target := filepath.Join(repo, "app.txt")
	if err := os.WriteFile(target, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "app.txt")
	runGit(t, repo, "commit", "-q", "-m", "init")

	// Modify two separated regions (hunk 1 near top, hunk 2 near bottom).
	modified := strings.Join([]string{
		"line1", "LINE2_CHANGED", "line3", "line4", "line5",
		"line6", "line7", "line8", "line9", "line10",
		"LINE11_CHANGED", "line12",
	}, "\n") + "\n"
	if err := os.WriteFile(target, []byte(modified), 0o644); err != nil {
		t.Fatal(err)
	}

	hunk1 := strings.Join([]string{
		"--- a/app.txt",
		"+++ b/app.txt",
		"@@ -1,4 +1,4 @@",
		" line1",
		"-line2",
		"+LINE2_CHANGED",
		" line3",
		" line4",
	}, "\n") + "\n"
	hunk2 := strings.Join([]string{
		"--- a/app.txt",
		"+++ b/app.txt",
		"@@ -9,4 +9,4 @@",
		" line9",
		" line10",
		"-line11",
		"+LINE11_CHANGED",
		" line12",
	}, "\n") + "\n"

	// 1. Stage ONLY hunk 1.
	if _, _, err := workspace.Apply(context.Background(), gitFactory, repo, hunk1, []string{"app.txt"}, false, false, nil); err != nil {
		t.Fatalf("stage hunk1: %v", err)
	}
	staged := runGit(t, repo, "diff", "--cached")
	if !strings.Contains(staged, "+LINE2_CHANGED") || strings.Contains(staged, "+LINE11_CHANGED") {
		t.Fatalf("unexpected staged diff after stage hunk1:\n%s", staged)
	}
	unstaged := runGit(t, repo, "diff")
	if strings.Contains(unstaged, "+LINE2_CHANGED") || !strings.Contains(unstaged, "+LINE11_CHANGED") {
		t.Fatalf("unexpected unstaged diff after stage hunk1:\n%s", unstaged)
	}

	// 2. Unstage hunk 1.
	if _, _, err := workspace.Apply(context.Background(), gitFactory, repo, hunk1, nil, true, false, nil); err != nil {
		t.Fatalf("unstage hunk1: %v", err)
	}
	if cached := runGit(t, repo, "diff", "--cached"); cached != "" {
		t.Fatalf("expected empty staged diff after unstage hunk1, got:\n%s", cached)
	}

	// 3. Discard ONLY hunk 2 in working tree; hunk 1 must remain intact.
	if _, _, err := workspace.Apply(context.Background(), gitFactory, repo, hunk2, nil, false, true, nil); err != nil {
		t.Fatalf("discard hunk2: %v", err)
	}
	after, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	gotText := string(after)
	if !strings.Contains(gotText, "LINE2_CHANGED") || strings.Contains(gotText, "LINE11_CHANGED") || !strings.Contains(gotText, "line11") {
		t.Fatalf("unexpected file content after discard hunk2:\n%s", gotText)
	}

	// 4. Reject combining unstage and discard, and reject mismatched paths.
	if _, _, err := workspace.Apply(context.Background(), gitFactory, repo, hunk1, nil, true, true, nil); err == nil {
		t.Fatal("expected error when combining unstage and discard")
	}
	if _, _, err := workspace.Apply(context.Background(), gitFactory, repo, hunk1, []string{"other.txt"}, false, false, nil); err == nil {
		t.Fatal("expected error when paths does not match patch target")
	}

	// 5. Reject patching a symlink escaping the repository.
	outside := filepath.Join(t.TempDir(), "outside.txt")
	_ = os.WriteFile(outside, []byte("secret\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(repo, "link.txt")); err == nil {
		symPatch := "--- a/link.txt\n+++ b/link.txt\n@@ -1 +1 @@\n-secret\n+pwned\n"
		if _, _, err := workspace.Apply(context.Background(), gitFactory, repo, symPatch, nil, false, true, nil); err == nil {
			t.Fatal("expected symlink patch to be rejected")
		}
	}
}
