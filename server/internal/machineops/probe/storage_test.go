package probe

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func testStorageDeps(t *testing.T) (storageDeps, string, string) {
	t.Helper()
	home := t.TempDir()
	dataDir := filepath.Join(home, ".persona")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 21, 15, 0, 0, 0, time.UTC)
	pct := 45.0
	deps := storageDeps{
		goos:    "linux",
		home:    home,
		dataDir: dataDir,
		getenv:  func(string) string { return "" },
		now:     func() time.Time { return now },
		mounts: func() ([]proto.MountStat, bool) {
			return []proto.MountStat{
				{Mount: "/", Device: "/dev/vda2", FSType: "ext4", UsedBytes: 50 << 30, AvailBytes: 50 << 30, TotalBytes: 100 << 30, UsedPercent: 50, InodesTotal: 1000, InodesUsed: 450, InodesFree: 550, InodesPercent: &pct},
			}, true
		},
		lookPath: func(string) (string, error) { return "", errors.New("not found") },
		runCmd:   func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("not called") },
		runningProcs: func(context.Context) (storageProcList, error) {
			return storageProcList{procs: []storageProcEntry{}, cmdlinesKnown: true}, nil
		},
		activeLogFiles: func(context.Context, []string) map[string]bool {
			return map[string]bool{}
		},
	}
	return deps, home, dataDir
}

func writeStorageFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCollectMachineStorage(t *testing.T) {
	deps, _, _ := testStorageDeps(t)
	rep := collectMachineStorage(deps)
	if !rep.Supported || rep.OS != "linux" || len(rep.Mounts) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.Mounts[0].Mount != "/" || rep.Mounts[0].InodesPercent == nil || *rep.Mounts[0].InodesPercent != 45 {
		t.Fatalf("unexpected mount: %+v", rep.Mounts[0])
	}
}

func TestCollectMachineStorageHotspotsCoversCategories(t *testing.T) {
	deps, home, dataDir := testStorageDeps(t)
	writeStorageFile(t, filepath.Join(home, ".cache", "go-build", "a.obj"), 2048)
	writeStorageFile(t, filepath.Join(home, ".cache", "pip", "wheel.whl"), 1024)
	writeStorageFile(t, filepath.Join(home, "go", "pkg", "mod", "cache.zip"), 4096)
	writeStorageFile(t, filepath.Join(home, ".npm", "_cacache", "tar.tgz"), 1536)
	writeStorageFile(t, filepath.Join(dataDir, "logs", "node.log"), 512)
	writeStorageFile(t, filepath.Join(dataDir, "logs", "node.log.1"), 1024)
	writeStorageFile(t, filepath.Join(dataDir, "backups", "snap-1.tar"), 3072)

	// Add a stale broken worktree under ~/.herdr/worktrees/repo/old-branch
	wtDir := filepath.Join(home, ".herdr", "worktrees", "repo", "old-branch")
	writeStorageFile(t, filepath.Join(wtDir, "payload.bin"), 2560)
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: /nonexistent/repo/.git/worktrees/old-branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Mock docker system df --format json
	deps.lookPath = func(bin string) (string, error) {
		if bin == "docker" {
			return "/usr/bin/docker", nil
		}
		return "", errors.New("missing")
	}
	deps.runCmd = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "docker" && len(args) >= 2 && args[0] == "system" && args[1] == "df" {
			return []byte(strings.Join([]string{
				`{"Type":"Images","TotalCount":"3","Active":"1","Size":"2GB","Reclaimable":"1GB (50%)"}`,
				`{"Type":"Build Cache","TotalCount":"10","Active":"0","Size":"500MB","Reclaimable":"500MB"}`,
			}, "\n")), nil
		}
		return nil, errors.New("unexpected cmd")
	}

	rep := collectMachineStorageHotspots(context.Background(), deps, proto.StorageHotspotsParams{TimeoutMS: 5000, MaxDepth: 4})
	if rep.Partial {
		t.Fatalf("expected non-partial scan, got partial")
	}
	byID := map[string]proto.StorageHotspotCategory{}
	for _, c := range rep.Categories {
		byID[c.ID] = c
	}
	if byID[proto.StorageCategoryGoBuild].Bytes != 2048 || !byID[proto.StorageCategoryGoBuild].Cleanable {
		t.Errorf("go-build = %+v", byID[proto.StorageCategoryGoBuild])
	}
	if byID[proto.StorageCategoryGoMod].Bytes != 4096 || !byID[proto.StorageCategoryGoMod].Cleanable {
		t.Errorf("go-mod = %+v", byID[proto.StorageCategoryGoMod])
	}
	if byID[proto.StorageCategoryNpmCache].Bytes != 1536 {
		t.Errorf("npm-cache = %+v", byID[proto.StorageCategoryNpmCache])
	}
	if byID[proto.StorageCategoryPipCache].Bytes != 1024 {
		t.Errorf("pip-cache = %+v", byID[proto.StorageCategoryPipCache])
	}
	if byID[proto.StorageCategoryPersonaLogs].Bytes != 1536 || byID[proto.StorageCategoryPersonaLogs].ReclaimableBytes != 1024 || !byID[proto.StorageCategoryPersonaLogs].Cleanable {
		t.Errorf("persona-logs = %+v", byID[proto.StorageCategoryPersonaLogs])
	}
	if byID[proto.StorageCategoryPersonaBackups].Bytes != 3072 || !byID[proto.StorageCategoryPersonaBackups].Cleanable {
		t.Errorf("persona-backups = %+v", byID[proto.StorageCategoryPersonaBackups])
	}
	if byID[proto.StorageCategoryUserCache].Cleanable {
		t.Errorf("user-cache must be advisory (cleanable=false)")
	}
	if byID[proto.StorageCategoryDocker].Bytes != 2_500_000_000 || !byID[proto.StorageCategoryDocker].Cleanable || byID[proto.StorageCategoryDocker].CleanupTargetID != proto.StorageTargetDockerBuildCache {
		t.Errorf("docker = %+v", byID[proto.StorageCategoryDocker])
	}
	wt := byID[proto.StorageCategoryGitWorktrees]
	if wt.ItemCount != 1 || wt.CleanupTargetID != proto.StorageTargetGitWorktreesPrune || !wt.Items[0].Stale {
		t.Errorf("git-worktrees = %+v", wt)
	}
}

