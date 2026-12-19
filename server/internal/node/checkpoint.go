package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node/checkpointrewind"
	"github.com/nwverse/persona/server/internal/proto"
)

// Working-tree checkpoints for a turn (#12533). A turn's end is captured in a hidden commit under
// refs/persona/checkpoints/<session>/<turn>; the end of turn N is the base of turn N+1. The capture uses a private
// index seeded from the real one (so Git's stat cache avoids re-reading unchanged files) and a private object
// directory that is published only once the snapshot is complete. The user's index, HEAD, branches, stash and working
// tree are never changed.

type checkpointLimits struct {
	timeout          time.Duration
	maxTracked       int
	disableAbove     int
	maxSnapshotBytes int64
	maxChangedBytes  int64
	keep             int
}

var checkpointDefaults = checkpointLimits{
	timeout:          2 * time.Second,
	maxTracked:       15000,
	disableAbove:     50000,
	maxSnapshotBytes: 250 << 20,
	maxChangedBytes:  20 << 20,
	keep:             20,
}

// checkpointRefTimeout bounds each git step once the snapshot is published: the ref write, the prune, the repair.
var checkpointRefTimeout = 10 * time.Second

// checkpointMaxConcurrent bounds background turn-end checkpoint captures so startup does not spawn
// dozens of concurrent Git and working-tree walks across large repositories.
const checkpointMaxConcurrent = 2

type checkpointTracker struct {
	mu      sync.Mutex
	status  map[string]string
	running map[string]bool
	pending map[string][]string
	waiters map[string][]chan struct{}
	repo    map[string]*sync.Mutex
	sem     chan struct{}
	limits  checkpointLimits
	capture func(context.Context, string, string, int64) (checkpointResult, error)
}

type checkpointRef struct {
	Ref  string
	Hash string
	Turn int64
}

type checkpointResult struct {
	Ref  string
	Hash string
	Turn int64
}

type checkpointSkipError struct{ reason string }

func (e *checkpointSkipError) Error() string { return "checkpoint skipped: " + e.reason }

func checkpointSkipped(reason string) error { return &checkpointSkipError{reason: reason} }

func (n *Node) checkpointConfig() checkpointLimits {
	l := n.checkpoints.limits
	d := checkpointDefaults
	if l.timeout <= 0 {
		l.timeout = d.timeout
	}
	if l.maxTracked <= 0 {
		l.maxTracked = d.maxTracked
	}
	if l.disableAbove <= 0 {
		l.disableAbove = d.disableAbove
	}
	if l.maxSnapshotBytes <= 0 {
		l.maxSnapshotBytes = d.maxSnapshotBytes
	}
	if l.maxChangedBytes <= 0 {
		l.maxChangedBytes = d.maxChangedBytes
	}
	if l.keep <= 0 {
		l.keep = d.keep
	}
	return l
}

// noteCheckpointEnds follows the rows a session list just built. A turn that went from working or blocked to idle or
// done gets one asynchronous capture; the caller never waits on Git.
func (n *Node) noteCheckpointEnds(rows []proto.Session) {
	if len(rows) == 0 {
		return
	}
	type start struct {
		id, cwd string
	}
	var starts []start
	seen := make(map[string]bool, len(rows))
	n.checkpoints.mu.Lock()
	if n.checkpoints.status == nil {
		n.checkpoints.status = map[string]string{}
	}
	if n.checkpoints.running == nil {
		n.checkpoints.running = map[string]bool{}
	}
	if n.checkpoints.pending == nil {
		n.checkpoints.pending = map[string][]string{}
	}
	// The status update and the running/pending reservation are one critical section: waitCheckpoint never observes a
	// turn as ended before its capture reservation exists.
	for _, row := range rows {
		if row.SessionID == "" || seen[row.SessionID] {
			continue
		}
		seen[row.SessionID] = true
		prev, had := n.checkpoints.status[row.SessionID]
		n.checkpoints.status[row.SessionID] = row.Status
		ended := had && checkpointTurnEnded(prev, row.Status)
		if !had {
			// A node that starts after the turn ended sees only done/idle. Capture that first observation too: it
			// establishes the base for the next turn instead of losing the turn entirely.
			ended = row.Status == proto.StatusDone || row.Status == proto.StatusIdle
		}
		cwd := n.checkpointRowCwd(row)
		if !ended || cwd == "" || !checkpointInRepo(cwd) {
			continue
		}
		if n.checkpoints.running[row.SessionID] {
			n.checkpoints.pending[row.SessionID] = append(n.checkpoints.pending[row.SessionID], cwd)
			continue
		}
		n.checkpoints.running[row.SessionID] = true
		starts = append(starts, start{id: row.SessionID, cwd: cwd})
	}
	n.checkpoints.mu.Unlock()

	for _, s := range starts {
		go n.captureTurnCheckpoint(s.id, s.cwd)
	}
}

