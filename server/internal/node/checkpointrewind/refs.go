package checkpointrewind

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ref is one turn ref under refs/persona/checkpoints/<session>/<turn>.
type ref struct {
	Ref  string
	Hash string
	Turn int64
}

// gitFunc runs Git in dir; env is appended to the command's environment.
type gitFunc func(ctx context.Context, dir string, env []string, args ...string) (string, error)

var repoLocks struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

// Lock serialises one repository across capture, list, restore and prune, so each sees a settled working tree.
func Lock(repo string) func() {
	repoLocks.mu.Lock()
	if repoLocks.m == nil {
		repoLocks.m = map[string]*sync.Mutex{}
	}
	lock := repoLocks.m[repo]
	if lock == nil {
		lock = &sync.Mutex{}
		repoLocks.m[repo] = lock
	}
	repoLocks.mu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// Refs reads a session's turn refs, oldest first.
func Refs(ctx context.Context, git gitFunc, root, session string) ([]ref, error) {
	prefix := "refs/persona/checkpoints/" + SessionComponent(session) + "/"
	out, err := git(ctx, root, nil, "for-each-ref", "--format=%(refname) %(objectname)", prefix)
	if err != nil {
		return nil, err
	}
	var refs []ref
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		turn, err := strconv.ParseInt(filepath.Base(f[0]), 10, 64)
		if err != nil || turn <= 0 {
			continue
		}
		refs = append(refs, ref{Ref: f[0], Hash: f[1], Turn: turn})
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Turn == refs[j].Turn {
			return refs[i].Ref < refs[j].Ref
		}
		return refs[i].Turn < refs[j].Turn
	})
	return refs, nil
}

// Prune deletes all but the newest keep turn refs in one transaction.
func Prune(ctx context.Context, git gitFunc, gitIn func(context.Context, string, []string, io.Reader, ...string) (string, error), root, session string, keep int) error {
	refs, err := Refs(ctx, git, root, session)
	if err != nil {
		return err
	}
	if keep <= 0 {
		keep = 20
	}
	if len(refs) <= keep {
		return nil
	}
	var in strings.Builder
	for _, r := range refs[:len(refs)-keep] {
		fmt.Fprintf(&in, "delete %s %s\n", r.Ref, r.Hash)
	}
	_, err = gitIn(ctx, root, nil, strings.NewReader(in.String()), "update-ref", "--stdin")
	return err
}

// RefName is the hidden ref of one turn.
func RefName(session string, turn int64) string {
	return fmt.Sprintf("refs/persona/checkpoints/%s/%d", SessionComponent(session), turn)
}

// SessionComponent is the session's path-safe ref component.
func SessionComponent(session string) string {
	return sessionComponent(session)
}
