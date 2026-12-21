package local

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
	"github.com/nwverse/persona/server/internal/wireids"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

const (
	storageInventoryTime = 8 * time.Second
	storageDirectoryCap  = 2048
	storageTreeCap       = 12000
)

func storageResourceID(kind repository.StorageResourceKind, keys ...string) repository.StorageResourceID {
	return repository.StorageResourceID(taskworkspace.Hash(append([]string{string(kind)}, keys...)))
}

func CheckoutStorageTarget(j *taskworkspace.Record, r *taskworkspace.Instance) repository.StorageTarget {
	return repository.StorageTarget{
		ResourceID: storageResourceID(repository.StorageManagedWorktree, j.OperationID, r.RepoID),
		Kind:       repository.StorageManagedWorktree, RepoID: repository.RepositoryID(r.RepoID),
	}
}

func emptyWorkspaceStorageTarget(j *journal) repository.StorageTarget {
	return repository.StorageTarget{
		ResourceID: storageResourceID(repository.StorageEmptyWorkspace, j.OperationID),
		Kind:       repository.StorageEmptyWorkspace,
	}
}

func receiptHasEmptyCheckoutLayout(j *journal) bool {
	return !slices.ContainsFunc(j.Repositories, func(r taskworkspace.Instance) bool { return !r.Removed }) &&
		!slices.ContainsFunc(j.Plan.Repositories, func(r workspacenaming.RepositoryPlan) bool { return r.AbsolutePath == j.Plan.RootPath })
}

// Directory identity includes the filesystem identity and a change stamp.
// The latter invalidates a preview when entries were exchanged on a
// filesystem that recycles directory inodes.
func storagePhysicalIdentity(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		return ""
	}
	id, err := FileID(path)
	if err != nil || managedworkspace.NoLinks(path) != nil {
		return ""
	}
	return taskworkspace.Hash([]any{id, info.ModTime()})
}

func storageDirEntries(path string, limit int) ([]os.DirEntry, bool) {
	if managedworkspace.NoLinks(path) != nil {
		return nil, true
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil, !errors.Is(err, os.ErrNotExist)
	}
	defer dir.Close()
	entries, err := dir.ReadDir(limit)
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err != io.EOF && (err != nil || limit > 0 && len(entries) == limit)
}

// StorageSize measures apparent bytes. Bound both individual trees and the
// time spent across all categories. Symlink targets are never counted.
func StorageSize(ctx context.Context, path string) (int64, bool) {
	var bytes int64
	left := storageTreeCap
	var walk func(string, int) bool
	walk = func(path string, depth int) bool {
		left--
		if ctx.Err() != nil || left < 0 || depth > 64 {
			return false
		}
		st, err := os.Lstat(path)
		if err != nil {
			return false
		}
		if !st.IsDir() {
			if st.Mode().IsRegular() {
				bytes += st.Size()
			}
			return true
		}
		dir, err := os.Open(path)
		if err != nil {
			return false
		}
		defer dir.Close()
		complete := true
		for ctx.Err() == nil && left > 0 {
			entries, err := dir.ReadDir(min(64, left))
			for _, entry := range entries {
				complete = walk(filepath.Join(path, entry.Name()), depth+1) && complete
			}
			if err != nil {
				return err == io.EOF && complete
			}
		}
		return false
	}
	if managedworkspace.NoLinks(path) != nil {
		return 0, true
	}
	complete := walk(path, 0)
	return bytes, !complete
}

func storageReceipt(path string) (journal, bool) {
	var j journal
	if managedworkspace.NoLinks(path) != nil {
		return j, false
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return j, false
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &j) != nil {
		return j, false
	}
	return j, true
}