func TestStorageHotspotsWhenProcessListUnavailable(t *testing.T) {
	deps, home, dataDir := testStorageDeps(t)
	goFile := filepath.Join(home, ".cache", "go-build", "build.o")
	npmFile := filepath.Join(home, ".npm", "_cacache", "tar.tgz")
	pipFile := filepath.Join(home, ".cache", "pip", "wheel.whl")
	backupFile := filepath.Join(dataDir, "backups", "old.tar")
	writeStorageFile(t, goFile, 2048)
	writeStorageFile(t, npmFile, 1024)
	writeStorageFile(t, pipFile, 512)
	writeStorageFile(t, backupFile, 4096)

	deps.runningProcs = func(context.Context) (storageProcList, error) {
		return storageProcList{}, errors.New("procfs unavailable")
	}

	// Hotspot scan must mark toolchain caches in_use when process state is unknown
	hotspots := collectMachineStorageHotspots(context.Background(), deps, proto.StorageHotspotsParams{TimeoutMS: 5000, MaxDepth: 4})
	for _, c := range hotspots.Categories {
		switch c.ID {
		case proto.StorageCategoryGoBuild, proto.StorageCategoryNpmCache, proto.StorageCategoryPipCache:
			if !c.InUse {
				t.Errorf("category %s should be marked in_use when process list is unavailable: %+v", c.ID, c)
			}
		case proto.StorageCategoryPersonaBackups:
			if c.InUse {
				t.Errorf("persona-backups should not depend on toolchain process list: %+v", c)
			}
		}
	}
}

type errAfterFirstLineReader struct {
	first string
	sent  bool
	err   error
}

func (r *errAfterFirstLineReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, r.first), nil
	}
	return 0, r.err
}

