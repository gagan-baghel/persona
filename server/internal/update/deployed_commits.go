package update

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// The deployed commits (#3205, docs/assistant/todo-status-sop.md "Deployed needs evidence"): a hub that cannot reach
// GitHub still knows what it runs when the deploy puts, next to the binaries, the commits the deployed one contains.
// The file is DeployedCommitsName in the hub's state directory or next to the running binary:
//
//	# persona deployed commits v1
//	# repo: <owner>/<name>
//	# base: <full sha>          merge-base of the deployed commit and the upstream baseline (origin/main), when resolved
//	<full sha> <subject>        the deployed commit first, then its ancestors, newest first (git log --format='%H %s')
//
// It is believed only when its first commit is the one the running hub reports (a file left from another deploy is
// ignored) and only for PRs of its repo. A PR can be identified by its subject, as GitHub writes it: a squash merge's
// "<title> (#N)", a merge commit's "Merge pull request #N from …". Found: deployed. Not found: not in the running hub as
// far as the file goes (it holds the last few thousand commits). Upstream merge status comes from the forge. The base
// line rescues a PR merged into upstream main when a local integration build's own commit was never pushed (GitHub
// cannot compare it): the forge checks the PR's merge commit against that base, which the listed history contains
// (ResolveUncertainDeploy).
//
// A build of a local branch can run a PR before it is merged upstream (#4867): the deploy names such PRs by their head
// commit, "# pr: <N> <full sha>" (scripts/deploy/deployed_commits.py), and the PR counts as deployed when that commit is
// one the file lists, so in the deployed one's history. A head the file does not list is not believed.

const DeployedCommitsName = "deployed-commits.txt"

const DeployedCommitsHeader = "# persona deployed commits v1"

const maxDeployedManifestSize = 8 << 20

var (
	squashSubject = lazyre.New(`\(#([0-9]+)\)\s*$`)
	mergeSubject  = lazyre.New(`^Merge pull request #([0-9]+)\b`)
	// prHeadLine is a PR the deployed commit contains by its head ("pr: <N> <sha>", after the "#").
	prHeadLine = lazyre.New(`^pr:\s*#?([0-9]+)\s+([0-9a-fA-F]{40})\s*$`)
)

// deploymentReceipt identifies the PR's commit in the running build and how the file named it.
type deploymentReceipt struct {
	sha    string
	byHead bool // the explicit "# pr:" line, rather than a commit subject
}

// DeploymentHistory is one deployed-commits file as read.
type DeploymentHistory struct {
	repo    string                    // owner/name, as the header says
	base    string                    // "# base: <sha>": merge-base of the deployed commit and origin/main, an upstream commit the build contains
	head    string                    // the deployed commit (its first line)
	prs     map[int]deploymentReceipt // PR number → the newest subject match or the explicit head
	commits map[string]bool
	history []deploymentCommit
}

type deploymentCommit struct {
	sha, subject string
	pr           int
}

func (l *DeploymentHistory) Repository() string       { return l.repo }
func (l *DeploymentHistory) Base() string             { return l.base }
func (l *DeploymentHistory) Contains(sha string) bool { return l.commits[sha] }

// PullRequest identifies the commit that names this PR and whether it was named by an explicit head.
func (l *DeploymentHistory) PullRequest(number int) (sha string, byHead bool) {
	receipt := l.prs[number]
	return receipt.sha, receipt.byHead
}

// Deploy states the fallback returns; their values are the assistant root package's deploy* constants.
const (
	DeployStateIn    = "in"
	DeployStateNotIn = "not_in"
)

// DeployBaseForge answers whether head contains base on the forge (GitHub compare).
type DeployBaseForge interface {
	Contains(ctx context.Context, repo, base, head string) (contains, found bool, err error)
}

// ResolveUncertainDeploy finalizes a deploy check the forge could not settle against the running hub commit
// (state "unknown" or "unverified", as the assistant gate names them), using the believed manifest l.
//
// A local integration build can run a PR that already merged upstream while its own commit was never pushed, so
// GitHub cannot compare the merge commit with the hub commit (404 → unverified). The manifest records the merge-base
// of the deployed commit and the upstream ref ("# base: <sha>"): an upstream commit the build itself contains, so it
// is in the listed history even when origin/main later advanced. The PR is deployed when its confirmed merge
// commit is listed in the manifest history, or when the merge is an ancestor of that base and the base is itself
// listed in the deployed history (the manifest's first commit is the running hub, so every listed commit is in it).
// Every missing link or failed comparison stays fail-closed at not_in; a forge outage (unknown) is never resolved by
// the base check and keeps prior.
func (l *DeploymentHistory) ResolveUncertainDeploy(ctx context.Context, f DeployBaseForge, repo, state, merge string, prior error) (string, error) {
	if state != "unknown" && state != "unverified" {
		return state, prior
	}
	if l == nil {
		return state, prior
	}
	if state == "unknown" || merge == "" {
		return DeployStateNotIn, prior
	}
	if l.Contains(merge) {
		return DeployStateIn, nil
	}
	base := l.Base()
	if base == "" || !l.Contains(base) {
		return DeployStateNotIn, prior
	}
	contains, found, err := f.Contains(ctx, repo, merge, base)
	if err != nil {
		return DeployStateNotIn, fmt.Errorf("base compare: %w", err)
	}
	if found && contains {
		return DeployStateIn, nil
	}
	return DeployStateNotIn, prior
}