func storageRepoEntries(root string, limit int) (ids []string, partial bool) {
	entries, partial := storageDirEntries(root, limit)
	for _, entry := range entries {
		id, git := strings.CutSuffix(entry.Name(), ".git")
		if git && entry.IsDir() && repository.ValidateMirrorRepoID(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, partial
}

func (n *Service) MachineGitStorage(ctx context.Context, _ struct{}) (proto.MachineGitStorageReport, error) {
	ctx, cancel := context.WithTimeout(ctx, storageInventoryTime)
	defer cancel()
	report := proto.MachineGitStorageReport{
		ManagedWorktrees: []repository.StorageResource{},
		ObjectStores:     []repository.StorageResource{}, RepoMirrors: []repository.StorageResource{},
	}
	workspaceCtx, done := context.WithTimeout(ctx, 5*time.Second)
	n.inventoryWorkspaces(workspaceCtx, &report)
	report.Partial = report.Partial || workspaceCtx.Err() != nil
	done()
	n.inventoryMirrors(ctx, &report)
	report.Partial = report.Partial || ctx.Err() != nil
	return report, nil
}

func (n *Service) inventoryWorkspaces(ctx context.Context, report *proto.MachineGitStorageReport) {
	control, err := n.ControlDir("task-workspaces")
	if err != nil {
		report.Partial = true
		return
	}
	entries, partial := storageDirEntries(control, storageDirectoryCap)
	report.Partial = report.Partial || partial
	knownPaths := map[string]bool{}
	stores := map[string]repository.StorageResourceID{}
	addStore := func(item repository.StorageResource) repository.StorageResourceID {
		fileID, err := FileID(item.Path)
		if err != nil || managedworkspace.NoLinks(item.Path) != nil {
			return ""
		}
		if id := stores[fileID]; id != "" {
			return id
		}
		if len(report.ObjectStores) >= proto.StorageInventoryLimit || ctx.Err() != nil {
			report.Partial = true
			return ""
		}
		stores[fileID] = item.ResourceID
		report.ObjectStores = append(report.ObjectStores, item)
		return item.ResourceID
	}
	receiptCount := 0
	for _, entry := range entries {
		if !entry.IsDir() || !repository.StorageResourceID(entry.Name()).Valid() {
			continue
		}
		if receiptCount == proto.StorageInventoryLimit || ctx.Err() != nil {
			report.Partial = true
			break
		}
		receiptCount++
		path := filepath.Join(control, entry.Name(), "receipt.json")
		journal, ok := storageReceipt(path)
		if !ok || taskworkspace.Hash(journal.WorkspaceID) != entry.Name() {
			report.Partial = true
			continue
		}
		e := Executor{n: n, path: path, journal: journal}
		for i := range journal.Repositories {
			r := &journal.Repositories[i]
			knownPaths[realPath(r.Path)] = true
			var storeID repository.StorageResourceID
			if e.ownsPrivateStorage(r) {
				id := addStore(e.privateStorageItem(r))
				if r.CommonDir == e.privateCommonDir(r.RepoID) {
					storeID = id
				}
			}
			if common := r.CommonDir; common != "" && r.WorkspaceOrigin() == repository.WorkspaceOriginSharedStore &&
				common == e.sharedCommonDir(r.RepoID) {
				storeID = addStore(sharedStorageItem(common, r.RepoID))
			}
			if r.Removed {
				continue
			}
			if len(report.ManagedWorktrees) >= proto.StorageInventoryLimit || ctx.Err() != nil {
				report.Partial = true
				break
			}
			item := repository.StorageResource{
				StorageTarget: CheckoutStorageTarget(&journal.Record, r),
				OperationID:   repository.WorkspaceOperationID(journal.OperationID), TaskID: wireids.TodoID(journal.Plan.Source.TodoID),
				WorkspacePath: journal.Plan.RootPath, Path: r.Path, ObjectStoreID: storeID,
			}
			if !e.owned(r.Path) || !e.owned(journal.Plan.RootPath) {
				item.SkipReason = e.ownershipProblem(r.Path)
				if item.SkipReason == "" {
					item.SkipReason = "identity_mismatch"
				}
			} else {
				item.PhysicalIdentity = storagePhysicalIdentity(r.Path)
				if head, err := managedworkspace.ReadGit(ctx, r.Path, "rev-parse", "--verify", "HEAD^{commit}"); err == nil && repository.FullOID(head) {
					item.ExpectedHead = repository.CommitOID(head)
				}
				item.EstimatedBytes, item.SizePartial = StorageSize(ctx, r.Path)
			}
			report.CheckoutBytes += item.EstimatedBytes
			report.Partial = report.Partial || item.SizePartial
			report.ManagedWorktrees = append(report.ManagedWorktrees, item)
		}
		if journal.State != "removed" && e.owned(journal.Plan.RootPath) && receiptHasEmptyCheckoutLayout(&journal) {
			if len(report.ManagedWorktrees) >= proto.StorageInventoryLimit || ctx.Err() != nil {
				report.Partial = true
				continue
			}
			item := repository.StorageResource{
				StorageTarget: emptyWorkspaceStorageTarget(&journal),
				OperationID:   repository.WorkspaceOperationID(journal.OperationID), TaskID: wireids.TodoID(journal.Plan.Source.TodoID),
				Path: journal.Plan.RootPath, WorkspacePath: journal.Plan.RootPath,
			}
			item.PhysicalIdentity = storagePhysicalIdentity(item.Path)
			item.EstimatedBytes, item.SizePartial = StorageSize(ctx, item.Path)
			report.CheckoutBytes += item.EstimatedBytes
			report.Partial = report.Partial || item.SizePartial
			report.ManagedWorktrees = append(report.ManagedWorktrees, item)
		}
	}
	ids, partial := storageRepoEntries(filepath.Join(control, managedworkspace.StoreDirectory), storageDirectoryCap)
	report.Partial = report.Partial || partial
	for _, id := range ids {
		addStore(sharedStorageItem(managedworkspace.StorePath(control, id), id))
	}
	for i := range report.ObjectStores {
		item := &report.ObjectStores[i]
		item.EstimatedBytes, item.SizePartial = StorageSize(ctx, item.Path)
		report.ObjectStoreBytes += item.EstimatedBytes
		report.Partial = report.Partial || item.SizePartial
		paths := n.inspectStorageStore(ctx, item)
		for _, path := range paths {
			if len(report.ManagedWorktrees) >= proto.StorageInventoryLimit || ctx.Err() != nil {
				report.Partial = true
				break
			}
			physicalPath := realPath(path)
			if knownPaths[physicalPath] {
				continue
			}
			knownPaths[physicalPath] = true
			report.ManagedWorktrees = append(report.ManagedWorktrees, repository.StorageResource{
				StorageTarget: repository.StorageTarget{
					ResourceID: storageResourceID(repository.StorageUnknownWorktree, physicalPath),
					Kind:       repository.StorageUnknownWorktree, RepoID: item.RepoID,
				},
				Path: path, ObjectStoreID: item.ResourceID, SkipReason: "unknown_ownership",
			})
		}
	}
}

func sharedStorageItem(common, repo string) repository.StorageResource {
	return repository.StorageResource{
		StorageTarget: repository.StorageTarget{
			Kind: repository.StorageSharedStore, RepoID: repository.RepositoryID(repo),
			ResourceID: storageResourceID(repository.StorageSharedStore, repo),
		},
		Path: common,
	}
}

func (e *Executor) privateStorageItem(r *taskworkspace.Instance) repository.StorageResource {
	j := &e.journal
	return repository.StorageResource{
		StorageTarget: repository.StorageTarget{
			Kind: repository.StoragePrivateStore, RepoID: repository.RepositoryID(r.RepoID),
			ResourceID: storageResourceID(repository.StoragePrivateStore, j.OperationID, r.RepoID),
		},
		Path: e.privateCommonDir(r.RepoID), OperationID: repository.WorkspaceOperationID(j.OperationID),
		TaskID: wireids.TodoID(j.Plan.Source.TodoID), WorkspacePath: j.Plan.RootPath,
	}
}

func (e *Executor) ownsPrivateStorage(r *taskworkspace.Instance) bool {
	common := e.privateCommonDir(r.RepoID)
	cleanup := e.journal.Cleanup
	return (r.WorkspaceOrigin() == repository.WorkspaceOriginLegacyPrivate && r.CommonDir == common ||
		cleanup != nil && slices.Contains(cleanup.RetainedPaths, common)) && e.owned(common)
}

// linkedStoragePaths reads the actual Git registrations, independent of tasks
// that share a repository ID with this store or cache.
func linkedStoragePaths(ctx context.Context, path string) ([]string, *int, error) {
	fields, err := managedworkspace.WorktreeList(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	var paths []string
	var active int
	for _, field := range fields {
		if checkout, ok := strings.CutPrefix(field, "worktree "); ok && !managedworkspace.SamePath(checkout, path) {
			paths = append(paths, checkout)
			if st, err := os.Stat(checkout); err == nil && st.IsDir() {
				active++
			}
		}
	}
	return paths, &active, nil
}