func TestReadRunningProcsCrossPlatformAndUnsupportedFailClosed(t *testing.T) {
	// Darwin ps -axo args= parsing (full paths, login shell dash, mixed case Python, node + npm-cli.js vs unrelated node)
	darwinRun := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "/bin/ps" || len(args) != 2 || args[0] != "-axo" || args[1] != "args=" {
			t.Fatalf("unexpected darwin cmd: %s %v", name, args)
		}
		return []byte(strings.Join([]string{
			"/opt/homebrew/bin/go build ./...",
			"-zsh",
			"/Library/Frameworks/Python.framework/Versions/3.12/Resources/Python.app/Contents/MacOS/Python -m pip install foo",
			"/usr/local/bin/node /app/dist/server.js --port 3000",
		}, "\n") + "\n"), nil
	}
	darwinList, err := readRunningProcsForOS(context.Background(), "darwin", darwinRun)
	if err != nil {
		t.Fatalf("darwin process enum failed: %v", err)
	}
	snap := storageProcSnapshot{procs: darwinList.procs, known: true, cmdlinesKnown: darwinList.cmdlinesKnown}
	if inUse, unknown := storageToolchainInUse([]string{"go", "gopls"}, snap); !inUse || unknown {
		t.Errorf("expected go in use on darwin, got inUse=%v unknown=%v", inUse, unknown)
	}
	if inUse, unknown := storageToolchainInUse([]string{"pip", "python"}, snap); !inUse || unknown {
		t.Errorf("expected python/pip in use on darwin, got inUse=%v unknown=%v", inUse, unknown)
	}
	// An unrelated node server must NOT block npm/npx cleanup.
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, snap); inUse || unknown {
		t.Errorf("unrelated node server should not mark npm/npx in use, got inUse=%v unknown=%v", inUse, unknown)
	}

	// Darwin ps with node invoking npm-cli.js MUST mark npm in use.
	darwinNpmRun := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte("/usr/local/bin/node --max-old-space-size=4096 /opt/homebrew/lib/node_modules/npm/bin/npm-cli.js install\n"), nil
	}
	darwinNpmList, err := readRunningProcsForOS(context.Background(), "darwin", darwinNpmRun)
	if err != nil {
		t.Fatalf("darwin npm process enum failed: %v", err)
	}
	if inUse, _ := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: darwinNpmList.procs, known: true, cmdlinesKnown: darwinNpmList.cmdlinesKnown}); !inUse {
		t.Errorf("expected node running npm-cli.js to mark npm in use on darwin")
	}

	// Darwin ps with spaces in node executable and npm-cli.js / npx-cli.js paths (unquoted & quoted)
	// MUST still detect npm/npx in use, while an unrelated node server with spaces in its path does NOT.
	darwinSpaceNpmRun := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte(strings.Join([]string{
			"/Users/alice/My Tools/bin/node --max-old-space-size=4096 /Users/alice/My Tools/lib/node_modules/npm/bin/npm-cli.js install",
		}, "\n") + "\n"), nil
	}
	darwinSpaceNpmList, err := readRunningProcsForOS(context.Background(), "darwin", darwinSpaceNpmRun)
	if err != nil {
		t.Fatalf("darwin space-path npm enum failed: %v", err)
	}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: darwinSpaceNpmList.procs, known: true, cmdlinesKnown: darwinSpaceNpmList.cmdlinesKnown}); !inUse || unknown {
		t.Errorf("expected darwin space-path node+npm-cli.js to mark npm in use, got inUse=%v unknown=%v", inUse, unknown)
	}

	darwinQuotedSpaceNpxRun := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte("\"/Users/alice/My Tools/bin/node\" \"/Users/alice/My Tools/lib/node_modules/npm/bin/npx-cli.js\" vitest\n"), nil
	}
	darwinQuotedNpxList, err := readRunningProcsForOS(context.Background(), "darwin", darwinQuotedSpaceNpxRun)
	if err != nil {
		t.Fatalf("darwin quoted space-path npx enum failed: %v", err)
	}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: darwinQuotedNpxList.procs, known: true, cmdlinesKnown: darwinQuotedNpxList.cmdlinesKnown}); !inUse || unknown {
		t.Errorf("expected darwin quoted space-path node+npx-cli.js to mark npx in use, got inUse=%v unknown=%v", inUse, unknown)
	}

	darwinSpaceServerRun := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte(strings.Join([]string{
			"/Applications/My Node App/Contents/MacOS/node /Applications/My Node App/Contents/Resources/server.js --port 3000",
			"/usr/bin/vim /Users/alice/My Tools/lib/node_modules/npm/bin/npm-cli.js",
		}, "\n") + "\n"), nil
	}
	darwinSpaceServerList, err := readRunningProcsForOS(context.Background(), "darwin", darwinSpaceServerRun)
	if err != nil {
		t.Fatalf("darwin space-path server enum failed: %v", err)
	}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: darwinSpaceServerList.procs, known: true, cmdlinesKnown: darwinSpaceServerList.cmdlinesKnown}); inUse || unknown {
		t.Errorf("unrelated darwin node server / vim with space paths should not mark npm/npx in use, got inUse=%v unknown=%v", inUse, unknown)
	}

	// Darwin ps output containing a >64 KiB command line BEFORE an active npm process
	// MUST parse completely without truncating or omitting the trailing npm process.
	hugeLine := "/usr/bin/python3 " + strings.Repeat("a", 80*1024)
	darwinHugeRun := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte(hugeLine + "\n/usr/local/bin/node /opt/homebrew/lib/node_modules/npm/bin/npm-cli.js ci\n"), nil
	}
	darwinHugeList, err := readRunningProcsForOS(context.Background(), "darwin", darwinHugeRun)
	if err != nil {
		t.Fatalf("darwin >64KiB ps output parse failed: %v", err)
	}
	if len(darwinHugeList.procs) != 2 {
		t.Fatalf("expected 2 processes after >64KiB line, got %d", len(darwinHugeList.procs))
	}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: darwinHugeList.procs, known: true, cmdlinesKnown: darwinHugeList.cmdlinesKnown}); !inUse || unknown {
		t.Errorf("expected npm after >64KiB line to be detected, got inUse=%v unknown=%v", inUse, unknown)
	}

	// parsePSArgsLines must propagate reader errors rather than returning partial output.
	if _, err := parsePSArgsLines(&errAfterFirstLineReader{first: "/opt/homebrew/bin/go version\n", err: errors.New("read failed")}); err == nil {
		t.Fatal("expected parsePSArgsLines to propagate reader error")
	}

	// Darwin ps failure must fail closed
	if _, err := readRunningProcsForOS(context.Background(), "darwin", func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("ps failed")
	}); err == nil {
		t.Fatal("expected error when darwin ps fails")
	}

	// Windows PowerShell Win32_Process CSV with full command lines:
	// - Detects node.exe running npm-cli.js (including quoted paths with spaces)
	// - Allows cleanup when only an unrelated node.exe server is running with a known CommandLine
	winCimNpmRun := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") != "pwsh" {
			t.Fatalf("unexpected windows cmd: %s", name)
		}
		return []byte(strings.Join([]string{
			`"Name","CommandLine"`,
			`"go.exe","""C:\Program Files\Go\bin\go.exe"" test ./..."`,
			`"python3.12.exe","""C:\Python312\python3.12.exe"" -m pip install wheel"`,
			`"node.exe","""C:\Program Files\nodejs\node.exe"" ""C:\Program Files\nodejs\node_modules\npm\bin\npm-cli.js"" install"`,
		}, "\r\n") + "\r\n"), nil
	}
	winNpmList, err := readRunningProcsForOS(context.Background(), "windows", winCimNpmRun)
	if err != nil {
		t.Fatalf("windows CIM process enum failed: %v", err)
	}
	winNpmSnap := storageProcSnapshot{procs: winNpmList.procs, known: true, cmdlinesKnown: winNpmList.cmdlinesKnown}
	if inUse, unknown := storageToolchainInUse([]string{"go"}, winNpmSnap); !inUse || unknown {
		t.Errorf("expected go in use on windows CIM, got inUse=%v unknown=%v", inUse, unknown)
	}
	if inUse, unknown := storageToolchainInUse([]string{"python"}, winNpmSnap); !inUse || unknown {
		t.Errorf("expected python3.12 in use on windows CIM, got inUse=%v unknown=%v", inUse, unknown)
	}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, winNpmSnap); !inUse || unknown {
		t.Errorf("expected Windows node.exe running npm-cli.js to mark npm in use, got inUse=%v unknown=%v", inUse, unknown)
	}

	// Windows PowerShell Win32_Process with only an unrelated node.exe server (readable CommandLine):
	// npm/npx is NOT in use.
	winCimServerRun := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") != "pwsh" {
			t.Fatalf("unexpected windows cmd: %s", name)
		}
		return []byte(strings.Join([]string{
			`"Name","CommandLine"`,
			`"node.exe","""C:\Program Files\nodejs\node.exe"" ""C:\srv\my app\server.js"" --port 3000"`,
		}, "\r\n") + "\r\n"), nil
	}
	winSrvList, err := readRunningProcsForOS(context.Background(), "windows", winCimServerRun)
	if err != nil {
		t.Fatalf("windows CIM unrelated node enum failed: %v", err)
	}
	winSrvSnap := storageProcSnapshot{procs: winSrvList.procs, known: true, cmdlinesKnown: winSrvList.cmdlinesKnown}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, winSrvSnap); inUse || unknown {
		t.Errorf("unrelated Windows node.exe server should not block npm cleanup, got inUse=%v unknown=%v", inUse, unknown)
	}

	// Windows PowerShell Win32_Process where a node.exe process has an empty/unreadable CommandLine
	// (e.g. elevated process): MUST fail closed for npm/npx.
	winCimEmptyNodeCmd := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte(strings.Join([]string{
			`"Name","CommandLine"`,
			`"go.exe","""C:\Go\bin\go.exe"" version"`,
			`"node.exe",""`,
		}, "\r\n") + "\r\n"), nil
	}
	winElevatedList, err := readRunningProcsForOS(context.Background(), "windows", winCimEmptyNodeCmd)
	if err != nil {
		t.Fatalf("windows CIM elevated node enum failed: %v", err)
	}
	winElevatedSnap := storageProcSnapshot{procs: winElevatedList.procs, known: true, cmdlinesKnown: winElevatedList.cmdlinesKnown}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, winElevatedSnap); !inUse || !unknown {
		t.Errorf("Windows node.exe with unreadable CommandLine must fail closed for npm/npx, got inUse=%v unknown=%v", inUse, unknown)
	}

	// Windows fallback to image-name-only tasklist CSV when PowerShell fails:
	// - go/python still detected accurately by image name
	// - npm/npx MUST fail closed (inUse=true, unknown=true) because command lines are unavailable
	winTasklistFallback := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") == "pwsh" {
			return nil, errors.New("powershell unavailable")
		}
		if name != "tasklist" {
			t.Fatalf("unexpected windows fallback cmd: %s", name)
		}
		return []byte("\"go.exe\",\"1234\",\"Console\",\"1\",\"10,000 K\"\n\"python3.12.exe\",\"5678\",\"Console\",\"1\",\"20,000 K\"\n"), nil
	}
	winFallbackList, err := readRunningProcsForOS(context.Background(), "windows", winTasklistFallback)
	if err != nil {
		t.Fatalf("windows tasklist fallback failed: %v", err)
	}
	if winFallbackList.cmdlinesKnown {
		t.Fatalf("expected tasklist fallback to report cmdlinesKnown=false")
	}
	winFallbackSnap := storageProcSnapshot{procs: winFallbackList.procs, known: true, cmdlinesKnown: winFallbackList.cmdlinesKnown}
	if inUse, unknown := storageToolchainInUse([]string{"go"}, winFallbackSnap); !inUse || unknown {
		t.Errorf("expected go in use on windows tasklist fallback, got inUse=%v unknown=%v", inUse, unknown)
	}
	if inUse, unknown := storageToolchainInUse([]string{"python"}, winFallbackSnap); !inUse || unknown {
		t.Errorf("expected python3.12 in use on windows tasklist fallback, got inUse=%v unknown=%v", inUse, unknown)
	}
	if inUse, unknown := storageToolchainInUse([]string{"npm", "npx"}, winFallbackSnap); !inUse || !unknown {
		t.Errorf("image-name-only tasklist fallback MUST fail closed for npm/npx, got inUse=%v unknown=%v", inUse, unknown)
	}

	// Unsupported OS must return an error so cleanup fails closed
	if _, err := readRunningProcsForOS(context.Background(), "plan9", nil); err == nil {
		t.Fatal("expected unsupported OS to return an error")
	}
}

