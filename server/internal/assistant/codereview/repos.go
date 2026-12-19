package codereview

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Bounds for sibling repository metadata and supervisor notes in multi-repo non-git workspaces.
const (
	MaxOtherRepos     = 6
	MaxRepoLabelRunes = 64
	MaxOtherNoteRunes = 512
)

// IsNotGitRepoErr reports whether err is specifically git.review's "not a Git repository"
// refusal (proto.CodeNotGit), distinct from real runtime/git/permission/offline errors.
func IsNotGitRepoErr(err error) bool {
	if err == nil {
		return false
	}
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == proto.CodeNotGit
}

// FillSessionReviewState populates out.HasChanges and out.NotGitRepo for a session review probe.
// Missing working directories and proto.CodeNotGit refusals are normal non-Git states, not errors.
func FillSessionReviewState(out *assistantwire.SessionReviewStateResponse, cwd string, load func(string) (*proto.GitReview, string, error)) error {
	if cwd == "" {
		out.HasChanges, out.NotGitRepo = false, true
		return nil
	}
	rev, _, err := load(cwd)
	if err != nil {
		if IsNotGitRepoErr(err) {
			out.HasChanges, out.NotGitRepo = false, true
			return nil
		}
		return err
	}
	out.HasChanges = len(rev.Files) > 0 || rev.Truncated
	return nil
}

// IsNoFolderErr reports whether err is proto.CodeNoFolder.
func IsNoFolderErr(err error) bool {
	if err == nil {
		return false
	}
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == proto.CodeNoFolder
}

// IsMethodUnsupportedErr reports whether an RPC error indicates the node does not implement the method.
func IsMethodUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	var re *rpc.Error
	if errors.As(err, &re) && (re.Code == proto.CodeNodeOutdated || re.Code == "method_not_found") {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unknown method") || strings.Contains(msg, "method not found")
}

// IsFilesystemRoot reports whether p is a filesystem root on the node.
func IsFilesystemRoot(p string) bool {
	if !proto.NodeAbs(p) {
		return false
	}
	clean := proto.NodeClean(p)
	return proto.NodeClean(proto.NodeJoin(clean, "..")) == clean
}

// SafeChildName reports whether name is a safe direct child directory name for non-git repo discovery.
func SafeChildName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return false
	}
	if strings.EqualFold(name, "node_modules") || strings.EqualFold(name, "__pycache__") {
		return false
	}
	return true
}

