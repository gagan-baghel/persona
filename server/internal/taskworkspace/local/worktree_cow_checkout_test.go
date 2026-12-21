package local

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorktreeCoWCheckoutWholeCleanDirsAndIsolatesDirtyCrossBranch(t *testing.T) {
	calls := fakeClone(t)

	repo := filepath.Join(t.TempDir(), "repo")
	for _, d := range []string{
		filepath.Join(repo, "cleanpkg", "sub"),
		filepath.Join(repo, "mixed"),
		filepath.Join(repo, "oldonly"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("mixed/ignored.txt\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "cleanpkg", "a.txt"), []byte("clean-a\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "cleanpkg", "sub", "b.txt"), []byte("clean-b\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "mixed", "clean_inside.txt"), []byte("from-base\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "mixed", "edited.txt"), []byte("committed\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "oldonly", "gone.txt"), []byte("old-branch-only\n"), 0o644)
	_ = os.Symlink("clean_inside.txt", filepath.Join(repo, "mixed", "link_inside"))
	for _, args := range [][]string{{"init", "-b", "main"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "Test"}, {"config", "core.autocrlf", "false"}} { // check out the LF written here on any host
		runGitTest(t, repo, args...)
	}
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "base commit")
	baseHEAD := strings.TrimSpace(runGitTestOut(t, repo, "rev-parse", "HEAD"))

	// Create branch feat/target without oldonly/ and with modified mixed/clean_inside.txt.
	runGitTest(t, repo, "checkout", "-b", "feat/target")
	runGitTest(t, repo, "rm", "-rf", "oldonly")
	_ = os.WriteFile(filepath.Join(repo, "mixed", "clean_inside.txt"), []byte("from-target-branch\n"), 0o644)
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "target branch")

	// Switch repo back to main (baseHEAD) and add dirty/untracked/ignored files inside root.
	runGitTest(t, repo, "checkout", "main")
	if cur := strings.TrimSpace(runGitTestOut(t, repo, "rev-parse", "HEAD")); cur != baseHEAD {
		t.Fatalf("expected main HEAD %s, got %s", baseHEAD, cur)
	}
	_ = os.WriteFile(filepath.Join(repo, "mixed", "edited.txt"), []byte("uncommitted-dirty\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "mixed", "untracked.txt"), []byte("secret-untracked\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "mixed", "ignored.txt"), []byte("ignored-secret\n"), 0o644)

	*calls = nil
	origClone := cloneEntry
	var clonedDev, clonedIno uint64
	var hasClonedDevIno bool
	cloneEntry = func(ctx context.Context, srcDir, dstDir, name string) error {
		if err := origClone(ctx, srcDir, dstDir, name); err != nil {
			return err
		}
		if name == "cleanpkg" {
			p := filepath.Join(dstDir, "cleanpkg", "a.txt")
			if info, err := os.Lstat(p); err == nil {
				if dev, ino, ok := pathDevIno(p, info); ok {
					clonedDev, clonedIno, hasClonedDevIno = dev, ino, true
				}
			}
		}
		return nil
	}
	defer func() { cloneEntry = origClone }()

	var logBuf bytes.Buffer
	n := testService(&Service{logger: log.New(&logBuf, "", 0)})
	n.state.buildCache.Store(true)

	dest := filepath.Join(t.TempDir(), "wt-cow")
	if err := n.AddWorktree(t.Context(), repo, dest, "worktree", "add", "--", dest, "feat/target"); err != nil {
		t.Fatalf("AddWorktree failed: %v", err)
	}
	if strings.Contains(logBuf.String(), "CoW checkout fallback") {
		t.Fatalf("unexpected CoW checkout fallback in log:\n%s", logBuf.String())
	}
	if hasClonedDevIno {
		p := filepath.Join(dest, "cleanpkg", "a.txt")
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("stat cloned cleanpkg/a.txt: %v", err)
		}
		destDev, destIno, ok := pathDevIno(p, info)
		if !ok || destDev != clonedDev || destIno != clonedIno {
			t.Fatalf("cleanpkg/a.txt inode changed after AddWorktree (dev/ino=%d/%d vs cloned=%d/%d); CoW tree was replaced", destDev, destIno, clonedDev, clonedIno)
		}
	}

	// Cleanpkg (including cleanpkg/sub) must be cloned in a single whole-directory clone call ("cleanpkg"), not per file!
	if !slices.Contains(*calls, "cleanpkg") {
		t.Fatalf("expected whole clean directory \"cleanpkg\" cloned in 1 call, got calls=%v", *calls)
	}
	if slices.Contains(*calls, "a.txt") || slices.Contains(*calls, "b.txt") {
		t.Fatalf("expected cleanpkg files cloned via parent dir only, got calls=%v", *calls)
	}
	// mixed/ had dirty/ignored/cross-branch diffs, so "mixed" dir itself must NOT be cloned; edited/untracked/ignored must not leak.
	if slices.Contains(*calls, "mixed") || slices.Contains(*calls, "untracked.txt") || slices.Contains(*calls, "ignored.txt") {
		t.Fatalf("expected mixed dir broken down cleanly without dirty leakage, got calls=%v", *calls)
	}

	if got, _ := os.ReadFile(filepath.Join(dest, "mixed", "edited.txt")); string(got) != "committed\n" {
		t.Fatalf("expected committed edited.txt in dest, got %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "mixed", "clean_inside.txt")); string(got) != "from-target-branch\n" {
		t.Fatalf("expected target branch content in dest, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(dest, "mixed", "untracked.txt")); err == nil {
		t.Fatal("untracked.txt leaked into CoW worktree")
	}
	if _, err := os.Stat(filepath.Join(dest, "mixed", "ignored.txt")); err == nil {
		t.Fatal("ignored.txt leaked into CoW worktree")
	}
	if _, err := os.Stat(filepath.Join(dest, "oldonly")); err == nil {
		t.Fatal("oldonly directory from srcHEAD leaked into target branch worktree")
	}
	if _, err := os.Lstat(filepath.Join(repo, "mixed", "link_inside")); err == nil {
		if target, err := os.Readlink(filepath.Join(dest, "mixed", "link_inside")); err != nil || target != "clean_inside.txt" {
			t.Fatalf("expected symlink preserved cleanly, got %q err=%v", target, err)
		}
	}
	if st := strings.TrimSpace(runGitTestOut(t, dest, "status", "--porcelain", "--untracked-files=all", "--ignored")); st != "" {
		t.Fatalf("expected completely clean git status in CoW worktree, got:\n%s", st)
	}
}

func TestWorktreeCoWCheckoutFallbackOnUnsupported(t *testing.T) {
	origClone := cloneEntry
	cloneEntry = func(context.Context, string, string, string) error { return errCloneUnsupported }
	defer func() { cloneEntry = origClone }()

	repo := initTestGitRepoWithCargo(t)
	n := testService(&Service{})
	n.state.buildCache.Store(true)

	dest := filepath.Join(t.TempDir(), "wt-fallback")
	if err := n.AddWorktree(t.Context(), repo, dest, "worktree", "add", "-b", "feat/fallback", "--", dest); err != nil {
		t.Fatalf("AddWorktree fallback failed: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "src", "lib.rs")); err != nil || len(got) == 0 {
		t.Fatalf("expected standard git worktree checkout on non-CoW fallback, got %q err=%v", got, err)
	}
	if st := strings.TrimSpace(runGitTestOut(t, dest, "status", "--porcelain")); st != "" {
		t.Fatalf("expected clean fallback worktree status, got %s", st)
	}
}

func TestWorktreeCoWPopulateDirectSameHeadAndDirty(t *testing.T) {
	calls := fakeClone(t)

	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "cleanpkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "dirtypkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("dirtypkg/ignored.txt\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "cleanpkg", "keep.txt"), []byte("same-head\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "dirtypkg", "tracked.txt"), []byte("committed-v1\n"), 0o644)
	for _, args := range [][]string{{"init", "-b", "main"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "Test"}, {"config", "core.autocrlf", "false"}} { // check out the LF written here on any host
		runGitTest(t, repo, args...)
	}
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "base")

	runGitTest(t, repo, "checkout", "-b", "feat/other")
	_ = os.WriteFile(filepath.Join(repo, "dirtypkg", "tracked.txt"), []byte("branch-v2\n"), 0o644)
	runGitTest(t, repo, "add", "dirtypkg/tracked.txt")
	runGitTest(t, repo, "commit", "-m", "other")
	runGitTest(t, repo, "checkout", "main")

	// 1. Clean same-HEAD worktree: zero missing files, checkout-index skipped completely.
	*calls = nil
	sameDest := filepath.Join(t.TempDir(), "wt-same")
	runGitTest(t, repo, "worktree", "add", "--no-checkout", "-b", "wt/same", "--", sameDest, "main")
	if err := cowPopulateWorktree(t.Context(), repo, sameDest); err != nil {
		t.Fatalf("cowPopulateWorktree same-HEAD failed: %v", err)
	}
	if !slices.Contains(*calls, "cleanpkg") || !slices.Contains(*calls, "dirtypkg") {
		t.Fatalf("expected whole cleanpkg and dirtypkg cloned on same-HEAD, got calls=%v", *calls)
	}
	if got, _ := os.ReadFile(filepath.Join(sameDest, "cleanpkg", "keep.txt")); string(got) != "same-head\n" {
		t.Fatalf("unexpected cleanpkg/keep.txt: %q", got)
	}
	if st := strings.TrimSpace(runGitTestOut(t, sameDest, "status", "--porcelain", "--untracked-files=all", "--ignored")); st != "" {
		t.Fatalf("expected clean same-HEAD git status, got:\n%s", st)
	}

	// 2. Cross-branch + dirty root: dirty/untracked/ignored skipped, target-branch file materialized via checkout-index --stdin.
	_ = os.WriteFile(filepath.Join(repo, "dirtypkg", "tracked.txt"), []byte("dirty-uncommitted\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "dirtypkg", "untracked.txt"), []byte("secret-untracked\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "dirtypkg", "ignored.txt"), []byte("secret-ignored\n"), 0o644)
	*calls = nil
	crossDest := filepath.Join(t.TempDir(), "wt-cross")
	runGitTest(t, repo, "worktree", "add", "--no-checkout", "--", crossDest, "feat/other")
	if err := cowPopulateWorktree(t.Context(), repo, crossDest); err != nil {
		t.Fatalf("cowPopulateWorktree cross-branch+dirty failed: %v", err)
	}
	if !slices.Contains(*calls, "cleanpkg") || slices.Contains(*calls, "dirtypkg") {
		t.Fatalf("expected cleanpkg cloned as dir and dirtypkg split, got calls=%v", *calls)
	}
	if got, _ := os.ReadFile(filepath.Join(crossDest, "dirtypkg", "tracked.txt")); string(got) != "branch-v2\n" {
		t.Fatalf("expected feat/other branch-v2 content, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(crossDest, "dirtypkg", "untracked.txt")); err == nil {
		t.Fatal("untracked.txt leaked into cowPopulateWorktree")
	}
	if _, err := os.Stat(filepath.Join(crossDest, "dirtypkg", "ignored.txt")); err == nil {
		t.Fatal("ignored.txt leaked into cowPopulateWorktree")
	}
	if st := strings.TrimSpace(runGitTestOut(t, crossDest, "status", "--porcelain", "--untracked-files=all", "--ignored")); st != "" {
		t.Fatalf("expected clean cross-branch git status, got:\n%s", st)
	}
}

func TestWorktreeCoWCheckoutTOCTOUFallbackOnDirtyDest(t *testing.T) {
	origClone := fakeClone(t)
	_ = origClone

	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "cleanpkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, "cleanpkg", "a.txt"), []byte("clean\n"), 0o644)
	for _, args := range [][]string{{"init", "-b", "main"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "Test"}, {"config", "core.autocrlf", "false"}} { // check out the LF written here on any host
		runGitTest(t, repo, args...)
	}
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "base")

	wrapped := cloneEntry
	cloneEntry = func(ctx context.Context, srcDir, dstDir, name string) error {
		if err := wrapped(ctx, srcDir, dstDir, name); err != nil {
			return err
		}
		if name == "cleanpkg" {
			_ = os.WriteFile(filepath.Join(dstDir, "cleanpkg", "leaked.env"), []byte("SECRET=1\n"), 0o600)
		}
		return nil
	}
	defer func() { cloneEntry = wrapped }()

	var logBuf bytes.Buffer
	n := testService(&Service{logger: log.New(&logBuf, "", 0)})
	n.state.buildCache.Store(true)

	dest := filepath.Join(t.TempDir(), "wt-toctou")
	if err := n.AddWorktree(t.Context(), repo, dest, "worktree", "add", "-b", "feat/toctou", "--", dest); err != nil {
		t.Fatalf("AddWorktree failed: %v", err)
	}
	if !strings.Contains(logBuf.String(), "CoW checkout fallback") {
		t.Fatalf("expected CoW checkout fallback when TOCTOU leak dirtied dest, got log:\n%s", logBuf.String())
	}
	if _, err := os.Lstat(filepath.Join(dest, "cleanpkg", "leaked.env")); err == nil {
		t.Fatal("leaked.env survived TOCTOU fallback")
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "cleanpkg", "a.txt")); string(got) != "clean\n" {
		t.Fatalf("expected pristine cleanpkg/a.txt after fallback, got %q", got)
	}
	if st := strings.TrimSpace(runGitTestOut(t, dest, "status", "--porcelain", "--untracked-files=all", "--ignored")); st != "" {
		t.Fatalf("expected clean git status after TOCTOU fallback, got:\n%s", st)
	}
}