// parseDeployedCommits reads a deployed-commits file; nil when it is not one (no header, no repo, no commit).
func parseDeployedCommits(text string) *DeploymentHistory {
	l := &DeploymentHistory{prs: map[int]deploymentReceipt{}, commits: map[string]bool{}}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	first := true
	heads := map[int]string{} // "# pr:" lines: PR number → its head commit, believed once the history lists it
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			if line != DeployedCommitsHeader {
				return nil
			}
			first = false
			continue
		}
		if line == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "#"); ok {
			rest = strings.TrimSpace(rest)
			if v, ok := strings.CutPrefix(rest, "repo:"); ok {
				l.repo = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v), ".git"))
			} else if v, ok := strings.CutPrefix(rest, "base:"); ok {
				if base := strings.ToLower(strings.TrimSpace(v)); IsFullCommitSHA(base) {
					l.base = base
				}
			} else if m := prHeadLine.FindStringSubmatch(rest); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil {
					heads[n] = strings.ToLower(m[2])
				}
			}
			continue
		}
		sha, subject, _ := strings.Cut(line, " ")
		sha = strings.ToLower(sha)
		if !IsFullCommitSHA(sha) {
			continue
		}
		if l.head == "" {
			l.head = sha
		}
		l.commits[sha] = true
		commit := deploymentCommit{sha: sha, subject: subject}
		m := squashSubject.FindStringSubmatch(subject)
		if m == nil {
			m = mergeSubject.FindStringSubmatch(subject)
		}
		if m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				commit.pr = n
				if _, seen := l.prs[n]; !seen {
					l.prs[n] = deploymentReceipt{sha: sha}
				}
			}
		}
		l.history = append(l.history, commit)
	}
	if sc.Err() != nil || l.repo == "" || l.head == "" {
		return nil
	}
	for n, sha := range heads {
		if _, bySubject := l.prs[n]; !bySubject && l.commits[sha] {
			l.prs[n] = deploymentReceipt{sha: sha, byHead: true}
		}
	}
	return l
}

// runs: the file is of the commit the running hub reports (a full one, or the short one of its version).
func (l *DeploymentHistory) runs(hub string) bool {
	hub = strings.ToLower(hub)
	return len(hub) >= 7 && strings.HasPrefix(l.head, hub)
}

// DeployedCommitPaths locates the manifest in the data root, next to the running binary, or in the installation bin.
func DeployedCommitPaths(dir string) []string {
	paths := []string{filepath.Join(dir, DeployedCommitsName)}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		paths = append(paths, filepath.Join(filepath.Dir(exe), DeployedCommitsName))
	}
	bin := filepath.Join(dir, "bin", DeployedCommitsName)
	if !slices.Contains(paths, bin) {
		paths = append(paths, bin)
	}
	return paths
}

// DeploymentFiles keeps each file as last read, by path, read again when its size or time changes.
type DeploymentFiles struct {
	mu    sync.Mutex
	files map[string]deployedFile
}

type deployedFile struct {
	size int64
	mod  time.Time
	list *DeploymentHistory
}

// For returns the manifest that names the running build, or nil when none does.
func (c *DeploymentFiles) For(hub string, paths []string) *DeploymentHistory {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files == nil {
		c.files = map[string]deployedFile{}
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() > maxDeployedManifestSize {
			continue
		}
		f, ok := c.files[p]
		if !ok || f.size != st.Size() || !f.mod.Equal(st.ModTime()) {
			file, err := os.Open(p)
			if err != nil {
				continue
			}
			raw, err := io.ReadAll(io.LimitReader(file, maxDeployedManifestSize+1))
			file.Close()
			if err != nil || len(raw) > maxDeployedManifestSize {
				continue
			}
			f = deployedFile{size: st.Size(), mod: st.ModTime(), list: parseDeployedCommits(string(raw))}
			c.files[p] = f
		}
		if f.list != nil && f.list.runs(hub) {
			return f.list
		}
	}
	return nil
}

// PruneStaleDeployedCommits removes regular deployed-commits manifests in paths whose header matches
// DeployedCommitsHeader and whose first commit does not match head. Unrecognized files, symlinks, matching manifests,
// and calls with an empty or too-short head are left untouched.
func PruneStaleDeployedCommits(paths []string, head string) ([]string, error) {
	head = commitPrefix(strings.TrimSuffix(strings.TrimSpace(head), "-dirty"))
	if head == "" {
		return nil, nil
	}
	seen := make(map[string]bool, len(paths))
	var removed []string
	var errs []error
	for _, rawPath := range paths {
		if rawPath == "" {
			continue
		}
		p := filepath.Clean(rawPath)
		if seen[p] {
			continue
		}
		seen[p] = true
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() > maxDeployedManifestSize {
			continue
		}
		file, err := os.Open(p)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(file, maxDeployedManifestSize+1))
		file.Close()
		if err != nil || len(raw) > maxDeployedManifestSize {
			continue
		}
		list := parseDeployedCommits(string(raw))
		if list == nil || list.runs(head) {
			continue
		}
		if err := os.Remove(p); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		removed = append(removed, p)
	}
	return removed, errors.Join(errs...)
}

// DeployedHead recovers the running commit from the build stamp or the git-describe version.
func DeployedHead(version, commit string) string {
	if sha := commitPrefix(strings.TrimSuffix(strings.TrimSpace(commit), "-dirty")); sha != "" {
		return sha
	}
	if m := deployedDescribeHash.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return ""
}

var deployedDescribeHash = lazyre.New(`(?:-g|^)([0-9a-f]{7,40})(?:-dirty)?-[0-9]{12}$`)

// IsFullCommitSHA reports whether s is a full, unadorned Git SHA-1.
func IsFullCommitSHA(s string) bool { return len(s) == 40 && isHex(s) }

func commitPrefix(s string) string {
	if len(s) < 7 || len(s) > 40 || !isHex(s) {
		return ""
	}
	return strings.ToLower(s)
}

func isHex(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}
