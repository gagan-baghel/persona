package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	localws "github.com/nwverse/persona/server/internal/taskworkspace/local"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

func TestRepositoryReferenceTransportsForMirrorAndWorkspace(t *testing.T) {
	const ssh = "ssh://git@code.example.test:2222/Team/App.git"
	identity, err := repository.Parse(ssh, repository.ReferenceProvider)
	if err != nil {
		t.Fatal(err)
	}
	n := &Node{}
	for _, tc := range []struct {
		transport string
		allowed   bool
	}{
		{ssh, true},
		{identity.CanonicalURL, true},
		{"https://code.example.test/Team/Other", false},
		{"ssh://other@code.example.test:2222/Team/App.git", false},
		{identity.CanonicalURL + "?token=secret", false},
	} {
		if got := n.localWorkspace().RepositorySourceAllowed(identity, tc.transport); got != tc.allowed {
			t.Errorf("mirror transport %q: allowed %v, want %v", tc.transport, got, tc.allowed)
		}
	}
}

func repoMirrorCall[R any](t *testing.T, n *Node, method string, req any) R {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := n.handle(t.Context(), method, raw)
	if err != nil {
		t.Fatalf("%s failed: %v", method, err)
	}
	return out.(R)
}

func testRepoIdentity(t *testing.T, name string) repository.Identity {
	t.Helper()
	id, err := repository.Parse("https://github.com/example/"+name, "")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRepoMirrorEnsureTTLPruneStatusAndRemove(t *testing.T) {
	home := workspaceTemp(t)
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var fetchCalls atomic.Int32
	n := &Node{
		home: home,
		dir:  filepath.Join(home, ".persona"),
		workspaceState: localws.MirrorState(func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}, func(_ context.Context, _ string) error { fetchCalls.Add(1); return nil }),
	}

	// Create a local remote repo plus an unrelated user checkout under ~/workspace/myrepo.
	remote := workspaceRemote(t, "main")
	userCheckout := filepath.Join(home, "workspace", "myrepo")
	if err := os.MkdirAll(userCheckout, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userCheckout, "untracked.txt"), []byte("user-owned"), 0600); err != nil {
		t.Fatal(err)
	}
	initialHead := strings.TrimSpace(workspaceGit(t, remote, "rev-parse", "HEAD"))
	workspaceGit(t, remote, "checkout", "-b", "temp-branch")
	if err := os.WriteFile(filepath.Join(remote, "temp.txt"), []byte("temp"), 0600); err != nil {
		t.Fatal(err)
	}
	workspaceGit(t, remote, "add", ".")
	workspaceGit(t, remote, "commit", "-m", "Temp branch")
	workspaceGit(t, remote, "checkout", "main")

	req := repository.MirrorEnsureRequest{
		RepoID:     "repo_web",
		Identity:   testRepoIdentity(t, "web"),
		CloneURL:   remote,
		TTLSeconds: 300,
	}

	// 1. Initial ensure initializes bare mirror strictly under ~/.persona/repos/repo_web.git.
	first := repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, req)
	wantPath := filepath.Join(n.dir, "repos", "repo_web.git")
	if !first.Exists || !first.Fetched || first.Path != wantPath || first.DefaultRef != "refs/heads/main" || first.HeadCommit != initialHead || first.DiskBytes != 0 {
		t.Fatalf("unexpected initial ensure: %+v", first)
	}
	if fetchCalls.Load() != 1 {
		t.Fatalf("expected 1 fetch call, got %d", fetchCalls.Load())
	}
	if strings.TrimSpace(workspaceGit(t, wantPath, "rev-parse", "--verify", "refs/heads/temp-branch")) == "" {
		t.Fatal("mirror did not fetch temp-branch")
	}

	// Verify ~/.persona/repos/ is protected from remote file-browsing APIs.
	if err := n.offLimits(wantPath); err == nil {
		t.Fatal("expected ~/.persona/repos mirror path to be off-limits")
	}

	// 2. Advance remote and delete temp-branch; ensure within TTL skips fetch.
	workspaceGit(t, remote, "branch", "-D", "temp-branch")
	if err := os.WriteFile(filepath.Join(remote, "file.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workspaceGit(t, remote, "add", ".")
	workspaceGit(t, remote, "commit", "-m", "Second commit")
	secondHead := strings.TrimSpace(workspaceGit(t, remote, "rev-parse", "HEAD"))

	mu.Lock()
	now = now.Add(2 * time.Minute)
	mu.Unlock()
	fresh := repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, req)
	if fresh.Fetched || fresh.SkippedReason != "ttl_fresh" || fresh.HeadCommit != initialHead || fresh.DiskBytes != 0 {
		t.Fatalf("expected ttl_fresh hit, got %+v", fresh)
	}
	if fetchCalls.Load() != 1 {
		t.Fatalf("expected still 1 fetch call within TTL, got %d", fetchCalls.Load())
	}

	// Change the default branch while leaving the old default's ref intact.
	workspaceGit(t, remote, "checkout", "-b", "main-next")
	workspaceGit(t, remote, "commit", "--allow-empty", "-m", "Advance new default")
	newHead := strings.TrimSpace(workspaceGit(t, remote, "rev-parse", "HEAD"))
	// 3. A warm refresh follows the new default and prunes temp-branch.
	mu.Lock()
	now = now.Add(4 * time.Minute)
	mu.Unlock()
	refreshed := repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, req)
	if !refreshed.Fetched || refreshed.DefaultRef != "refs/heads/main-next" || refreshed.HeadCommit != newHead || refreshed.SkippedReason != "" {
		t.Fatalf("expected refreshed mirror, got %+v", refreshed)
	}
	if fetchCalls.Load() != 2 {
		t.Fatalf("expected 2 fetch calls after TTL expiry, got %d", fetchCalls.Load())
	}
	if old := strings.TrimSpace(workspaceGit(t, wantPath, "rev-parse", "refs/heads/main")); old != secondHead {
		t.Fatalf("old default %s should still be cached at %s", old, secondHead)
	}
	if _, err := managedworkspace.ReadGit(t.Context(), wantPath, "rev-parse", "--verify", "refs/heads/temp-branch"); err == nil {
		t.Fatal("expected git fetch --prune to delete temp-branch in mirror")
	}

	// 4. Force bypasses TTL even at same timestamp.
	forceReq := req
	forceReq.Force = true
	forced := repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, forceReq)
	if !forced.Fetched || fetchCalls.Load() != 3 {
		t.Fatalf("expected forced fetch (calls=%d): %+v", fetchCalls.Load(), forced)
	}

	// 5. Status reports single mirror and aggregate disk usage.
	single := repoMirrorCall[repository.MirrorStatusResponse](t, n, repository.MethodRepoMirrorStatus, repository.MirrorStatusRequest{RepoID: "repo_web"})
	if single.Mirror == nil || !single.Mirror.Exists || single.Mirror.DefaultRef != "refs/heads/main-next" || single.Mirror.HeadCommit != newHead || single.TotalDiskBytes <= 0 {
		t.Fatalf("unexpected single status: %+v", single)
	}
	all := repoMirrorCall[repository.MirrorStatusResponse](t, n, repository.MethodRepoMirrorStatus, repository.MirrorStatusRequest{})
	if len(all.Mirrors) != 1 || all.Mirrors[0].RepoID != "repo_web" || all.TotalDiskBytes != single.TotalDiskBytes {
		t.Fatalf("unexpected list status: %+v", all)
	}

	// 6. Both removals preserve the lock file that an existing waiter opened.
	lockPath := filepath.Join(n.dir, "repos", "repo_web.lock")
	lockBefore, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	removed := repoMirrorCall[repository.MirrorRemoveResponse](t, n, repository.MethodRepoMirrorRemove, repository.MirrorRemoveRequest{RepoID: "repo_web"})
	if !removed.Removed || removed.FreedBytes <= 0 {
		t.Fatalf("unexpected remove response: %+v", removed)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Fatalf("mirror directory still exists: %v", err)
	}
	// Idempotent second remove.
	removedAgain := repoMirrorCall[repository.MirrorRemoveResponse](t, n, repository.MethodRepoMirrorRemove, repository.MirrorRemoveRequest{RepoID: "repo_web"})
	if removedAgain.Removed || removedAgain.FreedBytes != 0 {
		t.Fatalf("expected idempotent remove, got %+v", removedAgain)
	}
	if lockAfter, err := os.Stat(lockPath); err != nil || !os.SameFile(lockBefore, lockAfter) {
		t.Fatalf("mirror removal replaced its lock file: %v", err)
	}
	// User workspace untouched.
	data, err := os.ReadFile(filepath.Join(userCheckout, "untracked.txt"))
	if err != nil || string(data) != "user-owned" {
		t.Fatalf("user checkout modified: %q %v", data, err)
	}
}

