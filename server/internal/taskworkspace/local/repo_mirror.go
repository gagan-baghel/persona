package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/link"
	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

const (
	repoMirrorFetchTimeout = 2 * time.Minute
	repoMirrorReadTimeout  = 15 * time.Second
)

// repoMirrorFlight is an in-flight ensure operation shared by coalesced callers for one repo_id.
type repoMirrorFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	request repository.MirrorEnsureRequest
	waiters int
	info    repository.MirrorInfo
	err     error
}

// mirrorManager holds per-node single-flight and per-repo coordination for ~/.persona/repos/.
// Its zero value is ready to use.
type mirrorManager struct {
	mu      sync.Mutex
	flights map[string]*repoMirrorFlight
	// removing tracks repos currently being removed so ensure waits until removal finishes.
	removing map[string]chan struct{}

	// Test hooks (nil in production).
	now          func() time.Time
	fetchTimeout time.Duration // Overrides both fetch budgets.
	beforeFetch  func(ctx context.Context, repoID string) error
}

type repoMirrorMeta struct {
	SchemaVersion int                 `json:"schema_version"`
	RepoID        string              `json:"repo_id"`
	Identity      repository.Identity `json:"identity"`
	CloneURL      string              `json:"clone_url"`
	DefaultRef    string              `json:"default_ref,omitempty"`
	HeadCommit    string              `json:"head_commit,omitempty"`
	LastSyncedAt  time.Time           `json:"last_synced_at"`
}

func (m *mirrorManager) clock() time.Time {
	if m.now != nil {
		return m.now().UTC()
	}
	return time.Now().UTC()
}

func (m *mirrorManager) timeout(cold bool) time.Duration {
	if m.fetchTimeout > 0 {
		return m.fetchTimeout
	}
	if cold {
		return repository.MirrorColdFetchTimeout
	}
	return repoMirrorFetchTimeout
}

func (n *Service) repoMirrorRoot() (string, error) {
	return n.ControlDir("repos")
}

func (n *Service) repoMirrorPaths(repoID string) (root, mirrorDir, metaPath, hooksDir string, err error) {
	if !repository.ValidateMirrorRepoID(repoID) {
		return "", "", "", "", errors.New("invalid repository id")
	}
	root, err = n.repoMirrorRoot()
	if err != nil {
		return "", "", "", "", err
	}
	mirrorDir = filepath.Join(root, repoID+".git")
	metaPath = filepath.Join(root, repoID+".meta.json")
	hooksDir = filepath.Join(root, ".hooks")
	for _, p := range []string{mirrorDir, metaPath, hooksDir} {
		if managedworkspace.NoLinks(p) != nil {
			return "", "", "", "", errors.New("mirror path unavailable")
		}
	}
	return root, mirrorDir, metaPath, hooksDir, nil
}

