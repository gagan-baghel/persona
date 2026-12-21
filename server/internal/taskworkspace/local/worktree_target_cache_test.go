package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorktreeTargetCacheToggleOffIsNoOp(t *testing.T) {
	repo := initTestGitRepoWithCargo(t)
	wt1 := filepath.Join(t.TempDir(), "wt1")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/one", wt1)
	seedSyntheticTarget(t, repo, wt1, true)

	n := testService(&Service{}) // buildCache defaults to false
	n.HarvestWorktreeTargetCache(t.Context(), wt1)

	wt2 := filepath.Join(t.TempDir(), "wt2")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/two", wt2)
	n.CopyLocalFiles(t.Context(), repo, wt2)

	commonDir, _, err := ResolveWorktreeGitInfo(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(commonDir, TargetCacheDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no cache directory when toggle is off, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(wt2, "target")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no target/ in wt2 when toggle is off, got err=%v", err)
	}
}

func TestDepinfoClassificationAndDParser(t *testing.T) {
	dir := t.TempDir()
	wsRoot := filepath.Join(dir, "ws\\ with space")
	extRoot := filepath.Join(dir, "cargo-registry", "serde-1.0")
	if err := os.MkdirAll(wsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(extRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	extDep := filepath.Join(dir, "ext.d")
	contentExt := "/out/libserde.rlib: \\\n  " + strings.ReplaceAll(filepath.Join(extRoot, "lib.rs"), " ", "\\ ") + " \\\n  /opt/other/foo\\ bar.rs\n"
	if err := os.WriteFile(extDep, []byte(contentExt), 0o644); err != nil {
		t.Fatal(err)
	}
	targetRoot := filepath.Join(wsRoot, "target")
	escapeDepPath := func(p string) string {
		return strings.ReplaceAll(strings.ReplaceAll(p, "\\", "\\\\"), " ", "\\ ")
	}
	contentOutDir := "/out/libserde.rlib: \\\n  " + escapeDepPath(filepath.Join(extRoot, "lib.rs")) + " \\\n  " + escapeDepPath(filepath.Join(targetRoot, "debug", "build", "serde", "50f2", "out", "private.rs")) + "\n"
	outDirDep := filepath.Join(dir, "outdir.d")
	if err := os.WriteFile(outDirDep, []byte(contentOutDir), 0o644); err != nil {
		t.Fatal(err)
	}
	touches, err := depinfoTouchesWorkspace(extDep, []string{wsRoot}, []string{targetRoot})
	if err != nil || touches {
		t.Fatalf("ext depinfo: touches=%t err=%v, want false/nil", touches, err)
	}
	touches, err = depinfoTouchesWorkspace(outDirDep, []string{wsRoot}, []string{targetRoot})
	if err != nil || touches {
		t.Fatalf("generated OUT_DIR depinfo under target/: touches=%t err=%v, want false/nil", touches, err)
	}

	relDep := filepath.Join(dir, "rel.d")
	if err := os.WriteFile(relDep, []byte("/out/app.d: src/lib.rs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touches, err = depinfoTouchesWorkspace(relDep, []string{wsRoot}, []string{targetRoot})
	if err != nil || !touches {
		t.Fatalf("relative depinfo: touches=%t err=%v, want true/nil", touches, err)
	}

	absWsDep := filepath.Join(dir, "absws.d")
	wsFileEscaped := strings.ReplaceAll(strings.ReplaceAll(filepath.Join(wsRoot, "crates", "helper.rs"), "\\", "\\\\"), " ", "\\ ")
	if err := os.WriteFile(absWsDep, []byte("/out/app.rlib: "+wsFileEscaped+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touches, err = depinfoTouchesWorkspace(absWsDep, []string{wsRoot}, []string{targetRoot})
	if err != nil || !touches {
		t.Fatalf("workspace-abs depinfo: touches=%t err=%v, want true/nil", touches, err)
	}

	envDep := filepath.Join(dir, "envdep.d")
	contentEnvDep := "/out/libserde_core.rlib: /opt/registry/lib.rs\n\n# env-dep:OUT_DIR=" + filepath.Join(targetRoot, "debug", "build", "serde_core", "b0f5", "out") + "\n"
	if err := os.WriteFile(envDep, []byte(contentEnvDep), 0o644); err != nil {
		t.Fatal(err)
	}
	touches, err = depinfoTouchesWorkspace(envDep, []string{wsRoot}, []string{targetRoot})
	if err != nil || touches {
		t.Fatalf("env-dep OUT_DIR inside targetRoots: touches=%t err=%v, want false/nil", touches, err)
	}

	envWsDep := filepath.Join(dir, "envws.d")
	contentEnvWsDep := "/out/libcustom.rlib: /opt/registry/lib.rs\n\n# env-dep:ASSET_DIR=" + filepath.Join(wsRoot, "assets") + "\n"
	if err := os.WriteFile(envWsDep, []byte(contentEnvWsDep), 0o644); err != nil {
		t.Fatal(err)
	}
	touches, err = depinfoTouchesWorkspace(envWsDep, []string{wsRoot}, []string{targetRoot})
	if err != nil || !touches {
		t.Fatalf("env-dep pointing to workspace outside targetRoots: touches=%t err=%v, want true/nil", touches, err)
	}

	// Verify untainted OUT_DIR serde_core/serde_json stay shareable while tainted crates propagate transitively.
	prof := filepath.Join(dir, "prof")
	for _, d := range []string{
		filepath.Join(prof, "deps"),
		filepath.Join(prof, ".fingerprint", "ext_pure-1111111111111111"),
		filepath.Join(prof, ".fingerprint", "serde_core-2222222222222222"),
		filepath.Join(prof, ".fingerprint", "serde_json-3333333333333333"),
		filepath.Join(prof, ".fingerprint", "tainted_root-4444444444444444"),
		filepath.Join(prof, ".fingerprint", "tainted_child-5555555555555555"),
		filepath.Join(prof, "build", "serde_core-2222222222222222", "out"),
	} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(prof, "deps", "ext_pure-1111111111111111.d"), []byte("/x/libext_pure.rlib: /opt/registry/ext_pure/lib.rs\n"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "libext_pure-1111111111111111.rlib"), []byte("pure"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "serde_core-2222222222222222.d"), []byte("/x/libserde_core.rlib: /opt/registry/serde_core/lib.rs\n# env-dep:OUT_DIR="+filepath.Join(targetRoot, "debug", "build", "serde_core-2222222222222222", "out")+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "libserde_core-2222222222222222.rlib"), []byte("core"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "build", "serde_core-2222222222222222", "root-output"), []byte(filepath.Join(targetRoot, "debug", "build", "serde_core-2222222222222222", "out")+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "serde_json-3333333333333333.d"), []byte("/x/libserde_json.rlib: /opt/registry/serde_json/lib.rs\n"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "libserde_json-3333333333333333.rlib"), []byte("json"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "tainted_root-4444444444444444.d"), []byte("/x/libtainted_root.rlib: "+filepath.Join(wsRoot, "assets", "src.rs")+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "libtainted_root-4444444444444444.rlib"), []byte("tr"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "tainted_child-5555555555555555.d"), []byte("/x/libtainted_child.rlib: /opt/registry/tainted_child/lib.rs\n"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, "deps", "libtainted_child-5555555555555555.rlib"), []byte("tc"), 0o644)
	_ = os.WriteFile(filepath.Join(prof, ".fingerprint", "ext_pure-1111111111111111", "lib-ext_pure.json"), []byte(`{"deps":[]}`), 0o644)
	_ = os.WriteFile(filepath.Join(prof, ".fingerprint", "serde_core-2222222222222222", "lib-serde_core.json"), []byte(`{"deps":[]}`), 0o644)
	_ = os.WriteFile(filepath.Join(prof, ".fingerprint", "serde_json-3333333333333333", "lib-serde_json.json"), []byte(`{"deps":[[1,"serde_core",false,99],[2,"ext_pure",false,11]]}`), 0o644)
	_ = os.WriteFile(filepath.Join(prof, ".fingerprint", "tainted_root-4444444444444444", "lib-tainted_root.json"), []byte(`{"deps":[]}`), 0o644)
	_ = os.WriteFile(filepath.Join(prof, ".fingerprint", "tainted_child-5555555555555555", "lib-tainted_child.json"), []byte(`{"deps":[[1,"tainted_root",false,77]]}`), 0o644)

	plan, err := classifyCargoProfile(prof, "debug", []string{wsRoot}, []string{targetRoot}, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	var gotFiles []string
	for _, f := range plan.thirdPartyFiles {
		gotFiles = append(gotFiles, filepath.ToSlash(f.rel))
	}
	gotJoined := strings.Join(gotFiles, ",")
	if !strings.Contains(gotJoined, "libext_pure-1111111111111111.rlib") ||
		!strings.Contains(gotJoined, "libserde_core-2222222222222222.rlib") ||
		!strings.Contains(gotJoined, "libserde_json-3333333333333333.rlib") {
		t.Fatalf("expected ext_pure, serde_core (OUT_DIR in targetRoots), and serde_json retained, got %v", gotFiles)
	}
	if strings.Contains(gotJoined, "tainted_root") || strings.Contains(gotJoined, "tainted_child") {
		t.Fatalf("expected workspace-tainted crates excluded transitively, got %v", gotFiles)
	}
}

func TestWorktreeTargetCacheCowClonePrecedenceAndChtimes(t *testing.T) {
	restore := fakeClone(t) // reuses existing clone test stub that copies files & records cloned entries
	defer func() { _ = restore }()

	repo := initTestGitRepoWithCargo(t)
	if err := os.WriteFile(filepath.Join(repo, "src", "untouched.rs"), []byte("pub fn u() -> u32 { 0 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "src/untouched.rs")
	runGitTest(t, repo, "commit", "-m", "add untouched module")
	baseCommit := strings.TrimSpace(runGitTestOut(t, repo, "rev-parse", "HEAD"))

	// Seed cache in CoW mode at baseCommit.
	wt1 := filepath.Join(t.TempDir(), "wt-cow-1")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/cow-1", wt1, baseCommit)
	seedSyntheticTarget(t, repo, wt1, false)

	n := testService(&Service{})
	n.state.buildCache.Store(true)
	n.HarvestWorktreeTargetCache(t.Context(), wt1)

	// New commit changes src/lib.rs and leaves src/untouched.rs unchanged.
	if err := os.WriteFile(filepath.Join(repo, "src", "lib.rs"), []byte("pub fn v() -> u32 { 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "src/lib.rs")
	runGitTest(t, repo, "commit", "-m", "update lib.rs")

	wt2 := filepath.Join(t.TempDir(), "wt-cow-2")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/cow-2", wt2)
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(wt2, "src", "lib.rs"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(wt2, "src", "untouched.rs"), past, past); err != nil {
		t.Fatal(err)
	}

	n.CopyLocalFiles(t.Context(), repo, wt2)

	libInfo, err := os.Stat(filepath.Join(wt2, "target", targetCacheMarker))
	if err != nil {
		t.Fatalf("expected marker in seeded CoW target: %v", err)
	}
	_ = libInfo
	srcLibInfo, _ := os.Stat(filepath.Join(wt2, "src", "lib.rs"))
	if !srcLibInfo.ModTime().After(past) {
		t.Fatalf("expected changed src/lib.rs mtime bumped past %v, got %v", past, srcLibInfo.ModTime())
	}
	untouchedInfo, _ := os.Stat(filepath.Join(wt2, "src", "untouched.rs"))
	if !untouchedInfo.ModTime().Equal(past) {
		t.Fatalf("expected untouched.rs mtime preserved (%v), got %v", past, untouchedInfo.ModTime())
	}

	// Verify explicit .worktreeclone keeps precedence when target/ already exists in dest.
	wt3 := filepath.Join(t.TempDir(), "wt-clone-wins")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/clone-wins", wt3)
	if err := os.WriteFile(filepath.Join(repo, ".worktreeclone"), []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedSyntheticTarget(t, repo, repo, false)
	if err := os.WriteFile(filepath.Join(repo, "target", "from-worktreeclone"), []byte("yes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n.CopyLocalFiles(t.Context(), repo, wt3)
	if _, err := os.Stat(filepath.Join(wt3, "target", "from-worktreeclone")); err != nil {
		t.Fatalf("expected .worktreeclone target/ to win: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt3, "target", targetCacheMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected warm cache not to overwrite .worktreeclone target/, got err=%v", err)
	}
}

func TestWorktreeTargetCacheExt4HardlinkRoAndEvictionAndRollback(t *testing.T) {
	origClone := cloneEntry
	cloneEntry = func(context.Context, string, string, string) error { return errCloneUnsupported }
	defer func() { cloneEntry = origClone }()

	repo := initTestGitRepoWithCargo(t)
	wt1 := filepath.Join(t.TempDir(), "wt-ext4-1")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/ext4-1", wt1)
	seedSyntheticTarget(t, repo, wt1, false)

	n := testService(&Service{})
	n.state.buildCache.Store(true)
	n.HarvestWorktreeTargetCache(t.Context(), wt1)

	commonDir, _, err := ResolveWorktreeGitInfo(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(commonDir, TargetCacheDirName)
	key := cargoTargetCacheKey(wt1)
	meta, err := readTargetCacheMeta(filepath.Join(cacheRoot, key, targetCacheMetaFile))
	if err != nil || meta.Mode != targetCacheModeExt4 {
		t.Fatalf("meta = %+v err=%v, want mode=%s", meta, err, targetCacheModeExt4)
	}

	// Seed wt2 from harvested ext4 cache.
	wt2 := filepath.Join(t.TempDir(), "wt-ext4-2")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/ext4-2", wt2)
	n.CopyLocalFiles(t.Context(), repo, wt2)

	// Assert 3rd-party rlib shares the same inode, is read-only (no write bits), deps/ is 0755,
	// build script retains exec bit (0555), .fingerprint/ is writable, and workspace crates were NOT seeded.
	cacheRlib, err := os.Stat(filepath.Join(cacheRoot, key, "target", "debug", "deps", "libext_dep-0123456789abcdef.rlib"))
	if err != nil {
		t.Fatal(err)
	}
	wtRlib, err := os.Stat(filepath.Join(wt2, "target", "debug", "deps", "libext_dep-0123456789abcdef.rlib"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(cacheRlib, wtRlib) {
		t.Fatal("expected ext4 seeded 3p rlib to hardlink the cache inode")
	}
	if freezeSharedCacheFiles {
		if wtRlib.Mode()&0o222 != 0 {
			t.Fatalf("expected read-only 3p rlib mode, got %o", wtRlib.Mode())
		}
	} else if wtRlib.Mode()&0o200 == 0 {
		t.Fatalf("expected writable-unlinkable 3p rlib mode on Windows NTFS, got %o", wtRlib.Mode())
	}
	buildScript, err := os.Stat(filepath.Join(wt2, "target", "debug", "build", "ext_dep-0123456789abcdef", "build-script-build"))
	if err != nil {
		t.Fatal(err)
	}
	if freezeSharedCacheFiles && (buildScript.Mode()&0o222 != 0 || buildScript.Mode()&0o100 == 0) {
		t.Fatalf("expected build-script-build mode to be read-only + exec, got %o", buildScript.Mode())
	}
	depsDirInfo, err := os.Stat(filepath.Join(wt2, "target", "debug", "deps"))
	if err != nil || depsDirInfo.Mode().Perm()&0o200 == 0 {
		t.Fatalf("expected target/debug/deps to remain writable for workspace builds, got %v err=%v", depsDirInfo, err)
	}
	fpFile, err := os.Stat(filepath.Join(wt2, "target", "debug", ".fingerprint", "ext_dep-0123456789abcdef", "lib-ext_dep"))
	if err != nil || fpFile.Mode()&0o200 == 0 {
		t.Fatalf("expected 3p .fingerprint file to remain writable, got %v err=%v", fpFile, err)
	}
	cacheDep, err := os.Stat(filepath.Join(cacheRoot, key, "target", "debug", "deps", "ext_dep-0123456789abcdef.d"))
	if err != nil {
		t.Fatal(err)
	}
	wtDep, err := os.Stat(filepath.Join(wt2, "target", "debug", "deps", "ext_dep-0123456789abcdef.d"))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(cacheDep, wtDep) {
		t.Fatal("expected ext4 seeded .d depinfo to be copied per worktree rather than hardlinked")
	}
	if wtDep.Mode()&0o200 == 0 {
		t.Fatalf("expected ext4 seeded .d depinfo to remain writable, got %o", wtDep.Mode())
	}
	if _, err := os.Stat(filepath.Join(wt2, "target", "debug", "deps", "libws_app-fedcba9876543210.rlib")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected workspace crate rlib NOT to be seeded in ext4 mode, got err=%v", err)
	}

	// Verify eviction bounds cache to maxWarmTargetCaches (1) and cleans stale .stage-* dirs.
	for i, k := range []string{"cargo-old1", "cargo-old2", "cargo-new"} {
		dir := filepath.Join(cacheRoot, k)
		if err := os.MkdirAll(filepath.Join(dir, "target", "debug", "deps"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "target", "debug", ".fingerprint"), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = writeTargetCacheMeta(filepath.Join(dir, targetCacheMetaFile), targetCacheMeta{
			Mode:      targetCacheModeExt4,
			UpdatedAt: time.Now().UTC().Add(time.Duration(i-10) * time.Minute),
		})
	}
	staleStage := filepath.Join(cacheRoot, ".stage-abandoned")
	if err := os.MkdirAll(staleStage, 0o755); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(staleStage, oldTime, oldTime)
	cleanStaleTargetStages(cacheRoot)
	if _, err := os.Stat(staleStage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale stage directory pruned, err=%v", err)
	}
	pruneWarmTargetCaches(cacheRoot, maxWarmTargetCaches)
	ents, _ := os.ReadDir(cacheRoot)
	cargoCount := 0
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(e.Name(), "cargo-") {
			cargoCount++
		}
	}
	if cargoCount != maxWarmTargetCaches {
		t.Fatalf("expected %d cargo cache entries after pruning, got %d", maxWarmTargetCaches, cargoCount)
	}

	// Simulate an unremovable 0555 sub-dir inside seeded target/, toggle Lab off, and verify rollback removal succeeds.
	lockedDir := filepath.Join(wt2, "target", "debug", "build", "ext_dep-0123456789abcdef", "locked")
	if err := os.MkdirAll(lockedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lockedDir, "file.o"), []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(lockedDir, 0o555)
	n.state.buildCache.Store(false)
	if !RemoveSeededPaths(PrepareSeededWorktreeRemoval(wt2)) {
		t.Fatal("expected PrepareSeededWorktreeRemoval + RemoveSeededPaths to clean seeded target even when toggle is off")
	}
	if _, err := os.Stat(filepath.Join(wt2, "target")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected seeded target removed cleanly, err=%v", err)
	}
}

func TestWorktreeTargetCacheNestedCargoWorkspaceAndLiveProtectAndLRU(t *testing.T) {
	origClone := cloneEntry
	cloneEntry = func(context.Context, string, string, string) error { return errCloneUnsupported }
	defer func() { cloneEntry = origClone }()

	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	wsRel := "native/app-core"
	wsDir := filepath.Join(repo, filepath.FromSlash(wsRel))
	memberDir := filepath.Join(wsDir, "crates", "member")
	for _, d := range []string{filepath.Join(wsDir, "src"), memberDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("/native/app-core/target/\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "Cargo.toml"), []byte("[package]\nname = \"ws-app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "Cargo.lock"), []byte("# nested lock\nversion = 3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "src", "lib.rs"), []byte("pub fn nested() -> u32 { 1 }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(memberDir, "Cargo.toml"), []byte("[package]\nname = \"member\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"), 0o644)
	runGitTest(t, repo, "init", "-b", "main")
	runGitTest(t, repo, "config", "user.email", "test@example.com")
	runGitTest(t, repo, "config", "user.name", "Test")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "init nested cargo repo")

	seedSyntheticTarget(t, wsDir, wsDir, false)
	// Put ext_dep's depinfo prerequisite outside repo (base/external-cache) so classifyCargoTarget treats it as external rather than workspace-local.
	extDepPath := filepath.Join(wsDir, "target", "debug", "deps", "ext_dep-0123456789abcdef.d")
	extSrc := filepath.Join(base, "external-cache", "ext_dep", "src", "lib.rs")
	_ = os.WriteFile(extDepPath, []byte("/x/libext_dep.rlib: "+extSrc+"\n"), 0o644)
	liveRlibPath := filepath.Join(wsDir, "target", "debug", "deps", "libext_dep-0123456789abcdef.rlib")

	if got := discoverCargoWorkspaceDirs(repo); len(got) != 1 || got[0] != wsRel {
		t.Fatalf("discoverCargoWorkspaceDirs = %v, want [%s] (member without Cargo.lock must be excluded)", got, wsRel)
	}

	n := testService(&Service{home: base})
	n.state.buildCache.Store(true)
	checkouts := n.CheckoutsDir(nil, "repo")
	_ = os.MkdirAll(checkouts, 0o755)

	wt1 := filepath.Join(checkouts, "wt-nested-1")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/nested-1", wt1)
	n.CopyLocalFiles(t.Context(), repo, wt1)

	commonDir, _, err := ResolveWorktreeGitInfo(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(commonDir, TargetCacheDirName)
	key := cargoWorkspaceCacheKey(repo, wsRel)
	cacheDir := filepath.Join(cacheRoot, key)
	cacheRlibPath := filepath.Join(cacheDir, "target", "debug", "deps", "libext_dep-0123456789abcdef.rlib")
	wt1RlibPath := filepath.Join(wt1, filepath.FromSlash(wsRel), "target", "debug", "deps", "libext_dep-0123456789abcdef.rlib")

	liveInfo, err := os.Stat(liveRlibPath)
	if err != nil || liveInfo.Mode()&0o200 == 0 {
		t.Fatalf("expected live nested target rlib to remain writable, got %v err=%v", liveInfo, err)
	}
	cacheInfo, err := os.Stat(cacheRlibPath)
	if err != nil {
		t.Fatalf("expected cache nested target rlib: %v", err)
	}
	if freezeSharedCacheFiles && cacheInfo.Mode()&0o222 != 0 {
		t.Fatalf("expected cache nested target rlib read-only, got %o", cacheInfo.Mode())
	}
	if os.SameFile(liveInfo, cacheInfo) {
		t.Fatal("expected live nested target NOT to share inode with cache (main permissions stay untouched)")
	}
	wt1Info, err := os.Stat(wt1RlibPath)
	if err != nil || !os.SameFile(cacheInfo, wt1Info) {
		t.Fatalf("expected wt1 nested target rlib to hardlink shared cache inode, err=%v", err)
	}

	// Verify LRU bump on cache hit refreshes cacheEntryUpdatedAtTime via meta.json mtime.
	staleTime := time.Now().Add(-6 * 24 * time.Hour)
	_ = writeTargetCacheMeta(filepath.Join(cacheDir, targetCacheMetaFile), targetCacheMeta{
		Mode:      targetCacheModeExt4,
		UpdatedAt: staleTime,
	})
	_ = os.Chtimes(filepath.Join(cacheDir, targetCacheMetaFile), staleTime, staleTime)

	wt2 := filepath.Join(checkouts, "wt-nested-2")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/nested-2", wt2)
	n.CopyLocalFiles(t.Context(), repo, wt2)

	wt2RlibPath := filepath.Join(wt2, filepath.FromSlash(wsRel), "target", "debug", "deps", "libext_dep-0123456789abcdef.rlib")
	wt2Info, err := os.Stat(wt2RlibPath)
	if err != nil || !os.SameFile(cacheInfo, wt2Info) {
		t.Fatalf("expected wt2 nested target rlib to share cache inode, err=%v", err)
	}
	if bumped := cacheEntryUpdatedAtTime(cacheDir, nil); !bumped.After(staleTime.Add(time.Hour)) {
		t.Fatalf("expected cache hit to bump LRU mtime beyond stale %v, got %v", staleTime, bumped)
	}

	if !RemoveSeededPaths(PrepareSeededWorktreeRemoval(wt1)) {
		t.Fatal("expected nested seeded target path removed cleanly")
	}
	afterCache, err := os.Stat(cacheRlibPath)
	if err != nil {
		t.Fatalf("expected shared cache rlib after RemoveSeededPaths: %v", err)
	}
	if freezeSharedCacheFiles && afterCache.Mode()&0o222 != 0 {
		t.Fatalf("expected shared cache rlib to remain read-only after RemoveSeededPaths, got %o", afterCache.Mode())
	}
}

func TestWorktreeTargetCacheCargoOfflineE2E(t *testing.T) {
	cargoBin, err := exec.LookPath("cargo")
	if err != nil {
		t.Skipf("cargo not installed in PATH: %v", err)
	}
	runCargo := func(wtDir string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(cargoBin, args...)
		cmd.Dir = wtDir
		for _, env := range os.Environ() {
			if !strings.HasPrefix(env, "CARGO_TARGET_DIR=") {
				cmd.Env = append(cmd.Env, env)
			}
		}
		cmd.Env = append(cmd.Env, "CARGO_TARGET_DIR="+filepath.Join(wtDir, "target"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cargo %v failed: %v\n%s", args, err, out)
		}
		return out
	}

	// Create an external vendor crate OUTSIDE the git repository so its .d dependency paths
	// mirror an external registry cache and work 100% offline.
	base := t.TempDir()
	extCrate := filepath.Join(base, "external_vendor", "ext_math")
	if err := os.MkdirAll(filepath.Join(extCrate, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extCrate, "Cargo.toml"), []byte(`[package]
name = "ext_math"
version = "0.1.0"
edition = "2021"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extCrate, "build.rs"), []byte(`use std::{env, fs, path::Path};
fn main() {
    println!("cargo::rustc-check-cfg=cfg(persona_ext_math)");
    println!("cargo:rustc-cfg=persona_ext_math");
    let out = env::var("OUT_DIR").unwrap();
    fs::write(Path::new(&out).join("generated.rs"), "pub const GENERATED_BONUS: i32 = 0;\n").unwrap();
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extCrate, "src", "lib.rs"), []byte(`include!(concat!(env!("OUT_DIR"), "/generated.rs"));

pub fn add(a: i32, b: i32) -> i32 {
    #[cfg(persona_ext_math)]
    { a + b + GENERATED_BONUS }
    #[cfg(not(persona_ext_math))]
    { 0 }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	extPure := filepath.Join(base, "external_vendor", "ext_pure")
	if err := os.MkdirAll(filepath.Join(extPure, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extPure, "Cargo.toml"), []byte(`[package]
name = "ext_pure"
version = "0.1.0"
edition = "2021"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extPure, "src", "lib.rs"), []byte("pub fn mul(a: i32, b: i32) -> i32 { a * b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("/target/\n/Cargo.lock\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "Cargo.toml"), []byte(`[package]
name = "ws_app"
version = "0.1.0"
edition = "2021"

[dependencies]
ext_math = { path = "`+filepath.ToSlash(extCrate)+`" }
ext_pure = { path = "`+filepath.ToSlash(extPure)+`" }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "lib.rs"), []byte(`pub fn compute(x: i32) -> i32 {
    ext_math::add(ext_pure::mul(x, 1), 1)
}

#[cfg(test)]
mod tests {
    #[test]
    fn works() {
        assert_eq!(super::compute(41), 42);
    }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "init", "-b", "main")
	runGitTest(t, repo, "config", "user.email", "test@example.com")
	runGitTest(t, repo, "config", "user.name", "Test")
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "initial cargo repo")

	var logBuf bytes.Buffer
	n := testService(&Service{home: base, logger: log.New(&logBuf, "", 0)})
	checkoutsDir := n.CheckoutsDir(nil, "repo")
	if err := os.MkdirAll(checkoutsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// wt1 builds cold inside Persona's managed worktrees directory.
	wt1 := filepath.Join(checkoutsDir, "wt1")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/e2e-1", wt1)
	out1 := runCargo(wt1, "test", "--offline")
	if !hasWarmCargoTarget(filepath.Join(wt1, "target")) {
		var ents []string
		_ = filepath.WalkDir(wt1, func(p string, d fs.DirEntry, err error) error {
			if err == nil {
				ents = append(ents, p)
			}
			return nil
		})
		t.Fatalf("expected warm cargo target in %s; cargo out:\n%s\nwalk:\n%s", wt1, out1, strings.Join(ents, "\n"))
	}

	n.state.buildCache.Store(true)
	if _, err := removeTestTree(t, n, wt1, true, false); err != nil {
		t.Fatalf("worktreeRemove wt1 failed: %v", err)
	}

	// wt2 is seeded from cache, edits workspace src/lib.rs, and runs cargo build/test --offline.
	wt2 := filepath.Join(checkoutsDir, "wt2")
	runGitTest(t, repo, "worktree", "add", "-b", "feat/e2e-2", wt2)
	n.CopyLocalFiles(t.Context(), repo, wt2)
	if _, err := os.Stat(filepath.Join(wt2, "target", targetCacheMarker)); err != nil {
		t.Fatalf("expected seeded target cache in wt2: %v\nlogs:\n%s", err, logBuf.String())
	}
	if err := os.WriteFile(filepath.Join(wt2, "src", "lib.rs"), []byte(`pub fn compute(x: i32) -> i32 {
    ext_math::add(ext_pure::mul(x, 1), 2)
}

#[cfg(test)]
mod tests {
    #[test]
    fn works() {
        assert_eq!(super::compute(40), 42);
    }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, wt2, "commit", "-am", "update ws_app compute")

	buildOut := runCargo(wt2, "test", "--offline", "--message-format=json")
	if !cargoJSONHasFreshCrate(buildOut, "ext_pure") {
		t.Fatalf("expected external dependency ext_pure to report fresh=true on seeded wt2 build;\nnode logs:\n%s\ncargo output:\n%s", logBuf.String(), buildOut)
	}
	if !cargoJSONHasFreshCrate(buildOut, "ext_math") {
		t.Fatalf("expected external build.rs dep ext_math to report fresh=true after OUT_DIR relocation;\nnode logs:\n%s\ncargo output:\n%s", logBuf.String(), buildOut)
	}
	if commonDir, _, err := ResolveWorktreeGitInfo(t.Context(), repo); err == nil {
		_, cacheDir, ok := findBestWarmTargetCache(filepath.Join(commonDir, TargetCacheDirName), cargoTargetCacheKey(wt2))
		if !ok {
			t.Fatalf("expected warm cache dir for wt2")
		}
		if meta, merr := readTargetCacheMeta(filepath.Join(cacheDir, targetCacheMetaFile)); merr == nil && meta.Mode == targetCacheModeExt4 {
			assertFirstRlibSharedReadOnly(t, cacheDir, filepath.Join(wt2, "target"))
			assertAllDepinfoWritable(t, filepath.Join(wt2, "target"))
		}
	}

	// Turn toggle off and delete wt2 through non-forced worktreeRemove to prove lossless rollback cleanup.
	n.state.buildCache.Store(false)
	if _, err := removeTestTree(t, n, wt2, false, false); err != nil {
		t.Fatalf("worktreeRemove wt2 after rollback failed: %v", err)
	}
}

func assertAllDepinfoWritable(t *testing.T, wtTarget string) {
	t.Helper()
	var checked int
	_ = filepath.WalkDir(wtTarget, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".d") {
			return nil
		}
		info, ierr := os.Stat(p)
		if ierr != nil {
			t.Fatal(ierr)
		}
		if info.Mode()&0o200 == 0 {
			t.Fatalf("expected seeded depinfo %s to remain writable, got %o", p, info.Mode())
		}
		checked++
		return nil
	})
	if checked == 0 {
		t.Fatalf("expected at least one .d depinfo file under %s", wtTarget)
	}
}

func assertFirstRlibSharedReadOnly(t *testing.T, cacheDir, wtTarget string) {
	t.Helper()
	cacheTarget := filepath.Join(cacheDir, "target")
	var checked int
	_ = filepath.WalkDir(cacheTarget, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".rlib") {
			return nil
		}
		rel, err := filepath.Rel(cacheTarget, p)
		if err != nil {
			return nil
		}
		wtFile := filepath.Join(wtTarget, rel)
		ci, err1 := os.Stat(p)
		wi, err2 := os.Stat(wtFile)
		if err1 != nil || err2 != nil {
			t.Fatalf("missing rlib in cache/wt (%s): err1=%v err2=%v", rel, err1, err2)
		}
		if !os.SameFile(ci, wi) {
			t.Fatalf("expected %s to share inode with cache", rel)
		}
		if freezeSharedCacheFiles && wi.Mode()&0o222 != 0 {
			t.Fatalf("expected read-only mode for %s, got %o", rel, wi.Mode())
		}
		checked++
		return nil
	})
	if checked == 0 {
		t.Fatalf("expected at least one cached third-party .rlib under %s", cacheTarget)
	}
}

func cargoJSONHasFreshCrate(output []byte, targetName string) bool {
	for _, line := range bytes.Split(output, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("{")) {
			continue
		}
		var msg struct {
			Reason string `json:"reason"`
			Fresh  bool   `json:"fresh"`
			Target struct {
				Name string `json:"name"`
			} `json:"target"`
		}
		if json.Unmarshal(line, &msg) == nil && msg.Reason == "compiler-artifact" && msg.Target.Name == targetName && msg.Fresh {
			return true
		}
	}
	return false
}

func TestWindowsDepArtifactStemAndDepinfoAndRelocation(t *testing.T) {
	known := map[string]bool{
		"ext_dep-0123456789abcdef": true,
		"ws_app-fedcba9876543210":  false,
	}
	stemCases := []struct {
		file string
		want string
	}{
		{"ext_dep-0123456789abcdef.exe", "ext_dep-0123456789abcdef"},
		{"ext_dep-0123456789abcdef.lib", "ext_dep-0123456789abcdef"},
		{"ext_dep-0123456789abcdef.exp", "ext_dep-0123456789abcdef"},
		{"ext_dep-0123456789abcdef.dll.lib", "ext_dep-0123456789abcdef"},
		{"ext_dep-0123456789abcdef.dll.exp", "ext_dep-0123456789abcdef"},
		{"ext_dep-0123456789abcdef.DLL", "ext_dep-0123456789abcdef"},
		{"libext_dep-0123456789abcdef.dll.a", "ext_dep-0123456789abcdef"},
		{"ws_app-fedcba9876543210.exe", "ws_app-fedcba9876543210"},
	}
	for _, tc := range stemCases {
		if got := depArtifactStem(tc.file, known); got != tc.want {
			t.Fatalf("depArtifactStem(%q) = %q, want %q", tc.file, got, tc.want)
		}
	}
	if known[depArtifactStem("ws_app-fedcba9876543210.exe", known)] {
		t.Fatal("expected workspace .exe stem to remain excluded")
	}

	line := `\\?\C:\Users\My\ Name\out\libserde.rlib: C:\registry\lib.rs \\?\C:\Users\My\ Name\wt1\target\debug\build\pkg\out\gen.rs`
	depsPart, ok := splitDepinfoRule(line)
	if !ok {
		t.Fatal("expected splitDepinfoRule to ignore Windows drive colons and split rule")
	}
	toks := scanDepinfoTokens(depsPart)
	if len(toks) != 2 || toks[0] != `C:\registry\lib.rs` || toks[1] != `\\?\C:\Users\My Name\wt1\target\debug\build\pkg\out\gen.rs` {
		t.Fatalf("unexpected Windows tokens: %#v", toks)
	}

	wsRoot := `C:\Users\Dev\wt1`
	targetRoot := `C:\Users\Dev\wt1\target`
	dir := t.TempDir()

	extAndOutDirDep := filepath.Join(dir, "win-outdir.d")
	err := os.WriteFile(extAndOutDirDep, []byte(
		`C:\out\ext.rlib: C:\registry\lib.rs \\?\c:\users\dev\wt1\target\debug\out\g.rs`+"\n"+
			`# env-dep:OUT_DIR=\\?\c:\users\dev\wt1\target\debug\build\pkg\out`+"\n",
	), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if touches, err := depinfoTouchesWorkspace(extAndOutDirDep, []string{wsRoot}, []string{targetRoot}); err != nil || touches {
		t.Fatalf("Windows OUT_DIR inside targetRoots: touches=%t err=%v, want false/nil", touches, err)
	}

	envAssetDep := filepath.Join(dir, "win-asset.d")
	if err := os.WriteFile(envAssetDep, []byte("C:\\out\\ext.rlib: C:\\registry\\lib.rs\n# env-dep:ASSET_DIR=\\\\?\\c:\\users\\dev\\wt1\\assets\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if touches, err := depinfoTouchesWorkspace(envAssetDep, []string{wsRoot}, []string{targetRoot}); err != nil || !touches {
		t.Fatalf("Windows env-dep outside targetRoots: touches=%t err=%v, want true/nil", touches, err)
	}

	wsSrcDep := filepath.Join(dir, "win-src.d")
	if err := os.WriteFile(wsSrcDep, []byte("C:\\out\\app.rlib: c:/users/dev/wt1/src/lib.rs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if touches, err := depinfoTouchesWorkspace(wsSrcDep, []string{wsRoot}, []string{targetRoot}); err != nil || !touches {
		t.Fatalf("Windows workspace source: touches=%t err=%v, want true/nil", touches, err)
	}

	if !targetCachePathWithin(`\\?\c:\Users\Dev\wt1\target\x`, targetRoot) {
		t.Fatal("expected verbatim mixed-case Windows path inside targetRoot")
	}
	if targetCachePathWithin(`C:\Users\Dev\wt10\x`, wsRoot) {
		t.Fatal("expected sibling prefix wt10 NOT inside wt1")
	}

	repls := buildTargetRootReplacements([]string{targetRoot}, `C:\Users\Dev\wt2\target`)
	in := []byte(
		"verbatim=\\\\?\\c:\\users\\dev\\wt1\\target\\debug\\build\\p\\out\n" +
			"backslash=c:\\Users\\Dev\\wt1\\target\\debug\\build\\p\\out\\gen.rs\n" +
			"slash=C:/users/dev/wt1/target/debug/out/gen.rs\n" +
			"sibling=C:\\Users\\Dev\\wt10\\target\\keep\n",
	)
	got := string(replaceTargetRootRefs(in, repls))
	want := "verbatim=\\\\?\\C:\\Users\\Dev\\wt2\\target\\debug\\build\\p\\out\n" +
		"backslash=C:\\Users\\Dev\\wt2\\target\\debug\\build\\p\\out\\gen.rs\n" +
		"slash=C:/Users/Dev/wt2/target/debug/out/gen.rs\n" +
		"sibling=C:\\Users\\Dev\\wt10\\target\\keep\n"
	if got != want {
		t.Fatalf("replaceTargetRootRefs mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func initTestGitRepoWithCargo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("/target/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]\nname = \"ws-app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Cargo.lock"), []byte("# lock\nversion = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "lib.rs"), []byte("pub fn v() -> u32 { 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "init", "-b", "main")
	runGitTest(t, dir, "config", "user.email", "test@example.com")
	runGitTest(t, dir, "config", "user.name", "Test")
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-m", "initial")
	return dir
}

func seedSyntheticTarget(t *testing.T, wsRoot, targetRoot string, includeMarker bool) {
	t.Helper()
	prof := filepath.Join(targetRoot, "target", "debug")
	deps := filepath.Join(prof, "deps")
	buildDir := filepath.Join(prof, "build", "ext_dep-0123456789abcdef")
	fpExt := filepath.Join(prof, ".fingerprint", "ext_dep-0123456789abcdef")
	fpWs := filepath.Join(prof, ".fingerprint", "ws_app-fedcba9876543210")
	for _, d := range []string{deps, buildDir, fpExt, fpWs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	extSrc := filepath.Join(filepath.Dir(wsRoot), "external-cache", "ext_dep", "src", "lib.rs")
	_ = os.WriteFile(filepath.Join(targetRoot, "target", "CACHEDIR.TAG"), []byte("Signature: 8a477f597d28d172789f06886806bc55\n"), 0o644)
	_ = os.WriteFile(filepath.Join(deps, "ext_dep-0123456789abcdef.d"), []byte("/x/libext_dep.rlib: "+extSrc+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(deps, "libext_dep-0123456789abcdef.rlib"), []byte("rlib-ext"), 0o644)
	_ = os.WriteFile(filepath.Join(buildDir, "build-script-build"), []byte("bin"), 0o755)
	_ = os.WriteFile(filepath.Join(fpExt, "lib-ext_dep"), []byte("fp-ext"), 0o644)

	_ = os.WriteFile(filepath.Join(deps, "ws_app-fedcba9876543210.d"), []byte("/x/libws_app.rlib: "+filepath.Join(wsRoot, "src", "lib.rs")+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(deps, "libws_app-fedcba9876543210.rlib"), []byte("rlib-ws"), 0o644)
	_ = os.WriteFile(filepath.Join(fpWs, "lib-ws_app"), []byte("fp-ws"), 0o644)
	if includeMarker {
		_ = writeTargetCacheMarker(filepath.Join(targetRoot, "target"), targetCacheModeExt4)
	}
}

func runGitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	_ = runGitTestOut(t, dir, args...)
}

func runGitTestOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return string(out)
}