func TestGuardStorageDirAnyRootMultiRootBehavior(t *testing.T) {
	base := t.TempDir()
	missingRoot := filepath.Join(base, "missing-root")
	realRoot := filepath.Join(base, "real-root")
	target := filepath.Join(realRoot, "backups")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Earlier candidate root missing (or broken symlink) must NOT stop searching later roots.
	danglingRoot := filepath.Join(base, "dangling-root")
	if err := os.Symlink(filepath.Join(base, "no-such-dir"), danglingRoot); err != nil {
		t.Fatal(err)
	}
	got, err := guardStorageDirAnyRoot([]string{missingRoot, danglingRoot, realRoot}, target)
	if err != nil {
		t.Fatalf("guardStorageDirAnyRoot failed when later root matched: %v", err)
	}
	wantReal, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if got != wantReal {
		t.Fatalf("got %q, want %q", got, wantReal)
	}

	// 2. If an earlier root shares a prefix and returns fs.ErrNotExist (e.g. root itself missing)
	// while a later root matches via symlinked/real parent, the later root still succeeds;
	// and when a target inside dataDir (outside home) does not exist, ErrNotExist is preserved
	// instead of being overwritten by home's errStorageOutsideRoot.
	outsideDataDir := t.TempDir()
	home := t.TempDir()
	missingDevBackups := filepath.Join(outsideDataDir, "update", "development-backups")
	_, err = guardStorageDirAnyRoot([]string{outsideDataDir, home}, missingDevBackups)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected fs.ErrNotExist for missing subdir under dataDir with separate home root, got: %v", err)
	}

	// 3. Symlink escape across multiple roots must still return errStorageOutsideRoot (not ErrNotExist).
	outside := t.TempDir()
	symTarget := filepath.Join(realRoot, "escape")
	if err := os.Symlink(outside, symTarget); err != nil {
		t.Fatal(err)
	}
	if _, err := guardStorageDirAnyRoot([]string{missingRoot, realRoot}, symTarget); !errors.Is(err, errStorageOutsideRoot) {
		t.Fatalf("expected errStorageOutsideRoot for symlink escape, got %v", err)
	}
}

