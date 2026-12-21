package local

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	nodeModulesDirName      = "node_modules"
	nodeCachePrefix         = "node-"
	nodeModulesCacheTimeout = 90 * time.Second
)

var nodeLockfileNames = []string{
	"package-lock.json",
	"pnpm-lock.yaml",
	"yarn.lock",
	"bun.lock",
	"bun.lockb",
}

var mutableNodeModulesDirs = map[string]bool{
	".vite":         true,
	".vite-temp":    true,
	".cache":        true,
	".tmp":          true,
	".turbo":        true,
	".parcel-cache": true,
	".next":         true,
	".eslintcache":  true,
}

func (n *Service) seedWorktreeNodeCaches(ctx context.Context, src, dest string) {
	if n == nil || !n.state.buildCache.Load() || dest == "" {
		return
	}
	pkgRels := discoverNodePackageDirs(dest)
	if len(pkgRels) == 0 {
		return
	}

	cctx, cancel := context.WithTimeout(ctx, nodeModulesCacheTimeout)
	defer cancel()

	commonDir, _, err := ResolveWorktreeGitInfo(cctx, dest)
	if err != nil {
		n.logf("worktree %s: skip node_modules cache seed: %v", dest, err)
		return
	}
	cacheRoot := filepath.Join(commonDir, TargetCacheDirName)
	cleanStaleTargetStages(cacheRoot)

	for _, rel := range pkgRels {
		if err := cctx.Err(); err != nil {
			return
		}
		destPkg := pkgSubdirPath(dest, rel)
		destNM := filepath.Join(destPkg, nodeModulesDirName)
		cleanStaleStagesWithPrefix(destPkg, ".node-stage-")
		if _, err := os.Lstat(destNM); err == nil || !errors.Is(err, os.ErrNotExist) {
			continue // preserve explicit .worktreeclone or existing node_modules
		}
		key := nodeModulesCacheKey(dest, rel)
		srcNM := filepath.Join(pkgSubdirPath(src, rel), nodeModulesDirName)
		cacheDir := filepath.Join(cacheRoot, key)
		hasWarmCache := isDir(filepath.Join(cacheDir, nodeModulesDirName))
		hasLiveSrc := src != "" && isDir(srcNM)
		if !hasWarmCache && !hasLiveSrc {
			continue
		}
		if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
			n.logf("worktree %s: mkdir node_modules cache root: %v", destPkg, err)
			continue
		}
		markBackupExcluded(cacheRoot)

		var seeded bool
		if lerr := withTargetCacheLock(targetCacheLockPath(cacheRoot, key), func() error {
			if meta, merr := readTargetCacheMeta(filepath.Join(cacheDir, targetCacheMetaFile)); merr == nil && isDir(filepath.Join(cacheDir, nodeModulesDirName)) {
				if serr := seedNodeModulesFromCache(cctx, cacheDir, destPkg, meta); serr != nil {
					n.logf("worktree %s: seed node_modules %s (%s): %v", destPkg, key, meta.Mode, serr)
				} else {
					seeded = true
				}
				return nil
			}
			if hasLiveSrc {
				if serr := seedNodeModulesFromLiveCheckout(cctx, srcPkgDir(src, rel), destPkg, cacheRoot, key); serr != nil {
					n.logf("worktree %s: seed node_modules from %s: %v", destPkg, srcNM, serr)
				} else {
					seeded = true
				}
			}
			return nil
		}); lerr != nil {
			n.logf("worktree %s: lock node_modules %s: %v", destPkg, key, lerr)
		}
		if seeded {
			n.RecordWorktreeCacheRoot(cacheRoot)
			pruneWarmCachesByPrefix(cacheRoot, nodeCachePrefix, maxWarmTargetCaches)
		}
	}
}