func TestRepoMirrorFetchDeadlines(t *testing.T) {
	home := workspaceTemp(t)
	remote := workspaceRemote(t, "main")
	var remaining time.Duration
	n := &Node{
		home: home,
		dir:  filepath.Join(home, ".persona"),
		workspaceState: localws.MirrorState(nil, func(ctx context.Context, _ string) error {
			deadline, _ := ctx.Deadline()
			remaining = time.Until(deadline)
			return nil
		}),
	}
	for _, tc := range []struct {
		name, repoID string
		override     time.Duration
		min, max     time.Duration
	}{
		{"cold creation", "repo_web", 0, 9 * time.Minute, 10 * time.Minute},
		{"incremental refresh", "repo_web", 0, time.Minute, 2 * time.Minute},
		{"cold override", "repo_api", 30 * time.Second, 20 * time.Second, 30 * time.Second},
		{"incremental override", "repo_api", 30 * time.Second, 20 * time.Second, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n.workspaceState.SetMirrorFetchTimeout(tc.override)
			info := repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, repository.MirrorEnsureRequest{
				RepoID:   repository.RepositoryID(tc.repoID),
				Identity: testRepoIdentity(t, "web"),
				CloneURL: remote,
				Force:    true,
			})
			if !info.Fetched || remaining < tc.min || remaining > tc.max {
				t.Fatalf("fetch with %v remaining, want a completed fetch with deadline in [%v, %v]", remaining, tc.min, tc.max)
			}
		})
	}
}

