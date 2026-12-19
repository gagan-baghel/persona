package checkpointrewind

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/rpc"
)

func mustGitIn(t *testing.T, port repoPort, dir string, args ...string) string {
	t.Helper()
	out, err := port.Git(context.Background(), dir, nil, args...)
	if err != nil {
		t.Fatalf("git -C %s %v: %v %s", dir, args, err, out)
	}
	return out
}

func initForkRepo(t *testing.T) (string, repoPort, string) {
	t.Helper()
	dir, port := newRepo(t)
	port.write("a.txt", "base\n")
	port.write("gone.txt", "base only\n")
	port.write(".gitignore", "ignored.txt\n")
	mustGit(t, port, "add", "-A")
	mustGit(t, port, "commit", "-q", "-m", "base")
	head := strings.TrimSpace(mustGit(t, port, "rev-parse", "HEAD"))
	return dir, port, head
}

// snapshotTurn records the working tree as a turn checkpoint, like captureCheckpointRefLocked does.
func snapshotTurn(t *testing.T, port repoPort, turn int64) string {
	t.Helper()
	return port.snapshot(turn)
}

func TestForkToWorktreeMaterializesCheckpointWithoutTouchingSource(t *testing.T) {
	dir, port, head := initForkRepo(t)
	ctx := context.Background()
	// Turn 1: one tracked file modified, one tracked file deleted, one untracked file added, one ignored file present.
	port.write("a.txt", "turn one\n")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	port.write("new.txt", "untracked at turn one\n")
	port.write("ignored.txt", "ignored\n")
	first := snapshotTurn(t, port, 1)

	// The source is now dirty with edits and untracked files that no checkpoint holds.
	port.write("a.txt", "dirty after checkpoint\n")
	port.write("dirty.txt", "dirty untracked\n")
	port.write("ignored.txt", "ignored dirty\n")
	indexBefore, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	branchBefore := strings.TrimSpace(mustGit(t, port, "branch", "--show-current"))

	res, err := ForkToWorktree(ctx, port, "session-1", 1, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Turn != 1 || res.Hash != first || res.Ref != RefName("session-1", 1) {
		t.Fatalf("fork result = %+v, want turn 1 and checkpoint %s", res, first)
	}
	if !strings.HasPrefix(res.Branch, ForkBranchPrefix) {
		t.Fatalf("branch = %q, want prefix %q", res.Branch, ForkBranchPrefix)
	}
	if !strings.HasPrefix(filepath.Base(res.Path), ForkFolderPrefix) || !strings.HasPrefix(res.Path, port.base+string(filepath.Separator)) {
		t.Fatalf("fork path = %q, want a fork-* folder under %q", res.Path, port.base)
	}

	// The new worktree holds the checkpoint snapshot exactly, including the untracked file and the deletion.
	if got := read(t, res.Path, "a.txt"); got != "turn one\n" {
		t.Fatalf("a.txt in fork = %q, want turn one's content", got)
	}
	if got := read(t, res.Path, "new.txt"); got != "untracked at turn one\n" {
		t.Fatalf("new.txt in fork = %q, want the checkpoint's untracked file", got)
	}
	if _, err := os.Stat(filepath.Join(res.Path, "gone.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("gone.txt was in the checkpoint as deleted, still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Path, "dirty.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dirty.txt from the source leaked into the fork: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Path, "ignored.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ignored.txt from the source leaked into the fork: %v", err)
	}
	if got := strings.TrimSpace(mustGitIn(t, port, res.Path, "branch", "--show-current")); got != res.Branch {
		t.Fatalf("worktree branch = %q, want %q", got, res.Branch)
	}
	if got := strings.TrimSpace(mustGitIn(t, port, res.Path, "rev-parse", "HEAD")); got != head {
		t.Fatalf("fork HEAD = %s, want source HEAD %s", got, head)
	}

	// The source worktree, HEAD, branch and real index are untouched.
	if got := read(t, dir, "a.txt"); got != "dirty after checkpoint\n" {
		t.Fatalf("source a.txt = %q, want the dirty edit", got)
	}
	if got := read(t, dir, "dirty.txt"); got != "dirty untracked\n" {
		t.Fatalf("source dirty.txt = %q", got)
	}
	if got := strings.TrimSpace(mustGit(t, port, "rev-parse", "HEAD")); got != head {
		t.Fatalf("source HEAD = %s, want %s", got, head)
	}
	if got := strings.TrimSpace(mustGit(t, port, "branch", "--show-current")); got != branchBefore {
		t.Fatalf("source branch = %q, want %q", got, branchBefore)
	}
	indexAfter, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	if string(indexAfter) != string(indexBefore) {
		t.Fatal("the source index changed during fork")
	}

	// Adopting keeps the candidate: it can be worked in and committed, and its branch remains.
	mustGitIn(t, port, res.Path, "add", "-A")
	mustGitIn(t, port, res.Path, "commit", "-q", "-m", "candidate work")
	if got := strings.TrimSpace(mustGit(t, port, "rev-parse", "--verify", "refs/heads/"+res.Branch)); got == "" || got == head {
		t.Fatalf("candidate branch %s did not keep its commit (got %s)", res.Branch, got)
	}
	if st, err := os.Stat(res.Path); err != nil || !st.IsDir() {
		t.Fatalf("adopted worktree missing: %v", err)
	}
}

func TestForkAndDiscardFromLinkedWorktreeSource(t *testing.T) {
	mainDir, port, head := initForkRepo(t)
	port.rootBase = true
	linkedDir := filepath.Join(t.TempDir(), "linked-source")
	mustGit(t, port, "worktree", "add", "-b", "linked-source", "--", linkedDir, head)
	linked := port
	linked.root = linkedDir
	linked.write("a.txt", "linked turn\n")
	linked.write("linked.txt", "from linked worktree\n")
	first := snapshotTurn(t, linked, 1)
	linked.write("a.txt", "linked dirty\n")
	ctx := context.Background()
	res, err := ForkToWorktree(ctx, linked, "session-1", 1, linkedDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(res.Root, mainDir) {
		t.Fatalf("fork root = %q, want the main worktree root %q", res.Root, mainDir)
	}
	mainBase := port.WorktreeBase(mainDir)
	if !strings.HasPrefix(res.Path, mainBase+string(filepath.Separator)) {
		t.Fatalf("fork path = %q, want it under the main-root managed base %q", res.Path, mainBase)
	}
	if res.Hash != first {
		t.Fatalf("fork hash = %s, want %s", res.Hash, first)
	}
	if got := read(t, res.Path, "a.txt"); got != "linked turn\n" {
		t.Fatalf("fork a.txt = %q", got)
	}
	if got := read(t, res.Path, "linked.txt"); got != "from linked worktree\n" {
		t.Fatalf("fork linked.txt = %q", got)
	}
	if got := read(t, linkedDir, "a.txt"); got != "linked dirty\n" {
		t.Fatalf("source linked worktree changed: %q", got)
	}
	discarded, err := DiscardWorktree(ctx, linked, res.Path, res.Branch, res.Root)
	if err != nil {
		t.Fatalf("discard linked-source fork: %v", err)
	}
	if !discarded.Removed || !discarded.BranchDeleted || discarded.AlreadyGone {
		t.Fatalf("discard = %+v, want removed worktree and branch deleted", discarded)
	}
	if _, err := os.Stat(res.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discarded worktree still exists: %v", err)
	}
	if exists, err := branchExists(ctx, port.Git, mainDir, res.Branch); err != nil || exists {
		t.Fatalf("fork branch still exists: exists=%v err=%v", exists, err)
	}
	again, err := DiscardWorktree(ctx, linked, res.Path, res.Branch, res.Root)
	if err != nil || again.Removed || again.BranchDeleted || !again.AlreadyGone {
		t.Fatalf("repeat discard = %+v, %v; want already gone", again, err)
	}
}

func TestForkToWorktreeRefusesMissingCheckpoint(t *testing.T) {
	dir, port, _ := initForkRepo(t)
	port.write("a.txt", "dirty\n")
	before := read(t, dir, "a.txt")
	_, err := ForkToWorktree(context.Background(), port, "session-1", 7, dir, "")
	if err == nil {
		t.Fatal("forking a turn that was never captured succeeded")
	}
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "checkpoint_not_found" {
		t.Fatalf("fork error = %v, want checkpoint_not_found", err)
	}
	if got := read(t, dir, "a.txt"); got != before {
		t.Fatal("a refused fork changed the source working tree")
	}
	if entries, err := os.ReadDir(port.base); err == nil && len(entries) > 0 {
		t.Fatalf("a refused fork left worktrees behind: %v", entries)
	}
}

func TestDiscardWorktreeRemovesAndIsIdempotent(t *testing.T) {
	dir, port, _ := initForkRepo(t)
	port.write("a.txt", "turn one\n")
	snapshotTurn(t, port, 1)
	port.write("a.txt", "source dirty\n")
	res, err := ForkToWorktree(context.Background(), port, "session-1", 1, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	// Dirty files inside the candidate must not block an explicit discard.
	if err := os.WriteFile(filepath.Join(res.Path, "wip.txt"), []byte("candidate wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	discarded, err := DiscardWorktree(context.Background(), port, res.Path, res.Branch, res.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !discarded.Removed || !discarded.BranchDeleted || discarded.AlreadyGone {
		t.Fatalf("discard = %+v, want removed worktree and branch deleted", discarded)
	}
	if _, err := os.Stat(res.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discarded worktree still exists: %v", err)
	}
	if exists, err := branchExists(context.Background(), port.Git, dir, res.Branch); err != nil || exists {
		t.Fatalf("fork branch still exists: exists=%v err=%v", exists, err)
	}
	if got := read(t, dir, "a.txt"); got != "source dirty\n" {
		t.Fatalf("source changed after discard: %q", got)
	}
	// Repeating the discard is idempotent and touches nothing.
	again, err := DiscardWorktree(context.Background(), port, res.Path, res.Branch, res.Root)
	if err != nil {
		t.Fatalf("second discard: %v", err)
	}
	if again.Removed || again.BranchDeleted || !again.AlreadyGone {
		t.Fatalf("second discard = %+v, want already gone", again)
	}
	if got := read(t, dir, "a.txt"); got != "source dirty\n" {
		t.Fatalf("source changed after repeated discard: %q", got)
	}
}

func TestDiscardWorktreeRejectsIllegalPaths(t *testing.T) {
	dir, port, _ := initForkRepo(t)
	port.write("a.txt", "turn one\n")
	snapshotTurn(t, port, 1)
	ctx := context.Background()

	// The main checkout is never discarded.
	if _, err := DiscardWorktree(ctx, port, dir, "", dir); err == nil {
		t.Fatal("discarding the main worktree succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatalf("main checkout changed: %v", err)
	}

	// A plain unmanaged directory outside the managed base is refused and kept.
	unmanaged := filepath.Join(t.TempDir(), "unmanaged")
	if err := os.MkdirAll(unmanaged, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unmanaged, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DiscardWorktree(ctx, port, unmanaged, "", dir); err == nil {
		t.Fatal("discarding an unmanaged directory succeeded")
	}
	if _, err := os.Stat(filepath.Join(unmanaged, "keep.txt")); err != nil {
		t.Fatalf("unmanaged directory was modified: %v", err)
	}

	// A plain directory under the managed base that is not a linked worktree is refused and kept.
	plain := filepath.Join(port.base, ForkFolderPrefix+"plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plain, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DiscardWorktree(ctx, port, plain, "", dir); err == nil {
		t.Fatal("discarding a non-worktree directory under the fork base succeeded")
	}
	if _, err := os.Stat(filepath.Join(plain, "keep.txt")); err != nil {
		t.Fatalf("plain directory was modified: %v", err)
	}

	// A linked worktree outside the managed fork base is refused and kept.
	outside := filepath.Join(t.TempDir(), "outside-fork")
	mustGit(t, port, "worktree", "add", "-b", "persona/fork/outside", "--", outside, "HEAD")
	if _, err := DiscardWorktree(ctx, port, outside, "persona/fork/outside", dir); err == nil {
		t.Fatal("discarding a worktree outside the managed base succeeded")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside worktree was removed: %v", err)
	}
	mustGit(t, port, "worktree", "remove", "--force", "--", outside)

	// A non-fork branch in a fork-named folder is refused unless the caller names that branch, and an explicit
	// branch mismatch is refused.
	manual := filepath.Join(port.base, ForkFolderPrefix+"manual")
	mustGit(t, port, "worktree", "add", "-b", "other-work", "--", manual, "HEAD")
	if _, err := DiscardWorktree(ctx, port, manual, "", dir); err == nil {
		t.Fatal("discarding a non-fork branch succeeded")
	}
	if _, err := DiscardWorktree(ctx, port, manual, "different-branch", dir); err == nil {
		t.Fatal("discarding with a mismatched branch succeeded")
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatalf("manual worktree was removed: %v", err)
	}

	// With the folder already gone, an arbitrary existing branch is not deleted.
	mustGit(t, port, "branch", "keep-me", "HEAD")
	missing := filepath.Join(port.base, ForkFolderPrefix+"missing")
	if _, err := DiscardWorktree(ctx, port, missing, "keep-me", dir); err == nil {
		t.Fatal("discarding a missing fork path deleted a non-fork branch")
	}
	if exists, err := branchExists(ctx, port.Git, dir, "keep-me"); err != nil || !exists {
		t.Fatalf("non-fork branch was deleted: exists=%v err=%v", exists, err)
	}
}
