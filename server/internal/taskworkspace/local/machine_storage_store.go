package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

func (n *Service) inspectStorageStore(ctx context.Context, item *repository.StorageResource) []string {
	path := item.Path
	item.SkipReason = "inspection_failed"
	if !isValidBareRepo(ctx, path) || !managedworkspace.SelfContained(path) {
		return nil
	}
	paths, active, err := linkedStoragePaths(ctx, path)
	if err != nil {
		return nil
	}
	item.ActiveWorktrees = active
	refs, err := managedworkspace.ReadGit(ctx, path, "for-each-ref", "--count=1", "--format=%(refname)")
	if err != nil {
		return paths
	}
	item.RetainedRefs = repository.StoragePresenceOf(refs != "")
	if refs != "" {
		item.RetainedObjects = repository.StoragePresent
	}
	switch {
	case len(paths) != 0:
		item.SkipReason = "registered_worktrees"
	case refs != "":
		item.SkipReason = "retained_refs"
	default:
		objects, err := managedworkspace.ReadGit(ctx, path, "count-objects", "-v")
		if err != nil {
			return paths
		}
		empty := strings.HasPrefix(objects, "count: 0\n") && strings.Contains(objects, "\nin-pack: 0\n") &&
			strings.Contains(objects, "\npacks: 0\n") && strings.Contains(objects, "\ngarbage: 0\n")
		item.RetainedObjects = repository.StoragePresenceOf(!empty)
		if !empty {
			item.SkipReason = "retained_objects"
			return paths
		}
		if !n.SafeWorkspaceReclaim() {
			item.SkipReason = "unsupported"
			return paths
		}
		if item.Kind == repository.StorageSharedStore && !managedworkspace.HasStoreIdentity(ctx, path) {
			item.SkipReason = "unknown_ownership"
			return paths
		}
		signature, ok := emptyStorageLayout(path)
		if !ok {
			item.SkipReason = "retained_files"
			return paths
		}
		item.PhysicalIdentity = storagePhysicalIdentity(path)
		if item.PhysicalIdentity != "" {
			item.ExpectedVersion = signature
			item.SkipReason = ""
		}
	}
	return paths
}

// An empty store may contain Git's administrative skeleton. Reflogs,
// object files, lockfiles and anything outside that skeleton stay on disk.
func emptyStorageLayout(path string) (string, bool) {
	var state []string
	var visit func(string) bool
	visit = func(rel string) bool {
		entries, partial := storageDirEntries(filepath.Join(path, rel), 32)
		if partial {
			return false
		}
		for _, entry := range entries {
			child := filepath.ToSlash(filepath.Join(rel, entry.Name()))
			if entry.IsDir() {
				switch child {
				case "branches", "hooks", "info", "objects", "objects/info", "objects/pack",
					"refs", "refs/heads", "refs/tags", "refs/remotes", "refs/remotes/origin", "refs/persona",
					"refs/persona/base", "worktrees":
					if visit(child) {
						state = append(state, child)
						continue
					}
				default:
					if rel == "objects" && len(entry.Name()) == 2 && strings.Trim(entry.Name(), "0123456789abcdef") == "" &&
						visit(child) {
						state = append(state, child)
						continue
					}
				}
				return false
			}
			switch child {
			case "HEAD", "config", "description", "info/exclude", "FETCH_HEAD", "packed-refs":
			default:
				if rel != "hooks" || !strings.HasSuffix(entry.Name(), ".sample") {
					return false
				}
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
				return false
			}
			data, err := os.ReadFile(filepath.Join(path, child))
			if err != nil {
				return false
			}
			state = append(state, child, taskworkspace.Hash(data))
		}
		return true
	}
	ok := visit("")
	return taskworkspace.Hash(state), ok
}

func (n *Service) ReclaimSharedStorage(ctx context.Context, target repository.StorageTarget) (repository.StorageRemoval, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	result := repository.StorageRemoval{ResourceID: target.ResourceID, Kind: target.Kind}
	repo := string(target.RepoID)
	if !repository.ValidateMirrorRepoID(repo) || target.Kind != repository.StorageSharedStore ||
		target.ResourceID != storageResourceID(repository.StorageSharedStore, repo) {
		result.SkipReason = "invalid_input"
		return result, nil
	}
	control, err := n.ControlDir("task-workspaces")
	if err != nil {
		return result, err
	}
	lock, err := n.lockRepository(ctx, repo)
	if err != nil {
		return result, err
	}
	defer lock.Close()
	item := sharedStorageItem(managedworkspace.StorePath(control, repo), repo)
	n.removeEmptyStorage(ctx, target, &item, &result)
	return result, nil
}

// The owner holds the workspace or repository lock. Re-attest the empty
// skeleton and use a parent handle to keep the removal inside the control root.
func (n *Service) removeEmptyStorage(ctx context.Context, target repository.StorageTarget, item *repository.StorageResource, result *repository.StorageRemoval) {
	n.inspectStorageStore(ctx, item)
	if item.SkipReason != "" {
		result.SkipReason = item.SkipReason
		return
	}
	if target != item.StorageTarget || ctx.Err() != nil {
		result.SkipReason = "resource_changed"
		return
	}
	path := item.Path
	if n.host.WorkspaceTerminalIn(path) || n.agentRunsIn(path) {
		result.SkipReason = "worktree_in_use"
		return
	}
	if busy, err := n.host.ProcessBusy(ctx, path); err != nil {
		result.SkipReason = "worktree_process_unobservable"
		return
	} else if busy {
		result.SkipReason = "busy_process"
		return
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		result.SkipReason = "inspection_failed"
		return
	}
	defer parent.Close()
	if sig, ok := emptyStorageLayout(path); !ok || sig != target.ExpectedVersion ||
		storagePhysicalIdentity(path) != target.PhysicalIdentity {
		result.SkipReason = "resource_changed"
		return
	}
	before, measured := workspaceFreeBytes(filepath.Dir(path))
	if err := parent.RemoveAll(filepath.Base(path)); err != nil {
		result.SkipReason = "cleanup_failed"
		return
	}
	result.Removed = true
	result.FreedBytes = storageFreedBytes(filepath.Dir(path), before, measured)
}

func storageFreedBytes(parent string, before int64, measured bool) *int64 {
	if after, ok := workspaceFreeBytes(parent); ok && measured {
		return new(max(0, after-before))
	}
	return nil
}

func StoragePathMissing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}