func checkpointTurnEnded(prev, status string) bool {
	return (prev == proto.StatusWorking || prev == proto.StatusBlocked) &&
		(status == proto.StatusIdle || status == proto.StatusDone)
}

func (n *Node) checkpointRowCwd(row proto.Session) string {
	if row.Cwd != "" {
		return row.Cwd
	}
	if n.state != nil {
		if st, ok := n.state.get(row.SessionID); ok {
			return st.Cwd
		}
	}
	return ""
}

// checkpointInRepo avoids spawning Git for the many sessions whose folder is not a repository. A linked worktree has a
// .git file, and a session started in a subdirectory finds the repository above it.
func checkpointInRepo(cwd string) bool {
	cwd = filepath.Clean(cwd)
	for {
		if _, err := os.Stat(filepath.Join(cwd, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cwd)
		if parent == cwd {
			return false
		}
		cwd = parent
	}
}

func (n *Node) captureTurnCheckpoint(session, cwd string) {
	for {
		capture := n.captureCheckpoint
		n.checkpoints.mu.Lock()
		if n.checkpoints.capture != nil {
			capture = n.checkpoints.capture
		}
		if n.checkpoints.sem == nil {
			n.checkpoints.sem = make(chan struct{}, checkpointMaxConcurrent)
		}
		sem := n.checkpoints.sem
		n.checkpoints.mu.Unlock()
		sem <- struct{}{}
		_, err := capture(context.Background(), cwd, session, 0)
		<-sem
		if err != nil {
			n.logf("checkpoint %s: %v", checkpointSessionLabel(session), err)
		}
		n.checkpoints.mu.Lock()
		if queue := n.checkpoints.pending[session]; len(queue) > 0 {
			next := queue[0]
			if len(queue) == 1 {
				delete(n.checkpoints.pending, session)
			} else {
				n.checkpoints.pending[session] = queue[1:]
			}
			n.checkpoints.mu.Unlock()
			cwd = next
			continue
		}
		delete(n.checkpoints.running, session)
		waiters := n.checkpoints.waiters[session]
		delete(n.checkpoints.waiters, session)
		for _, ch := range waiters {
			close(ch)
		}
		n.checkpoints.mu.Unlock()
		return
	}
}

// waitCheckpoint keeps the next turn from starting while the previous turn's capture is still reading the working tree.
func (n *Node) waitCheckpoint(ctx context.Context, session string) error {
	n.checkpoints.mu.Lock()
	if !n.checkpoints.running[session] {
		n.checkpoints.mu.Unlock()
		return nil
	}
	if n.checkpoints.waiters == nil {
		n.checkpoints.waiters = map[string][]chan struct{}{}
	}
	ch := make(chan struct{})
	n.checkpoints.waiters[session] = append(n.checkpoints.waiters[session], ch)
	n.checkpoints.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func checkpointSessionLabel(session string) string {
	if len(session) <= 12 {
		return session
	}
	return session[:12]
}

func checkpointErrReason(ctx context.Context, err error) string {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timed out"
	}
	return err.Error()
}

func splitNul(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// captureCheckpoint writes one snapshot commit for session. turn zero chooses the next turn after the refs already
// present. It returns a skip error for every expected refusal: outside Git, too large, too slow, or no index space.
func (n *Node) captureCheckpoint(ctx context.Context, cwd, session string, turn int64) (checkpointResult, error) {
	return n.captureCheckpointRef(ctx, cwd, session, turn, "")
}

// captureCheckpointRef is captureCheckpoint under a ref named here instead of the session's next turn: the
// pre-restore backup. Its snapshot is pruned only when it is a turn's.
func (n *Node) captureCheckpointRef(ctx context.Context, cwd, session string, turn int64, explicitRef string) (checkpointResult, error) {
	return n.captureCheckpointRefLocked(ctx, cwd, session, turn, explicitRef, false)
}

// captureCheckpointRefLocked is captureCheckpointRef; assumeRepoLock skips taking the repository lock when the
// caller already holds it (a restore writing its pre-restore snapshot).
func (n *Node) captureCheckpointRefLocked(ctx context.Context, cwd, session string, turn int64, explicitRef string, assumeRepoLock bool) (checkpointResult, error) {
	cfg := n.checkpointConfig()
	ctx, cancel := context.WithTimeout(ctx, cfg.timeout)
	defer cancel()
	fail := func(reason string) (checkpointResult, error) {
		return checkpointResult{}, checkpointSkipped(reason)
	}
	if strings.TrimSpace(session) == "" {
		return fail("empty session")
	}
	dir, err := n.gitDir(cwd)
	if err != nil {
		return fail(err.Error())
	}
	if _, err := os.Stat(dir); err != nil {
		return fail("folder is not there")
	}
	revOut, err := git(ctx, dir, "rev-parse", "--show-toplevel", "--absolute-git-dir", "--git-common-dir")
	if err != nil {
		if ctx.Err() != nil {
			return fail("timed out")
		}
		return fail("not a Git repository")
	}
	revLines := strings.Split(strings.TrimRight(revOut, "\r\n"), "\n")
	if len(revLines) < 3 {
		return fail("not a Git repository")
	}
	root := strings.TrimSpace(revLines[0])
	gitDir := strings.TrimSpace(revLines[1])
	commonDir := strings.TrimSpace(revLines[2])
	if root == "" {
		return fail("not a Git repository")
	}
	cleanupCheckpointTemps(gitDir)
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(dir, commonDir)
	}
	commonDir = filepath.Clean(commonDir)
	objectsDir := filepath.Join(commonDir, "objects")
	if st, err := os.Stat(objectsDir); err != nil || !st.IsDir() {
		return fail("Git object directory is not there")
	}

	head, _ := git(ctx, root, "rev-parse", "--verify", "-q", "HEAD")
	head = strings.TrimSpace(head)
	refs, err := checkpointRefs(ctx, root, session)
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	if turn <= 0 {
		if len(refs) > 0 {
			turn = refs[len(refs)-1].Turn + 1
		} else {
			turn = 1
		}
	}

	trackedOut, err := git(ctx, root, "ls-files", "-z", "--cached")
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	tracked := splitNul(trackedOut)
	if len(tracked) > cfg.disableAbove {
		return fail(fmt.Sprintf("repository too large (%d tracked files)", len(tracked)))
	}
	if len(tracked) > cfg.maxTracked {
		return fail(fmt.Sprintf("too many tracked files (%d > %d)", len(tracked), cfg.maxTracked))
	}
	allOut, err := git(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	snapshotBytes, err := pathBytesLimit(ctx, root, splitNul(allOut), cfg.maxSnapshotBytes)
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	if snapshotBytes > cfg.maxSnapshotBytes {
		return fail(fmt.Sprintf("snapshot is too large (%d > %d bytes)", snapshotBytes, cfg.maxSnapshotBytes))
	}

	var changed []string
	if head == "" {
		changed = splitNul(allOut)
	} else {
		diffOut, err := git(ctx, root, "diff", "--name-only", "-z", "HEAD", "--")
		if err != nil {
			return fail(checkpointErrReason(ctx, err))
		}
		changed = splitNul(diffOut)
		othersOut, err := git(ctx, root, "ls-files", "-z", "--others", "--exclude-standard")
		if err != nil {
			return fail(checkpointErrReason(ctx, err))
		}
		changed = append(changed, splitNul(othersOut)...)
	}
	changedBytes, err := pathBytesLimit(ctx, root, uniqueStrings(changed), cfg.maxChangedBytes)
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	if changedBytes > cfg.maxChangedBytes {
		return fail(fmt.Sprintf("changed content is too large (%d > %d bytes)", changedBytes, cfg.maxChangedBytes))
	}
	if err := ctx.Err(); err != nil {
		return fail("timed out")
	}

	indexPath, err := checkpointrewind.SeedIndex(gitDir)
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	defer func() {
		_ = os.Remove(indexPath)
		_ = os.Remove(indexPath + ".lock")
	}()
	tmpObjects, err := os.MkdirTemp(gitDir, checkpointrewind.TempPrefix("objects"))
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	defer os.RemoveAll(tmpObjects)
	if err := os.MkdirAll(filepath.Join(tmpObjects, "pack"), 0o700); err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	captureEnv := []string{
		"GIT_INDEX_FILE=" + indexPath,
		"GIT_OBJECT_DIRECTORY=" + tmpObjects,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + objectsDir,
	}
	if _, err := gitWithEnv(ctx, root, captureEnv, "add", "-A"); err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	tree, err := gitWithEnv(ctx, root, captureEnv, "write-tree")
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	tree = strings.TrimSpace(tree)
	args := []string{"commit-tree", tree}
	if head != "" {
		args = append(args, "-p", head)
	}
	commitEnv := append(append([]string{}, captureEnv...),
		"GIT_AUTHOR_NAME=Persona Checkpoints",
		"GIT_AUTHOR_EMAIL=persona@localhost",
		"GIT_COMMITTER_NAME=Persona Checkpoints",
		"GIT_COMMITTER_EMAIL=persona@localhost",
	)
	commit, err := gitWithEnvInput(ctx, root, commitEnv, strings.NewReader(fmt.Sprintf("persona checkpoint: turn %d\n", turn)), args...)
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	commit = strings.TrimSpace(commit)
	if commit == "" {
		return fail("commit-tree wrote no commit")
	}
	publishDir := filepath.Join(tmpObjects, "publish")
	if err := os.MkdirAll(publishDir, 0o700); err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	packPrefix := filepath.Join(publishDir, "pack")
	var revisions strings.Builder
	revisions.WriteString(commit + "\n")
	if head != "" {
		revisions.WriteString("^" + head + "\n")
	}
	packName, err := gitWithEnvInput(ctx, root, captureEnv, strings.NewReader(revisions.String()), "pack-objects", "--revs", "--delta-base-offset", packPrefix)
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	packName = strings.TrimSpace(packName)
	if packName == "" {
		return fail("pack-objects wrote no pack")
	}
	tmpIdx := packPrefix + "-" + packName + ".idx"
	tmpPack := packPrefix + "-" + packName + ".pack"
	if _, err := os.Stat(tmpIdx); err != nil {
		return fail("pack index is not there")
	}
	if _, err := os.Stat(tmpPack); err != nil {
		return fail("pack is not there")
	}
	if !assumeRepoLock {
		repoUnlock := n.checkpointRepoLock(commonDir)
		defer repoUnlock()
	}
	gcLock, err := acquireCheckpointGCLock(commonDir)
	if err != nil {
		return fail(err.Error())
	}
	defer gcLock()
	mainPackDir := filepath.Join(objectsDir, "pack")
	if err := os.MkdirAll(mainPackDir, 0o755); err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	dstIdx := filepath.Join(mainPackDir, filepath.Base(tmpIdx))
	dstPack := filepath.Join(mainPackDir, filepath.Base(tmpPack))
	_, idxErr := os.Stat(dstIdx)
	_, packErr := os.Stat(dstPack)
	hadIdx, hadPack := idxErr == nil, packErr == nil
	if hadIdx != hadPack {
		return fail("published pack is incomplete")
	}
	published := !hadIdx
	if published {
		if err := os.Rename(tmpIdx, dstIdx); err != nil {
			return fail(checkpointErrReason(ctx, err))
		}
		if err := os.Rename(tmpPack, dstPack); err != nil {
			_ = os.Remove(dstIdx)
			return fail(checkpointErrReason(ctx, err))
		}
		defer func() {
			if published {
				_ = os.Remove(dstPack)
				_ = os.Remove(dstIdx)
			}
		}()
	}
	// Objects are in the repository before the ref exists; the pack goes again only if the ref needs none (#32447).
	if err := ctx.Err(); err != nil {
		return fail("timed out")
	}
	ref := explicitRef
	if ref == "" {
		ref = checkpointRefName(session, turn)
	}
	keep, err := checkpointrewind.CreateRef(ctx, gitWithEnv, root, ref, commit, checkpointRefTimeout)
	published = published && !keep
	if err != nil {
		return fail(checkpointErrReason(ctx, err))
	}
	if explicitRef == "" {
		// The prune has its own deadline, not what the capture left of its own.
		pctx, pcancel := context.WithTimeout(context.WithoutCancel(ctx), checkpointRefTimeout)
		defer pcancel()
		if err := n.pruneCheckpointRefs(pctx, root, session, cfg.keep); err != nil {
			n.logf("checkpoint %s: prune: %v", checkpointSessionLabel(session), err)
		}
	}
	checkpointrewind.DropBrokenOnce(ctx, gitWithEnv, gitWithEnvInput, root, commonDir, n.logf)
	return checkpointResult{Ref: ref, Hash: commit, Turn: turn}, nil
}

func pathBytes(ctx context.Context, root string, paths []string) (int64, error) {
	return pathBytesLimit(ctx, root, paths, 0)
}

func pathBytesLimit(ctx context.Context, root string, paths []string, limit int64) (int64, error) {
	var total int64
	for i, p := range paths {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return total, err
			}
		}
		if p == "" {
			continue
		}
		st, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return total, err
		}
		if st.IsDir() {
			continue
		}
		total += st.Size()
		if limit > 0 && total > limit {
			return total, nil
		}
	}
	return total, nil
}