// lockRepository serializes mirror and managed work-store writes on this machine.
func (n *Service) lockRepository(ctx context.Context, repoID string) (*os.File, error) {
	if !repository.ValidateMirrorRepoID(repoID) {
		return nil, errors.New("invalid repository id")
	}
	root, err := n.repoMirrorRoot()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(root, repoID+".lock")
	if err := managedworkspace.NoLinks(path); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		f, err := link.LockFileHandle(path, false)
		if !errors.Is(err, link.ErrLocked) {
			return f, err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return nil, ctx.Err()
}

func (n *Service) RepoMirrorEnsureRPC(ctx context.Context, req repository.MirrorEnsureRequest) (repository.MirrorInfo, error) {
	return n.ensureRepoMirror(ctx, req)
}

func (n *Service) RepoMirrorStatusRPC(ctx context.Context, req repository.MirrorStatusRequest) (repository.MirrorStatusResponse, error) {
	return n.repoMirrorStatus(ctx, req)
}

func (n *Service) RepoMirrorRemoveRPC(ctx context.Context, req repository.MirrorRemoveRequest) (repository.MirrorRemoveResponse, error) {
	return n.removeRepoMirror(ctx, req)
}

func (n *Service) RepoMirrorRemoveConfirmedRPC(ctx context.Context, target repository.StorageTarget) (repository.MirrorRemoveResponse, error) {
	if target.Kind != repository.StorageRepoMirror || target.PhysicalIdentity == "" || target.ExpectedVersion == "" {
		return repository.MirrorRemoveResponse{}, errors.New("mirror confirmation identity is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return n.removeRepoMirror(ctx, repository.MirrorRemoveRequest{RepoID: target.RepoID}, target)
}

// ensureRepoMirror ensures ~/.persona/repos/<repo_id>.git exists and is synced within TTL.
// Concurrent requests for the same repo_id coalesce via single-flight locking.
func (n *Service) ensureRepoMirror(ctx context.Context, req repository.MirrorEnsureRequest) (repository.MirrorInfo, error) {
	repoID := string(req.RepoID)
	if !repository.ValidateMirrorRepoID(repoID) {
		return repository.MirrorInfo{}, errors.New("invalid repository id")
	}
	ttlSeconds, err := repository.NormalizeMirrorTTLSeconds(req.TTLSeconds)
	if err != nil {
		return repository.MirrorInfo{}, errors.New("invalid ttl_seconds")
	}
	if !n.RepositorySourceAllowed(req.Identity, req.CloneURL) {
		return repository.MirrorInfo{}, errors.New("invalid repository source")
	}

	m := &n.state.mirrors
	for {
		m.mu.Lock()
		if remDone, removing := m.removing[repoID]; removing {
			m.mu.Unlock()
			select {
			case <-remDone:
				continue
			case <-ctx.Done():
				return repository.MirrorInfo{}, ctx.Err()
			}
		}
		if f, exists := m.flights[repoID]; exists {
			// Share only a result for the same source and freshness request.
			if req.Identity != f.request.Identity || req.CloneURL != f.request.CloneURL ||
				req.Force && !f.request.Force || ttlSeconds < f.request.TTLSeconds && !f.request.Force {
				done := f.done
				m.mu.Unlock()
				select {
				case <-done:
					continue
				case <-ctx.Done():
					return repository.MirrorInfo{}, ctx.Err()
				}
			}
			f.waiters++
			m.mu.Unlock()
			return waitRepoMirrorFlight(ctx, m, f, true)
		}
		if m.flights == nil {
			m.flights = map[string]*repoMirrorFlight{}
		}
		// Bound the whole shared flight, including time queued for network Git.
		// Individual commands get their cold or warm budgets after admission.
		flightCtx, cancel := context.WithTimeout(context.Background(), repository.MirrorColdFetchTimeout)
		req.TTLSeconds = ttlSeconds
		f := &repoMirrorFlight{
			done:    make(chan struct{}),
			cancel:  cancel,
			request: req,
			waiters: 1,
		}
		m.flights[repoID] = f
		m.mu.Unlock()

		go func() {
			defer cancel()
			info, runErr := n.runRepoMirrorEnsure(flightCtx, req, time.Duration(ttlSeconds)*time.Second)
			m.mu.Lock()
			f.info = info
			f.err = runErr
			delete(m.flights, repoID)
			close(f.done)
			m.mu.Unlock()
		}()

		return waitRepoMirrorFlight(ctx, m, f, false)
	}
}

func waitRepoMirrorFlight(ctx context.Context, m *mirrorManager, f *repoMirrorFlight, coalesced bool) (repository.MirrorInfo, error) {
	select {
	case <-f.done:
		info := f.info
		if coalesced {
			info.Coalesced = true
		}
		return info, f.err
	case <-ctx.Done():
		m.mu.Lock()
		f.waiters--
		if f.waiters <= 0 {
			f.cancel()
		}
		m.mu.Unlock()
		return repository.MirrorInfo{}, ctx.Err()
	}
}

func (n *Service) runRepoMirrorEnsure(ctx context.Context, req repository.MirrorEnsureRequest, ttl time.Duration) (repository.MirrorInfo, error) {
	lockFile, err := n.lockRepository(ctx, string(req.RepoID))
	if err != nil {
		return repository.MirrorInfo{}, err
	}
	defer lockFile.Close()
	root, mirrorDir, metaPath, hooksDir, err := n.repoMirrorPaths(string(req.RepoID))
	if err != nil {
		return repository.MirrorInfo{}, err
	}
	if err := os.MkdirAll(hooksDir, 0700); err != nil {
		return repository.MirrorInfo{}, err
	}

	now := n.state.mirrors.clock()
	meta, hasMeta := readRepoMirrorMeta(metaPath)
	exists := isValidBareRepo(ctx, mirrorDir)
	if err := ctx.Err(); err != nil {
		return repository.MirrorInfo{}, err
	}

	// Re-initialize cleanly if the bare repo is corrupt or belongs to a different identity.
	if exists && hasMeta && meta.Identity != (repository.Identity{}) && meta.Identity != req.Identity {
		if err := os.RemoveAll(mirrorDir); err != nil {
			return repository.MirrorInfo{}, err
		}
		_ = os.Remove(metaPath)
		exists = false
		hasMeta = false
	}

	// Short-circuit within TTL when the mirror is already initialized for the same CloneURL.
	if exists && hasMeta && !req.Force && meta.CloneURL == req.CloneURL && !meta.LastSyncedAt.IsZero() && now.Sub(meta.LastSyncedAt) < ttl {
		return repository.MirrorInfo{
			RepoID:        req.RepoID,
			Path:          mirrorDir,
			Exists:        true,
			CloneURL:      meta.CloneURL,
			DefaultRef:    meta.DefaultRef,
			HeadCommit:    meta.HeadCommit,
			LastSyncedAt:  meta.LastSyncedAt,
			Fetched:       false,
			SkippedReason: "ttl_fresh",
		}, nil
	}

	git := repoMirrorGit{node: n, dir: mirrorDir, hooks: hooksDir, lock: lockFile}
	timeout := n.state.mirrors.timeout(!exists)
	var defaultRef, headCommit string
	if !exists {
		if err := os.RemoveAll(mirrorDir); err != nil {
			return repository.MirrorInfo{}, err
		}
		defaultRef, headCommit, err = git.init(ctx, req, timeout, root)
	} else {
		defaultRef, headCommit, err = git.refresh(ctx, req, timeout, false)
	}
	if err != nil {
		return repository.MirrorInfo{}, err
	}
	syncedAt := n.state.mirrors.clock()
	nextMeta := repoMirrorMeta{
		SchemaVersion: 1,
		RepoID:        string(req.RepoID),
		Identity:      req.Identity,
		CloneURL:      req.CloneURL,
		DefaultRef:    defaultRef,
		HeadCommit:    headCommit,
		LastSyncedAt:  syncedAt,
	}
	if err := WriteReceipt(metaPath, &nextMeta); err != nil {
		return repository.MirrorInfo{}, err
	}
	return repository.MirrorInfo{
		RepoID:       req.RepoID,
		Path:         mirrorDir,
		Exists:       true,
		CloneURL:     req.CloneURL,
		DefaultRef:   defaultRef,
		HeadCommit:   headCommit,
		LastSyncedAt: syncedAt,
		Fetched:      true,
	}, nil
}

type repoMirrorGit struct {
	node       *Service
	dir, hooks string
	lock       *os.File
}

func (g repoMirrorGit) init(ctx context.Context, req repository.MirrorEnsureRequest, timeout time.Duration, root string) (string, string, error) {
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	mirrorDir := g.dir
	g.dir = filepath.Join(root, ".staging-"+hex.EncodeToString(rnd[:])+".git")
	if err := os.Mkdir(g.dir, 0700); err != nil {
		return "", "", err
	}
	defer os.RemoveAll(g.dir)

	ref, commit, err := g.refresh(ctx, req, timeout, true)
	if err != nil {
		return "", "", err
	}
	if err := os.Rename(g.dir, mirrorDir); err != nil {
		return "", "", err
	}
	_ = SyncDir(root)
	return ref, commit, nil
}

func (g repoMirrorGit) refresh(ctx context.Context, req repository.MirrorEnsureRequest, timeout time.Duration, cold bool) (string, string, error) {
	for _, part := range []string{"config", "objects", "refs"} {
		if managedworkspace.NoLinks(filepath.Join(g.dir, part)) != nil {
			return "", "", errors.New("mirror layout invalid")
		}
	}
	// The old default can keep resolving after the upstream renames it.
	// Resolve the advertised branch on every refresh and pin its fetched tip.
	ref, advertised, err := g.remoteDefaultHead(ctx, req, timeout)
	if err != nil {
		return "", "", err
	}
	if cold {
		objectFormat := "sha1"
		if len(advertised) == 64 {
			objectFormat = "sha256"
		}
		if _, err := g.local(ctx, "init", "--bare", "--object-format="+objectFormat, "."); err != nil {
			return "", "", errors.New("mirror init failed")
		}
	}
	if _, err := g.local(ctx, "config", "remote.origin.url", req.CloneURL); err != nil {
		return "", "", errors.New("mirror config failed")
	}
	if _, err := g.local(ctx, "config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*"); err != nil {
		return "", "", errors.New("mirror config failed")
	}
	if _, err := g.source(ctx, req, timeout, "fetch", "--prune", "--tags", "--no-recurse-submodules", "origin"); err != nil {
		return "", "", err
	}
	if ref == "" {
		return "", "", nil
	}
	commit, err := managedworkspace.ReadGit(ctx, g.dir, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", "", errors.New("mirror default ref missing after refresh")
	}
	if _, err := g.local(ctx, "symbolic-ref", "HEAD", ref); err != nil {
		return "", "", errors.New("mirror default ref update failed")
	}
	return ref, commit, nil
}

func (g repoMirrorGit) remoteDefaultHead(ctx context.Context, req repository.MirrorEnsureRequest, timeout time.Duration) (defaultRef, advertised string, err error) {
	listing, err := g.source(ctx, req, timeout, "ls-remote", "--symref", "--", req.CloneURL, "HEAD")
	if err != nil {
		return "", "", err
	}
	defaultRef, advertised = managedworkspace.ParseAdvertisement(listing, "HEAD")
	if defaultRef == "HEAD" {
		defaultRef = ""
	}
	return defaultRef, advertised, nil
}

func (g repoMirrorGit) source(ctx context.Context, req repository.MirrorEnsureRequest, timeout time.Duration, verb string, args ...string) (string, error) {
	return g.node.state.remoteFetches.run(ctx, req.CloneURL, func(ctx context.Context) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if hook := g.node.state.mirrors.beforeFetch; hook != nil && verb == "fetch" {
			if err := hook(cmdCtx, string(req.RepoID)); err != nil {
				return "", err
			}
		}
		out, err := g.run(cmdCtx, append([]string{verb}, args...)...)
		if err != nil {
			if ctxErr := cmdCtx.Err(); ctxErr != nil {
				return "", ctxErr
			}
			return "", fmt.Errorf("mirror %s failed", verb)
		}
		return out, nil
	})
}

func (g repoMirrorGit) local(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, taskworkspace.GitTimeout)
	defer cancel()
	return g.run(ctx, args...)
}

func (g repoMirrorGit) run(ctx context.Context, args ...string) (string, error) {
	base := []string{"-C", g.dir, "--no-pager", "-c", "core.hooksPath=" + g.hooks, "-c", "core.quotepath=off", "-c", "core.fsmonitor=false", "-c", "gc.auto=0"}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = taskworkspace.GitEnv(os.Environ())
	cmd.WaitDelay = time.Second
	stopGitTransportOnCancel(cmd, args)
	if g.lock != nil {
		workspaceInheritLocks(cmd, []*os.File{g.lock})
	}
	var out managedworkspace.GitOutput
	stderr := workspaceStderr{limit: workspaceStderrCaptureLimit}
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		g.node.logGitFailure("repo mirror", args, "", "", ctx.Err(), err, stderr.String())
	}
	if out.Overflowed() {
		return "", errors.New("output limit")
	}
	return strings.TrimSpace(out.String()), err
}