func pathWithin(p, dir string) bool {
	if dir == "" {
		return false
	}
	p, dir = strings.ReplaceAll(proto.NodeKey(p), `\`, "/"), strings.TrimRight(strings.ReplaceAll(proto.NodeKey(dir), `\`, "/"), "/")
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// SafeRelativeRepoPath joins relative path rel under absolute directory base while refusing traversal or escape.
func SafeRelativeRepoPath(base, rel string) (string, bool) {
	if !proto.NodeAbs(base) {
		return "", false
	}
	rel = strings.TrimSpace(rel)
	if rel == "" || rel == "." || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || proto.WindowsPath(rel) {
		return "", false
	}
	parts := strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return "", false
	}
	joined := proto.NodeClean(base)
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
		joined = proto.NodeJoin(joined, part)
	}
	if !pathWithin(joined, base) || proto.NodeKey(joined) == proto.NodeKey(base) {
		return "", false
	}
	return joined, true
}

// MapPathToRealParent maps a path under parentLogical onto its corresponding path under parentReal.
func MapPathToRealParent(p, parentLogical, parentReal string, key func(string) string) string {
	if !proto.NodeAbs(p) || !proto.NodeAbs(parentLogical) || !proto.NodeAbs(parentReal) {
		return ""
	}
	pk, lk, rk := key(p), key(parentLogical), key(parentReal)
	if lk == rk || !pathWithin(pk, lk) {
		return ""
	}
	if pk == lk {
		return proto.NodeClean(parentReal)
	}
	normP := strings.ReplaceAll(proto.NodeClean(p), `\`, "/")
	normL := strings.TrimRight(strings.ReplaceAll(proto.NodeClean(parentLogical), `\`, "/"), "/")
	var suffix string
	if proto.WindowsPath(parentLogical) {
		if !strings.HasPrefix(strings.ToUpper(normP), strings.ToUpper(normL)+"/") {
			return ""
		}
		suffix = normP[len(normL)+1:]
	} else {
		var ok bool
		suffix, ok = strings.CutPrefix(normP, normL+"/")
		if !ok {
			return ""
		}
	}
	joined, ok := SafeRelativeRepoPath(parentReal, suffix)
	if !ok {
		return ""
	}
	return joined
}

// MatchesCandidatePath reports whether gotKey matches any non-empty expected key.
func MatchesCandidatePath(gotKey string, expectedKeys ...string) bool {
	if gotKey == "" {
		return false
	}
	for _, want := range expectedKeys {
		if want != "" && gotKey == want {
			return true
		}
	}
	return false
}

// NodeBase returns the final path segment of a POSIX or Windows node path.
func NodeBase(p string) string {
	clean := strings.TrimRight(strings.ReplaceAll(proto.NodeClean(p), `\`, "/"), "/")
	if clean == "" {
		return ""
	}
	if i := strings.LastIndexByte(clean, '/'); i >= 0 {
		return clean[i+1:]
	}
	return clean
}

// NodeParentAndBase returns "parent/base" when a non-drive parent segment exists, otherwise NodeBase.
func NodeParentAndBase(p string) string {
	clean := strings.TrimRight(strings.ReplaceAll(proto.NodeClean(p), `\`, "/"), "/")
	parts := strings.Split(clean, "/")
	if len(parts) >= 2 && parts[len(parts)-2] != "" && !strings.HasSuffix(parts[len(parts)-2], ":") {
		return parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
	return NodeBase(p)
}

// RepoLabels builds concise, disambiguated, rune-bounded display labels for repository roots.
func RepoLabels(roots []string) []string {
	counts := make(map[string]int, len(roots))
	bases := make([]string, len(roots))
	for i, r := range roots {
		b := NodeBase(r)
		bases[i] = b
		counts[b]++
	}
	out := make([]string, len(roots))
	for i, r := range roots {
		label := bases[i]
		if counts[bases[i]] > 1 {
			label = NodeParentAndBase(r)
		}
		if utf8.RuneCountInString(label) > MaxRepoLabelRunes {
			label = textfmt.Clip(label, MaxRepoLabelRunes-1)
		}
		out[i] = label
	}
	return out
}

// AppendOtherReposNote appends a bounded note naming sibling changed repos not included in this review round.
func AppendOtherReposNote(findings string, otherRepos []string) string {
	if len(otherRepos) == 0 {
		return findings
	}
	shown := otherRepos
	if len(shown) > MaxOtherRepos+1 {
		shown = append(slices.Clone(shown[:MaxOtherRepos]), fmt.Sprintf("等另 %d 个仓库", len(otherRepos)-MaxOtherRepos)) // i18n-ignore: supervisor prompt
	}
	note := fmt.Sprintf("注：同工作区另有其他存在改动的仓库未纳入本轮独立评审：%s", strings.Join(shown, "、")) // i18n-ignore: supervisor prompt
	if utf8.RuneCountInString(note) > MaxOtherNoteRunes {
		note = textfmt.Clip(note, MaxOtherNoteRunes-1)
	}
	if findings == "" {
		return note
	}
	budget := max(FindingMaxRunes-utf8.RuneCountInString(note)-2, 1)
	return textfmt.ClipMiddle(findings, budget) + "\n\n" + note
}

type dirListReq struct {
	Cwd  string `json:"cwd"`
	Path string `json:"path"`
}

type dirEntry struct {
	Name       string `json:"name"`
	Dir        bool   `json:"dir"`
	Symlink    bool   `json:"symlink,omitempty"`
	LinkTarget string `json:"link_target,omitempty"`
	LinkBroken bool   `json:"link_broken,omitempty"`
}

type dirListResp struct {
	Path      string     `json:"path"`
	Entries   []dirEntry `json:"entries"`
	Truncated bool       `json:"truncated"`
}

type resolveReq struct {
	Path string `json:"path"`
}

type statReq struct {
	Paths  []string `json:"paths"`
	Detail bool     `json:"detail"`
}

type pathStat struct {
	Path       string `json:"path"`
	Entry      string `json:"kind"`
	Symlink    bool   `json:"symlink,omitempty"`
	LinkTarget string `json:"link_target,omitempty"`
	LinkReal   string `json:"link_real,omitempty"`
	LinkBroken bool   `json:"link_broken,omitempty"`
}

type statResp struct {
	Stats []pathStat `json:"stats"`
}

// ResolveParentRealPath resolves dir's canonical path on machine via workspace.resolve.
func ResolveParentRealPath(ctx context.Context, host RunnerHost, machine, dir string, timeout time.Duration) (string, error) {
	if !proto.NodeAbs(dir) {
		return "", nil
	}
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var ws proto.Workspace
	err := host.Call(qctx, machine, methodWorkspaceResolve, resolveReq{Path: dir}, &ws)
	if err != nil {
		if IsMethodUnsupportedErr(err) {
			return "", nil
		}
		return "", err
	}
	if ws.Available && proto.NodeAbs(ws.Cwd) {
		return proto.NodeClean(ws.Cwd), nil
	}
	return "", nil
}

// CheckDotGitSafe inspects <repoDir>/.git via fs.stat(detail=true) to reject .git symlink escapes.
func CheckDotGitSafe(ctx context.Context, host RunnerHost, machine, repoDir, whyUnknown string, timeout time.Duration) (string, error) {
	dotGit := proto.NodeJoin(repoDir, ".git")
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var res statResp
	err := host.Call(qctx, machine, methodFsStat, statReq{Paths: []string{dotGit}, Detail: true}, &res)
	if err != nil {
		if IsMethodUnsupportedErr(err) {
			return "", nil
		}
		return whyUnknown, err
	}
	if len(res.Stats) == 0 {
		return "", nil
	}
	st := res.Stats[0]
	if st.Entry == "denied" {
		return whyUnknown, errors.New("permission denied inspecting .git")
	}
	if st.Symlink || st.LinkBroken || st.LinkTarget != "" || st.LinkReal != "" {
		return whyUnknown, nil
	}
	return "", nil
}

// VerifyRepoWorktree verifies .git safety and checks worktree.status on machine.
func VerifyRepoWorktree(ctx context.Context, host RunnerHost, machine, repoRoot, expectedLogical, expectedReal string, requireOurs bool, key func(string) string, whyUnknown, whyMain string, listTimeout, probeTimeout time.Duration) (string, error) {
	if why, err := CheckDotGitSafe(ctx, host, machine, repoRoot, whyUnknown, listTimeout); err != nil || why != "" {
		return why, err
	}
	return VerifyRepoWorktreeStatus(ctx, host, machine, repoRoot, expectedLogical, expectedReal, requireOurs, key, whyUnknown, whyMain, probeTimeout)
}

// VerifyRepoWorktreeStatus checks worktree.status on machine without re-running CheckDotGitSafe.
func VerifyRepoWorktreeStatus(ctx context.Context, host RunnerHost, machine, repoRoot, expectedLogical, expectedReal string, requireOurs bool, key func(string) string, whyUnknown, whyMain string, timeout time.Duration) (string, error) {
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var wt proto.WorktreeStatus
	if err := host.Call(qctx, machine, methodWorktreeStatus, map[string]string{"cwd": repoRoot}, &wt); err != nil {
		return whyUnknown, err
	}
	if !proto.NodeAbs(wt.Path) {
		return whyUnknown, nil
	}
	wtKey := key(wt.Path)
	if !MatchesCandidatePath(wtKey, key(repoRoot), expectedLogical, expectedReal) {
		return whyUnknown, nil
	}
	if !wt.Worktree {
		return whyMain, nil
	}
	if !proto.NodeAbs(wt.Root) || key(wt.Root) == wtKey {
		return whyUnknown, nil
	}
	if requireOurs && !wt.Ours {
		return whyUnknown, nil
	}
	return "", nil
}

// ListChildDirs lists depth-1 non-symlink subdirectories under parentDir on machine, returning parallel path, realPath,
// and aliasMatch slices ordered with alias matches first and limited to limit entries.
func ListChildDirs(ctx context.Context, host RunnerHost, machine, parentDir, parentReal string, key func(string) string, seen, aliases map[string]bool, limit int, timeout time.Duration) (paths, realPaths []string, aliasMatches []bool, err error) {
	req := dirListReq{Cwd: parentDir, Path: "."}
	callList := func(method string) (dirListResp, error) {
		var out dirListResp
		qctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		callErr := host.Call(qctx, machine, method, req, &out)
		return out, callErr
	}
	res, err := callList(methodFsTaskList)
	if err != nil && IsMethodUnsupportedErr(err) {
		res, err = callList(methodFsList)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	parentKey := key(parentDir)
	parentRealKey := ""
	if parentReal != "" {
		parentRealKey = key(parentReal)
	}
	type item struct {
		path, real string
		alias      bool
	}
	var prioritized, others []item
	for _, e := range res.Entries {
		if !e.Dir || e.Symlink || e.LinkBroken || e.LinkTarget != "" || !SafeChildName(e.Name) {
			continue
		}
		child := proto.NodeJoin(parentDir, e.Name)
		if !proto.NodeAbs(child) {
			continue
		}
		childKey := key(child)
		if childKey == parentKey || !pathWithin(childKey, parentKey) || seen[childKey] {
			continue
		}
		childReal := ""
		if parentReal != "" {
			childReal = proto.NodeJoin(parentReal, e.Name)
			childRealKey := key(childReal)
			if childRealKey == parentRealKey || !pathWithin(childRealKey, parentRealKey) || seen[childRealKey] {
				continue
			}
			seen[childRealKey] = true
		}
		seen[childKey] = true
		cand := item{path: child, real: childReal, alias: aliases[strings.ToLower(e.Name)]}
		if cand.alias {
			prioritized = append(prioritized, cand)
		} else {
			others = append(others, cand)
		}
	}
	cmpItem := func(a, b item) int { return strings.Compare(key(a.path), key(b.path)) }
	slices.SortFunc(prioritized, cmpItem)
	slices.SortFunc(others, cmpItem)
	all := append(prioritized, others...)
	if len(all) > limit {
		all = all[:limit]
	}
	paths = make([]string, len(all))
	realPaths = make([]string, len(all))
	aliasMatches = make([]bool, len(all))
	for i, it := range all {
		paths[i], realPaths[i], aliasMatches[i] = it.path, it.real, it.alias
	}
	return paths, realPaths, aliasMatches, nil
}

// SelectPrimaryRepo deduplicates and deterministically picks the primary changed repo index, updated scope line,
// and bounded sibling-repo labels.
func SelectPrimaryRepo(
	n int,
	root func(int) string,
	bound func(int) bool,
	aliasMatch func(int) bool,
	rev func(int) *proto.GitReview,
	scope func(int) string,
	key func(string) string,
) (chosenIdx int, outScope string, otherRepos []string) {
	deduped := make([]int, 0, n)
	seenRoot := map[string]bool{}
	for i := range n {
		rk := key(root(i))
		if seenRoot[rk] {
			continue
		}
		seenRoot[rk] = true
		deduped = append(deduped, i)
	}
	slices.SortFunc(deduped, func(a, b int) int {
		if ba, bb := bound(a), bound(b); ba != bb {
			if ba {
				return -1
			}
			return 1
		}
		if aa, ab := aliasMatch(a), aliasMatch(b); aa != ab {
			if aa {
				return -1
			}
			return 1
		}
		ra, rb := rev(a), rev(b)
		if ra.Truncated != rb.Truncated {
			if ra.Truncated {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(len(rb.Files), len(ra.Files)); c != 0 {
			return c
		}
		return strings.Compare(key(root(a)), key(root(b)))
	})
	chosenIdx = deduped[0]
	outScope = scope(chosenIdx)
	if len(deduped) > 1 {
		roots := make([]string, len(deduped))
		for i, idx := range deduped {
			roots[i] = root(idx)
		}
		labels := RepoLabels(roots)
		others := labels[1:]
		shownCount := min(len(others), MaxOtherRepos)
		otherRepos = append([]string(nil), others[:shownCount]...)
		otherDetails := make([]string, 0, shownCount+1)
		for i := 1; i <= shownCount; i++ {
			r := rev(deduped[i])
			if r.Truncated {
				otherDetails = append(otherDetails, fmt.Sprintf("%s（多文件）", labels[i])) // i18n-ignore: the reviewer's prompt, as agents/review.md
			} else {
				otherDetails = append(otherDetails, fmt.Sprintf("%s（%d 个文件）", labels[i], len(r.Files))) // i18n-ignore: the reviewer's prompt, as agents/review.md
			}
		}
		if extra := len(others) - shownCount; extra > 0 {
			summary := fmt.Sprintf("等另 %d 个仓库", extra) // i18n-ignore: the reviewer's prompt, as agents/review.md
			otherRepos = append(otherRepos, summary)
			otherDetails = append(otherDetails, summary)
		}
		outScope = fmt.Sprintf("%s（仓库 %s；同工作区另有 %d 个仓库存在改动：%s，本轮仅独立评审主改动仓库）", // i18n-ignore: the reviewer's prompt, as agents/review.md
			outScope, labels[0], len(others), strings.Join(otherDetails, "、"))
	}
	return chosenIdx, outScope, otherRepos
}

// ProbeRepoCandidate validates a single candidate directory's .git safety, git.review diff, containment, and worktree ownership.
func ProbeRepoCandidate(
	ctx context.Context,
	host RunnerHost,
	machine, path, realPath string,
	bound, underParent bool,
	parentKey, parentRealKey string,
	key func(string) string,
	whyUnknown, whyMain string,
	listTimeout, probeTimeout time.Duration,
) (repoRoot string, rev *proto.GitReview, scope string, isGit, mainCheckout, unverified bool, err error) {
	if dotGitWhy, dotGitErr := CheckDotGitSafe(ctx, host, machine, path, whyUnknown, listTimeout); dotGitErr != nil {
		return "", nil, "", false, false, false, dotGitErr
	} else if dotGitWhy != "" {
		return "", nil, "", false, false, true, nil
	}
	rev, scope, err = ReviewChange(ctx, host, machine, path, probeTimeout)
	if err != nil {
		if IsNotGitRepoErr(err) || (!bound && IsNoFolderErr(err)) {
			return "", nil, "", false, false, false, nil
		}
		return "", nil, "", false, false, false, err
	}
	if !proto.NodeAbs(rev.Root) {
		return "", nil, "", false, false, true, nil
	}
	rootKey := key(rev.Root)
	expectedLogical := key(path)
	expectedReal := ""
	if realPath != "" {
		expectedReal = key(realPath)
	}
	if !MatchesCandidatePath(rootKey, expectedLogical, expectedReal) {
		return "", nil, "", false, false, true, nil
	}
	if underParent {
		inLogical := pathWithin(rootKey, parentKey) && rootKey != parentKey
		inReal := parentRealKey != "" && pathWithin(rootKey, parentRealKey) && rootKey != parentRealKey
		if !inLogical && !inReal {
			return "", nil, "", false, false, true, nil
		}
	}
	repoRoot = proto.NodeClean(rev.Root)
	var wtWhy string
	var wtErr error
	if key(repoRoot) == expectedLogical {
		wtWhy, wtErr = VerifyRepoWorktreeStatus(ctx, host, machine, repoRoot, expectedLogical, expectedReal, !bound, key, whyUnknown, whyMain, probeTimeout)
	} else {
		wtWhy, wtErr = VerifyRepoWorktree(ctx, host, machine, repoRoot, expectedLogical, expectedReal, !bound, key, whyUnknown, whyMain, listTimeout, probeTimeout)
	}
	if wtErr != nil {
		return "", nil, "", false, false, false, wtErr
	}
	switch wtWhy {
	case whyMain:
		return "", nil, "", false, true, false, nil
	case whyUnknown:
		return "", nil, "", false, false, true, nil
	}
	return repoRoot, rev, scope, true, false, false, nil
}

// IsUnsafeChildDiscoveryDir reports whether dir is a filesystem root, macOS temp root, or an ancestor containing home.
func IsUnsafeChildDiscoveryDir(dir, home, homeReal string, key func(string) string) bool {
	if !proto.NodeAbs(dir) || IsFilesystemRoot(dir) {
		return true
	}
	switch key(dir) {
	case "/private/tmp", "/private/var/tmp":
		return true
	}
	rawDir := proto.NodeKey(dir)
	if proto.NodeAbs(home) && pathWithin(proto.NodeKey(home), rawDir) {
		return true
	}
	return proto.NodeAbs(homeReal) && pathWithin(proto.NodeKey(homeReal), rawDir)
}

// VerifyOutsideGitRepo confirms via worktree.status that dir is outside any Git repository.
func VerifyOutsideGitRepo(ctx context.Context, host RunnerHost, machine, dir, whyUnknown, whyMain string, timeout time.Duration) string {
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var git proto.WorktreeStatus
	if err := host.Call(qctx, machine, methodWorktreeStatus, map[string]string{"cwd": dir}, &git); err != nil {
		return whyUnknown
	}
	if git.Path != "" {
		if !git.Worktree {
			return whyMain
		}
		return whyUnknown
	}
	return ""
}

// MatchReviewDirOccupancy builds pure path/session matchers for targetDir/bound and reports whether any active peer
// session on the machine already occupies the same physical tree or directory.
func MatchReviewDirOccupancy(worker proto.Session, targetDir, bound string, list []proto.Session, key func(string) string) (usesPath func(string) bool, usesTree func(proto.Session) bool, peerOccupied bool) {
	root := ""
	if proto.NodeAbs(targetDir) {
		root = key(targetDir)
	}
	if root == "" && bound == "" {
		return nil, nil, false
	}
	var nested []string
	if root != "" {
		for _, row := range list {
			if proto.NodeAbs(row.Worktree) {
				if dir := key(row.Worktree); dir != root && pathWithin(dir, root) {
					nested = append(nested, dir)
				}
			}
		}
	}
	usesPath = func(path string) bool {
		if !proto.NodeAbs(path) {
			return false
		}
		dir := key(path)
		inRoot := root != "" && pathWithin(dir, root)
		inBound := bound != "" && pathWithin(dir, bound)
		return (inRoot || inBound) && !slices.ContainsFunc(nested, func(other string) bool {
			return pathWithin(dir, other)
		})
	}
	usesTree = func(row proto.Session) bool {
		if proto.NodeAbs(row.Worktree) {
			return root != "" && key(row.Worktree) == root
		}
		return usesPath(cmp.Or(row.WorkspaceCwd, row.Cwd))
	}
	for _, other := range list {
		if other.SessionID == worker.SessionID || (other.Status == proto.StatusOffline || other.Status == proto.StatusInterrupted) &&
			!other.Starting && !other.BackgroundWorking && other.Loop == nil {
			continue
		}
		if usesTree(other) {
			return usesPath, usesTree, true
		}
	}
	return usesPath, usesTree, false
}