// cleanupCheckpointTemps removes a crashed earlier node's private index/object directories in this repository. Names
// carry the PID so this process's concurrent captures are left alone.
func cleanupCheckpointTemps(gitDir string) {
	entries, err := os.ReadDir(gitDir)
	if err != nil {
		return
	}
	now := time.Now()
	for _, e := range entries {
		name := e.Name()
		kind := ""
		for _, k := range []string{"index", "objects"} {
			if strings.HasPrefix(name, "persona-checkpoint-"+k+"-") {
				kind = k
				break
			}
		}
		if kind == "" {
			continue
		}
		rest := strings.TrimPrefix(name, "persona-checkpoint-"+kind+"-")
		pidText, _, ok := strings.Cut(rest, "-")
		if ok {
			if pid, err := strconv.Atoi(pidText); err == nil && pid == os.Getpid() {
				continue
			} else if err == nil && checkpointProcessAlive(pid) {
				continue
			}
		} else if info, err := e.Info(); err == nil && info.ModTime().After(now.Add(-time.Minute)) {
			continue // a name from before PIDs were added: give a live writer time to finish
		}
		_ = os.RemoveAll(filepath.Join(gitDir, name))
	}
}

// acquireCheckpointGCLock keeps an automatic or explicit git gc from pruning the pack between its publication and the
// checkpoint ref. Git's own gc.pid check makes a concurrent gc refuse; the lock is removed as soon as the ref exists.
func acquireCheckpointGCLock(gitDir string) (func(), error) {
	path := filepath.Join(gitDir, "gc.pid")
	host, _ := os.Hostname()
	content := fmt.Sprintf("%d %s\n", os.Getpid(), host)
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			if _, writeErr := f.WriteString(content); writeErr != nil {
				_ = f.Close()
				_ = os.Remove(path)
				return nil, writeErr
			}
			if closeErr := f.Close(); closeErr != nil {
				_ = os.Remove(path)
				return nil, closeErr
			}
			return func() {
				if data, err := os.ReadFile(path); err == nil && string(data) == content {
					_ = os.Remove(path)
				}
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		data, readErr := os.ReadFile(path)
		fields := strings.Fields(string(data))
		if readErr == nil && len(fields) > 0 {
			if pid, parseErr := strconv.Atoi(fields[0]); parseErr == nil && checkpointProcessAlive(pid) {
				return nil, fmt.Errorf("git gc is already running")
			}
			if len(fields) > 1 && fields[1] != host {
				if info, statErr := os.Stat(path); statErr == nil && info.ModTime().After(time.Now().Add(-12*time.Hour)) {
					return nil, fmt.Errorf("git gc is already running")
				}
			}
		}
		if info, statErr := os.Stat(path); statErr == nil && info.ModTime().After(time.Now().Add(-12*time.Hour)) && len(fields) == 0 {
			return nil, fmt.Errorf("git gc is already running")
		}
		_ = os.Remove(path)
	}
	return nil, fmt.Errorf("could not acquire the git gc lock")
}

