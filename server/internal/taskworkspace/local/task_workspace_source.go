package local

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

func (e *Executor) sourceFetchTimeout(transport string, createdCommonDir bool) time.Duration {
	if createdCommonDir && remoteFetchKey(transport) != "" {
		return cmp.Or(e.coldFetchTimeout, taskworkspace.ColdFetchTimeout)
	}
	return taskworkspace.GitTimeout
}

// sourceGit takes any network slot before starting the Git command timeout.
func (e *Executor) sourceGit(ctx context.Context, transport string, timeout time.Duration, dir string, args ...string) (string, error) {
	return e.n.state.remoteFetches.run(ctx, transport, func(ctx context.Context) (string, error) {
		return e.gitWithTimeout(ctx, timeout, dir, args...)
	})
}

func (e *Executor) initPrivateSource(ctx context.Context, r *taskworkspace.Instance, transport, advertised string) (created bool, code string) {
	if !e.owned(r.CommonDir) {
		if err := e.claimDir(r.CommonDir); err != nil {
			return false, "path_conflict"
		}
		created = true
	}
	for _, name := range []string{"config", "objects", "refs"} {
		if managedworkspace.NoLinks(filepath.Join(r.CommonDir, name)) != nil {
			return created, "git_layout_mismatch"
		}
	}
	objectFormat := "sha1"
	if len(advertised) == 64 {
		objectFormat = "sha256"
	}
	if _, err := e.git(ctx, r.CommonDir, "init", "--bare", "--object-format="+objectFormat, "."); err != nil {
		return created, "source_failed"
	}
	// Use the upstream URL even when the initial objects come from a mirror.
	if _, err := e.git(ctx, r.CommonDir, "config", "remote.origin.url", transport); err != nil {
		return created, "source_failed"
	}
	return created, ""
}

// The caller holds the workspace locks and created this directory on this
// attempt. The receipt and any registered worktrees keep their own lifetimes.
func (e *Executor) removeIncompleteCommonDir(r *taskworkspace.Instance) {
	if e.journal.InFlight || r.State != "pending" || r.ResolvedCommit != "" || r.Input.Local != nil || r.CommonDir != e.privateCommonDir(r.RepoID) {
		return
	}
	info, err := os.Lstat(r.CommonDir)
	if err != nil || !e.owned(r.CommonDir) {
		return
	}
	parent, err := os.OpenRoot(filepath.Dir(r.CommonDir))
	if err != nil {
		return
	}
	defer parent.Close()
	name := filepath.Base(r.CommonDir)
	current, err := parent.Lstat(name)
	if err != nil || !os.SameFile(info, current) {
		return
	}
	if _, err := parent.Lstat(filepath.Join(name, "worktrees")); !errors.Is(err, os.ErrNotExist) {
		return
	}
	if err := parent.RemoveAll(name); err == nil {
		delete(e.journal.Identities, r.CommonDir)
	}
}

func (e *Executor) sharedCommonDir(repoID string) string {
	if !repository.ValidateMirrorRepoID(repoID) {
		return ""
	}
	control, err := e.n.ControlDir("task-workspaces")
	if err != nil {
		return ""
	}
	return managedworkspace.StorePath(control, repoID)
}

func (e *Executor) withRepositoryLock(ctx context.Context, repoID string, action func() string) string {
	lock, err := e.n.lockRepository(ctx, repoID)
	if err != nil {
		var problem *taskworkspace.Problem
		if errors.As(err, &problem) {
			return problem.Code
		}
		if ctx.Err() != nil {
			return "operation_busy"
		}
		return "resource_conflict"
	}
	e.locks = append(e.locks, lock)
	defer func() {
		e.locks = e.locks[:len(e.locks)-1]
		lock.Close()
	}()
	return action()
}

func (e *Executor) withStoreLock(ctx context.Context, r *taskworkspace.Instance, action func() string) string {
	if r.WorkspaceOrigin() == repository.WorkspaceOriginSharedStore {
		return e.withRepositoryLock(ctx, r.RepoID, action)
	}
	return action()
}

const mirrorRefreshRequired = "mirror_refresh_required"