func TestNpmCacheResolutionAndCmdlineInUseDetection(t *testing.T) {
	// 1. npm_config_cache pointing directly to a flat cache root (no _cacache child) is honored directly.
	deps, home, _ := testStorageDeps(t)
	flatNpmCache := filepath.Join(home, "custom-npm-cache")
	flatFile := filepath.Join(flatNpmCache, "content-v2.bin")
	writeStorageFile(t, flatFile, 4096)
	deps.getenv = func(k string) string {
		if k == "npm_config_cache" {
			return flatNpmCache
		}
		return ""
	}
	// Unrelated long-running node server must NOT block npm cache cleanup.
	deps.runningProcs = func(context.Context) (storageProcList, error) {
		return storageProcList{
			procs: []storageProcEntry{
				{comm: "node", args: []string{"/usr/bin/node", "/srv/app/server.js", "--port", "8080"}, cmdlineKnown: true},
			},
			cmdlinesKnown: true,
		}, nil
	}

	rep := collectMachineStorageHotspots(context.Background(), deps, proto.StorageHotspotsParams{TimeoutMS: 5000, MaxDepth: 4})
	var npmCat proto.StorageHotspotCategory
	for _, c := range rep.Categories {
		if c.ID == proto.StorageCategoryNpmCache {
			npmCat = c
			break
		}
	}
	if npmCat.Bytes != 4096 || npmCat.InUse || !npmCat.Cleanable {
		t.Fatalf("expected flat npm_config_cache cleanable & not in_use, got %+v", npmCat)
	}

	// 3. npm_config_cache already ending in _cacache must not double-append _cacache.
	directCacache := filepath.Join(home, "explicit-npm", "_cacache")
	if got := resolveNpmCacheDir(home, directCacache); got != directCacache {
		t.Fatalf("resolveNpmCacheDir(%q) = %q, want %q", directCacache, got, directCacache)
	}

	// 3b. If `_cacache` is a symlink, resolveNpmCacheDir must return `_cacache` so guardStorageDir
	// rejects it instead of falling back to and wiping the parent cache root and sibling files.
	symRoot := filepath.Join(home, "symlinked-npm")
	symSibling := filepath.Join(symRoot, "npmrc-sibling.txt")
	writeStorageFile(t, symSibling, 256)
	realTarget := filepath.Join(home, "real-npm-store")
	realTargetFile := filepath.Join(realTarget, "blob.bin")
	writeStorageFile(t, realTargetFile, 1024)
	if err := os.Symlink(realTarget, filepath.Join(symRoot, "_cacache")); err != nil {
		t.Fatal(err)
	}
	if got := resolveNpmCacheDir(home, symRoot); got != filepath.Join(symRoot, "_cacache") {
		t.Fatalf("symlinked _cacache resolved to %q, want %q", got, filepath.Join(symRoot, "_cacache"))
	}
	// 3c. If `_cacache` is a regular file (non-directory), resolveNpmCacheDir must also return
	// `_cacache` so guardStorageDir rejects it without touching parent sibling files.
	fileRoot := filepath.Join(home, "file-cacache-npm")
	fileSibling := filepath.Join(fileRoot, "sibling.txt")
	cacacheFile := filepath.Join(fileRoot, "_cacache")
	writeStorageFile(t, fileSibling, 256)
	writeStorageFile(t, cacacheFile, 64)
	if got := resolveNpmCacheDir(home, fileRoot); got != cacacheFile {
		t.Fatalf("regular-file _cacache resolved to %q, want %q", got, cacacheFile)
	}
	// 4. Linux /proc cmdline parsing: detects node running npm-cli.js / npx-cli.js / env npm / process.title "npm install"
	// while ignoring unrelated node processes.
	procDir := t.TempDir()
	writeProc := func(pid, comm string, cmdline []byte) {
		t.Helper()
		dir := filepath.Join(procDir, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if cmdline != nil {
			if err := os.WriteFile(filepath.Join(dir, "cmdline"), cmdline, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Unrelated node process only -> NOT in use
	writeProc("100", "node", []byte("/usr/bin/node\x00/home/dev/server.js\x00--npm-like-flag\x00"))
	procs, err := readLinuxProcs(procDir)
	if err != nil {
		t.Fatalf("readLinuxProcs failed: %v", err)
	}
	if inUse, _ := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: procs.procs, known: true, cmdlinesKnown: procs.cmdlinesKnown}); inUse {
		t.Fatalf("unrelated node process should not mark npm/npx in use")
	}

	// Add node running npm-cli.js with comm="node" -> MUST be in use
	writeProc("101", "node", []byte("/usr/bin/node20\x00--max-old-space-size=4096\x00/usr/lib/node_modules/npm/bin/npm-cli.js\x00install\x00"))
	procs, err = readLinuxProcs(procDir)
	if err != nil {
		t.Fatalf("readLinuxProcs failed: %v", err)
	}
	if inUse, _ := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: procs.procs, known: true, cmdlinesKnown: procs.cmdlinesKnown}); !inUse {
		t.Fatalf("expected node20 running npm-cli.js to mark npm in use")
	}

	// Test npx-cli.js via /usr/bin/env node
	procDir2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procDir2, "201"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(procDir2, "201", "comm"), []byte("env\n"), 0o644)
	_ = os.WriteFile(filepath.Join(procDir2, "201", "cmdline"), []byte("/usr/bin/env\x00NODE_ENV=dev\x00node\x00/opt/node/lib/node_modules/npm/bin/npx-cli.js\x00tsc\x00"), 0o644)
	procs2, err := readLinuxProcs(procDir2)
	if err != nil {
		t.Fatalf("readLinuxProcs failed: %v", err)
	}
	if inUse, _ := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: procs2.procs, known: true, cmdlinesKnown: procs2.cmdlinesKnown}); !inUse {
		t.Fatalf("expected env node npx-cli.js to mark npx in use")
	}

	// Test process.title overwriting argv[0] & truncated 15-char comm ("npm install --n")
	procDir3 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procDir3, "301"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(procDir3, "301", "comm"), []byte("npm install --n\n"), 0o644)
	_ = os.WriteFile(filepath.Join(procDir3, "301", "cmdline"), []byte("npm install --no-audit\x00"), 0o644)
	procs3, err := readLinuxProcs(procDir3)
	if err != nil {
		t.Fatalf("readLinuxProcs failed: %v", err)
	}
	if inUse, _ := storageToolchainInUse([]string{"npm", "npx"}, storageProcSnapshot{procs: procs3.procs, known: true, cmdlinesKnown: procs3.cmdlinesKnown}); !inUse {
		t.Fatalf("expected npm process.title to mark npm in use")
	}
}

func TestParseHumanBytes(t *testing.T) {
	cases := map[string]int64{
		"0B":            0,
		"512kB":         512_000,
		"12.5MB (100%)": 12_500_000,
		"2GB":           2_000_000_000,
		"1.5GiB (50%)":  1610612736,
		"bad":           0,
	}
	for in, want := range cases {
		if got := ParseHumanBytes(in); got != want {
			t.Errorf("ParseHumanBytes(%q) = %d, want %d", in, got, want)
		}
	}
}