func (n *Node) checkpointRepoLock(repo string) func() { return checkpointrewind.Lock(repo) }

func checkpointRefs(ctx context.Context, root, session string) ([]checkpointRef, error) {
	refs, err := checkpointrewind.Refs(ctx, gitWithEnv, root, session)
	out := make([]checkpointRef, len(refs))
	for i, r := range refs {
		out[i] = checkpointRef{Ref: r.Ref, Hash: r.Hash, Turn: r.Turn}
	}
	return out, err
}

func (n *Node) pruneCheckpointRefs(ctx context.Context, root, session string, keep int) error {
	return checkpointrewind.Prune(ctx, gitWithEnv, gitWithEnvInput, root, session, keep)
}

func checkpointRefName(session string, turn int64) string {
	return checkpointrewind.RefName(session, turn)
}

func gitWithEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return gitWithEnvInput(ctx, dir, env, nil, args...)
}

func gitWithEnvInput(ctx context.Context, dir string, env []string, in io.Reader, args ...string) (string, error) {
	cmd := gitCmd(ctx, dir, args...)
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = in
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), gitFailed(ctx, args, errb.String(), err)
	}
	return out.String(), nil
}

// ---- listing and restoring a session's turn checkpoints (Labs: workspace_checkpoint_rewind) ----
// The list and restore live in internal/node/checkpointrewind; these wrappers pass the node's primitives in.