func (e *Executor) prepareRepository(ctx context.Context, r *taskworkspace.Instance) (stage, code string) {
	stage = "source"
	if r.Input.Local != nil {
		if code := e.localSource(ctx, r); code != "" {
			return stage, code
		}
		return "worktree", e.materialize(ctx, r)
	}

	// Join the refresh flight before taking the file lock. The source ref
	// is resolved only after taking the lock and rechecking the mirror.
	snapshot := r.Input.SourceSnapshot
	req := repository.MirrorEnsureRequest{
		RepoID: repository.RepositoryID(r.RepoID), Identity: snapshot.Identity,
		CloneURL: snapshot.CloneURL, TTLSeconds: e.mirrorTTLSeconds,
	}
	cacheOnly := slices.Contains(e.mirrorCacheOnlyRepos, r.RepoID)
	useMirror := !cacheOnly && r.ResolvedCommit == "" && slices.Contains(e.mirrorRepos, r.RepoID) && repository.ValidateMirrorRepoID(r.RepoID)
	var observation repository.MirrorInfo
	if useMirror {
		defer func() {
			e.mirrorSyncResults = append(e.mirrorSyncResults, observation)
		}()
	}
	for {
		var mirror repository.MirrorInfo
		if useMirror {
			info, err := e.n.ensureRepoMirror(ctx, req)
			observation = info
			observation.RepoID = req.RepoID
			observation.Path, observation.CloneURL = "", ""
			if err != nil {
				observation.Error = err.Error()
			}
			var problem *taskworkspace.Problem
			if errors.As(err, &problem) {
				return stage, problem.Code
			}
			mirror = info
		}
		prepare := func() string {
			if code := e.remoteSource(ctx, r, mirror, !req.Force && !mirror.Fetched, cacheOnly); code != "" {
				return code
			}
			stage = "worktree"
			return e.materialize(ctx, r)
		}
		if r.WorkspaceOrigin() == repository.WorkspaceOriginSharedStore || mirror.Exists || cacheOnly {
			code = e.withRepositoryLock(ctx, r.RepoID, prepare)
		} else {
			code = prepare()
		}
		if code != mirrorRefreshRequired {
			return stage, code
		}
		req.Force = true
	}
}

func (e *Executor) remoteSource(ctx context.Context, r *taskworkspace.Instance, mirror repository.MirrorInfo, mayRefresh, cacheOnly bool) string {
	if r.ResolvedCommit != "" {
		if !e.sameGitDir(r) {
			return "identity_mismatch"
		}
		if _, err := managedworkspace.ReadGit(ctx, r.CommonDir, "cat-file", "-e", r.ResolvedCommit+"^{commit}"); err != nil {
			return "source_missing"
		}
		if r.State == "pending" {
			return e.pinBase(ctx, r)
		}
		return ""
	}
	ref, err := repository.NormalizeRef(r.Input.RequestedRef)
	if err != nil {
		return "ref_invalid"
	}
	if mirror.Exists || cacheOnly {
		path, resolved, commit := e.mirrorSource(ctx, r, ref)
		if commit != "" {
			retryDirect, code := e.seed(ctx, r, ref, resolved, commit, path, repository.WorkspaceSeedMirror)
			if !retryDirect || e.journal.InFlight || ctx.Err() != nil {
				return code
			}
		} else if mayRefresh && !cacheOnly && path != "" {
			return mirrorRefreshRequired
		}
	}
	if cacheOnly {
		return taskworkspace.MirrorSyncRequired
	}
	transport := r.Input.SourceSnapshot.CloneURL
	resolved, advertised, code := managedworkspace.ResolveUpstream(ref, func(option, ref string) (string, error) {
		args := []string{"ls-remote", option, "--", transport}
		if ref != "" {
			args = append(args, ref)
		}
		return e.sourceGit(ctx, transport, taskworkspace.GitTimeout, e.journal.Plan.RootPath, args...)
	})
	if code != "" {
		return code
	}
	_, code = e.seed(ctx, r, ref, resolved, advertised, transport, repository.WorkspaceSeedUpstream)
	return code
}