func TestRepoMirrorValidationRejectsTraversalAndSymlinks(t *testing.T) {
	home := workspaceTemp(t)
	n := &Node{home: home, dir: filepath.Join(home, ".persona")}
	remote := workspaceRemote(t, "main")

	for _, badID := range []string{"", "../escape", "a/b", "CON", "repo..bad", ".hidden"} {
		if _, err := n.localWorkspace().RepoMirrorEnsureRPC(t.Context(), repository.MirrorEnsureRequest{
			RepoID:   repository.RepositoryID(badID),
			Identity: testRepoIdentity(t, "web"),
			CloneURL: remote,
		}); err == nil {
			t.Errorf("expected invalid repo_id %q to fail ensure", badID)
		}
		if _, err := n.localWorkspace().RepoMirrorRemoveRPC(t.Context(), repository.MirrorRemoveRequest{RepoID: repository.RepositoryID(badID)}); err == nil {
			t.Errorf("expected invalid repo_id %q to fail remove", badID)
		}
	}

	// Symlinked repos root is rejected.
	outside := workspaceTemp(t)
	if err := os.MkdirAll(n.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(n.dir, "repos")); err != nil {
		t.Fatal(err)
	}
	if _, err := n.localWorkspace().RepoMirrorEnsureRPC(t.Context(), repository.MirrorEnsureRequest{
		RepoID:   "repo_web",
		Identity: testRepoIdentity(t, "web"),
		CloneURL: remote,
	}); err == nil {
		t.Fatal("expected symlinked repos directory to be rejected")
	}
}