func (n *Node) checkpointRewindDeps() checkpointrewind.Port { return rewindPort{n} }

// rewindPort is one list or restore's access to the node.
type rewindPort struct{ n *Node }

func (p rewindPort) Git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return gitWithEnv(ctx, dir, env, args...)
}

func (p rewindPort) GitDir(cwd string) (string, error) { return p.n.gitDir(cwd) }

func (p rewindPort) SessionCwd(session string) string {
	if p.n.state != nil {
		if st, ok := p.n.state.get(session); ok {
			return st.Cwd
		}
	}
	return ""
}

func (p rewindPort) Lock(commonDir string) func() { return p.n.checkpointRepoLock(commonDir) }

func (p rewindPort) Backup(ctx context.Context, cwd, session, ref string) (string, string, error) {
	backup, err := p.n.captureCheckpointRefLocked(ctx, cwd, session, 0, ref, true)
	return backup.Ref, backup.Hash, err
}

func (p rewindPort) WorktreeBase(root string) string {
	h, _ := p.n.hostOfKind("")
	return filepath.Join(p.n.localWorkspace().CheckoutsDir(h, filepath.Base(filepath.Clean(root))), "forks")
}

// listCheckpoints reads the turn refs of a session, oldest first.
func (n *Node) listCheckpoints(ctx context.Context, session, cwd string) ([]map[string]any, error) {
	return checkpointrewind.List(ctx, n.checkpointRewindDeps(), session, cwd)
}