func isValidBareRepo(ctx context.Context, mirrorDir string) bool {
	st, err := os.Lstat(mirrorDir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if managedworkspace.NoLinks(mirrorDir) != nil {
		return false
	}
	out, err := managedworkspace.ReadGit(ctx, mirrorDir, "rev-parse", "--is-bare-repository")
	return err == nil && out == "true"
}

func inspectRepoMirrorHead(ctx context.Context, mirrorDir string) (defaultRef, headCommit string) {
	readCtx, cancel := context.WithTimeout(ctx, repoMirrorReadTimeout)
	defer cancel()
	if sym, err := managedworkspace.ReadGit(readCtx, mirrorDir, "symbolic-ref", "--quiet", "HEAD"); err == nil {
		defaultRef = sym
	}
	if commit, err := managedworkspace.ReadGit(readCtx, mirrorDir, "rev-parse", "--verify", "HEAD^{commit}"); err == nil {
		headCommit = commit
	}
	return defaultRef, headCommit
}

func readRepoMirrorMeta(path string) (repoMirrorMeta, bool) {
	if managedworkspace.NoLinks(path) != nil {
		return repoMirrorMeta{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return repoMirrorMeta{}, false
	}
	var meta repoMirrorMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return repoMirrorMeta{}, false
	}
	return meta, true
}

func dirDiskBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (n *Service) repoMirrorStatus(ctx context.Context, req repository.MirrorStatusRequest) (repository.MirrorStatusResponse, error) {
	if req.RepoID != "" {
		info, err := n.inspectSingleRepoMirror(ctx, string(req.RepoID))
		if err != nil {
			return repository.MirrorStatusResponse{}, err
		}
		return repository.MirrorStatusResponse{
			Mirror:         &info,
			TotalDiskBytes: info.DiskBytes,
		}, nil
	}
	root, err := n.repoMirrorRoot()
	if err != nil {
		return repository.MirrorStatusResponse{}, err
	}
	ids, partial := storageRepoEntries(root, -1)
	if partial {
		return repository.MirrorStatusResponse{}, errors.New("mirror directory unavailable")
	}
	mirrors := make([]repository.MirrorInfo, 0)
	var total int64
	for _, repoID := range ids {
		info, err := n.inspectSingleRepoMirror(ctx, repoID)
		if err != nil || !info.Exists {
			continue
		}
		mirrors = append(mirrors, info)
		total += info.DiskBytes
	}
	return repository.MirrorStatusResponse{
		Mirrors:        mirrors,
		TotalDiskBytes: total,
	}, nil
}

func (n *Service) inspectSingleRepoMirror(ctx context.Context, repoID string) (repository.MirrorInfo, error) {
	info, _, err := n.repoMirrorInfo(ctx, repoID)
	if info.Exists {
		info.DiskBytes = dirDiskBytes(info.Path)
	}
	return info, err
}

func (n *Service) repoMirrorInfo(ctx context.Context, repoID string) (repository.MirrorInfo, repoMirrorMeta, error) {
	_, mirrorDir, metaPath, _, err := n.repoMirrorPaths(repoID)
	if err != nil {
		return repository.MirrorInfo{}, repoMirrorMeta{}, err
	}
	if !isValidBareRepo(ctx, mirrorDir) {
		return repository.MirrorInfo{RepoID: repository.RepositoryID(repoID), Exists: false}, repoMirrorMeta{}, nil
	}
	meta, hasMeta := readRepoMirrorMeta(metaPath)
	defaultRef, headCommit := meta.DefaultRef, meta.HeadCommit
	if !hasMeta {
		defaultRef, headCommit = inspectRepoMirrorHead(ctx, mirrorDir)
	}
	info := repository.MirrorInfo{
		RepoID:     repository.RepositoryID(repoID),
		Path:       mirrorDir,
		Exists:     true,
		CloneURL:   meta.CloneURL,
		DefaultRef: defaultRef,
		HeadCommit: headCommit,
	}
	if hasMeta && !meta.LastSyncedAt.IsZero() {
		info.LastSyncedAt = meta.LastSyncedAt
	}
	return info, meta, nil
}

func (n *Service) removeRepoMirror(ctx context.Context, req repository.MirrorRemoveRequest, expected ...repository.StorageTarget) (repository.MirrorRemoveResponse, error) {
	repoID := string(req.RepoID)
	if !repository.ValidateMirrorRepoID(repoID) {
		return repository.MirrorRemoveResponse{}, errors.New("invalid repository id")
	}
	m := &n.state.mirrors
	for {
		m.mu.Lock()
		if f, exists := m.flights[repoID]; exists {
			done := f.done
			m.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return repository.MirrorRemoveResponse{}, ctx.Err()
			}
		}
		if remDone, removing := m.removing[repoID]; removing {
			m.mu.Unlock()
			select {
			case <-remDone:
				continue
			case <-ctx.Done():
				return repository.MirrorRemoveResponse{}, ctx.Err()
			}
		}
		if m.removing == nil {
			m.removing = map[string]chan struct{}{}
		}
		remDone := make(chan struct{})
		m.removing[repoID] = remDone
		m.mu.Unlock()

		defer func() {
			m.mu.Lock()
			delete(m.removing, repoID)
			close(remDone)
			m.mu.Unlock()
		}()
		break
	}

	// Keep the lock file in place so another process waiting on this inode
	// still serializes with callers that arrive after the mirror was removed.
	lockFile, err := n.lockRepository(ctx, repoID)
	if err != nil {
		return repository.MirrorRemoveResponse{}, err
	}
	defer lockFile.Close()
	_, mirrorDir, metaPath, _, err := n.repoMirrorPaths(repoID)
	if err != nil {
		return repository.MirrorRemoveResponse{}, err
	}
	if len(expected) != 0 {
		item := n.inspectStorageMirror(ctx, repoID)
		if item.SkipReason != "" {
			return repository.MirrorRemoveResponse{RepoID: req.RepoID, SkipReason: item.SkipReason}, nil
		}
		if item.StorageTarget != expected[0] || ctx.Err() != nil {
			return repository.MirrorRemoveResponse{RepoID: req.RepoID, SkipReason: "resource_changed"}, nil
		}
	}
	if _, err := os.Lstat(mirrorDir); errors.Is(err, os.ErrNotExist) {
		if len(expected) != 0 {
			return repository.MirrorRemoveResponse{RepoID: req.RepoID, SkipReason: "missing"}, nil
		}
		_ = os.Remove(metaPath)
		return repository.MirrorRemoveResponse{RepoID: req.RepoID}, nil
	} else if err != nil {
		return repository.MirrorRemoveResponse{}, err
	}

	var freed, before int64
	var measured bool
	if len(expected) == 0 {
		freed = dirDiskBytes(mirrorDir)
	} else {
		before, measured = workspaceFreeBytes(filepath.Dir(mirrorDir))
	}
	parent, err := os.OpenRoot(filepath.Dir(mirrorDir))
	if err != nil {
		return repository.MirrorRemoveResponse{}, err
	}
	defer parent.Close()
	if len(expected) != 0 && storagePhysicalIdentity(mirrorDir) != expected[0].PhysicalIdentity {
		return repository.MirrorRemoveResponse{RepoID: req.RepoID, SkipReason: "resource_changed"}, nil
	}
	if err := parent.RemoveAll(filepath.Base(mirrorDir)); err != nil {
		return repository.MirrorRemoveResponse{}, err
	}
	_ = os.Remove(metaPath)
	return repository.MirrorRemoveResponse{
		RepoID:             req.RepoID,
		Removed:            true,
		FreedBytes:         freed,
		MeasuredFreedBytes: storageFreedBytes(filepath.Dir(mirrorDir), before, measured),
	}, nil
}
