package checkpointrewind

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const missingCommit = "0e4ad7347448970d5631bc6287ac76c8f7572454"

// gitStdin runs real Git with in as its standard input and returns what it printed on standard output.
func gitStdin(ctx context.Context, dir string, env []string, in io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = in
	out, err := cmd.Output()
	return string(out), err
}

// committedRepo is a repository with one commit, and that commit's hash.
func committedRepo(t *testing.T) (string, repoPort, string) {
	t.Helper()
	dir, port := newRepo(t)
	port.write("a.txt", "one\n")
	mustGit(t, port, "add", "-A")
	mustGit(t, port, "commit", "-q", "-m", "base")
	return dir, port, strings.TrimSpace(mustGit(t, port, "rev-parse", "HEAD"))
}

// writeRefFile writes a loose ref by hand, as Git never would for a missing object.
func writeRefFile(t *testing.T, dir, ref, hash string) {
	t.Helper()
	p := filepath.Join(dir, ".git", filepath.FromSlash(ref))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(hash+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func refValue(t *testing.T, port repoPort, ref string) string {
	t.Helper()
	return strings.TrimSpace(mustGit(t, port, "for-each-ref", "--format=%(objectname)", ref))
}

// #32447: an update-ref that reports a failure after it wrote the ref (stopped after its transaction committed, or
// exited just as it was canceled) must not lose the objects: the ref is read back, holds the commit, and counts.
func TestCreateRefKeepsTheObjectsOfARefWrittenByAFailedUpdateRef(t *testing.T) {
	dir, port, head := committedRepo(t)
	const ref = "refs/persona/checkpoints/session-1/9"
	stoppedAfterCommit := func(ctx context.Context, dir string, env []string, args ...string) (string, error) {
		out, err := port.Git(ctx, dir, env, args...)
		if err == nil && args[0] == "update-ref" {
			return out, errors.New("signal: killed")
		}
		return out, err
	}
	keep, err := CreateRef(context.Background(), stoppedAfterCommit, dir, ref, head, time.Minute)
	if !keep || err != nil {
		t.Fatalf("CreateRef = %v, %v; want the written ref kept without an error", keep, err)
	}
	if got := refValue(t, port, ref); got != head {
		t.Fatalf("%s = %q, want %s", ref, got, head)
	}
}

// A ref write that fails and leaves the ref without the commit lets the caller remove the objects; one whose outcome
// cannot be read back keeps them (gc removes a pack nothing needs) and still reports the failure.
func TestCreateRefLetsTheObjectsGoOnlyWhenTheRefIsKnownNotToHoldThem(t *testing.T) {
	dir, port, head := committedRepo(t)
	const ref = "refs/persona/checkpoints/session-1/1"
	writeRefFile(t, dir, ref+".lock", "")
	keep, err := CreateRef(context.Background(), port.Git, dir, ref, head, time.Minute)
	if keep || err == nil {
		t.Fatalf("CreateRef onto a locked ref = %v, %v; want the objects released and an error", keep, err)
	}
	unreadable := func(ctx context.Context, dir string, env []string, args ...string) (string, error) {
		return "", errors.New("git is not answering")
	}
	if keep, err := CreateRef(context.Background(), unreadable, dir, ref, head, time.Minute); !keep || err == nil {
		t.Fatalf("CreateRef that cannot read its ref back = %v, %v; want the objects kept and an error", keep, err)
	}
}

// The caller's context ending does not stop the ref write: the objects are published, and a git killed halfway there
// (Windows) would keep the ref's lock.
func TestCreateRefIgnoresTheCallersCancellation(t *testing.T) {
	dir, port, head := committedRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	const ref = "refs/persona/checkpoints/session-1/1"
	if keep, err := CreateRef(ctx, port.Git, dir, ref, head, time.Minute); !keep || err != nil {
		t.Fatalf("CreateRef with a canceled caller = %v, %v; want the ref written", keep, err)
	}
	if got := refValue(t, port, ref); got != head {
		t.Fatalf("%s = %q, want %s", ref, got, head)
	}
}

// DropBroken removes the checkpoint refs, of any session and loose or packed, whose object is missing, and nothing
// else: a checkpoint ref whose commit is there stays, and a broken ref outside refs/persona/checkpoints/ is not the
// node's to remove.
func TestDropBrokenRemovesOnlyCheckpointRefsToMissingObjects(t *testing.T) {
	dir, port, _ := committedRepo(t)
	kept := port.snapshot(1)
	writeRefFile(t, dir, "refs/persona/checkpoints/session-1/9", missingCommit)
	writeRefFile(t, dir, "refs/persona/base/other", missingCommit)
	f, err := os.OpenFile(filepath.Join(dir, ".git", "packed-refs"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(missingCommit + " refs/persona/checkpoints/session-2/3\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	dropped, err := DropBroken(context.Background(), port.Git, gitStdin, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(dropped, " "), "refs/persona/checkpoints/session-1/9 refs/persona/checkpoints/session-2/3"; got != want {
		t.Fatalf("dropped %q, want %q", got, want)
	}
	out := strings.TrimSpace(mustGit(t, port, "for-each-ref", "--format=%(refname) %(objectname)", "refs/persona/"))
	if want := "refs/persona/base/other " + missingCommit + "\nrefs/persona/checkpoints/session-1/1 " + kept; out != want {
		t.Fatalf("refs after DropBroken:\n%s\nwant:\n%s", out, want)
	}
	if again, err := DropBroken(context.Background(), port.Git, gitStdin, dir); err != nil || len(again) != 0 {
		t.Fatalf("second DropBroken = %q, %v; want nothing", again, err)
	}
}

// DropBrokenOnce reads a repository once per process (refs to missing commits come only from builds before #32447), and
// logs what it removed.
func TestDropBrokenOnceReadsARepositoryOnce(t *testing.T) {
	dir, port, _ := committedRepo(t)
	common := filepath.Join(dir, ".git")
	var logged []string
	logf := func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	writeRefFile(t, dir, "refs/persona/checkpoints/session-1/9", missingCommit)
	DropBrokenOnce(context.Background(), port.Git, gitStdin, dir, common, logf)
	if got := refValue(t, port, "refs/persona/checkpoints/session-1/9"); got != "" || len(logged) != 1 ||
		!strings.Contains(logged[0], "refs/persona/checkpoints/session-1/9") {
		t.Fatalf("first DropBrokenOnce: ref %q, log %q; want the ref removed and named", got, logged)
	}
	writeRefFile(t, dir, "refs/persona/checkpoints/session-1/10", missingCommit)
	DropBrokenOnce(context.Background(), port.Git, gitStdin, dir, common, logf)
	if got := refValue(t, port, "refs/persona/checkpoints/session-1/10"); got != missingCommit || len(logged) != 1 {
		t.Fatalf("second DropBrokenOnce: ref %q, log %q; want no second pass", got, logged)
	}
}