func TestBackendWorkspacePreparationLeveragesManagedMirror(t *testing.T) {
	home := workspaceTemp(t)
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	var fetchCalls atomic.Int32
	n := &Node{
		home: home,
		dir:  filepath.Join(home, ".persona"),
		workspaceState: localws.MirrorState(func() time.Time { return now },
			func(_ context.Context, _ string) error {
				fetchCalls.Add(1)
				return nil
			}),
	}

	remote := workspaceRemote(t, "trunk")
	head := strings.TrimSpace(workspaceGit(t, remote, "rev-parse", "HEAD"))

	// Pre-populate the managed mirror for repo "web".
	info := repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, repository.MirrorEnsureRequest{
		RepoID:   "web",
		Identity: testRepoIdentity(t, "web"),
		CloneURL: remote,
	})
	if !info.Exists || !info.Fetched || fetchCalls.Load() != 1 {
		t.Fatalf("unexpected pre-ensure: %+v", info)
	}

	// Prepare a backend workspace with MirrorRepos=["web"] while mirror is fresh within TTL:
	// should NOT perform another remote fetch (fetchCalls remains 1), and should create a
	// self-contained worktree pointing origin at the real remote with zero alternates.
	plan := workspacePlan(t, home, repository.LayoutRoot, remote)
	req := taskworkspace.Request{
		WorkspaceID: "ws_mirror",
		OperationID: "op_mirror",
		Plan:        plan,
		MirrorRepos: []string{"web"},
		UseID:       "use_active",
	}
	result := workspaceCall(t, n, "prepare", req)
	if result.State != "ready" || len(result.Repositories) != 1 {
		t.Fatalf("prepare failed: %+v", result)
	}
	if fetchCalls.Load() != 1 {
		t.Fatalf("expected TTL-fresh mirror reuse without extra remote fetch, got %d fetches", fetchCalls.Load())
	}
	if got := result.MirrorSyncResults; len(got) != 1 || got[0].Fetched || got[0].SkippedReason != "ttl_fresh" ||
		got[0].HeadCommit != head || !got[0].LastSyncedAt.Equal(info.LastSyncedAt) {
		t.Fatalf("prepare lost the mirror observation: %+v", got)
	}
	repo := result.Repositories[0]
	if repo.ResolvedCommit != head || repo.ResolvedRef != "refs/heads/trunk" ||
		repo.SeedKind != repository.WorkspaceSeedMirror || repo.SeedSource != info.Path {
		t.Fatalf("unexpected resolved repo: %+v", repo)
	}
	// Verify remote.origin.url points to the real remote, not ~/.persona/repos/.
	originURL := strings.TrimSpace(workspaceGit(t, repo.Path, "config", "--get", "remote.origin.url"))
	if originURL != remote {
		t.Fatalf("expected origin=%q, got %q", remote, originURL)
	}
	// Verify no objects/info/alternates file exists (workspace remains self-contained).
	if _, err := os.Stat(filepath.Join(repo.CommonDir, "objects", "info", "alternates")); !os.IsNotExist(err) {
		t.Fatalf("expected no alternates file, err=%v", err)
	}
	if acquired := workspaceCall(t, n, "acquire", req); acquired.Error != nil || len(acquired.Uses) != 1 {
		t.Fatalf("acquire failed: %+v", acquired)
	}
	removed := repoMirrorCall[repository.MirrorRemoveResponse](t, n, repository.MethodRepoMirrorRemove, repository.MirrorRemoveRequest{RepoID: "web"})
	if !removed.Removed {
		t.Fatalf("mirror removal failed: %+v", removed)
	}
	if _, err := os.Stat(info.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mirror still exists: %v", err)
	}
	inspected := workspaceCall(t, n, "inspect", req)
	if inspected.Error != nil || inspected.Repositories[0].CurrentHead != head || len(inspected.MirrorSyncResults) != 0 {
		t.Fatalf("inspect after mirror removal failed: %+v", inspected)
	}
	workspaceGit(t, repo.Path, "-c", "user.name=Example", "-c", "user.email=me@example.com", "commit", "--allow-empty", "-m", "Work after mirror removal")
	committed := strings.TrimSpace(workspaceGit(t, repo.Path, "rev-parse", "HEAD"))
	workspaceGit(t, repo.Path, "push", "-u", "origin", repo.TaskBranch)
	if pushed := strings.TrimSpace(workspaceGit(t, remote, "rev-parse", "refs/heads/"+repo.TaskBranch)); pushed != committed || committed == head {
		t.Fatalf("upstream branch = %s, want new commit %s", pushed, committed)
	}
	if got := workspaceCall(t, n, "inspect", req); got.Error != nil || got.Repositories[0].CurrentHead != committed {
		t.Fatalf("inspection did not observe committed work: %+v", got)
	}
}