func (n *Service) harvestWorktreeNodeCaches(ctx context.Context, wtDir string) {
	if n == nil || !n.state.buildCache.Load() || wtDir == "" {
		return
	}
	pkgRels := discoverNodePackageDirs(wtDir)
	if len(pkgRels) == 0 {
		return
	}

	cctx, cancel := context.WithTimeout(ctx, nodeModulesCacheTimeout)
	defer cancel()

	commonDir, headCommit, err := ResolveWorktreeGitInfo(cctx, wtDir)
	if err != nil {
		n.logf("worktree %s: skip node_modules cache harvest: %v", wtDir, err)
		return
	}
	cacheRoot := filepath.Join(commonDir, TargetCacheDirName)
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		n.logf("worktree %s: mkdir node_modules cache root: %v", wtDir, err)
		return
	}
	markBackupExcluded(cacheRoot)
	cleanStaleTargetStages(cacheRoot)
	if isLowDiskSpace(cacheRoot) {
		n.triggerWorktreeCacheSweepAsync(ctx)
		return
	}

	harvestedAny := false
	for _, rel := range pkgRels {
		if err := cctx.Err(); err != nil {
			return
		}
		wtPkg := pkgSubdirPath(wtDir, rel)
		wtNM := filepath.Join(wtPkg, nodeModulesDirName)
		if !isDir(wtNM) {
			continue
		}
		key := nodeModulesCacheKey(wtDir, rel)
		if err := withTargetCacheLock(targetCacheLockPath(cacheRoot, key), func() error {
			return harvestNodeModulesIntoCache(cctx, wtPkg, cacheRoot, key, headCommit)
		}); err != nil {
			n.logf("worktree %s: harvest node_modules %s: %v", wtPkg, key, err)
			continue
		}
		harvestedAny = true
		n.RecordWorktreeCacheRoot(cacheRoot)
		pruneWarmCachesByPrefix(cacheRoot, nodeCachePrefix, maxWarmTargetCaches)
	}
	if harvestedAny {
		n.triggerWorktreeCacheSweepAsync(ctx)
	}
}

func seededNodeModulesPaths(wtPath string) []string {
	if wtPath == "" {
		return nil
	}
	var out []string
	for _, rel := range candidateNodePackageDirs(wtPath) {
		nmDir := filepath.Join(pkgSubdirPath(wtPath, rel), nodeModulesDirName)
		if isCacheRegularFile(filepath.Join(nmDir, targetCacheMarker)) {
			out = append(out, nmDir)
		}
	}
	return out
}

func discoverNodePackageDirs(wtRoot string) []string {
	var out []string
	for _, rel := range candidateNodePackageDirs(wtRoot) {
		pkgDir := pkgSubdirPath(wtRoot, rel)
		if !isCacheRegularFile(filepath.Join(pkgDir, "package.json")) {
			continue
		}
		for _, lockName := range nodeLockfileNames {
			if isCacheRegularFile(filepath.Join(pkgDir, lockName)) {
				out = append(out, rel)
				break
			}
		}
	}
	return out
}

func candidateNodePackageDirs(wtRoot string) []string {
	rels := []string{"."}
	entries, err := os.ReadDir(wtRoot)
	if err != nil {
		return rels
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == nodeModulesDirName || name == "target" {
			continue
		}
		rels = append(rels, name)
	}
	return rels
}

func pkgSubdirPath(root, rel string) string {
	if rel == "." || rel == "" {
		return root
	}
	return filepath.Join(root, rel)
}

func srcPkgDir(src, rel string) string {
	return pkgSubdirPath(src, rel)
}

func nodeModulesCacheKey(wtRoot, rel string) string {
	pkgDir := pkgSubdirPath(wtRoot, rel)
	h := sha256.New()
	_, _ = h.Write([]byte(rel + "\n"))
	for _, lockName := range nodeLockfileNames {
		if data, err := readFileBounded(filepath.Join(pkgDir, lockName), maxCacheManifestBytes); err == nil {
			_, _ = h.Write([]byte(lockName + "\n"))
			_, _ = h.Write(data)
			return nodeCachePrefix + hex.EncodeToString(h.Sum(nil)[:8])
		}
	}
	if data, err := readFileBounded(filepath.Join(pkgDir, "package.json"), maxCacheManifestBytes); err == nil {
		_, _ = h.Write(data)
		return nodeCachePrefix + hex.EncodeToString(h.Sum(nil)[:8])
	}
	return nodeCachePrefix + "default"
}