// restoreCheckpoint puts the working tree back to the snapshot commit of one turn.
func (n *Node) restoreCheckpoint(ctx context.Context, session string, turn int64, cwd string) (map[string]any, error) {
	return checkpointrewind.RestoreTurn(ctx, n.checkpointRewindDeps(), session, turn, cwd)
}

func init() {
	nodeRPC("checkpoint.list", (*Node).checkpointListRPC)
	nodeRPC("checkpoint.restore", (*Node).checkpointRestoreRPC)
	nodeRPC("checkpoint.fork", (*Node).checkpointForkRPC)
	nodeRPC("checkpoint.discard", (*Node).checkpointDiscardRPC)
}

// checkpointListRPC is checkpoint.list: the session's turn checkpoints, for the rewind menu.
func (n *Node) checkpointListRPC(ctx context.Context, p struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
}) (map[string]any, error) {
	if p.SessionID == "" {
		return nil, errors.New("checkpoint.list needs session_id")
	}
	points, err := n.listCheckpoints(ctx, p.SessionID, p.Cwd)
	if err != nil {
		return nil, err
	}
	return map[string]any{"checkpoints": points}, nil
}

// checkpointRestoreRPC is checkpoint.restore: one turn's working tree back, after its conversation was rewound.
func (n *Node) checkpointRestoreRPC(ctx context.Context, p struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	Turn      int64  `json:"turn"`
}) (map[string]any, error) {
	if p.SessionID == "" || p.Turn <= 0 {
		return nil, errors.New("checkpoint.restore needs session_id and a positive turn")
	}
	return n.restoreCheckpoint(ctx, p.SessionID, p.Turn, p.Cwd)
}

