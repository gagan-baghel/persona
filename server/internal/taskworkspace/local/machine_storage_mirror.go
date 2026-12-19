package local

import (
	"context"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/proto"
	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

func (n *Service) inventoryMirrors(ctx context.Context, report *proto.MachineGitStorageReport) {
	root, err := n.repoMirrorRoot()
	if err != nil {
		report.Partial = true
		return
	}
	ids, partial := storageRepoEntries(root, storageDirectoryCap)
	report.Partial = report.Partial || partial
	for _, id := range ids {
		if len(report.RepoMirrors) >= proto.StorageInventoryLimit || ctx.Err() != nil {
			report.Partial = true
			break
		}
		item := n.inspectStorageMirror(ctx, id)
		if item.Path != "" {
			item.EstimatedBytes, item.SizePartial = StorageSize(ctx, item.Path)
		}
		report.Partial = report.Partial || item.SizePartial
		report.MirrorBytes += item.EstimatedBytes
		report.RepoMirrors = append(report.RepoMirrors, item)
	}
}

func (n *Service) inspectStorageMirror(ctx context.Context, repoID string) repository.StorageResource {
	item := repository.StorageResource{
		StorageTarget: repository.StorageTarget{
			ResourceID: storageResourceID(repository.StorageRepoMirror, repoID),
			Kind:       repository.StorageRepoMirror, RepoID: repository.RepositoryID(repoID),
		},
		SkipReason: "inspection_failed",
	}
	info, meta, err := n.repoMirrorInfo(ctx, repoID)
	if err != nil {
		return item
	}
	item.MirrorPresence = repository.StoragePresenceOf(info.Exists)
	if !info.Exists {
		item.SkipReason = "missing"
		return item
	}
	path := info.Path
	item.Path, item.MirrorDefaultRef, item.MirrorLastSyncedAt = path, info.DefaultRef, info.LastSyncedAt
	for _, part := range []string{"objects", "refs", "config", "worktrees", "packed-refs"} {
		if managedworkspace.NoLinks(filepath.Join(path, part)) != nil {
			return item
		}
	}
	if meta.RepoID != repoID || meta.SchemaVersion != 1 || !managedworkspace.SelfContained(path) {
		item.SkipReason = "unknown_ownership"
		return item
	}
	origin, err := managedworkspace.ReadGit(ctx, path, "config", "--local", "--get-all", "remote.origin.url")
	if err != nil || origin == "" || origin != meta.CloneURL {
		item.SkipReason = "identity_mismatch"
		return item
	}
	paths, active, err := linkedStoragePaths(ctx, path)
	if err != nil {
		return item
	}
	item.ActiveWorktrees = active
	if len(paths) != 0 {
		item.SkipReason = "registered_worktrees"
		return item
	}
	if !n.SafeWorkspaceReclaim() {
		item.SkipReason = "unsupported"
		return item
	}
	if n.agentRunsIn(path) || n.host.WorkspaceTerminalIn(path) {
		item.SkipReason = "worktree_in_use"
		return item
	}
	if busy, err := n.host.ProcessBusy(ctx, path); err != nil {
		item.SkipReason = "worktree_process_unobservable"
		return item
	} else if busy {
		item.SkipReason = "busy_process"
		return item
	}
	refs, err := managedworkspace.ReadGit(ctx, path, "for-each-ref", "--format=%(refname) %(objectname) %(symref)")
	if err != nil {
		return item
	}
	ref, head := inspectRepoMirrorHead(ctx, path)
	item.PhysicalIdentity = storagePhysicalIdentity(path)
	if item.PhysicalIdentity != "" && (repository.FullOID(head) || head == "" && refs == "" && meta.HeadCommit == "") {
		item.ExpectedHead = repository.CommitOID(head)
		item.ExpectedVersion = taskworkspace.Hash([]any{meta, refs, ref})
		item.SkipReason = ""
	}
	return item
}