func seedNodeModulesFromLiveCheckout(ctx context.Context, srcPkg, destPkg, cacheRoot, key string) error {
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return err
	}
	markBackupExcluded(cacheRoot)
	stageDest, err := os.MkdirTemp(destPkg, ".node-stage-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDest)
	stageNM := filepath.Join(stageDest, nodeModulesDirName)

	if err := cloneEntry(ctx, srcPkg, stageDest, nodeModulesDirName); err == nil {
		stripMutableNodeDirs(stageNM)
		_, _ = removeCloneLocks(ctx, stageNM)
		if err := writeTargetCacheMarker(stageNM, targetCacheModeCow); err != nil {
			return err
		}
		markBackupExcluded(stageNM)
		if err := renameCacheDir(stageNM, filepath.Join(destPkg, nodeModulesDirName)); err != nil {
			return err
		}
		if stageCache, err := os.MkdirTemp(cacheRoot, ".stage-node-"); err == nil {
			defer removeTreeForced(stageCache)
			if cerr := cloneEntry(ctx, srcPkg, stageCache, nodeModulesDirName); cerr == nil {
				cacheNM := filepath.Join(stageCache, nodeModulesDirName)
				stripMutableNodeDirs(cacheNM)
				_, _ = removeCloneLocks(ctx, cacheNM)
				_ = os.Remove(filepath.Join(cacheNM, targetCacheMarker))
				meta := targetCacheMeta{Mode: targetCacheModeCow, UpdatedAt: time.Now().UTC()}
				if merr := writeTargetCacheMeta(filepath.Join(stageCache, targetCacheMetaFile), meta); merr == nil {
					_ = swapStageDir(stageCache, filepath.Join(cacheRoot, key))
				}
			}
		}
		return nil
	} else if !errors.Is(err, errCloneUnsupported) {
		return err
	}

	if !sameFilesystemDevice(cacheRoot, destPkg) {
		return fmt.Errorf("cache root %s and package %s are on different devices", cacheRoot, destPkg)
	}
	if isLowDiskSpace(cacheRoot) {
		return nil
	}
	cacheDir := filepath.Join(cacheRoot, key)
	if err := buildExt4NodeCache(ctx, filepath.Join(srcPkg, nodeModulesDirName), cacheDir, false); err != nil {
		return err
	}
	meta, err := readTargetCacheMeta(filepath.Join(cacheDir, targetCacheMetaFile))
	if err != nil {
		return err
	}
	return seedNodeModulesFromCache(ctx, cacheDir, destPkg, meta)
}

