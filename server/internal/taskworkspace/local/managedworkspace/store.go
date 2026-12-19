package managedworkspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const TrackingRefspec = "+refs/heads/*:refs/remotes/origin/*"
const StoreDirectory = "stores"

const storeIdentityKey = "persona.repositoryIdentity"

// StorePath is the common directory for a registered repository with a validated ID.
func StorePath(control, repoID string) string {
	return filepath.Join(control, StoreDirectory, repoID+".git")
}

// HasStoreIdentity recognizes the Node's own shared store configuration.
func HasStoreIdentity(ctx context.Context, path string) bool {
	id, err := ReadGit(ctx, path, "config", "--local", "--get", storeIdentityKey)
	return err == nil && len(id) == 64 && strings.Trim(id, "0123456789abcdef") == ""
}

// OpenStore initializes or reopens a machine-owned bare store under its repository
// lock. It publishes the configured Git directory before any fetch so interrupted
// transfers leave objects in the same store for the next attempt.
func OpenStore(ctx context.Context, path, identity, upstream, advertised string, git func(context.Context, string, ...string) (string, error)) (cold bool, code string) {
	if NoLinks(path) != nil {
		return false, "git_layout_mismatch"
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, initStore(ctx, path, identity, upstream, advertised, git)
	}
	if err != nil || !st.IsDir() {
		return false, "path_conflict"
	}
	for _, part := range []string{"config", "objects", "refs", "worktrees"} {
		if NoLinks(filepath.Join(path, part)) != nil {
			return false, "git_layout_mismatch"
		}
	}
	bare, err := ReadGit(ctx, path, "rev-parse", "--is-bare-repository")
	if err != nil || bare != "true" || !SelfContained(path) {
		return false, "git_layout_mismatch"
	}
	stored, err := ReadGit(ctx, path, "config", "--local", "--get", storeIdentityKey)
	if err != nil || stored != identity {
		return false, "identity_mismatch"
	}
	if code := configureOrigin(ctx, path, upstream, git); code != "" {
		return false, code
	}
	refs, err := ReadGit(ctx, path, "for-each-ref", "--count=1", "--format=%(refname)")
	if err != nil {
		return false, "source_failed"
	}
	return refs == "", ""
}

func initStore(ctx context.Context, path, identity, upstream, advertised string, git func(context.Context, string, ...string) (string, error)) string {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "source_failed"
	}
	staging, err := os.MkdirTemp(parent, ".init-")
	if err != nil {
		return "source_failed"
	}
	defer os.RemoveAll(staging)

	objectFormat := "sha1"
	if len(advertised) == 64 {
		objectFormat = "sha256"
	}
	if _, err := git(ctx, staging, "init", "--bare", "--object-format="+objectFormat, "--template=", "."); err != nil {
		return "source_failed"
	}
	if _, err := git(ctx, staging, "config", "--local", storeIdentityKey, identity); err != nil {
		return "source_failed"
	}
	if code := configureOrigin(ctx, staging, upstream, git); code != "" {
		return code
	}
	if err := os.Rename(staging, path); err != nil {
		return "source_failed"
	}
	return ""
}

func configureOrigin(ctx context.Context, path, upstream string, git func(context.Context, string, ...string) (string, error)) string {
	for _, setting := range [][2]string{{"remote.origin.url", upstream}, {"remote.origin.fetch", TrackingRefspec}} {
		key, want := setting[0], setting[1]
		if value, err := ReadGit(ctx, path, "config", "--local", "--get-all", key); err == nil && value == want {
			continue
		}
		if _, err := git(ctx, path, "config", "--local", "--replace-all", key, want); err != nil {
			return "source_failed"
		}
	}
	return ""
}

// PinOperationBase keeps a task's baseline reachable without changing another
// operation's base. A repeated write of the same OID is already complete.
func PinOperationBase(ctx context.Context, common, operation, commit string, git func(context.Context, string, ...string) (string, error)) string {
	ref := "refs/persona/base/" + operation
	tip, err := RefTip(ctx, common, ref)
	if err != nil {
		return "source_failed"
	}
	if tip == commit {
		return ""
	}
	if tip != "" {
		return "operation_conflict"
	}
	if _, err := git(ctx, common, "update-ref", "--no-deref", ref, commit, strings.Repeat("0", len(commit))); err != nil {
		return "source_failed"
	}
	return ""
}
