package local

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/pelletier/go-toml/v2"
)

const (
	TargetCacheDirName    = "persona-worktree-cache"
	targetCacheMarker     = ".persona-worktree-cache"
	targetCacheMetaFile   = "meta.json"
	targetCacheModeCow    = "cow-full"
	targetCacheModeExt4   = "ext4-3p-ro"
	maxWarmTargetCaches   = 1
	targetCacheStageTTL   = time.Hour
	targetCacheTimeout    = 30 * time.Second
	cargoProfileDep       = "deps"
	cargoProfileBuild     = "build"
	cargoProfileFinger    = ".fingerprint"
	maxCacheManifestBytes = 16 << 20
	maxCacheDepinfoBytes  = 4 << 20
	maxCacheMetaBytes     = 1 << 20
)

type targetCacheMeta struct {
	BaseCommit        string    `json:"base_commit"`
	Mode              string    `json:"mode"`
	SourceTargetRoots []string  `json:"source_target_roots,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}

var cargoHashSuffixRE = lazyre.New(`-([0-9a-f]{16})$`)

// seedWorktreeTargetCache populates dest/target from a warm per-repository cache under <commonGitDir>
// (or directly from src/target on a cold CoW/non-CoW miss) when worktree_build_cache is enabled.
// It preserves .worktreeclone precedence and never fails worktree creation.
func (n *Service) seedWorktreeTargetCache(ctx context.Context, src, dest string) {
	if n == nil || !n.state.buildCache.Load() {
		return
	}
	n.seedWorktreeCargoTargets(ctx, src, dest)
	n.seedWorktreeNodeCaches(ctx, src, dest)
}

func (n *Service) seedWorktreeCargoTargets(ctx context.Context, src, dest string) {
	wsRels := discoverCargoWorkspaceDirs(dest)
	if len(wsRels) == 0 {
		return
	}

	cctx, cancel := context.WithTimeout(ctx, targetCacheTimeout)
	defer cancel()

	commonDir, headCommit, err := ResolveWorktreeGitInfo(cctx, dest)
	if err != nil {
		n.logf("worktree %s: skip target cache seed: %v", dest, err)
		return
	}
	srcCommit := ""
	srcResolved := false
	cacheRoot := filepath.Join(commonDir, TargetCacheDirName)
	cleanStaleTargetStages(cacheRoot)

	for _, rel := range wsRels {
		if err := cctx.Err(); err != nil {
			return
		}
		wsDest := pkgSubdirPath(dest, rel)
		wsSrc := srcPkgDir(src, rel)
		cleanStaleDestTargetStages(wsDest)
		if _, err := os.Lstat(filepath.Join(wsDest, "target")); err == nil || !errors.Is(err, os.ErrNotExist) {
			continue
		}

		desiredKey := cargoWorkspaceCacheKey(dest, rel)
		key, cacheDir, ok := findBestWarmTargetCache(cacheRoot, desiredKey)
		if ok {
			err := withTargetCacheLock(targetCacheLockPath(cacheRoot, key), func() error {
				meta, merr := readTargetCacheMeta(filepath.Join(cacheDir, targetCacheMetaFile))
				if merr != nil || !hasWarmCargoTarget(filepath.Join(cacheDir, "target")) {
					return nil
				}
				return seedTargetFromCache(cctx, dest, wsDest, cacheDir, headCommit, meta)
			})
			if err != nil {
				n.logf("worktree %s: seed target cache %s: %v", wsDest, key, err)
			} else {
				n.RecordWorktreeCacheRoot(cacheRoot)
			}
			continue
		}

		// Cold miss in <commonDir>/persona-worktree-cache: bootstrap once from the source checkout if it has a warm target/.
		srcTarget := filepath.Join(wsSrc, "target")
		if src == "" || !hasWarmCargoTarget(srcTarget) {
			continue
		}
		if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
			n.logf("worktree %s: mkdir target cache root: %v", wsDest, err)
			continue
		}
		markBackupExcluded(cacheRoot)
		if !srcResolved {
			_, srcCommit, _ = ResolveWorktreeGitInfo(cctx, src)
			srcResolved = true
		}
		var seededLive bool
		err = withTargetCacheLock(targetCacheLockPath(cacheRoot, desiredKey), func() error {
			// Another concurrent worktree creation may have populated the cache while waiting on the lock.
			cacheDir = filepath.Join(cacheRoot, desiredKey)
			if meta, merr := readTargetCacheMeta(filepath.Join(cacheDir, targetCacheMetaFile)); merr == nil && hasWarmCargoTarget(filepath.Join(cacheDir, "target")) {
				return seedTargetFromCache(cctx, dest, wsDest, cacheDir, headCommit, meta)
			}
			seededLive = true
			return seedFromLiveCheckout(cctx, src, dest, rel, cacheRoot, desiredKey, srcCommit, headCommit)
		})
		if err != nil {
			n.logf("worktree %s: seed target cache from %s: %v", wsDest, wsSrc, err)
			continue
		}
		n.RecordWorktreeCacheRoot(cacheRoot)
		if seededLive {
			pruneWarmCachesByBucket(cacheRoot, cargoCacheBucket(desiredKey), maxWarmTargetCaches)
		}
	}
}

// HarvestWorktreeTargetCache saves a warm target/ and node_modules/ cache from wtDir into <commonGitDir>/persona-worktree-cache
// before a worktree is deleted, so subsequent worktrees reuse 3rd-party builds. It never fails deletion.
func (n *Service) HarvestWorktreeTargetCache(ctx context.Context, wtDir string) {
	if n == nil || !n.state.buildCache.Load() || wtDir == "" {
		return
	}
	n.harvestWorktreeCargoTargets(ctx, wtDir)
	n.harvestWorktreeNodeCaches(ctx, wtDir)
}

func (n *Service) harvestWorktreeCargoTargets(ctx context.Context, wtDir string) {
	wsRels := discoverCargoWorkspaceDirs(wtDir)
	if len(wsRels) == 0 {
		return
	}

	cctx, cancel := context.WithTimeout(ctx, targetCacheTimeout)
	defer cancel()

	var (
		commonDir    string
		headCommit   string
		cacheRoot    string
		resolved     bool
		harvestedAny bool
	)
	for _, rel := range wsRels {
		if err := cctx.Err(); err != nil {
			return
		}
		wsDir := pkgSubdirPath(wtDir, rel)
		if !hasWarmCargoTarget(filepath.Join(wsDir, "target")) {
			continue
		}
		if !resolved {
			var err error
			commonDir, headCommit, err = ResolveWorktreeGitInfo(cctx, wtDir)
			if err != nil {
				n.logf("worktree %s: skip target cache harvest: %v", wtDir, err)
				return
			}
			cacheRoot = filepath.Join(commonDir, TargetCacheDirName)
			if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
				n.logf("worktree %s: mkdir target cache root: %v", wtDir, err)
				return
			}
			markBackupExcluded(cacheRoot)
			cleanStaleTargetStages(cacheRoot)
			if isLowDiskSpace(cacheRoot) {
				n.triggerWorktreeCacheSweepAsync(ctx)
				return
			}
			resolved = true
		}
		key := cargoWorkspaceCacheKey(wtDir, rel)
		if err := withTargetCacheLock(targetCacheLockPath(cacheRoot, key), func() error {
			return harvestIntoCacheDir(cctx, wtDir, wsDir, cacheRoot, key, headCommit)
		}); err != nil {
			n.logf("worktree %s: harvest target cache %s: %v", wsDir, key, err)
			continue
		}
		harvestedAny = true
		n.RecordWorktreeCacheRoot(cacheRoot)
		pruneWarmCachesByBucket(cacheRoot, cargoCacheBucket(key), maxWarmTargetCaches)
	}
	if harvestedAny {
		n.triggerWorktreeCacheSweepAsync(ctx)
	}
}

func withTargetCacheLock(lockPath string, fn func() error) error {
	unlock, err := acquireTargetCacheLock(lockPath)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// seededWorktreeCachePaths returns all <wtPath>/[subpath/]target and <wtPath>/[subdir/]node_modules
// directories that carry our .persona-worktree-cache marker file.
func seededWorktreeCachePaths(wtPath string) []string {
	if wtPath == "" {
		return nil
	}
	var paths []string
	_ = filepath.WalkDir(wtPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p == wtPath {
			targetDir := filepath.Join(wtPath, "target")
			if isCacheRegularFile(filepath.Join(targetDir, targetCacheMarker)) {
				paths = append(paths, targetDir)
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || name == nodeModulesDirName {
			return filepath.SkipDir
		}
		rel, rerr := filepath.Rel(wtPath, p)
		if rerr != nil {
			return filepath.SkipDir
		}
		slashRel := filepath.ToSlash(rel)
		if name == "target" {
			if isCacheRegularFile(filepath.Join(p, targetCacheMarker)) {
				paths = append(paths, p)
			}
			return filepath.SkipDir
		}
		if strings.Count(slashRel, "/") >= 3 {
			return filepath.SkipDir
		}
		return nil
	})
	paths = append(paths, seededNodeModulesPaths(wtPath)...)
	return paths
}

func cacheArtifactMode(mode fs.FileMode) fs.FileMode {
	if freezeSharedCacheFiles {
		return mode &^ 0o222
	}
	return mode | 0o200
}

// PrepareSeededWorktreeRemoval makes directories inside seeded cache trees writable (0700) before
// git worktree remove runs so read-only subdirs cannot cause git to unlink .git and fail mid-way,
// while leaving shared read-only file inodes intact.
func PrepareSeededWorktreeRemoval(wtPath string) []string {
	paths := seededWorktreeCachePaths(wtPath)
	for _, p := range paths {
		chmodDirsWritable(p)
	}
	return paths
}

func RemoveSeededPaths(paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	removed := false
	for _, p := range paths {
		if removeTreeForced(p) == nil {
			removed = true
		}
	}
	return removed
}

func chmodDirsWritable(root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
}

func seedFromLiveCheckout(ctx context.Context, src, dest, rel, cacheRoot, key, srcCommit, headCommit string) error {
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return err
	}
	markBackupExcluded(cacheRoot)
	wsSrc := srcPkgDir(src, rel)
	wsDest := pkgSubdirPath(dest, rel)
	stageDest, err := os.MkdirTemp(wsDest, ".target-stage-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDest)

	// Prefer copy-on-write cloning first (never mutates live src/target permissions).
	srcTargetRoots := uniqueCleanPaths(filepath.Join(wsSrc, "target"))
	destTarget := filepath.Join(wsDest, "target")
	if err := cloneEntry(ctx, wsSrc, stageDest, "target"); err == nil {
		stageTarget := filepath.Join(stageDest, "target")
		stripCargoIncremental(stageTarget)
		relocateTargetRoots(stageTarget, srcTargetRoots, destTarget)
		_, _ = removeCloneLocks(ctx, stageTarget)
		if err := writeTargetCacheMarker(stageTarget, targetCacheModeCow); err != nil {
			return err
		}
		if err := renameCacheDir(stageTarget, destTarget); err != nil {
			return err
		}
		touchChangedFiles(ctx, dest, srcCommit, headCommit)
		// Populate <cacheRoot>/<key> via O(1) CoW from src as well so the cache stays warm after src changes.
		if stageCache, err := os.MkdirTemp(cacheRoot, ".stage-seed-"); err == nil {
			defer removeTreeForced(stageCache)
			if cerr := cloneEntry(ctx, wsSrc, stageCache, "target"); cerr == nil {
				cacheTarget := filepath.Join(stageCache, "target")
				stripCargoIncremental(cacheTarget)
				_, _ = removeCloneLocks(ctx, cacheTarget)
				_ = os.Remove(filepath.Join(cacheTarget, targetCacheMarker))
				meta := targetCacheMeta{
					BaseCommit:        srcCommit,
					Mode:              targetCacheModeCow,
					SourceTargetRoots: srcTargetRoots,
					UpdatedAt:         time.Now().UTC(),
				}
				if merr := writeTargetCacheMeta(filepath.Join(stageCache, targetCacheMetaFile), meta); merr == nil {
					_ = swapStageDir(stageCache, filepath.Join(cacheRoot, key))
				}
			}
		}
		return nil
	} else if !errors.Is(err, errCloneUnsupported) {
		return err
	}

	// Non-CoW fallback: extract one private read-only 3p cache copy from live src (never modifying src permissions),
	// then seed wt1..wtN via O(1) read-only hardlinks + writable metadata from the cache.
	if !sameFilesystemDevice(cacheRoot, wsDest) {
		return fmt.Errorf("cache root %s and worktree %s are on different devices", cacheRoot, wsDest)
	}
	if isLowDiskSpace(cacheRoot) {
		return nil
	}
	cacheDir := filepath.Join(cacheRoot, key)
	if err := buildExt4ThirdPartyCache(ctx, src, wsSrc, cacheDir, srcCommit, false); err != nil {
		return err
	}
	meta, err := readTargetCacheMeta(filepath.Join(cacheDir, targetCacheMetaFile))
	if err != nil {
		return err
	}
	return seedTargetFromCache(ctx, dest, wsDest, cacheDir, headCommit, meta)
}

func seedTargetFromCache(ctx context.Context, wtRoot, wsDest, cacheDir, headCommit string, meta targetCacheMeta) error {
	stageDest, err := os.MkdirTemp(wsDest, ".target-stage-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDest)
	stageTarget := filepath.Join(stageDest, "target")
	destTarget := filepath.Join(wsDest, "target")

	switch meta.Mode {
	case targetCacheModeCow:
		if err := cloneEntry(ctx, cacheDir, stageDest, "target"); err != nil {
			if !errors.Is(err, errCloneUnsupported) {
				return err
			}
			// Fallback if cache is on non-CoW and dest supports ext4-3p-ro hardlinks cleanly.
			if !sameFilesystemDevice(cacheDir, wsDest) {
				return err
			}
			if err := seedExt4FromCache(ctx, filepath.Join(cacheDir, "target"), stageTarget, destTarget, meta.SourceTargetRoots); err != nil {
				return err
			}
		} else {
			stripCargoIncremental(stageTarget)
			relocateTargetRoots(stageTarget, meta.SourceTargetRoots, destTarget)
			_, _ = removeCloneLocks(ctx, stageTarget)
		}
		if err := writeTargetCacheMarker(stageTarget, meta.Mode); err != nil {
			return err
		}
		if err := renameCacheDir(stageTarget, destTarget); err != nil {
			return err
		}
		touchCacheMeta(cacheDir)
		touchChangedFiles(ctx, wtRoot, meta.BaseCommit, headCommit)
		return nil

	case targetCacheModeExt4:
		if !sameFilesystemDevice(cacheDir, wsDest) {
			return fmt.Errorf("cache %s and worktree %s are on different devices", cacheDir, wsDest)
		}
		if err := seedExt4FromCache(ctx, filepath.Join(cacheDir, "target"), stageTarget, destTarget, meta.SourceTargetRoots); err != nil {
			return err
		}
		if err := writeTargetCacheMarker(stageTarget, targetCacheModeExt4); err != nil {
			return err
		}
		if err := renameCacheDir(stageTarget, destTarget); err != nil {
			return err
		}
		touchCacheMeta(cacheDir)
		return nil

	default:
		return fmt.Errorf("unknown target cache mode %q", meta.Mode)
	}
}

func harvestIntoCacheDir(ctx context.Context, wtRoot, wsDir, cacheRoot, key, headCommit string) error {
	cacheDir := filepath.Join(cacheRoot, key)
	stageDir, err := os.MkdirTemp(cacheRoot, ".stage-harvest-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDir)

	if err := cloneEntry(ctx, wsDir, stageDir, "target"); err == nil {
		stageTarget := filepath.Join(stageDir, "target")
		stripCargoIncremental(stageTarget)
		_, _ = removeCloneLocks(ctx, stageTarget)
		_ = os.Remove(filepath.Join(stageTarget, targetCacheMarker))
		meta := targetCacheMeta{
			BaseCommit:        headCommit,
			Mode:              targetCacheModeCow,
			SourceTargetRoots: uniqueCleanPaths(filepath.Join(wsDir, "target")),
			UpdatedAt:         time.Now().UTC(),
		}
		if err := writeTargetCacheMeta(filepath.Join(stageDir, targetCacheMetaFile), meta); err != nil {
			return err
		}
		return swapStageDir(stageDir, cacheDir)
	} else if !errors.Is(err, errCloneUnsupported) {
		return err
	}

	if !sameFilesystemDevice(cacheRoot, wsDir) {
		return fmt.Errorf("cache root %s and worktree %s are on different devices", cacheRoot, wsDir)
	}
	return buildExt4ThirdPartyCache(ctx, wtRoot, wsDir, cacheDir, headCommit, true)
}

func buildExt4ThirdPartyCache(ctx context.Context, wtRoot, wsDir, cacheDir, headCommit string, allowHardlink bool) error {
	wtTarget := filepath.Join(wsDir, "target")
	plan, err := classifyCargoTarget(wtRoot, wsDir, wtTarget)
	if err != nil {
		return err
	}
	if len(plan.profiles) == 0 {
		return nil
	}

	stageDir, err := os.MkdirTemp(filepath.Dir(cacheDir), ".stage-ext4-")
	if err != nil {
		return err
	}
	defer removeTreeForced(stageDir)
	stageTarget := filepath.Join(stageDir, "target")
	if err := os.MkdirAll(stageTarget, 0o755); err != nil {
		return err
	}

	copiedAny := false
	for _, rootMeta := range []string{"CACHEDIR.TAG", ".rustc_info.json"} {
		srcFile := filepath.Join(wtTarget, rootMeta)
		if info, err := os.Lstat(srcFile); err == nil && info.Mode().IsRegular() {
			if err := copyFilePreserveTimes(ctx, srcFile, filepath.Join(stageTarget, rootMeta), 0o644); err != nil {
				return err
			}
		}
	}

	for _, p := range plan.profiles {
		if len(p.thirdPartyFiles) == 0 {
			continue
		}
		copiedAny = true
		dstProfile := filepath.Join(stageTarget, p.relProfile)
		if err := os.MkdirAll(dstProfile, 0o755); err != nil {
			return err
		}
		for _, item := range p.thirdPartyFiles {
			if err := ctx.Err(); err != nil {
				return err
			}
			srcPath := filepath.Join(wtTarget, p.relProfile, item.rel)
			dstPath := filepath.Join(dstProfile, item.rel)
			if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
				return err
			}
			slashRel := filepath.ToSlash(filepath.Join(p.relProfile, item.rel))
			if isWritableCachePath(slashRel) {
				if err := copyFilePreserveTimes(ctx, srcPath, dstPath, item.mode|0o200); err != nil {
					return err
				}
				continue
			}
			targetMode := cacheArtifactMode(item.mode)
			if allowHardlink && sameFilesystemDevice(srcPath, filepath.Dir(dstPath)) {
				if err := os.Link(srcPath, dstPath); err == nil {
					if freezeSharedCacheFiles || item.mode&0o200 == 0 {
						_ = os.Chmod(dstPath, targetMode)
					}
					continue
				}
			}
			if err := copyFilePreserveTimes(ctx, srcPath, dstPath, targetMode); err != nil {
				return err
			}
		}
		for _, treeRel := range p.thirdPartyWritableTrees {
			if err := ctx.Err(); err != nil {
				return err
			}
			srcTree := filepath.Join(wtTarget, p.relProfile, treeRel)
			dstTree := filepath.Join(dstProfile, treeRel)
			if err := copyTreeWritablePreserveTimes(ctx, srcTree, dstTree); err != nil {
				return err
			}
		}
	}

	if !copiedAny {
		return nil
	}
	meta := targetCacheMeta{
		BaseCommit:        headCommit,
		Mode:              targetCacheModeExt4,
		SourceTargetRoots: uniqueCleanPaths(wtTarget),
		UpdatedAt:         time.Now().UTC(),
	}
	if err := writeTargetCacheMeta(filepath.Join(stageDir, targetCacheMetaFile), meta); err != nil {
		return err
	}
	return swapStageDir(stageDir, cacheDir)
}

func seedExt4FromCache(ctx context.Context, cacheTarget, stageTarget, destTarget string, sourceTargetRoots []string) error {
	if err := os.MkdirAll(stageTarget, 0o755); err != nil {
		return err
	}
	repls := buildTargetRootReplacements(sourceTargetRoots, destTarget)
	return filepath.WalkDir(cacheTarget, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(cacheTarget, p)
		if err != nil {
			return err
		}
		if rel == "." || d.Name() == targetCacheMarker {
			return nil
		}
		dst := filepath.Join(stageTarget, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() || cloneLockName(d.Name()) {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		if isWritableCachePath(slashRel) {
			info, err := d.Info()
			if err != nil {
				return err
			}
			if len(repls) > 0 && shouldRelocateTargetFile(slashRel) {
				if data, rerr := readFileBounded(p, maxCacheDepinfoBytes); rerr == nil {
					updated := replaceTargetRootRefs(data, repls)
					if werr := os.WriteFile(dst, updated, (info.Mode()&0o777)|0o200); werr != nil {
						return werr
					}
					_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
					return nil
				}
			}
			return copyFilePreserveTimes(ctx, p, dst, info.Mode()|0o200)
		}
		if err := os.Link(p, dst); err == nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFilePreserveTimes(ctx, p, dst, cacheArtifactMode(info.Mode()))
	})
}

func isWritableCachePath(slashRel string) bool {
	if path.Dir(slashRel) == "." ||
		strings.HasSuffix(slashRel, ".d") ||
		strings.Contains("/"+slashRel, "/"+cargoProfileFinger+"/") ||
		strings.Contains("/"+slashRel, "/fingerprint/") ||
		strings.Contains("/"+slashRel, "/run/") {
		return true
	}
	if strings.Contains("/"+slashRel, "/"+cargoProfileBuild+"/") && !strings.Contains("/"+slashRel, "/out/") {
		base := path.Base(slashRel)
		return base == "root-output" || base == "output" || base == "invoked.timestamp"
	}
	return false
}

func stripCargoIncremental(targetDir string) {
	for _, relProfile := range discoverCargoProfiles(targetDir) {
		_ = removeTreeForced(filepath.Join(targetDir, relProfile, "incremental"))
	}
}

func shouldRelocateTargetFile(slashRel string) bool {
	if strings.HasSuffix(slashRel, ".d") || strings.HasSuffix(slashRel, "/run/stdout") {
		return true
	}
	if strings.Contains("/"+slashRel, "/"+cargoProfileBuild+"/") && !strings.Contains("/"+slashRel, "/out/") {
		base := path.Base(slashRel)
		return base == "root-output" || base == "output"
	}
	return false
}

func buildTargetRootReplacements(oldRoots []string, newTargetRoot string) [][2]string {
	cleanNew := filepath.Clean(stripWindowsVerbatimPrefix(newTargetRoot))
	if cleanNew == "" || len(oldRoots) == 0 {
		return nil
	}
	var repls [][2]string
	seen := make(map[string]bool, len(oldRoots)*6)
	addPair := func(oldVal, newVal string) {
		if oldVal == "" || oldVal == newVal || seen[oldVal] {
			return
		}
		seen[oldVal] = true
		repls = append(repls, [2]string{oldVal, newVal})
	}
	for _, r := range oldRoots {
		c := filepath.Clean(stripWindowsVerbatimPrefix(r))
		if c == "" {
			continue
		}
		if runtime.GOOS == "windows" || isWindowsPathLike(r) || isWindowsPathLike(cleanNew) {
			slashOld := strings.ReplaceAll(c, `\`, `/`)
			slashNew := strings.ReplaceAll(cleanNew, `\`, `/`)
			bsOld := strings.ReplaceAll(slashOld, `/`, `\`)
			bsNew := strings.ReplaceAll(slashNew, `/`, `\`)
			addPair(bsOld, bsNew)
			addPair(slashOld, slashNew)
			if isWindowsDrivePath(slashOld) && isWindowsDrivePath(slashNew) {
				addPair(`\\?\`+bsOld, `\\?\`+bsNew)
				addPair(`//?/`+slashOld, `//?/`+slashNew)
				if strings.Contains(bsOld, " ") {
					addPair(strings.ReplaceAll(`\\?\`+bsOld, " ", `\ `), strings.ReplaceAll(`\\?\`+bsNew, " ", `\ `))
				}
			}
			if strings.Contains(slashOld, " ") {
				addPair(strings.ReplaceAll(bsOld, " ", `\ `), strings.ReplaceAll(bsNew, " ", `\ `))
				addPair(strings.ReplaceAll(slashOld, " ", `\ `), strings.ReplaceAll(slashNew, " ", `\ `))
				addPair(strings.ReplaceAll(strings.ReplaceAll(bsOld, `\`, `\\`), " ", `\ `), strings.ReplaceAll(strings.ReplaceAll(bsNew, `\`, `\\`), " ", `\ `))
			}
			continue
		}
		slashOld := filepath.ToSlash(c)
		slashNew := filepath.ToSlash(cleanNew)
		addPair(c, cleanNew)
		addPair(slashOld, slashNew)
		if strings.Contains(slashOld, " ") {
			addPair(strings.ReplaceAll(c, " ", "\\ "), strings.ReplaceAll(cleanNew, " ", "\\ "))
			addPair(strings.ReplaceAll(slashOld, " ", "\\ "), strings.ReplaceAll(slashNew, " ", "\\ "))
		}
	}
	slices.SortFunc(repls, func(a, b [2]string) int {
		return len(b[0]) - len(a[0])
	})
	return repls
}

func relocateTargetRoots(targetDir string, oldRoots []string, newTargetRoot string) {
	repls := buildTargetRootReplacements(oldRoots, newTargetRoot)
	if len(repls) == 0 {
		return
	}
	_ = filepath.WalkDir(targetDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, rerr := filepath.Rel(targetDir, p)
		if rerr != nil || !shouldRelocateTargetFile(filepath.ToSlash(rel)) {
			return nil
		}
		data, rerr := readFileBounded(p, maxCacheDepinfoBytes)
		if rerr != nil {
			return nil
		}
		updated := replaceTargetRootRefs(data, repls)
		if bytes.Equal(updated, data) {
			return nil
		}
		info, ierr := os.Stat(p)
		mode := fs.FileMode(0o644)
		if ierr == nil {
			mode = (info.Mode() & 0o777) | 0o200
		}
		_ = os.Remove(p)
		if os.WriteFile(p, updated, mode) == nil && ierr == nil {
			_ = os.Chtimes(p, info.ModTime(), info.ModTime())
		}
		return nil
	})
}

func replaceTargetRootRefs(data []byte, repls [][2]string) []byte {
	out := data
	for _, pair := range repls {
		oldBytes := []byte(pair[0])
		fold := runtime.GOOS == "windows" || isWindowsPathLike(pair[0])
		indexFn := bytes.Index
		if fold {
			indexFn = asciiBytesIndexFold
		}
		if indexFn(out, oldBytes) < 0 {
			continue
		}
		newBytes := []byte(pair[1])
		var buf bytes.Buffer
		pos := 0
		for pos < len(out) {
			idx := indexFn(out[pos:], oldBytes)
			if idx < 0 {
				buf.Write(out[pos:])
				break
			}
			absIdx := pos + idx
			endIdx := absIdx + len(oldBytes)
			if hasPathBoundaryBefore(out, absIdx) && hasPathPrefixBoundaryAfter(out, endIdx) {
				buf.Write(out[pos:absIdx])
				buf.Write(newBytes)
				pos = endIdx
				continue
			}
			buf.Write(out[pos : absIdx+1])
			pos = absIdx + 1
		}
		out = buf.Bytes()
	}
	return out
}

func asciiBytesIndexFold(haystack, needle []byte) int {
	if len(needle) == 0 {
		return 0
	}
	if len(needle) > len(haystack) {
		return -1
	}
	limit := len(haystack) - len(needle)
	for i := 0; i <= limit; i++ {
		if asciiEqualFoldBytes(haystack[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

func asciiEqualFoldBytes(a, b []byte) bool {
	for i := range a {
		ca, cb := a[i], b[i]
		if ca == cb {
			continue
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func hasPathBoundaryBefore[T ~string | ~[]byte](s T, pos int) bool {
	if pos <= 0 {
		return true
	}
	b := s[pos-1]
	return b != '/' && b != '\\' && !isPathIdentByte(b)
}

func hasPathPrefixBoundaryAfter[T ~string | ~[]byte](s T, end int) bool {
	if end >= len(s) {
		return true
	}
	switch s[end] {
	case '/', '\\', ' ', '\t', '\r', '\n', ':', ',', ';', '"', '\'', ')', ']', '}':
		return true
	default:
		return false
	}
}

func isPathIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' || b == '.'
}

type cargoTargetFile struct {
	rel  string
	mode fs.FileMode
}

type cargoProfilePlan struct {
	relProfile              string
	thirdPartyFiles         []cargoTargetFile
	thirdPartyWritableTrees []string
}

type cargoTargetPlan struct {
	profiles []cargoProfilePlan
}

func classifyCargoTarget(wtRoot, wsDir, wtTarget string) (cargoTargetPlan, error) {
	wsCrates := workspaceCrateNames(wsDir)
	roots := uniqueCleanPaths(wsDir)
	if wtRoot != "" && filepath.Clean(wtRoot) != filepath.Clean(wsDir) {
		roots = append(roots, uniqueCleanPaths(wtRoot)...)
	}
	targetRoots := uniqueCleanPaths(wtTarget)

	profiles := discoverCargoProfiles(wtTarget)
	out := cargoTargetPlan{profiles: make([]cargoProfilePlan, 0, len(profiles))}
	for _, relProfile := range profiles {
		profDir := filepath.Join(wtTarget, relProfile)
		plan, err := classifyCargoProfile(profDir, relProfile, roots, targetRoots, wsCrates)
		if err != nil {
			return cargoTargetPlan{}, err
		}
		if len(plan.thirdPartyFiles) > 0 {
			out.profiles = append(out.profiles, plan)
		}
	}
	return out, nil
}

func uniqueCleanPaths(p string) []string {
	if p == "" {
		return nil
	}
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		c := filepath.Clean(stripWindowsVerbatimPrefix(s))
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	u := stripWindowsVerbatimPrefix(p)
	if abs, err := filepath.Abs(u); err == nil {
		add(abs)
		add(localpath.LongPath(abs))
		if r := realPath(abs); r != "" {
			add(r)
			add(localpath.LongPath(r))
		}
	} else {
		add(u)
		add(localpath.LongPath(u))
		if r := realPath(u); r != "" {
			add(r)
			add(localpath.LongPath(r))
		}
	}
	return out
}

func discoverCargoProfiles(wtTarget string) []string {
	var profiles []string
	check := func(rel string) {
		p := filepath.Join(wtTarget, rel)
		if (isDir(filepath.Join(p, cargoProfileDep)) && isDir(filepath.Join(p, cargoProfileFinger))) || isCargoNewLayoutProfile(p) {
			profiles = append(profiles, rel)
		}
	}
	entries, err := os.ReadDir(wtTarget)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		check(e.Name())
		subEntries, err := os.ReadDir(filepath.Join(wtTarget, e.Name()))
		if err != nil {
			continue
		}
		for _, sub := range subEntries {
			if sub.IsDir() && !strings.HasPrefix(sub.Name(), ".") {
				check(filepath.Join(e.Name(), sub.Name()))
			}
		}
	}
	return profiles
}

func isCargoNewLayoutProfile(profDir string) bool {
	buildRoot := filepath.Join(profDir, cargoProfileBuild)
	crateEntries, err := os.ReadDir(buildRoot)
	if err != nil {
		return false
	}
	for _, ce := range crateEntries {
		if !ce.IsDir() {
			continue
		}
		unitEntries, err := os.ReadDir(filepath.Join(buildRoot, ce.Name()))
		if err != nil {
			continue
		}
		for _, ue := range unitEntries {
			if !ue.IsDir() || !isHex16(ue.Name()) {
				continue
			}
			unitDir := filepath.Join(buildRoot, ce.Name(), ue.Name())
			if isDir(filepath.Join(unitDir, "fingerprint")) || isDir(filepath.Join(unitDir, "out")) {
				return true
			}
		}
	}
	return false
}

func isHex16(s string) bool {
	return len(s) == 16 && strings.Trim(s, "0123456789abcdef") == ""
}

func classifyCargoProfile(profDir, relProfile string, roots, targetRoots []string, wsCrates map[string]bool) (cargoProfilePlan, error) {
	plan := cargoProfilePlan{relProfile: relProfile}
	if isDir(filepath.Join(profDir, cargoProfileDep)) && isDir(filepath.Join(profDir, cargoProfileFinger)) {
		if err := classifyClassicCargoProfile(profDir, roots, targetRoots, wsCrates, &plan); err != nil {
			return cargoProfilePlan{}, err
		}
	}
	if isCargoNewLayoutProfile(profDir) {
		if err := classifyNewLayoutCargoProfile(profDir, roots, targetRoots, wsCrates, &plan); err != nil {
			return cargoProfilePlan{}, err
		}
	}
	return plan, nil
}

func classifyNewLayoutCargoProfile(profDir string, roots, targetRoots []string, wsCrates map[string]bool, plan *cargoProfilePlan) error {
	buildRoot := filepath.Join(profDir, cargoProfileBuild)
	crateEntries, err := os.ReadDir(buildRoot)
	if err != nil {
		return err
	}
	tainted := maps.Clone(wsCrates)
	crateDeps := make(map[string]map[string]bool)
	type crateUnits struct {
		dirName   string
		crateName string
		hashes    []string
	}
	var candidates []crateUnits

	for _, ce := range crateEntries {
		if !ce.IsDir() {
			continue
		}
		crateName := normalizeCrateName(ce.Name())
		crateDir := filepath.Join(buildRoot, ce.Name())
		unitEntries, err := os.ReadDir(crateDir)
		if err != nil {
			continue
		}
		var hashes []string
		depFiles := 0
		directTaint := tainted[crateName]
		for _, ue := range unitEntries {
			if !ue.IsDir() || !isHex16(ue.Name()) {
				continue
			}
			h := ue.Name()
			hashes = append(hashes, h)
			unitDir := filepath.Join(crateDir, h)
			outDir := filepath.Join(unitDir, "out")
			if outEntries, err := os.ReadDir(outDir); err == nil {
				for _, oe := range outEntries {
					if oe.IsDir() || !strings.HasSuffix(oe.Name(), ".d") {
						continue
					}
					depFiles++
					touches, perr := depinfoTouchesWorkspace(filepath.Join(outDir, oe.Name()), roots, targetRoots)
					if perr != nil || touches {
						directTaint = true
					}
				}
			}
			if newLayoutBuildRunContainsWorkspaceRoot(filepath.Join(unitDir, "run"), roots, targetRoots) {
				directTaint = true
			}
			recordCrateDeps(crateDeps, crateName, readFingerprintDepNames(filepath.Join(unitDir, "fingerprint")))
		}
		if directTaint || depFiles == 0 {
			tainted[crateName] = true
			continue
		}
		candidates = append(candidates, crateUnits{dirName: ce.Name(), crateName: crateName, hashes: hashes})
	}

	propagateTaintedCrates(tainted, crateDeps)

	for _, c := range candidates {
		if tainted[c.crateName] {
			continue
		}
		crateDir := filepath.Join(buildRoot, c.dirName)
		for _, h := range c.hashes {
			unitDir := filepath.Join(crateDir, h)
			outDir := filepath.Join(unitDir, "out")
			_ = filepath.WalkDir(outDir, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil || d.IsDir() || !d.Type().IsRegular() || cloneLockName(d.Name()) {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil
				}
				rel, err := filepath.Rel(profDir, p)
				if err != nil {
					return nil
				}
				plan.thirdPartyFiles = append(plan.thirdPartyFiles, cargoTargetFile{rel: rel, mode: info.Mode()})
				return nil
			})
			if isDir(filepath.Join(unitDir, "fingerprint")) {
				plan.thirdPartyWritableTrees = append(plan.thirdPartyWritableTrees, filepath.Join(cargoProfileBuild, c.dirName, h, "fingerprint"))
			}
			if isDir(filepath.Join(unitDir, "run")) {
				plan.thirdPartyWritableTrees = append(plan.thirdPartyWritableTrees, filepath.Join(cargoProfileBuild, c.dirName, h, "run"))
			}
		}
	}
	return nil
}

func newLayoutBuildRunContainsWorkspaceRoot(runDir string, roots, targetRoots []string) bool {
	data, err := readFileBounded(filepath.Join(runDir, "stdout"), maxCacheMetaBytes)
	if err != nil {
		return false
	}
	return containsWorkspaceOutsideTarget(string(data), roots, targetRoots)
}

func classifyClassicCargoProfile(profDir string, roots, targetRoots []string, wsCrates map[string]bool, plan *cargoProfilePlan) error {
	depsDir := filepath.Join(profDir, cargoProfileDep)
	depEntries, err := os.ReadDir(depsDir)
	if err != nil {
		return err
	}

	// Build map from depinfo stem ("crate_name-0123456789abcdef") to whether it is direct third-party,
	// and collect direct taints + fingerprint dependency edges before propagating taint transitively.
	stemThirdParty := make(map[string]bool)
	crateThirdParty := make(map[string]bool)
	tainted := maps.Clone(wsCrates)
	crateDeps := make(map[string]map[string]bool)

	for _, e := range depEntries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".d") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".d")
		crateName := normalizeCrateName(stripCargoHash(stem))
		if tainted[crateName] {
			stemThirdParty[stem] = false
			continue
		}
		touches, perr := depinfoTouchesWorkspace(filepath.Join(depsDir, e.Name()), roots, targetRoots)
		if perr != nil || touches {
			stemThirdParty[stem] = false
			tainted[crateName] = true
			continue
		}
		stemThirdParty[stem] = true
		crateThirdParty[crateName] = true
	}

	buildRoot := filepath.Join(profDir, cargoProfileBuild)
	skippedBuildDir := make(map[string]bool)
	buildEntries, buildReadErr := os.ReadDir(buildRoot)
	if buildReadErr == nil {
		for _, be := range buildEntries {
			if !be.IsDir() {
				continue
			}
			crateName := normalizeCrateName(stripCargoHash(be.Name()))
			subDir := filepath.Join(buildRoot, be.Name())
			if tainted[crateName] || !crateThirdParty[crateName] || buildDirContainsWorkspaceRoot(subDir, roots, targetRoots) {
				tainted[crateName] = true
				skippedBuildDir[be.Name()] = true
			}
		}
	}

	fpRoot := filepath.Join(profDir, cargoProfileFinger)
	fpEntries, fpReadErr := os.ReadDir(fpRoot)
	if fpReadErr == nil {
		for _, fe := range fpEntries {
			if !fe.IsDir() {
				continue
			}
			crateName := normalizeCrateName(stripCargoHash(fe.Name()))
			recordCrateDeps(crateDeps, crateName, readFingerprintDepNames(filepath.Join(fpRoot, fe.Name())))
		}
	}

	propagateTaintedCrates(tainted, crateDeps)

	for _, e := range depEntries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		stem := depArtifactStem(e.Name(), stemThirdParty)
		if stem == "" || !stemThirdParty[stem] {
			continue
		}
		crateName := normalizeCrateName(stripCargoHash(stem))
		if tainted[crateName] {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		plan.thirdPartyFiles = append(plan.thirdPartyFiles, cargoTargetFile{
			rel:  filepath.Join(cargoProfileDep, e.Name()),
			mode: info.Mode(),
		})
	}

	thirdPartyBuildKeys := make(map[string]bool)
	if buildReadErr == nil {
		for _, be := range buildEntries {
			if !be.IsDir() || skippedBuildDir[be.Name()] {
				continue
			}
			crateName := normalizeCrateName(stripCargoHash(be.Name()))
			if tainted[crateName] || !crateThirdParty[crateName] {
				continue
			}
			thirdPartyBuildKeys[be.Name()] = true
			subDir := filepath.Join(buildRoot, be.Name())
			_ = filepath.WalkDir(subDir, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil || d.IsDir() || !d.Type().IsRegular() {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return nil
				}
				rel, err := filepath.Rel(profDir, p)
				if err != nil {
					return nil
				}
				plan.thirdPartyFiles = append(plan.thirdPartyFiles, cargoTargetFile{rel: rel, mode: info.Mode()})
				return nil
			})
		}
	}

	if fpReadErr == nil {
		for _, fe := range fpEntries {
			if !fe.IsDir() {
				continue
			}
			crateName := normalizeCrateName(stripCargoHash(fe.Name()))
			if tainted[crateName] || !crateThirdParty[crateName] {
				continue
			}
			if strings.Contains(fe.Name(), "-") {
				// Skip build-script run fingerprint when we did not share build/<pkg>-<hash>/.
				if isBuildRunFingerprint(filepath.Join(fpRoot, fe.Name())) && !thirdPartyBuildKeys[fe.Name()] {
					continue
				}
			}
			plan.thirdPartyWritableTrees = append(plan.thirdPartyWritableTrees, filepath.Join(cargoProfileFinger, fe.Name()))
		}
	}

	return nil
}

func readFingerprintDepNames(fpDir string) []string {
	entries, err := os.ReadDir(fpDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := readFileBounded(filepath.Join(fpDir, e.Name()), maxCacheMetaBytes)
		if err != nil {
			continue
		}
		var doc struct {
			Deps [][]json.RawMessage `json:"deps"`
		}
		if json.Unmarshal(data, &doc) != nil {
			continue
		}
		for _, row := range doc.Deps {
			if len(row) < 2 {
				continue
			}
			var depName string
			if json.Unmarshal(row[1], &depName) != nil || depName == "" || depName == "build_script_build" {
				continue
			}
			out = append(out, normalizeCrateName(depName))
		}
	}
	return out
}

func recordCrateDeps(crateDeps map[string]map[string]bool, crateName string, deps []string) {
	if len(deps) == 0 {
		return
	}
	set := crateDeps[crateName]
	if set == nil {
		set = make(map[string]bool, len(deps))
		crateDeps[crateName] = set
	}
	for _, dep := range deps {
		if dep != crateName {
			set[dep] = true
		}
	}
}

func propagateTaintedCrates(tainted map[string]bool, crateDeps map[string]map[string]bool) {
	changed := true
	for changed {
		changed = false
		for crateName, deps := range crateDeps {
			if tainted[crateName] {
				continue
			}
			for dep := range deps {
				if tainted[dep] {
					tainted[crateName] = true
					changed = true
					break
				}
			}
		}
	}
}

func isBuildRunFingerprint(fpDir string) bool {
	entries, err := os.ReadDir(fpDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "run-") {
			return true
		}
	}
	return false
}

func buildDirContainsWorkspaceRoot(buildSubDir string, roots, targetRoots []string) bool {
	for _, metaName := range []string{"output", "root-output"} {
		data, err := readFileBounded(filepath.Join(buildSubDir, metaName), maxCacheMetaBytes)
		if err != nil {
			continue
		}
		if containsWorkspaceOutsideTarget(string(data), roots, targetRoots) {
			return true
		}
	}
	return false
}

func depArtifactStem(filename string, knownStems map[string]bool) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".d", ".rlib", ".rmeta", ".so", ".dylib", ".a", ".dll", ".pdb", ".timestamp", ".exe", ".lib", ".exp":
		base := filename[:len(filename)-len(ext)]
		if (ext == ".lib" || ext == ".exp" || ext == ".a") && strings.HasSuffix(strings.ToLower(base), ".dll") {
			base = base[:len(base)-4]
		}
		if knownStems != nil {
			if _, ok := knownStems[base]; ok {
				return base
			}
		}
		if ext != ".d" && strings.HasPrefix(base, "lib") && cargoHashSuffixRE.MatchString(base) {
			return strings.TrimPrefix(base, "lib")
		}
		return base
	default:
		if cargoHashSuffixRE.MatchString(filename) {
			return filename
		}
		return ""
	}
}

func stripCargoHash(name string) string {
	return cargoHashSuffixRE.ReplaceAllString(name, "")
}

func normalizeCrateName(name string) string {
	return strings.ReplaceAll(name, "-", "_")
}

func workspaceCrateNames(wtDir string) map[string]bool {
	out := make(map[string]bool)
	manifestPath := filepath.Join(wtDir, "Cargo.toml")
	data, err := readFileBounded(manifestPath, maxCacheManifestBytes)
	if err != nil {
		return out
	}
	var root struct {
		Package struct {
			Name string `toml:"name"`
		} `toml:"package"`
		Workspace struct {
			Members []string `toml:"members"`
		} `toml:"workspace"`
	}
	if err := toml.Unmarshal(data, &root); err != nil {
		return out
	}
	if root.Package.Name != "" {
		out[normalizeCrateName(root.Package.Name)] = true
	}
	for _, memberPattern := range root.Workspace.Members {
		pattern := filepath.Join(wtDir, filepath.FromSlash(memberPattern))
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		for _, matchDir := range matches {
			mData, err := readFileBounded(filepath.Join(matchDir, "Cargo.toml"), maxCacheManifestBytes)
			if err != nil {
				continue
			}
			var member struct {
				Package struct {
					Name string `toml:"name"`
				} `toml:"package"`
			}
			if toml.Unmarshal(mData, &member) == nil && member.Package.Name != "" {
				out[normalizeCrateName(member.Package.Name)] = true
			}
		}
	}
	return out
}

// containsWorkspaceOutsideTarget reports whether s contains any workspace root occurrence
// that does not fall under targetRoots (such as # env-dep:OUT_DIR=<target>/build/.../out).
func containsWorkspaceOutsideTarget(s string, wtRoots, targetRoots []string) bool {
	var winContent string
	hasWinContent := false
	for _, root := range wtRoots {
		useWin := runtime.GOOS == "windows" || isWindowsPathLike(root)
		scanText := s
		cleanRoot := filepath.Clean(root)
		if useWin {
			if !hasWinContent {
				winContent = normalizeWinPathMatchText(s)
				hasWinContent = true
			}
			scanText = winContent
			cleanRoot = normalizeCacheComparePath(root)
		}
		if cleanRoot == "" || cleanRoot == "." || cleanRoot == "/" || isWindowsDriveRoot(cleanRoot) {
			continue
		}
		for offset := 0; offset < len(scanText); {
			idx := strings.Index(scanText[offset:], cleanRoot)
			if idx < 0 {
				break
			}
			pos := offset + idx
			offset = pos + len(cleanRoot)
			if !hasPathBoundaryBefore(scanText, pos) || !hasPathPrefixBoundaryAfter(scanText, pos+len(cleanRoot)) {
				continue
			}
			inTarget := false
			for _, tRoot := range targetRoots {
				cleanTarget := filepath.Clean(tRoot)
				if useWin || isWindowsPathLike(tRoot) {
					cleanTarget = normalizeCacheComparePath(tRoot)
				}
				if cleanTarget != "" && strings.HasPrefix(scanText[pos:], cleanTarget) && hasPathPrefixBoundaryAfter(scanText, pos+len(cleanTarget)) {
					inTarget = true
					break
				}
			}
			if !inTarget {
				return true
			}
		}
	}
	return false
}

// depinfoTouchesWorkspace parses a Cargo .d file and returns true when any prerequisite path is
// relative (or resolves inside wtRoots outside targetRoots), keeping third-party sharing strictly limited
// to external deps while ignoring generated $OUT_DIR artifacts under targetRoots.
func depinfoTouchesWorkspace(depPath string, wtRoots, targetRoots []string) (bool, error) {
	data, err := readFileBounded(depPath, maxCacheDepinfoBytes)
	if err != nil {
		return true, err
	}
	for _, line := range splitDepinfoLogicalLines(string(data)) {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
			if containsWorkspaceOutsideTarget(trimmed, wtRoots, targetRoots) {
				return true, nil
			}
			continue
		}
		depsPart, ok := splitDepinfoRule(line)
		if !ok {
			continue
		}
		for _, tok := range scanDepinfoTokens(depsPart) {
			if tok == "" {
				continue
			}
			if !isCacheAbsPath(tok) {
				return true, nil
			}
			cleanTok := cleanCachePath(tok)
			resolved := cleanTok
			if r := realPath(cleanTok); r != "" {
				resolved = cleanCachePath(r)
			}
			inTarget := false
			for _, tRoot := range targetRoots {
				if targetCachePathWithin(cleanTok, tRoot) || targetCachePathWithin(resolved, tRoot) {
					inTarget = true
					break
				}
			}
			if inTarget {
				continue
			}
			for _, root := range wtRoots {
				if targetCachePathWithin(cleanTok, root) || targetCachePathWithin(resolved, root) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func splitDepinfoLogicalLines(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\\\n", " ")
	return strings.Split(raw, "\n")
}

func splitDepinfoRule(line string) (string, bool) {
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) && (line[i+1] == ' ' || line[i+1] == ':' || line[i+1] == '\\') {
			i++
			continue
		}
		if line[i] == ':' {
			// Skip Windows drive colons like C:\... or \\?\C:\...
			if i > 0 && isASCIIAlpha(line[i-1]) && i+1 < len(line) && (line[i+1] == '\\' || line[i+1] == '/') &&
				(i == 1 || line[i-2] == ' ' || line[i-2] == '\t' || line[i-2] == '\\' || line[i-2] == '/') {
				continue
			}
			return line[i+1:], true
		}
	}
	return "", false
}

func scanDepinfoTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	inToken := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !inToken && ch == '\\' && i+1 < len(s) && s[i+1] == '\\' && (i+2 >= len(s) || s[i+2] != '\\') {
			cur.WriteString(`\\`)
			inToken = true
			i++
			continue
		}
		if ch == '\\' && i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\\' || s[i+1] == ':') {
			cur.WriteByte(s[i+1])
			inToken = true
			i++
			continue
		}
		if ch == ' ' || ch == '\t' {
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteByte(ch)
		inToken = true
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func asciiToLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func isWindowsDrivePath(p string) bool {
	return len(p) >= 3 && isASCIIAlpha(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func isWindowsDriveRoot(p string) bool {
	return (len(p) == 2 || (len(p) == 3 && (p[2] == '/' || p[2] == '\\'))) && isASCIIAlpha(p[0]) && p[1] == ':'
}

func stripWindowsVerbatimPrefix(p string) string {
	switch {
	case strings.HasPrefix(p, `\\?\UNC\`) || strings.HasPrefix(p, `\\?\unc\`):
		return `\\` + p[8:]
	case strings.HasPrefix(p, `\\?\`):
		return p[4:]
	case strings.HasPrefix(p, `//?/UNC/`) || strings.HasPrefix(p, `//?/unc/`):
		return `//` + p[8:]
	case strings.HasPrefix(p, `//?/`):
		return p[4:]
	default:
		return p
	}
}

func isWindowsPathLike(p string) bool {
	u := stripWindowsVerbatimPrefix(p)
	return u != p || isWindowsDrivePath(u) || strings.HasPrefix(u, `\\`)
}

func isCacheAbsPath(p string) bool {
	u := stripWindowsVerbatimPrefix(p)
	return filepath.IsAbs(u) || isWindowsDrivePath(u) || strings.HasPrefix(u, `\\`) || strings.HasPrefix(u, `//`)
}

func cleanCachePath(p string) string {
	u := stripWindowsVerbatimPrefix(p)
	if isWindowsPathLike(p) && filepath.Separator != '\\' {
		return path.Clean(strings.ReplaceAll(u, `\`, `/`))
	}
	return filepath.Clean(u)
}

func normalizeCacheComparePath(p string) string {
	if p == "" {
		return ""
	}
	win := runtime.GOOS == "windows" || isWindowsPathLike(p)
	u := stripWindowsVerbatimPrefix(p)
	if win {
		u = strings.ReplaceAll(u, `\`, `/`)
		cleaned := path.Clean(u)
		if strings.HasPrefix(u, `//`) && !strings.HasPrefix(cleaned, `//`) {
			cleaned = "/" + cleaned
		}
		if len(cleaned) > 3 && strings.HasSuffix(cleaned, "/") {
			cleaned = strings.TrimRight(cleaned, "/")
		}
		return asciiToLower(cleaned)
	}
	return filepath.Clean(u)
}

func normalizeWinPathMatchText(s string) string {
	s = strings.NewReplacer(
		`\\?\UNC\`, `//`,
		`\\?\unc\`, `//`,
		`//?/UNC/`, `//`,
		`//?/unc/`, `//`,
		`\\?\`, ``,
		`//?/`, ``,
	).Replace(s)
	s = strings.ReplaceAll(s, `\`, `/`)
	return asciiToLower(s)
}

func targetCachePathWithin(candidate, root string) bool {
	c := normalizeCacheComparePath(candidate)
	r := normalizeCacheComparePath(root)
	if c == "" || r == "" {
		return false
	}
	if c == r {
		return true
	}
	sep := string(filepath.Separator)
	if runtime.GOOS == "windows" || isWindowsPathLike(c) || isWindowsPathLike(r) {
		sep = "/"
	}
	return strings.HasPrefix(c, strings.TrimRight(r, sep)+sep)
}

func ResolveWorktreeGitInfo(ctx context.Context, dir string) (commonDir, headCommit string, err error) {
	raw, err := GitTimed(ctx, dir, 10*time.Second, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	common := strings.TrimSpace(raw)
	if common == "" {
		return "", "", errors.New("empty git common dir")
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	common = filepath.Clean(common)
	head, _ := GitTimed(ctx, dir, 10*time.Second, "rev-parse", "--verify", "HEAD")
	return common, strings.TrimSpace(head), nil
}

func discoverCargoWorkspaceDirs(wtRoot string) []string {
	if wtRoot == "" {
		return nil
	}
	var out []string
	if hasCargoManifest(wtRoot) {
		out = append(out, ".")
	}
	_ = filepath.WalkDir(wtRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == wtRoot {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || name == nodeModulesDirName || name == "target" {
			return filepath.SkipDir
		}
		rel, rerr := filepath.Rel(wtRoot, p)
		if rerr != nil {
			return filepath.SkipDir
		}
		slashRel := filepath.ToSlash(rel)
		if strings.Count(slashRel, "/")+1 > 3 {
			return filepath.SkipDir
		}
		if hasCargoManifest(p) && isCacheRegularFile(filepath.Join(p, "Cargo.lock")) {
			out = append(out, slashRel)
		}
		return nil
	})
	return out
}

func cargoWorkspaceCacheKey(wtRoot, rel string) string {
	if rel == "" || rel == "." {
		return cargoTargetCacheKey(wtRoot)
	}
	wsDir := pkgSubdirPath(wtRoot, rel)
	relSum := sha256.Sum256([]byte(rel))
	lockHex := "default"
	for _, name := range []string{"Cargo.lock", "Cargo.toml"} {
		if data, err := readFileBounded(filepath.Join(wsDir, name), maxCacheManifestBytes); err == nil {
			sum := sha256.Sum256(data)
			lockHex = hex.EncodeToString(sum[:6])
			break
		}
	}
	return "cargo-ws-" + hex.EncodeToString(relSum[:4]) + "-" + lockHex
}

func cacheEntryBucket(key string) string {
	if strings.HasPrefix(key, "cargo-ws-") {
		parts := strings.SplitN(key, "-", 4)
		if len(parts) >= 3 && parts[2] != "" {
			return "cargo-ws-" + parts[2]
		}
		return "cargo-ws"
	}
	if strings.HasPrefix(key, "cargo-") {
		return "cargo"
	}
	if strings.HasPrefix(key, nodeCachePrefix) {
		return "node"
	}
	return key
}

func cargoCacheBucket(key string) string {
	return cacheEntryBucket(key)
}

func cargoTargetCacheKey(dir string) string {
	for _, name := range []string{"Cargo.lock", "Cargo.toml"} {
		data, err := readFileBounded(filepath.Join(dir, name), maxCacheManifestBytes)
		if err == nil {
			sum := sha256.Sum256(data)
			return "cargo-" + hex.EncodeToString(sum[:8])
		}
	}
	return "cargo-default"
}

func findBestWarmTargetCache(cacheRoot, desiredKey string) (key, cacheDir string, ok bool) {
	desiredDir := filepath.Join(cacheRoot, desiredKey)
	if _, err := readTargetCacheMeta(filepath.Join(desiredDir, targetCacheMetaFile)); err == nil && hasWarmCargoTarget(filepath.Join(desiredDir, "target")) {
		return desiredKey, desiredDir, true
	}
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		return "", "", false
	}
	bucket := cargoCacheBucket(desiredKey)
	type candidate struct {
		key       string
		dir       string
		updatedAt time.Time
	}
	var best *candidate
	for _, e := range entries {
		if !e.IsDir() || cargoCacheBucket(e.Name()) != bucket {
			continue
		}
		dir := filepath.Join(cacheRoot, e.Name())
		if _, err := readTargetCacheMeta(filepath.Join(dir, targetCacheMetaFile)); err != nil || !hasWarmCargoTarget(filepath.Join(dir, "target")) {
			continue
		}
		ts := cacheEntryUpdatedAtTime(dir, e)
		if best == nil || ts.After(best.updatedAt) {
			best = &candidate{key: e.Name(), dir: dir, updatedAt: ts}
		}
	}
	if best == nil {
		return "", "", false
	}
	return best.key, best.dir, true
}

func pruneWarmTargetCaches(cacheRoot string, maxEntries int) {
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		return
	}
	seen := make(map[string]bool)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "cargo-") {
			continue
		}
		b := cargoCacheBucket(e.Name())
		if !seen[b] {
			seen[b] = true
			pruneWarmCachesByBucket(cacheRoot, b, maxEntries)
		}
	}
}

func pruneWarmCachesByPrefix(cacheRoot, prefix string, maxEntries int) {
	pruneWarmCachesByBucket(cacheRoot, cacheEntryBucket(prefix+"default"), maxEntries)
}

func pruneWarmCachesByBucket(cacheRoot, bucket string, maxEntries int) {
	if maxEntries <= 0 {
		return
	}
	unlock, err := acquireTargetCacheLock(filepath.Join(cacheRoot, ".prune-"+bucket+".lock"))
	if err != nil {
		return
	}
	defer unlock()

	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		return
	}
	type entry struct {
		key       string
		dir       string
		updatedAt time.Time
	}
	var items []entry
	for _, e := range entries {
		if !e.IsDir() || cacheEntryBucket(e.Name()) != bucket {
			continue
		}
		dir := filepath.Join(cacheRoot, e.Name())
		items = append(items, entry{key: e.Name(), dir: dir, updatedAt: cacheEntryUpdatedAtTime(dir, e)})
	}
	if len(items) <= maxEntries {
		return
	}
	slices.SortFunc(items, func(a, b entry) int {
		if a.updatedAt.After(b.updatedAt) {
			return -1
		}
		if b.updatedAt.After(a.updatedAt) {
			return 1
		}
		return strings.Compare(b.key, a.key)
	})
	for _, old := range items[maxEntries:] {
		lockPath := targetCacheLockPath(cacheRoot, old.key)
		entryUnlock, locked, err := tryAcquireTargetCacheLock(lockPath)
		if err != nil || !locked {
			continue
		}
		_ = removeTreeForced(old.dir)
		if runtime.GOOS == "windows" {
			entryUnlock()
			_ = os.Remove(lockPath)
		} else {
			_ = os.Remove(lockPath)
			entryUnlock()
		}
	}
}

func targetCacheLockPath(cacheRoot, key string) string {
	return filepath.Join(cacheRoot, ".lock-"+key)
}

func cleanStaleTargetStages(cacheRoot string) {
	cleanStaleStagesWithPrefix(cacheRoot, ".stage-")
	cleanStaleStagesWithPrefix(cacheRoot, ".old-")
}

func cleanStaleDestTargetStages(dest string) {
	cleanStaleStagesWithPrefix(dest, ".target-stage-")
}

func cleanStaleStagesWithPrefix(dir, prefix string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-targetCacheStageTTL)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = removeTreeForced(filepath.Join(dir, e.Name()))
	}
}

func swapStageDir(stageDir, dstDir string) error {
	var oldDir string
	if _, err := os.Lstat(dstDir); err == nil {
		oldDir = filepath.Join(filepath.Dir(dstDir), ".old-"+filepath.Base(dstDir)+"-"+strconv.FormatInt(time.Now().UnixNano(), 36))
		if err := renameCacheDir(dstDir, oldDir); err != nil {
			oldDir = ""
			if rerr := removeTreeForced(dstDir); rerr != nil {
				return rerr
			}
		}
	}
	if err := renameCacheDir(stageDir, dstDir); err != nil {
		if oldDir != "" {
			_ = renameCacheDir(oldDir, dstDir)
		}
		return err
	}
	if oldDir != "" {
		_ = removeTreeForced(oldDir)
	}
	return nil
}

func touchChangedFiles(ctx context.Context, wtDir, baseCommit, headCommit string) {
	if baseCommit == "" || headCommit == "" || baseCommit == headCommit {
		return
	}
	out, err := GitTimed(ctx, wtDir, 10*time.Second, "diff", "--name-only", "-z", baseCommit, headCommit)
	if err != nil {
		return
	}
	now := time.Now()
	for _, rel := range strings.Split(out, "\x00") {
		if rel == "" {
			continue
		}
		p := filepath.Join(wtDir, filepath.FromSlash(rel))
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		_ = os.Chtimes(p, now, now)
	}
}

func copyTreeWritablePreserveTimes(ctx context.Context, src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() || cloneLockName(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFilePreserveTimes(ctx, p, target, info.Mode()|0o200)
	})
}

func copyFilePreserveTimes(ctx context.Context, src, dst string, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	return os.Chmod(dst, mode)
}

func removeTreeForced(root string) error {
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.RemoveAll(root); err == nil {
		return nil
	}
	prepareForcedTreeDelete(root)
	return os.RemoveAll(root)
}

func hasCargoManifest(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Lstat(filepath.Join(dir, "Cargo.toml"))
	return err == nil && info.Mode().IsRegular()
}

func hasWarmCargoTarget(targetDir string) bool {
	return len(discoverCargoProfiles(targetDir)) > 0
}

func isDir(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.IsDir()
}

func writeTargetCacheMarker(targetDir, mode string) error {
	return os.WriteFile(filepath.Join(targetDir, targetCacheMarker), []byte(mode+"\n"), 0o644)
}

func readTargetCacheMeta(path string) (targetCacheMeta, error) {
	data, err := readFileBounded(path, maxCacheMetaBytes)
	if err != nil {
		return targetCacheMeta{}, err
	}
	var m targetCacheMeta
	if err := json.Unmarshal(data, &m); err != nil {
		return targetCacheMeta{}, err
	}
	return m, nil
}

func readFileBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if maxBytes <= 0 {
		return io.ReadAll(f)
	}
	if info, err := f.Stat(); err == nil && info.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, maxBytes)
	}
	return data, nil
}

func touchCacheMeta(cacheDir string) {
	now := time.Now()
	_ = os.Chtimes(filepath.Join(cacheDir, targetCacheMetaFile), now, now)
}

func cacheEntryUpdatedAtTime(dir string, de os.DirEntry) time.Time {
	var best time.Time
	metaPath := filepath.Join(dir, targetCacheMetaFile)
	if meta, err := readTargetCacheMeta(metaPath); err == nil && !meta.UpdatedAt.IsZero() {
		best = meta.UpdatedAt
	}
	if info, err := os.Stat(metaPath); err == nil && info.ModTime().After(best) {
		best = info.ModTime()
	}
	if best.IsZero() && de != nil {
		if info, err := de.Info(); err == nil {
			best = info.ModTime()
		}
	}
	return best
}

func writeTargetCacheMeta(path string, m targetCacheMeta) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