func seedNodeModulesFromCache(ctx context.Context, cacheDir, destPkg string, meta targetCacheMeta) error {
	stageDest, err := os.MkdirTemp(destPkg, ".node-stage-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDest)
	stageNM := filepath.Join(stageDest, nodeModulesDirName)

	switch meta.Mode {
	case targetCacheModeCow:
		if err := cloneEntry(ctx, cacheDir, stageDest, nodeModulesDirName); err != nil {
			if !errors.Is(err, errCloneUnsupported) || !sameFilesystemDevice(cacheDir, destPkg) {
				return err
			}
			if err := linkNodeModulesTree(ctx, filepath.Join(cacheDir, nodeModulesDirName), stageNM, false, true); err != nil {
				return err
			}
		} else {
			stripMutableNodeDirs(stageNM)
			_, _ = removeCloneLocks(ctx, stageNM)
		}
		if err := writeTargetCacheMarker(stageNM, meta.Mode); err != nil {
			return err
		}
		markBackupExcluded(stageNM)
		if err := renameCacheDir(stageNM, filepath.Join(destPkg, nodeModulesDirName)); err != nil {
			return err
		}
		touchCacheMeta(cacheDir)
		return nil

	case targetCacheModeExt4:
		if !sameFilesystemDevice(cacheDir, destPkg) {
			return fmt.Errorf("cache %s and package %s are on different devices", cacheDir, destPkg)
		}
		if err := linkNodeModulesTree(ctx, filepath.Join(cacheDir, nodeModulesDirName), stageNM, false, true); err != nil {
			return err
		}
		if err := writeTargetCacheMarker(stageNM, targetCacheModeExt4); err != nil {
			return err
		}
		markBackupExcluded(stageNM)
		if err := renameCacheDir(stageNM, filepath.Join(destPkg, nodeModulesDirName)); err != nil {
			return err
		}
		touchCacheMeta(cacheDir)
		return nil

	default:
		return fmt.Errorf("unknown node_modules cache mode %q", meta.Mode)
	}
}

func harvestNodeModulesIntoCache(ctx context.Context, wtPkg, cacheRoot, key, headCommit string) error {
	cacheDir := filepath.Join(cacheRoot, key)
	stageDir, err := os.MkdirTemp(cacheRoot, ".stage-node-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDir)

	if err := cloneEntry(ctx, wtPkg, stageDir, nodeModulesDirName); err == nil {
		stageNM := filepath.Join(stageDir, nodeModulesDirName)
		stripMutableNodeDirs(stageNM)
		_, _ = removeCloneLocks(ctx, stageNM)
		_ = os.Remove(filepath.Join(stageNM, targetCacheMarker))
		meta := targetCacheMeta{BaseCommit: headCommit, Mode: targetCacheModeCow, UpdatedAt: time.Now().UTC()}
		if err := writeTargetCacheMeta(filepath.Join(stageDir, targetCacheMetaFile), meta); err != nil {
			return err
		}
		return swapStageDir(stageDir, cacheDir)
	} else if !errors.Is(err, errCloneUnsupported) {
		return err
	}

	if !sameFilesystemDevice(cacheRoot, wtPkg) {
		return fmt.Errorf("cache root %s and package %s are on different devices", cacheRoot, wtPkg)
	}
	return buildExt4NodeCache(ctx, filepath.Join(wtPkg, nodeModulesDirName), cacheDir, true)
}

func buildExt4NodeCache(ctx context.Context, srcNM, cacheDir string, allowHardlink bool) error {
	stageDir, err := os.MkdirTemp(filepath.Dir(cacheDir), ".stage-node-ext4-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDir)
	stageNM := filepath.Join(stageDir, nodeModulesDirName)

	if err := linkNodeModulesTree(ctx, srcNM, stageNM, true, allowHardlink); err != nil {
		return err
	}
	meta := targetCacheMeta{Mode: targetCacheModeExt4, UpdatedAt: time.Now().UTC()}
	if err := writeTargetCacheMeta(filepath.Join(stageDir, targetCacheMetaFile), meta); err != nil {
		return err
	}
	return swapStageDir(stageDir, cacheDir)
}

// linkNodeModulesTree copies or hardlinks a node_modules tree: skips mutable tool caches (.vite, .cache, etc.),
// preserves safe internal relative symlinks (node_modules/.bin/*, falling back to regular-file links/copies on
// Windows when symlink privileges are absent), keeps all directories 0755, keeps top-level .package-lock.json
// writable, and stores regular package files via cacheArtifactMode when freezeReadOnly is true or hardlinks cached
// files when freezeReadOnly is false.
func linkNodeModulesTree(ctx context.Context, srcNM, dstNM string, freezeReadOnly, allowHardlink bool) error {
	if err := os.MkdirAll(dstNM, 0o755); err != nil {
		return err
	}
	sameDev := allowHardlink && sameFilesystemDevice(srcNM, dstNM)
	err := filepath.WalkDir(srcNM, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(srcNM, p)
		if err != nil {
			return err
		}
		if rel == "." || d.Name() == targetCacheMarker {
			return nil
		}
		if d.IsDir() {
			if mutableNodeModulesDirs[d.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dstNM, rel), 0o755)
		}
		dst := filepath.Join(dstNM, rel)
		if d.Type()&os.ModeSymlink != 0 {
			rawTarget, err := os.Readlink(p)
			if err != nil {
				return nil
			}
			if _, ok := safeNodeModulesSymlinkTarget(filepath.ToSlash(rel), rawTarget); !ok {
				return nil
			}
			_ = os.Remove(dst)
			if err := os.Symlink(rawTarget, dst); err != nil {
				if runtime.GOOS == "windows" {
					resolved := filepath.Join(filepath.Dir(p), filepath.FromSlash(rawTarget))
					if info, statErr := os.Stat(resolved); statErr == nil && info.Mode().IsRegular() {
						if sameDev {
							if lerr := os.Link(resolved, dst); lerr == nil {
								return nil
							}
						}
						return copyFilePreserveTimes(ctx, resolved, dst, cacheArtifactMode(info.Mode()))
					}
				}
				return err
			}
			return nil
		}
		if !d.Type().IsRegular() || cloneLockName(d.Name()) {
			return nil
		}
		if filepath.ToSlash(rel) == ".package-lock.json" {
			return copyFilePreserveTimes(ctx, p, dst, 0o644)
		}
		if !freezeReadOnly {
			if sameDev {
				if err := os.Link(p, dst); err == nil {
					return nil
				}
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			return copyFilePreserveTimes(ctx, p, dst, cacheArtifactMode(info.Mode()))
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		targetMode := cacheArtifactMode(info.Mode())
		if sameDev {
			if err := os.Link(p, dst); err == nil {
				if freezeSharedCacheFiles || info.Mode()&0o200 == 0 {
					_ = os.Chmod(dst, targetMode)
				}
				return nil
			}
		}
		return copyFilePreserveTimes(ctx, p, dst, targetMode)
	})
	return err
}

func safeNodeModulesSymlinkTarget(relInsideNM, rawTarget string) (string, bool) {
	if rawTarget == "" || filepath.IsAbs(rawTarget) || filepath.VolumeName(rawTarget) != "" {
		return "", false
	}
	const virtualRoot = "nmroot"
	dir := filepath.Dir(filepath.Join(virtualRoot, filepath.FromSlash(relInsideNM)))
	cleaned := filepath.Clean(filepath.Join(dir, filepath.FromSlash(rawTarget)))
	if cleaned != virtualRoot && !strings.HasPrefix(cleaned, virtualRoot+string(filepath.Separator)) {
		return "", false
	}
	return rawTarget, true
}

func stripMutableNodeDirs(nmRoot string) {
	for dirName := range mutableNodeModulesDirs {
		_ = removeTreeForced(filepath.Join(nmRoot, dirName))
	}
}

func isCacheRegularFile(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode().IsRegular()
}
