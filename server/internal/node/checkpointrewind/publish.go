package checkpointrewind

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// gitInFunc runs Git in dir with in as its standard input; env is appended to the command's environment.
type gitInFunc func(ctx context.Context, dir string, env []string, in io.Reader, args ...string) (string, error)

// settleTimeout bounds reading a ref back after a failed write, and removing broken refs: single git processes that
// must not be cut short by the deadline that stopped the write.
const settleTimeout = 10 * time.Second

// CreateRef points the new ref at commit, whose objects the caller has just published, and says whether those objects
// must stay. A failed update-ref may still have written the ref: git stopped after its transaction committed, or one
// that exited just as it was canceled, reports an error too. Removing the objects then left a ref to a missing commit,
// and every git fetch and gc in the repository failed on it (#32447). So after a failure the ref is read back: keep is
// false only when the ref is known not to hold commit, and err is nil when it does.
//
// The write has its own deadline (timeout), not the caller's: with the objects published, stopping it halfway saves
// nothing, and a git killed there (Windows) keeps the ref's lock.
func CreateRef(ctx context.Context, git gitFunc, root, ref, commit string, timeout time.Duration) (keep bool, err error) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if _, err = git(wctx, root, nil, "update-ref", ref, commit, strings.Repeat("0", len(commit))); err == nil {
		return true, nil
	}
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer rcancel()
	// for-each-ref prints nothing for an absent ref where rev-parse fails, so a failed read is never taken for absence.
	out, readErr := git(rctx, root, nil, "for-each-ref", "--format=%(objectname)", ref)
	if readErr != nil {
		return true, err
	}
	if strings.TrimSpace(out) == commit {
		return true, nil
	}
	return false, err
}

// DropBroken deletes every checkpoint ref in the repository, of any session, whose object is missing, in one
// transaction, and returns their names. Such a ref restores nothing, and git fetch and gc fail on it ("bad object").
// Only refs under refs/persona/checkpoints/ are read; each is deleted only if it still holds the hash that was checked.
func DropBroken(ctx context.Context, git gitFunc, gitIn gitInFunc, root string) ([]string, error) {
	// GIT_REF_PARANOIA=1 lists broken refs on every Git version (the default since Git 2.36).
	out, err := git(ctx, root, []string{"GIT_REF_PARANOIA=1"}, "for-each-ref", "--format=%(objectname) %(refname)", "refs/persona/checkpoints/")
	if err != nil {
		return nil, err
	}
	var refs [][2]string
	var hashes strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || strings.Trim(f[0], "0") == "" {
			continue
		}
		refs = append(refs, [2]string{f[0], f[1]})
		hashes.WriteString(f[0] + "\n")
	}
	if len(refs) == 0 {
		return nil, nil
	}
	checked, err := gitIn(ctx, root, nil, strings.NewReader(hashes.String()), "cat-file", "--batch-check")
	if err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	for _, line := range strings.Split(checked, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == "missing" {
			missing[f[0]] = true
		}
	}
	var in strings.Builder
	var dropped []string
	for _, r := range refs {
		if missing[r[0]] {
			fmt.Fprintf(&in, "delete %s %s\n", r[1], r[0])
			dropped = append(dropped, r[1])
		}
	}
	if len(dropped) == 0 {
		return nil, nil
	}
	if _, err := gitIn(ctx, root, nil, strings.NewReader(in.String()), "update-ref", "--stdin"); err != nil {
		return nil, err
	}
	return dropped, nil
}

var repaired struct {
	mu   sync.Mutex
	done map[string]bool
}

// DropBrokenOnce is DropBroken, with its own deadline, until it first succeeds for a repository (its common dir) in
// this process, and logs what it removed or why it could not. Only builds before #32447 left such refs, so one pass per
// node start is enough. The caller holds the repository's Lock.
func DropBrokenOnce(ctx context.Context, git gitFunc, gitIn gitInFunc, root, commonDir string, logf func(string, ...any)) {
	repaired.mu.Lock()
	done := repaired.done[commonDir]
	repaired.mu.Unlock()
	if done {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	dropped, err := DropBroken(ctx, git, gitIn, root)
	if err != nil {
		logf("checkpoint: removing refs to missing commits: %v", err)
		return
	}
	if len(dropped) > 0 {
		logf("checkpoint: removed refs to missing commits: %s", strings.Join(dropped, ", "))
	}
	repaired.mu.Lock()
	if repaired.done == nil {
		repaired.done = map[string]bool{}
	}
	repaired.done[commonDir] = true
	repaired.mu.Unlock()
}