func TestBackendWorkspaceMirrorForceRefreshesMissingRef(t *testing.T) {
	home := workspaceTemp(t)
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	var fetchCalls atomic.Int32
	n := &Node{
		home: home,
		dir:  filepath.Join(home, ".persona"),
		workspaceState: localws.MirrorState(func() time.Time { return now },
			func(_ context.Context, _ string) error {
				fetchCalls.Add(1)
				return nil
			}),
	}

	remote := workspaceRemote(t, "main")
	// Populate mirror before new feature branch exists.
	_ = repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, repository.MirrorEnsureRequest{
		RepoID:   "web",
		Identity: testRepoIdentity(t, "web"),
		CloneURL: remote,
	})
	if fetchCalls.Load() != 1 {
		t.Fatalf("expected 1 fetch, got %d", fetchCalls.Load())
	}

	// Push a brand-new branch on remote while mirror is still within TTL.
	workspaceGit(t, remote, "checkout", "-b", "release/v2")
	if err := os.WriteFile(filepath.Join(remote, "v2.txt"), []byte("release\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workspaceGit(t, remote, "add", ".")
	workspaceGit(t, remote, "commit", "-m", "Release v2")
	v2Head := strings.TrimSpace(workspaceGit(t, remote, "rev-parse", "HEAD"))
	workspaceGit(t, remote, "checkout", "main")

	plan := workspacePlanWithRef(t, home, remote, repository.RequestedRef{Kind: "branch", Value: "release/v2"})

	req := taskworkspace.Request{
		WorkspaceID: "ws_mirror_ref",
		OperationID: "op_mirror_ref",
		Plan:        plan,
		MirrorRepos: []string{"web"},
	}
	result := workspaceCall(t, n, "prepare", req)
	if result.State != "ready" || result.Repositories[0].ResolvedCommit != v2Head {
		t.Fatalf("expected mirror force-refresh to resolve new branch commit %s, got %+v", v2Head, result)
	}
	if fetchCalls.Load() != 2 {
		t.Fatalf("expected 1 initial fetch + 1 force refresh for missing branch, got %d", fetchCalls.Load())
	}
	if got := result.MirrorSyncResults; len(got) != 1 || !got[0].Fetched || got[0].Error != "" {
		t.Fatalf("prepare did not report the refresh after a TTL miss: %+v", got)
	}
}

func TestBackendWorkspaceReportsMirrorFailureWithDirectFallback(t *testing.T) {
	home, upstream := workspaceTemp(t), workspaceRemote(t, "main")
	n := &Node{home: home, dir: filepath.Join(home, ".persona"), workspaceState: localws.MirrorState(nil, func(context.Context, string) error { return context.DeadlineExceeded })}
	req := sharedStoreRequest(t, home, upstream, "mirror_fallback", "")
	req.MirrorRepos = []string{"web"}
	result := workspaceCall(t, n, "prepare", req)
	if result.State != "ready" || result.Repositories[0].SeedKind != repository.WorkspaceSeedUpstream {
		t.Fatalf("mirror failure prevented the upstream fallback: %+v", result)
	}
	if got := result.MirrorSyncResults; len(got) != 1 || got[0].RepoID != "web" || got[0].Error == "" || got[0].Fetched {
		t.Fatalf("prepare did not report the failed mirror refresh: %+v", got)
	}
}

func TestBackendWorkspaceManualMirrorUsesOnlyCachedRefs(t *testing.T) {
	home, upstream := workspaceTemp(t), workspaceRemote(t, "main")
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var upstreamSyncs atomic.Int32
	n := &Node{home: home, dir: filepath.Join(home, ".persona"), workspaceState: localws.MirrorState(func() time.Time { return now },
		func(context.Context, string) error {
			upstreamSyncs.Add(1)
			return nil
		})}
	if caps := repoMirrorCall[taskworkspace.Capabilities](t, n, "task.workspace.capabilities", nil); !caps.MirrorCacheOnly {
		t.Fatal("Node did not advertise cache-only preparation")
	}

	cached := sharedStoreRequest(t, home, upstream, "cached", "")
	cached.MirrorCacheOnlyRepos = []string{"web"}
	expectSyncRequired := func(req taskworkspace.Request, syncs int32) {
		t.Helper()
		got := workspaceCall(t, n, "prepare", req)
		if got.Error == nil || got.Error.Code != taskworkspace.MirrorSyncRequired ||
			len(got.MirrorSyncResults) != 0 || upstreamSyncs.Load() != syncs {
			t.Fatalf("cache miss must request an explicit sync: %+v, fetches = %d", got, upstreamSyncs.Load())
		}
	}
	expectSyncRequired(cached, 0)
	syncReq := repository.MirrorEnsureRequest{RepoID: "web", Identity: testRepoIdentity(t, "web"), CloneURL: upstream, Force: true}
	initial := repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, syncReq)

	workspaceGit(t, upstream, "commit", "--allow-empty", "-m", "Advance main")
	workspaceGit(t, upstream, "branch", "new")
	newHead := strings.TrimSpace(workspaceGit(t, upstream, "rev-parse", "HEAD"))
	now = now.Add(time.Hour)
	ready := workspaceCall(t, n, "prepare", cached)
	if ready.State != "ready" || ready.Repositories[0].ResolvedCommit != initial.HeadCommit ||
		ready.Repositories[0].SeedKind != repository.WorkspaceSeedMirror || upstreamSyncs.Load() != 1 {
		t.Fatalf("prepare did not use the stale mirror as-is: %+v, fetches = %d", ready, upstreamSyncs.Load())
	}

	missingRef := sharedStoreRequest(t, home, upstream, "missing", "")
	source := &missingRef.Plan.Source.Repositories.Repositories[0]
	source.RequestedRef = repository.RequestedRef{Kind: "branch", Value: "new"}
	missingRef.Plan = *workspacenaming.Resolve(missingRef.Plan.Source, missingRef.Plan.Node).Plan
	missingRef.MirrorCacheOnlyRepos = []string{"web"}
	expectSyncRequired(missingRef, 1)
	repoMirrorCall[repository.MirrorInfo](t, n, repository.MethodRepoMirrorEnsure, syncReq)
	ready = workspaceCall(t, n, "prepare", missingRef)
	if ready.State != "ready" || ready.Repositories[0].ResolvedCommit != newHead || upstreamSyncs.Load() != 2 {
		t.Fatalf("retry did not use the manually refreshed mirror: %+v, fetches = %d", ready, upstreamSyncs.Load())
	}
}

func workspacePlanWithRef(t *testing.T, home, url string, ref repository.RequestedRef) workspacenaming.Plan {
	t.Helper()
	id := testRepoIdentity(t, "web")
	rows := []repository.PreparationRepository{{
		RepoID:         "web",
		RequestedRef:   ref,
		SourceSnapshot: repository.SourceSnapshot{Identity: id, CloneURL: url},
	}}
	source := workspacenaming.Source{
		Manager:   "example",
		TodoID:    "todo_example",
		MachineID: "node_example",
		Title:     "Example",
		PlannedAt: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
		Timezone:  "UTC",
		Rules:     workspacenaming.Defaults(),
		Layout:    repository.LayoutRoot,
		Repositories: repository.PreparationSnapshot{
			SchemaVersion: 1,
			Manager:       "example",
			TodoID:        "todo_example",
			Repositories:  rows,
		},
	}
	preview := workspacenaming.Resolve(source, workspacenaming.NodeContext{Home: home, PersonaHome: filepath.Join(home, ".persona")})
	if preview.Plan == nil {
		t.Fatal(preview)
	}
	return *preview.Plan
}