// mirrorSource checks the cache after taking the lock. A missing mirror or one
// refreshed for a different upstream is treated as unavailable.
func (e *Executor) mirrorSource(ctx context.Context, r *taskworkspace.Instance, ref repository.RequestedRef) (path, resolved, commit string) {
	_, path, metaPath, _, err := e.n.repoMirrorPaths(r.RepoID)
	if err != nil {
		return "", "", ""
	}
	meta, ok := readRepoMirrorMeta(metaPath)
	snapshot := r.Input.SourceSnapshot
	if !ok || meta.Identity != snapshot.Identity || meta.CloneURL != snapshot.CloneURL || !isValidBareRepo(ctx, path) {
		return "", "", ""
	}
	resolved, commit = managedworkspace.ResolveMirrorRef(ctx, path, meta.DefaultRef, ref)
	return path, resolved, commit
}

// seed is used by both transports. Store and receipt failures are final;
// an unavailable mirror object can be retried against the frozen upstream.
func (e *Executor) seed(ctx context.Context, r *taskworkspace.Instance, ref repository.RequestedRef, resolved, advertised, transport string, kind repository.WorkspaceSeedKind) (retryDirect bool, code string) {
	upstream := r.Input.SourceSnapshot.CloneURL
	var cold bool
	switch r.WorkspaceOrigin() {
	case repository.WorkspaceOriginSharedStore:
		if r.CommonDir != e.sharedCommonDir(r.RepoID) || e.journal.SharedGitIdentities[r.RepoID] != "" && !e.sameGitDir(r) {
			return false, "identity_mismatch"
		}
		cold, code = managedworkspace.OpenStore(ctx, r.CommonDir, taskworkspace.Hash(r.Input.SourceSnapshot.Identity), upstream, advertised, e.git)
		if code != "" {
			return false, code
		}
		id, err := FileID(r.CommonDir)
		if err != nil {
			return false, "identity_mismatch"
		}
		if e.journal.SharedGitIdentities == nil {
			e.journal.SharedGitIdentities = make(map[string]string)
		}
		e.journal.SharedGitIdentities[r.RepoID] = id
	case repository.WorkspaceOriginLegacyPrivate:
		if r.CommonDir != e.privateCommonDir(r.RepoID) {
			return false, "identity_mismatch"
		}
		cold, code = e.initPrivateSource(ctx, r, upstream, advertised)
		if cold {
			defer e.removeIncompleteCommonDir(r)
		}
		if code != "" {
			return false, code
		}
	default:
		return false, "identity_mismatch"
	}

	timeout := e.sourceFetchTimeout(transport, cold)
	_, err := e.sourceGit(ctx, transport, timeout, r.CommonDir, "fetch", "--no-recurse-submodules",
		"--tags", "--", transport, resolved, managedworkspace.TrackingRefspec)
	if err != nil {
		if !cold {
			e.reapPrivateGitTemps(r)
		}
		if ref.Kind == "commit" && kind == repository.WorkspaceSeedUpstream {
			return true, managedworkspace.FetchErrorCode(err, "ref_not_found")
		}
		return true, managedworkspace.FetchErrorCode(err, "source_fetch_failed")
	}
	commit, err := managedworkspace.ReadGit(ctx, r.CommonDir, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return true, "ref_not_found"
	}
	normalized, err := repository.NormalizeRef(repository.RequestedRef{Kind: "commit", Value: commit})
	if err != nil || kind == repository.WorkspaceSeedMirror && normalized.Value != advertised {
		return true, "source_failed"
	}
	r.ResolvedRef, r.ResolvedCommit = resolved, normalized.Value
	r.SeedSource, r.SeedKind = transport, kind
	return false, e.pinBase(ctx, r)
}

func (e *Executor) pinBase(ctx context.Context, r *taskworkspace.Instance) string {
	// Git saves the frozen OID in the receipt before updating the ref. A retry
	// after an interrupted write can finish the pin without asking upstream again.
	if r.WorkspaceOrigin() == repository.WorkspaceOriginSharedStore {
		if code := managedworkspace.PinOperationBase(ctx, r.CommonDir, e.journal.OperationID, r.ResolvedCommit, e.git); code != "" {
			return code
		}
	} else if _, err := e.git(ctx, r.CommonDir, "update-ref", "--no-deref", "refs/persona/base", r.ResolvedCommit); err != nil {
		return "source_failed"
	}
	r.State = "source_ready"
	if err := e.save(); err != nil {
		return "persistence_failed"
	}
	return ""
}
