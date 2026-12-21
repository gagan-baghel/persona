package probe

import (
	"context"
	"errors"
	"io/fs"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// StorageTargets resolves the same cache and log locations used by the hotspot report.
func StorageTargets(goos, home, dir string, getenv func(string) string) map[string]StorageTarget {
	targets := make(map[string]StorageTarget)
	for _, spec := range storageDirTargets(storageDeps{goos: goos, home: home, dataDir: dir, getenv: getenv}) {
		targets[spec.targetID] = spec
	}
	return targets
}

// CacheInUse reports whether a cache is in use and whether missing process data blocked the check.
type CacheInUse func([]string) (inUse, unknown bool)

// StorageUsers checks cache usage against one snapshot for the whole request.
func StorageUsers(ctx context.Context) CacheInUse {
	snapshot := readStorageProcs(ctx, listStorageProcs)
	return func(users []string) (bool, bool) { return storageToolchainInUse(users, snapshot) }
}

// Inspect returns the preview and the corresponding guarded directories or rotated
// log files. Missing, protected and failed targets never return paths.
func (spec StorageTarget) Inspect(ctx context.Context, home string, inUse CacheInUse, activeLogs func(context.Context, []string) map[string]bool) (proto.StorageCleanupItem, []string) {
	item := proto.StorageCleanupItem{
		TargetID: spec.targetID,
		Action:   spec.action,
		Status:   proto.StorageCleanupMissing,
	}
	if len(spec.paths) > 0 {
		item.Path = storageTilde(home, spec.paths[0])
	}
	var guarded []string
	for _, p := range spec.paths {
		realDir, err := guardStorageDirAnyRoot(spec.roots, p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			item.Status = proto.StorageCleanupFailed
			item.Error = SanitizeStorageError(home, err)
			return item, nil
		default:
			guarded = append(guarded, realDir)
		}
	}
	if len(guarded) == 0 {
		return item, nil
	}
	if spec.rotatedLogsOnly {
		return inspectRotatedLogs(ctx, activeLogs(ctx, guarded), guarded, item)
	}
	sizeCtx, cancel := context.WithTimeout(ctx, storageDefaultTimeout)
	var totalBytes int64
	budget := storageMaxWalkEntries
	nonEmpty := false
	for _, d := range guarded {
		if !isStorageDirEmpty(d) {
			nonEmpty = true
		}
		sz, _, _ := boundedDirSize(sizeCtx, d, storageMaxDepthLimit, &budget)
		totalBytes += sz
	}
	cancel()
	if !nonEmpty && totalBytes == 0 {
		return item, nil
	}
	item.Bytes = totalBytes
	if inUse, procsUnknown := inUse(spec.users); inUse {
		item.Status = proto.StorageCleanupInUse
		if procsUnknown {
			item.Error = "process list unavailable"
		}
		return item, nil
	}

	item.Status = proto.StorageCleanupPreview
	return item, guarded
}

func inspectRotatedLogs(ctx context.Context, activeLogs map[string]bool, guarded []string, item proto.StorageCleanupItem) (proto.StorageCleanupItem, []string) {
	sizeCtx, cancel := context.WithTimeout(ctx, storageDefaultTimeout)
	var totalBytes, reclaimableBytes int64
	var files []string
	protectedCount := 0
	budget := storageMaxWalkEntries
	for _, d := range guarded {
		sz, rec, _, cleanable, prot, _ := collectRotatedLogFiles(sizeCtx, d, storageMaxDepthLimit, &budget, activeLogs)
		totalBytes += sz
		reclaimableBytes += rec
		files = append(files, cleanable...)
		protectedCount += prot
	}
	cancel()
	if len(files) == 0 {
		if protectedCount > 0 || totalBytes > 0 {
			item.Status = proto.StorageCleanupInUse
			item.Error = "only active log files present"
		}
		return item, nil
	}
	item.Bytes = reclaimableBytes

	item.Status = proto.StorageCleanupPreview
	return item, files
}

// WorktreeRepositories returns the repositories under known worktree roots and
// the display path of the first one.
func WorktreeRepositories(home, dir string) ([]string, string) {
	repoSet := map[string]bool{}
	for _, root := range worktreeScanRoots(storageDeps{home: home, dataDir: dir}) {
		realRoot, err := guardStorageDirAnyRoot([]string{home, dir}, root)
		if err != nil {
			continue
		}
		for _, wt := range discoverWorktreeDirs(realRoot, storageMaxWorktreeScans) {
			if wt.repoRoot != "" {
				repoSet[wt.repoRoot] = true
			}
		}
	}
	if len(repoSet) == 0 {
		return nil, ""
	}
	repos := make([]string, 0, len(repoSet))
	for r := range repoSet {
		repos = append(repos, r)
	}
	slices.Sort(repos)

	return repos, storageTilde(home, repos[0])
}

// DockerBuildCacheBytes extracts the reclaimable build cache size from docker system df.
func DockerBuildCacheBytes(raw []byte) int64 {
	_, _, _, size, _ := parseDockerSystemDF(raw)
	return size
}