// forkCheckpoint creates a managed worktree materialized from one turn's checkpoint on a new branch.
func (n *Node) forkCheckpoint(ctx context.Context, session string, turn int64, cwd, branch string) (assistantwire.CheckpointForkNodeResult, error) {
	return checkpointrewind.ForkToWorktree(ctx, n.checkpointRewindDeps(), session, turn, cwd, branch)
}

// discardCheckpointWorktree removes a verified managed fork worktree and its branch (idempotent).
func (n *Node) discardCheckpointWorktree(ctx context.Context, path, branch, root string) (assistantwire.CheckpointDiscardNodeResult, error) {
	p := proto.ExpandHome(strings.TrimSpace(path), n.home)
	if filepath.IsAbs(p) {
		if err := n.localWorkspace().GuardBackendDeletion(p); err != nil {
			return assistantwire.CheckpointDiscardNodeResult{}, err
		}
	}
	return checkpointrewind.DiscardWorktree(ctx, n.checkpointRewindDeps(), p, branch, root)
}

// checkpointForkRPC is checkpoint.fork: fork one turn's checkpoint into a new managed worktree and branch.
func (n *Node) checkpointForkRPC(ctx context.Context, p assistantwire.CheckpointForkNodeRequest) (assistantwire.CheckpointForkNodeResult, error) {
	if p.SessionID == "" || p.Turn <= 0 {
		return assistantwire.CheckpointForkNodeResult{}, errors.New("checkpoint.fork needs session_id and a positive turn")
	}
	return n.forkCheckpoint(ctx, string(p.SessionID), p.Turn, p.Cwd, p.Branch)
}

// checkpointDiscardRPC is checkpoint.discard: remove a managed fork worktree and its temporary branch.
func (n *Node) checkpointDiscardRPC(ctx context.Context, p assistantwire.CheckpointDiscardNodeRequest) (assistantwire.CheckpointDiscardNodeResult, error) {
	if strings.TrimSpace(p.Path) == "" {
		return assistantwire.CheckpointDiscardNodeResult{}, errors.New("checkpoint.discard needs path")
	}
	return n.discardCheckpointWorktree(ctx, p.Path, p.Branch, p.Root)
}
